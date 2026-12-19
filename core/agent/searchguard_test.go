package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/deepnoodle-ai/dive"
	"github.com/deepnoodle-ai/dive/llm"
)

func TestSearchGuardUnbounded(t *testing.T) {
	for _, p := range []string{"/", "/home", "/go/src", "/usr", "/var", "~", "$HOME"} {
		if !unboundedPath(p) {
			t.Errorf("unboundedPath(%q) = false", p)
		}
	}
	for _, p := range []string{"", ".", "./src", "/tmp/opencode", "/go/src/github.com/uidbz", "/go/src/github.com/uidbz/tie"} {
		if unboundedPath(p) {
			t.Errorf("unboundedPath(%q) = true", p)
		}
	}
	for _, cmd := range []string{
		"find / -xdev -type d -name 'gentoo-setup'",
		"find / -maxdepth 4 -iname '*gentoo*'",
		"grep -rl foo /go/src",
		"grep -r -e /foo /go/src",
		"rg foo /",
		"ls -R /",
		"cd /tmp && find / -name x",
	} {
		if !unboundedBashSearch(cmd) {
			t.Errorf("unboundedBashSearch(%q) = false", cmd)
		}
	}
	for _, cmd := range []string{
		"find /go/src/github.com/uidbz/tie -name '*.go'",
		"grep -rl foo /go/src/github.com/uidbz/tie",
		"grep -r '/service/' .",
		"grep -r '/service/' /go/src/github.com/uidbz/tie",
		"grep -n foo main.go",
		"go test ./...",
		"curl -s http://storage:1163/api/services",
		"ls ~",
	} {
		if unboundedBashSearch(cmd) {
			t.Errorf("unboundedBashSearch(%q) = true", cmd)
		}
	}
	if got := unboundedSearchMessage("Bash", []byte(`{"command":"find / -name x"}`)); !strings.HasPrefix(got, guardBlockPrefix) {
		t.Fatalf("Bash search message = %q", got)
	}
	if got := unboundedSearchMessage("Grep", []byte(`{"path":"/go/src/github.com/uidbz"}`)); got != "" {
		t.Fatalf("targeted parent path was rejected: %q", got)
	}
}

func TestBashShape(t *testing.T) {
	cases := map[string]string{
		"find / -xdev -name x":                         "Bash|search:find",
		"grep -rl foo /go/src/github.com/uidbz":        "Bash|search:grep",
		"go test ./...":                                "Bash|go test",
		"ls ~":                                         "Bash|ls ~",
		"ls /repo | grep foo":                          "Bash|search:ls|grep",
		"cd /repo && ls | grep foo":                    "Bash|search:ls|grep",
		"ls /repo | sort > /tmp/a; diff /tmp/a /tmp/b": "Bash|ls /repo",
		"go test ./... | grep FAIL":                    "Bash|go test",
	}
	for cmd, want := range cases {
		if got := bashShape(cmd); got != want {
			t.Errorf("bashShape(%q) = %q, want %q", cmd, got, want)
		}
	}
	// Different paths must not share a plain-ls shape (a diff exit 1 on one
	// directory cannot poison listing another directory).
	if a, b := bashShape("ls /one/path | sort; diff /tmp/a /tmp/b"), bashShape("ls /two/path | sort; diff /tmp/a /tmp/b"); a == b {
		t.Fatalf("unrelated ls paths share shape %q", a)
	}
}

