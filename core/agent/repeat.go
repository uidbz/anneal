package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/deepnoodle-ai/dive"
)

const (
	longSearchThreshold = 5 * time.Second

	// maxBlockedShapeRetries is how many additional blocked attempts are
	// tolerated before the guard aborts the run. One blocked result is
	// delivered so the model can adapt (switch tools/report); retrying the
	// same blocked shape again ends the run instead of looping.
	maxBlockedShapeRetries = 1
)

type staticOutputState struct {
	hash string
	n    int
}

// repeatGuard catches the issue #13 pattern: the model retries the same
// failing call (sometimes with a slightly different pattern or command)
// instead of changing approach. For Grep/Bash failures it counts by call
// shape: the first failure adds a warning to the result, and after two
// failures another call with the same shape is blocked before execution.
// It also detects successful Bash calls returning byte-identical output
// (static results) and budgets broad filesystem searches or rejects
// unbounded ones.
type repeatGuard struct {
	mu     sync.Mutex
	counts map[string]int
	blocks map[string]int
	static map[string]staticOutputState
	broad  int
	cwd    string
}

func newRepeatGuard() *repeatGuard {
	return &repeatGuard{counts: map[string]int{}, blocks: map[string]int{}, static: map[string]staticOutputState{}}
}

// staticCallKey identifies a Bash invocation whose successful output can be
// compared across repeats. Description changes are ignored; command and
// working directory are kept.
func staticCallKey(tool string, input []byte) string {
	if tool != "Bash" {
		return ""
	}
	m := decodeRawObject(input)
	cmd := rawString(m, "command")
	if cmd == "" {
		return ""
	}
	return "Bash\x00" + rawString(m, "working_directory") + "\x00" + cmd
}

// noteSuccess records one successful Bash result. When two consecutive runs
// of the same call return byte-identical output, the second result gets a
// "result is static" warning; the next call is blocked by decide/check.
func (g *repeatGuard) noteSuccess(tool string, input []byte, output string) string {
	key := staticCallKey(tool, input)
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(output))
	hash := hex.EncodeToString(sum[:])
	g.mu.Lock()
	if g.static == nil {
		g.static = map[string]staticOutputState{}
	}
	st := g.static[key]
	if st.hash == hash {
		st.n++
	} else {
		st = staticOutputState{hash: hash, n: 1}
	}
	g.static[key] = st
	g.mu.Unlock()
	if st.n >= 2 {
		return fmt.Sprintf("This %s call returned byte-identical output %d times in a row. The result is static: do not repeat it; move on to the next blocker or change approach.", tool, st.n)
	}
	return ""
}

func (g *repeatGuard) staticOutput(tool string, input []byte) (int, bool) {
	key := staticCallKey(tool, input)
	if key == "" {
		return 0, false
	}
	g.mu.Lock()
	st := g.static[key]
	g.mu.Unlock()
	return st.n, st.n >= 2
}

func (g *repeatGuard) resetStatic(tool string, input []byte) {
	key := staticCallKey(tool, input)
	if key == "" {
		return
	}
	g.mu.Lock()
	delete(g.static, key)
	g.mu.Unlock()
}

type guardDecision struct {
	message  string
	blockKey string
}

// preCheck runs before permission checks and execution. It returns a message
// when the call should be denied without prompting the user.
func (g *repeatGuard) preCheck(tool string, input []byte) string {
	msg, _ := g.check(tool, input)
	return msg
}

// check is preCheck plus escalation: when the model keeps sending a call
// shape that is already blocked, abort=true tells the hook to stop the run
// with HookAbortError instead of returning another denial to loop on.
func (g *repeatGuard) check(tool string, input []byte) (msg string, abort bool) {
	d := g.decide(tool, input)
	if d.message == "" {
		return "", false
	}
	g.mu.Lock()
	if g.blocks == nil {
		g.blocks = map[string]int{}
	}
	g.blocks[d.blockKey]++
	n := g.blocks[d.blockKey]
	g.mu.Unlock()
	if n > maxBlockedShapeRetries {
		return fmt.Sprintf("%sthis %s call shape was already blocked and has now been repeated %d times; stopping the run instead of looping. Switch tools or report what you have to the user.", guardBlockPrefix, tool, n), true
	}
	return d.message, false
}

func (g *repeatGuard) decide(tool string, input []byte) guardDecision {
	if msg := unboundedSearchMessage(tool, input); msg != "" {
		return guardDecision{message: msg, blockKey: "unbounded|" + guardShape(tool, input)}
	}
	if n, static := g.staticOutput(tool, input); static {
		return guardDecision{
			message:  fmt.Sprintf("%sthis %s call already returned byte-identical output %d times; the result is static. Do not repeat it: move on to the next blocker or change approach.", guardBlockPrefix, tool, n),
			blockKey: "static|" + staticCallKey(tool, input),
		}
	}
	if isRepeatGuardedTool(tool) {
		key := guardShape(tool, input)
		g.mu.Lock()
		n := g.counts[key]
		g.mu.Unlock()
		shellSearch := tool == "Bash" && isBashShellSearchInput(input)
		if shellSearch && n >= 1 {
			return guardDecision{
				message:  fmt.Sprintf("%sthis Bash search call shape has already failed %d time(s). Do not retry Bash ls/grep/find pipelines: switch to the Grep, Glob, or ListDirectory tool with a path/filter, or ask the user for a hint.", guardBlockPrefix, n),
				blockKey: key,
			}
		}
		if n >= 2 {
			if tool == "Bash" && isBashListingInput(input) {
				return guardDecision{
					message:  fmt.Sprintf("%sthis Bash ls/diff call shape has already failed %d times. Do not rephrase the pipeline: use ListDirectory for directory listings and Grep or Read to inspect or compare files, or ask the user for a hint.", guardBlockPrefix, n),
					blockKey: key,
				}
			}
			return guardDecision{
				message:  fmt.Sprintf("%sthis %s call shape has already failed %d times. Change the path/filters or switch to Read/Grep/Glob/ListDirectory; if you still do not know where to look, ask the user for a hint.", guardBlockPrefix, tool, n),
				blockKey: key,
			}
		}
	}
	if isBroadSearch(tool, input, g.cwd) {
		g.mu.Lock()
		g.broad++
		n := g.broad
		g.mu.Unlock()
		if n > broadSearchBudget {
			return guardDecision{
				message:  fmt.Sprintf("%s%d broad filesystem searches already ran in this turn. Stop widening the search: ask the user for a hint (which repository or directory?) or use a targeted path/filter.", guardBlockPrefix, n-1),
				blockKey: "broad",
			}
		}
	}
	return guardDecision{}
}

func isRepeatGuardedTool(tool string) bool {
	return tool == "Grep" || tool == "Bash"
}

// guardedPreTool is the main and subagent PreToolUse hook: repeat/search
// guards run before the permission check so a blocked call never prompts the
// user, and timing starts only after permission is granted.
func (r *Runner) guardedPreTool(guard *repeatGuard) dive.PreToolUseHook {
	return func(ctx context.Context, hctx *dive.HookContext) error {
		if hctx != nil && hctx.Call != nil {
			if msg, abort := guard.check(hctx.Call.Name, hctx.Call.Input); msg != "" {
				if abort {
					return dive.AbortGeneration(msg)
				}
				return fmt.Errorf("%s", msg)
			}
		}
		if err := r.permissionHook(ctx, hctx); err != nil {
			return err
		}
		guard.markStart(hctx)
		return nil
	}
}

// guardShape returns the grouping key for a guarded call. Grep ignores the
// pattern and output mode so changing only the regex on the same path still
// counts as the same failing shape; narrowing path/glob/type changes it.
func guardShape(tool string, input []byte) string {
	m := decodeRawObject(input)
	switch tool {
	case "Grep":
		p := rawString(m, "path")
		if p != "" {
			p = filepath.Clean(p)
		}
		return fmt.Sprintf("Grep|path=%s|glob=%s|type=%s|i=%t|ml=%t",
			p, rawString(m, "glob"), rawString(m, "type"), rawBool(m, "-i"), rawBool(m, "multiline"))
	case "Bash":
		return bashShape(rawString(m, "command"))
	}
	return tool
}