func TestBashShellSearchOneStrike(t *testing.T) {
	for _, cmd := range []string{
		"ls /repo | grep foo",
		"cd /repo && ls -la | grep foo",
		"find /repo -name '*.go'",
		"grep -rn foo /repo",
		"rg foo /repo",
		"ls -R /repo",
	} {
		if !isBashShellSearch(cmd) {
			t.Errorf("isBashShellSearch(%q) = false", cmd)
		}
	}
	for _, cmd := range []string{
		"ls /repo | sort > /tmp/a; ls /other | sort > /tmp/b; diff /tmp/a /tmp/b",
		"ls -la /repo",
		"go test ./... | grep FAIL",
		"go test ./...",
		"git status",
		"curl -s http://storage:1163/api/services",
	} {
		if isBashShellSearch(cmd) {
			t.Errorf("isBashShellSearch(%q) = true", cmd)
		}
	}
	// A compound ls/diff failure must not block an unrelated ls command.
	g0 := newRepeatGuard()
	g0.cwd = "/var/lib/anneal/work"
	h0 := &dive.HookContext{
		Call:   &llm.ToolUseContent{ID: "d1", Name: "Bash", Input: json.RawMessage(`{"command":"ls /one/path | sort > /tmp/a; diff /tmp/a /tmp/b"}`)},
		Result: &dive.ToolCallResult{Result: dive.NewToolResultError("Exit code 1")},
	}
	if err := g0.hook()(context.Background(), h0); err != nil {
		t.Fatal(err)
	}
	if msg := g0.preCheck("Bash", []byte(`{"command":"ls -la /two/path"}`)); msg != "" {
		t.Fatalf("unrelated ls blocked after diff failure: %q", msg)
	}

	g := newRepeatGuard()
	g.cwd = "/var/lib/anneal/work"
	hook := g.hook()
	first := &dive.HookContext{
		Call:   &llm.ToolUseContent{ID: "b1", Name: "Bash", Input: json.RawMessage(`{"command":"ls /repo | grep foo"}`)},
		Result: &dive.ToolCallResult{Result: dive.NewToolResultError("exit status 1")},
	}
	if err := hook(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if got := toolResultText(first.Result.Result); !strings.Contains(got, "Grep, Glob, or ListDirectory") {
		t.Fatalf("first Bash search failure tool hint missing: %q", got)
	}
	// The next same-shape Bash search is blocked immediately (one strike),
	// even with a different pattern/path.
	retry := json.RawMessage(`{"command":"ls /other | grep bar"}`)
	if msg := g.preCheck("Bash", retry); !strings.HasPrefix(msg, guardBlockPrefix) || !strings.Contains(msg, "Grep, Glob, or ListDirectory") {
		t.Fatalf("Bash search retry not blocked with tool hint: %q", msg)
	}
	// Non-search Bash keeps the two-strike behavior.
	for i := 0; i < 2; i++ {
		h := &dive.HookContext{
			Call:   &llm.ToolUseContent{ID: "t", Name: "Bash", Input: json.RawMessage(`{"command":"go test ./..."}`)},
			Result: &dive.ToolCallResult{Result: dive.NewToolResultError("exit status 1")},
		}
		if err := hook(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
	if msg := g.preCheck("Bash", []byte(`{"command":"go test ./pkg"}`)); !strings.HasPrefix(msg, guardBlockPrefix) {
		t.Fatalf("non-search Bash shape not blocked after two failures: %q", msg)
	}
}

func TestBashListingBlockSuggestsToolsAndAbortsOnRepeat(t *testing.T) {
	g := newRepeatGuard()
	g.cwd = "/var/lib/anneal/work"
	hook := g.hook()
	cmd1 := `{"command":"ls /repo | sort > /tmp/a; diff /tmp/a /tmp/b"}`
	cmd2 := `{"command":"ls /repo | sort > /tmp/a && diff /tmp/a /tmp/b"}`
	for i, raw := range []string{cmd1, cmd2} {
		h := &dive.HookContext{
			Call:   &llm.ToolUseContent{ID: "l", Name: "Bash", Input: json.RawMessage(raw)},
			Result: &dive.ToolCallResult{Result: dive.NewToolResultError("Exit code 1")},
		}
		if err := hook(context.Background(), h); err != nil {
			t.Fatal(err)
		}
		if got := toolResultText(h.Result.Result); !strings.Contains(got, "ListDirectory") || !strings.Contains(got, "Grep") {
			t.Fatalf("listing failure %d hint missing tool names: %q", i+1, got)
		}
	}
	// The rephrased pipeline shares the same shape and is blocked with a
	// tool-switch instruction, not a generic "change path/filters".
	if msg := g.preCheck("Bash", json.RawMessage(cmd2)); !strings.HasPrefix(msg, guardBlockPrefix) ||
		!strings.Contains(msg, "ListDirectory") || !strings.Contains(msg, "Grep") ||
		!strings.Contains(msg, "Do not rephrase") {
		t.Fatalf("listing block hint missing: %q", msg)
	}
	// Retrying the blocked shape aborts immediately.
	r := &Runner{}
	err := r.guardedPreTool(g)(context.Background(), &dive.HookContext{
		Tool: &captureTool{},
		Call: &llm.ToolUseContent{Name: "Bash", Input: json.RawMessage(cmd2)},
	})
	var abort *dive.HookAbortError
	if !errors.As(err, &abort) {
		t.Fatalf("blocked listing repeat did not abort: %v", err)
	}
}

func TestStaticBashOutputBlocked(t *testing.T) {
	g := newRepeatGuard()
	post := g.postHook()
	input := json.RawMessage(`{"command":"git status --short"}`)
	run := func(id, output string) *dive.HookContext {
		h := &dive.HookContext{
			Call:   &llm.ToolUseContent{ID: id, Name: "Bash", Input: input},
			Result: &dive.ToolCallResult{Result: dive.NewToolResultText(output)},
		}
		if err := post(context.Background(), h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	h1 := run("1", " M main.go\n")
	if got := toolResultText(h1.Result.Result); strings.Contains(got, "byte-identical") {
		t.Fatalf("static warning after first result: %q", got)
	}
	h2 := run("2", " M main.go\n")
	if got := toolResultText(h2.Result.Result); !strings.Contains(got, "byte-identical output 2 times") ||
		!strings.Contains(got, "move on to the next blocker") {
		t.Fatalf("static warning missing on second identical result: %q", got)
	}
	msg := g.preCheck("Bash", input)
	if !strings.HasPrefix(msg, guardBlockPrefix) || !strings.Contains(msg, "static") ||
		!strings.Contains(msg, "move on") {
		t.Fatalf("static Bash call not blocked: %q", msg)
	}
	// Changing output means the result is not static; a fresh call key is
	// allowed and an oscillation resets the repeat count.
	g2 := newRepeatGuard()
	post2 := g2.postHook()
	cmd := json.RawMessage(`{"command":"stat /tmp/x"}`)
	for i, out := range []string{"a", "b", "a"} {
		h := &dive.HookContext{
			Call:   &llm.ToolUseContent{ID: fmt.Sprintf("s%d", i), Name: "Bash", Input: cmd},
			Result: &dive.ToolCallResult{Result: dive.NewToolResultText(out)},
		}
		if err := post2(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
	if msg := g2.preCheck("Bash", cmd); msg != "" {
		t.Fatalf("changing output was treated as static: %q", msg)
	}
	// A failed run clears the static history for that call.
	g3 := newRepeatGuard()
	post3, fail3 := g3.postHook(), g3.hook()
	for i := 0; i < 2; i++ {
		h := &dive.HookContext{
			Call:   &llm.ToolUseContent{ID: fmt.Sprintf("c%d", i), Name: "Bash", Input: input},
			Result: &dive.ToolCallResult{Result: dive.NewToolResultText("same")},
		}
		if err := post3(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
	fail := &dive.HookContext{
		Call:   &llm.ToolUseContent{ID: "f", Name: "Bash", Input: input},
		Result: &dive.ToolCallResult{Result: dive.NewToolResultError("exit status 1")},
	}
	if err := fail3(context.Background(), fail); err != nil {
		t.Fatal(err)
	}
	if msg := g3.preCheck("Bash", input); msg != "" {
		t.Fatalf("failure did not clear static history: %q", msg)
	}
}

func TestRepeatGuardSameSearchShape(t *testing.T) {
	g := newRepeatGuard()
	g.cwd = "/var/lib/anneal/work"
	hook := g.hook()
	call := func(pattern, id string) *dive.HookContext {
		return &dive.HookContext{
			Call: &llm.ToolUseContent{
				ID:    id,
				Name:  "Grep",
				Input: json.RawMessage(`{"path":"/go/src/github.com/uidbz","pattern":"` + pattern + `"}`),
			},
			Result: &dive.ToolCallResult{
				Result: dive.NewToolResultError("Search incomplete: permission denied"),
			},
		}
	}
	h1 := call("gentoo-setup", "1")
	if err := hook(context.Background(), h1); err != nil {
		t.Fatal(err)
	}
	if got := toolResultText(h1.Result.Result); !strings.Contains(got, "Do not retry the same call shape") {
		t.Fatalf("first failure hint missing: %q", got)
	}
	// After one failure the same shape is still allowed.
	if msg := g.preCheck("Grep", h1.Call.Input); msg != "" {
		t.Fatalf("preCheck blocked after one failure: %q", msg)
	}
	h2 := call("gentoo", "2") // different pattern, same path shape
	if err := hook(context.Background(), h2); err != nil {
		t.Fatal(err)
	}
	if got := toolResultText(h2.Result.Result); !strings.Contains(got, "next call with the same shape will be blocked") {
		t.Fatalf("second failure hint missing: %q", got)
	}
	if msg := g.preCheck("Grep", h1.Call.Input); !strings.HasPrefix(msg, guardBlockPrefix) {
		t.Fatalf("same shape not blocked after two failures: %q", msg)
	}
	// Narrowing the path changes the shape and is allowed.
	if msg := g.preCheck("Grep", []byte(`{"path":"/go/src/github.com/uidbz/tie","pattern":"gentoo"}`)); msg != "" {
		t.Fatalf("targeted path blocked: %q", msg)
	}
	// A blocked synthetic result must not increment the counter.
	h3 := call("other", "3")
	h3.Result = &dive.ToolCallResult{Result: dive.NewToolResultError(guardBlockPrefix + "test")}
	if err := hook(context.Background(), h3); err != nil {
		t.Fatal(err)
	}
}

func TestBroadSearchBudget(t *testing.T) {
	g := newRepeatGuard()
	g.cwd = "/var/lib/anneal/work"
	broad := []byte(`{"path":"/go/src/github.com/uidbz","pattern":"x"}`)
	for i := 0; i < broadSearchBudget; i++ {
		if msg := g.preCheck("Grep", broad); msg != "" {
			t.Fatalf("broad search %d blocked early: %q", i+1, msg)
		}
	}
	if msg := g.preCheck("Grep", broad); !strings.HasPrefix(msg, guardBlockPrefix) || !strings.Contains(msg, "broad filesystem searches") {
		t.Fatalf("broad budget did not block: %q", msg)
	}
	if msg := g.preCheck("Grep", []byte(`{"path":"/go/src/github.com/uidbz/tie","pattern":"x"}`)); msg != "" {
		t.Fatalf("targeted search counted as broad: %q", msg)
	}
}

func TestLongSearchHint(t *testing.T) {
	g := newRepeatGuard()
	hctx := &dive.HookContext{
		Call: &llm.ToolUseContent{
			ID:    "c1",
			Name:  "Grep",
			Input: json.RawMessage(`{"path":"/go/src/github.com/uidbz/tie","pattern":"x"}`),
		},
		Result: &dive.ToolCallResult{Result: dive.NewToolResultText("matches")},
		Values: map[string]any{
			guardStartKey: map[string]time.Time{"c1": time.Now().Add(-6 * time.Second)},
		},
	}
	if err := g.postHook()(context.Background(), hctx); err != nil {
		t.Fatal(err)
	}
	if got := toolResultText(hctx.Result.Result); !strings.Contains(got, "search took") {
		t.Fatalf("long search hint missing: %q", got)
	}
}

func TestGuardedPreToolBlocksBeforePermission(t *testing.T) {
	g := newRepeatGuard()
	g.cwd = "/var/lib/anneal/work"
	raw := json.RawMessage(`{"path":"/go/src/github.com/uidbz","pattern":"x"}`)
	hook := g.hook()
	for i := 0; i < 2; i++ {
		h := &dive.HookContext{
			Call:   &llm.ToolUseContent{ID: "same", Name: "Grep", Input: raw},
			Result: &dive.ToolCallResult{Result: dive.NewToolResultError("Search incomplete")},
		}
		if err := hook(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
	r := &Runner{}
	pre := r.guardedPreTool(g)
	err := pre(context.Background(), &dive.HookContext{
		Tool: &captureTool{},
		Call: &llm.ToolUseContent{Name: "Grep", Input: raw},
	})
	if err == nil || !strings.HasPrefix(err.Error(), guardBlockPrefix) {
		t.Fatalf("repeat block error = %v", err)
	}
}

func TestBlockedShapeEscalatesToAbort(t *testing.T) {
	g := newRepeatGuard()
	g.cwd = "/var/lib/anneal/work"
	hook := g.hook()
	raw := json.RawMessage(`{"command":"go test ./..."}`)
	for i := 0; i < 2; i++ {
		h := &dive.HookContext{
			Call:   &llm.ToolUseContent{ID: "f", Name: "Bash", Input: raw},
			Result: &dive.ToolCallResult{Result: dive.NewToolResultError("exit status 1")},
		}
		if err := hook(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
	r := &Runner{}
	pre := r.guardedPreTool(g)
	call := func() error {
		return pre(context.Background(), &dive.HookContext{
			Tool: &captureTool{},
			Call: &llm.ToolUseContent{Name: "Bash", Input: raw},
		})
	}
	for attempt := 1; attempt <= maxBlockedShapeRetries; attempt++ {
		err := call()
		if err == nil || !strings.HasPrefix(err.Error(), guardBlockPrefix) {
			t.Fatalf("blocked attempt %d: %v", attempt, err)
		}
		var abort *dive.HookAbortError
		if errors.As(err, &abort) {
			t.Fatalf("aborted too early on blocked attempt %d", attempt)
		}
	}
	err := call()
	var abort *dive.HookAbortError
	if !errors.As(err, &abort) {
		t.Fatalf("repeated blocked shape did not abort: %v", err)
	}
	if !strings.Contains(abort.Reason, "stopping the run") {
		t.Fatalf("abort reason = %q", abort.Reason)
	}
}

func TestPermissionHookBlocksUnboundedSearch(t *testing.T) {
	r := &Runner{}
	hctx := &dive.HookContext{
		Tool: &captureTool{},
		Call: &llm.ToolUseContent{Name: "Bash", Input: json.RawMessage(`{"command":"find / -name x"}`)},
	}
	err := r.permissionHook(context.Background(), hctx)
	if err == nil || !strings.HasPrefix(err.Error(), guardBlockPrefix) {
		t.Fatalf("unbounded Bash error = %v", err)
	}
}