// hook runs after a tool failure. It records the failure and appends the
// warning directly to the tool result (as well as AdditionalContext when no
// tool result object exists) so the model sees it in the failing result.
func (g *repeatGuard) hook() dive.PostToolUseFailureHook {
	return func(_ context.Context, hctx *dive.HookContext) error {
		if hctx == nil || hctx.Call == nil {
			return nil
		}
		if isGuardBlockedResult(hctx.Result) {
			return nil
		}
		_ = g.takeStart(hctx)
		name := hctx.Call.Name
		g.resetStatic(name, hctx.Call.Input)
		guarded := isRepeatGuardedTool(name)
		key := guardShape(name, hctx.Call.Input)
		if !guarded {
			key += "\x00" + errorClass(hctx.Result)
		}
		g.mu.Lock()
		if g.counts == nil {
			g.counts = map[string]int{}
		}
		g.counts[key]++
		n := g.counts[key]
		g.mu.Unlock()
		if !guarded && n < 2 {
			return nil
		}
		var msg string
		if guarded {
			shellSearch := name == "Bash" && isBashShellSearchInput(hctx.Call.Input)
			listing := name == "Bash" && isBashListingInput(hctx.Call.Input)
			switch {
			case shellSearch && n == 1:
				msg = "This Bash search call failed. Do not retry it with another ls/grep/find pipeline or a slightly different pattern: switch to the Grep, Glob, or ListDirectory tool with a path and filter, or ask the user for a hint."
			case shellSearch:
				msg = fmt.Sprintf("This Bash search shape has failed %d times; do not retry it. Use the Grep, Glob, or ListDirectory tool instead, or ask the user for a hint.", n)
			case listing && n == 1:
				msg = "This Bash ls/diff listing call failed. Do not rephrase the pipeline: use ListDirectory to list directories and Grep or Read to inspect or compare files, or ask the user for a hint."
			case listing:
				msg = fmt.Sprintf("This Bash ls/diff call shape has failed %d times; the next call with the same shape will be blocked. Switch to ListDirectory, Grep, or Read instead of rephrasing the pipeline.", n)
			case n == 1:
				msg = fmt.Sprintf("This %s call failed. Do not retry the same call shape with a slightly different pattern: narrow the path/filters, switch tools, or stop and ask the user for a hint.", name)
			default:
				msg = fmt.Sprintf("This %s call shape has failed %d times; the next call with the same shape will be blocked. Change the path/filters or switch to Read/Grep/Glob/ListDirectory; if you still do not know where to look, ask the user for a hint.", name, n)
			}
		} else {
			msg = fmt.Sprintf("This %s call failed the same way %d times. Do not retry the same call shape: change the arguments, pass the required context, or switch tools (Read/Grep/Glob).", name, n)
		}
		appendGuardContext(hctx, msg)
		return nil
	}
}

// postHook adds a warning after a search that took several seconds, even if
// it succeeded, so the model narrows the next search or asks the user. It
// also flags successful Bash calls whose output is byte-identical to the
// previous run so the model stops polling a static verification result.
func (g *repeatGuard) postHook() dive.PostToolUseHook {
	return func(_ context.Context, hctx *dive.HookContext) error {
		if hctx == nil || hctx.Call == nil {
			return nil
		}
		if hctx.Result != nil && hctx.Result.Result != nil && !isGuardBlockedResult(hctx.Result) {
			if msg := g.noteSuccess(hctx.Call.Name, hctx.Call.Input, toolResultText(hctx.Result.Result)); msg != "" {
				appendGuardContext(hctx, msg)
			}
		}
		started := g.takeStart(hctx)
		if started.IsZero() {
			return nil
		}
		d := time.Since(started)
		if d < longSearchThreshold || !isSearchCall(hctx.Call.Name, hctx.Call.Input) {
			return nil
		}
		msg := fmt.Sprintf("This %s search took %s. Do not widen it: narrow the path/filters or ask the user for a hint.", hctx.Call.Name, d.Round(time.Second))
		appendGuardContext(hctx, msg)
		return nil
	}
}

func appendGuardContext(hctx *dive.HookContext, msg string) {
	if hctx.Result != nil && hctx.Result.Result != nil {
		hctx.Result.Result.Content = append(hctx.Result.Result.Content, &dive.ToolResultContent{
			Type: dive.ToolResultContentTypeText, Text: "\n\n" + msg,
		})
		return
	}
	hctx.AdditionalContext = msg
}

func isGuardBlockedResult(res *dive.ToolCallResult) bool {
	if res == nil || res.Result == nil {
		return false
	}
	text := strings.TrimSpace(toolResultText(res.Result))
	return strings.HasPrefix(text, guardBlockPrefix)
}

// markStart records when a tool call was actually allowed to start (after
// permission wait) so postHook can measure search duration.
func (g *repeatGuard) markStart(hctx *dive.HookContext) {
	if hctx == nil || hctx.Call == nil || hctx.Values == nil {
		return
	}
	m, _ := hctx.Values[guardStartKey].(map[string]time.Time)
	if m == nil {
		m = map[string]time.Time{}
		hctx.Values[guardStartKey] = m
	}
	m[hctx.Call.ID] = time.Now()
}

func (g *repeatGuard) takeStart(hctx *dive.HookContext) time.Time {
	if hctx == nil || hctx.Call == nil || hctx.Values == nil {
		return time.Time{}
	}
	m, _ := hctx.Values[guardStartKey].(map[string]time.Time)
	if m == nil {
		return time.Time{}
	}
	t := m[hctx.Call.ID]
	delete(m, hctx.Call.ID)
	return t
}

const guardStartKey = "anneal.repeat.start"

// errorClass is a stable fingerprint of a tool failure (first line, clipped).
func errorClass(res *dive.ToolCallResult) string {
	text := ""
	if res != nil {
		switch {
		case res.Error != nil:
			text = res.Error.Error()
		case res.Result != nil:
			text = toolResultText(res.Result)
		}
	}
	text = strings.ToLower(strings.TrimSpace(text))
	if i := strings.IndexByte(text, '\n'); i > 0 {
		text = text[:i]
	}
	if len(text) > 160 {
		text = text[:160]
	}
	return text
}
