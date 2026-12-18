package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// guardBlockPrefix marks a synthetic result produced by the harness guard.
	// The repeat-failure hook ignores these so a blocked call is not counted
	// as another failure.
	guardBlockPrefix = "blocked: "

	// broadSearchBudget is the number of broad (outside-cwd, shallow-path)
	// searches allowed per run before further ones are blocked with a hint to
	// ask the user for a scope. Targeted searches inside a named project do
	// not count.
	broadSearchBudget = 3
)

func decodeRawObject(raw []byte) map[string]any {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}

func rawString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func rawBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

// unboundedSearchMessage rejects filesystem-wide scans before they reach the
// tool. Root/home/source-parent scans are the ones that turn into multi-minute
// searches; a search of a specific project or file remains allowed.
func unboundedSearchMessage(tool string, raw []byte) string {
	m := decodeRawObject(raw)
	switch tool {
	case "Grep", "Glob", "ListDirectory":
		p := rawString(m, "path")
		if unboundedPath(p) {
			return fmt.Sprintf("%sunbounded %s path %q; narrow it to the project or a subdirectory (or add path/glob/type filters), or ask the user for a hint.", guardBlockPrefix, tool, p)
		}
	case "Bash":
		if unboundedBashSearch(rawString(m, "command")) {
			return guardBlockPrefix + "unbounded filesystem search; narrow the path to the project or directory (or add filters), or ask the user for a hint instead of scanning / or a whole home/source tree."
		}
	}
	return ""
}

// unboundedPath reports whether p is a filesystem-wide or high-level tree
// that should not be searched recursively. Single files and targeted
// subdirectories are allowed.
func unboundedPath(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || p == "." {
		return false
	}
	if p == "~" || p == "~/" || p == "$HOME" || p == "$HOME/" {
		return true
	}
	if !filepath.IsAbs(p) {
		return false
	}
	clean := filepath.Clean(p)
	if clean == "/" {
		return true
	}
	if st, err := os.Stat(clean); err == nil && !st.IsDir() {
		return false
	}
	// /tmp/... is commonly used for scratch output; allow it.
	if clean == "/tmp" || strings.HasPrefix(clean, "/tmp/") {
		return false
	}
	// /home, /root, /usr, /var, /go, /go/src, /mnt, ... are parents of many
	// trees. A named project lives at depth >= 3.
	return pathDepth(clean) <= 2
}

func pathDepth(p string) int {
	p = strings.Trim(p, "/")
	if p == "" {
		return 0
	}
	return strings.Count(p, "/") + 1
}

// shellSegments splits a compound shell command on unquoted separators. It is
// deliberately conservative: more segments only makes the guards see more
// candidate paths, never fewer.
func shellSegments(command string) []string {
	var out []string
	var b strings.Builder
	var quote rune
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	for _, r := range command {
		if quote != 0 {
			b.WriteRune(r)
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			b.WriteRune(r)
		case ';', '|', '&', '\n':
			flush()
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return out
}

// commandFields returns the command words after stripping leading environment
// assignments and transparent wrappers such as sudo/env/time.
func commandFields(segment string) []string {
	fields := strings.Fields(segment)
	wrappers := map[string]bool{
		"sudo": true, "env": true, "command": true, "time": true,
		"nohup": true, "nice": true, "timeout": true,
	}
	for len(fields) > 0 {
		f := fields[0]
		if strings.Contains(f, "=") && !strings.HasPrefix(f, "-") && !strings.HasPrefix(f, "/") {
			fields = fields[1:]
			continue
		}
		if wrappers[filepath.Base(f)] {
			fields = fields[1:]
			// Skip wrapper options and their simple arguments.
			for len(fields) > 0 && strings.HasPrefix(fields[0], "-") {
				fields = fields[1:]
			}
			continue
		}
		break
	}
	return fields
}

func trimQuotes(s string) string {
	return strings.Trim(s, `"'`)
}

func hasRecursiveFlag(args []string) bool {
	for _, a := range args {
		if a == "--recursive" || a == "-r" || a == "-R" || a == "-rl" || a == "-rn" || a == "-rin" {
			return true
		}
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") {
			if strings.ContainsRune(a[1:], 'r') || strings.ContainsRune(a[1:], 'R') {
				return true
			}
		}
	}
	return false
}

// hasUpperRecursive is the ls-style flag check: -r means reverse, -R recursive.
func hasUpperRecursive(args []string) bool {
	for _, a := range args {
		if a == "--recursive" || a == "-R" {
			return true
		}
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a[1:], 'R') {
			return true
		}
	}
	return false
}

// pathTokens extracts arguments that look like absolute/home paths. It is
// used only for guards; false positives simply narrow one search earlier.
func pathTokens(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") {
			if !strings.Contains(a, "=") {
				// --include/--exclude/--glob/--type take one value.
				switch a {
				case "--include", "--exclude", "--glob", "--type", "--type-not",
					"--max-depth", "--context", "--after-context", "--before-context":
					i++
				}
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			switch a {
			case "-e", "-f", "-m", "-A", "-B", "-C", "-g", "-t", "-T":
				i++
			}
			continue
		}
		tok := trimQuotes(a)
		if filepath.IsAbs(tok) || strings.HasPrefix(tok, "~") || strings.HasPrefix(tok, "$HOME") {
			out = append(out, tok)
		}
	}
	return out
}

// grepPaths returns path arguments for grep/rg, skipping the pattern (the
// first non-option argument unless -e/-f supplied it) so a regex beginning
// with "/" is not mistaken for an absolute path.
func grepPaths(args []string) []string {
	var out []string
	patternSupplied := false
	patternSeen := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") {
			if !strings.Contains(a, "=") {
				switch a {
				case "--include", "--exclude", "--glob", "--type", "--type-not",
					"--max-depth", "--context", "--after-context", "--before-context":
					i++
				case "--regexp", "--file":
					patternSupplied = true
					i++
				}
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			switch a {
			case "-e", "-f":
				patternSupplied = true
				i++
			case "-m", "-A", "-B", "-C", "-g", "-t", "-T", "-j":
				i++
			default:
				if strings.ContainsAny(a[1:], "ef") {
					patternSupplied = true
				}
			}
			continue
		}
		if !patternSupplied && !patternSeen {
			patternSeen = true
			continue
		}
		out = append(out, trimQuotes(a))
	}
	return out
}

func isSearchCommand(name string) bool {
	switch name {
	case "find", "grep", "egrep", "fgrep", "rg", "fd", "tree", "du", "ls":
		return true
	}
	return false
}

// isPipelineSearchFilter reports whether name filters a listing/search
// pipeline such as "ls ... | grep ...".
func isPipelineSearchFilter(name string) bool {
	switch name {
	case "find", "grep", "egrep", "fgrep", "rg", "fd", "tree":
		return true
	}
	return false
}

func isSetupCommand(name string) bool {
	switch name {
	case "cd", "pushd", "popd", "export", "unset", "set":
		return true
	}
	return false
}

// splitShellPipelines splits a shell script into compound commands at
// unquoted ";", newline, "&&", "||", or background "&", preserving single
// pipes inside each command.
func splitShellPipelines(command string) []string {
	rs := []rune(command)
	var out []string
	var b strings.Builder
	var quote rune
	flush := func() {
		if strings.TrimSpace(b.String()) != "" {
			out = append(out, b.String())
			b.Reset()
		}
	}
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if quote != 0 {
			b.WriteRune(r)
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			b.WriteRune(r)
		case ';', '\n':
			flush()
		case '&':
			switch {
			case i+1 < len(rs) && rs[i+1] == '&':
				i++
				flush()
			case strings.HasSuffix(b.String(), ">"):
				// Redirection like 2>&1: not a command separator.
				b.WriteRune(r)
			default:
				flush()
			}
		case '|':
			if i+1 < len(rs) && rs[i+1] == '|' {
				i++
				flush()
			} else {
				b.WriteRune(r)
			}
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return out
}

// splitShellStages splits one pipeline into its unquoted "|" stages.
func splitShellStages(pipeline string) []string {
	rs := []rune(pipeline)
	var out []string
	var b strings.Builder
	var quote rune
	flush := func() {
		if strings.TrimSpace(b.String()) != "" {
			out = append(out, b.String())
			b.Reset()
		}
	}
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if quote != 0 {
			b.WriteRune(r)
			if r == quote {
				quote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			b.WriteRune(r)
		case '|':
			if i+1 < len(rs) && rs[i+1] == '|' {
				b.WriteRune(r)
				b.WriteRune(r)
				i++
			} else {
				flush()
			}
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return out
}

// leadingCommand returns the fields of the first real command in a shell
// script, skipping leading setup segments such as "cd /path".
func leadingCommand(command string) []string {
	for _, seg := range shellSegments(command) {
		fields := commandFields(seg)
		if len(fields) == 0 {
			continue
		}
		if isSetupCommand(filepath.Base(fields[0])) {
			continue
		}
		return fields
	}
	return nil
}

// bashSearchSignature identifies actual shell search/list commands and
// returns a coarse shape ignoring paths and patterns:
//
//	grep/rg/find/fd/tree            -> the command name
//	ls [flags] | grep/rg/...        -> "ls|grep", "ls|rg", ...
//	ls -R                           -> "ls -R" (with |filter when piped)
//
// Plain "ls" listings and compound commands ending in diff/wc/sort do not
// count as searches: a "diff exit 1" or "ls path | sort" must not block later
// unrelated ls calls.
func bashSearchSignature(command string) string {
	for _, pipe := range splitShellPipelines(command) {
		stages := splitShellStages(pipe)
		if len(stages) == 0 {
			continue
		}
		fields := commandFields(stages[0])
		if len(fields) == 0 {
			continue
		}
		first := filepath.Base(fields[0])
		if isSetupCommand(first) {
			continue
		}
		switch {
		case isPipelineSearchFilter(first):
			return first
		case first == "ls":
			recursive := hasUpperRecursive(fields[1:])
			filter := ""
			for _, st := range stages[1:] {
				sf := commandFields(st)
				if len(sf) == 0 {
					continue
				}
				if name := filepath.Base(sf[0]); isPipelineSearchFilter(name) {
					filter = name
					break
				}
			}
			if filter != "" {
				if recursive {
					return "ls -R|" + filter
				}
				return "ls|" + filter
			}
			if recursive {
				return "ls -R"
			}
		}
		return ""
	}
	return ""
}

// isBashShellSearch reports whether a shell command is a real file-search
// command ("ls ... | grep ...", find, grep, rg, recursive ls, ...). Such
// calls should switch to Glob/Grep/ListDirectory after the first failure
// instead of retrying shell shapes.
func isBashShellSearch(command string) bool {
	return bashSearchSignature(command) != ""
}

func isBashShellSearchInput(raw []byte) bool {
	m := decodeRawObject(raw)
	return isBashShellSearch(rawString(m, "command"))
}

// isBashListing reports whether a Bash command is an ls-based listing or
// listing/diff pipeline. These are not one-strike search shapes, but when
// blocked the model should switch to ListDirectory/Grep/Read instead of
// rephrasing the shell pipeline.
func isBashListing(command string) bool {
	fields := leadingCommand(command)
	if len(fields) == 0 {
		return false
	}
	return filepath.Base(fields[0]) == "ls"
}

func isBashListingInput(raw []byte) bool {
	m := decodeRawObject(raw)
	return isBashListing(rawString(m, "command"))
}

type bashSearch struct {
	cmd   string
	paths []string
}

// bashSearches returns the search commands and candidate path roots in a
// shell command. It understands find/grep/rg/ls -R/tree/du/fd; other commands
// are ignored.
func bashSearches(command string) []bashSearch {
	var out []bashSearch
	for _, seg := range shellSegments(command) {
		fields := commandFields(seg)
		if len(fields) == 0 {
			continue
		}
		cmd := filepath.Base(fields[0])
		args := fields[1:]
		switch cmd {
		case "find":
			root := ""
			for _, a := range args {
				if strings.HasPrefix(a, "-") {
					continue
				}
				root = trimQuotes(a)
				break
			}
			if root == "" {
				root = "."
			}
			out = append(out, bashSearch{cmd: cmd, paths: []string{root}})
		case "grep", "egrep", "fgrep":
			if !hasRecursiveFlag(args) {
				continue
			}
			out = append(out, bashSearch{cmd: cmd, paths: grepPaths(args)})
		case "rg":
			out = append(out, bashSearch{cmd: cmd, paths: grepPaths(args)})
		case "ls":
			if hasUpperRecursive(args) {
				out = append(out, bashSearch{cmd: cmd, paths: pathTokens(args)})
			}
		case "fd":
			out = append(out, bashSearch{cmd: cmd, paths: grepPaths(args)})
		case "tree", "du":
			out = append(out, bashSearch{cmd: cmd, paths: pathTokens(args)})
		}
	}
	return out
}

func unboundedBashSearch(command string) bool {
	for _, s := range bashSearches(command) {
		for _, p := range s.paths {
			if unboundedPath(p) {
				return true
			}
		}
	}
	return false
}

func isWithin(path, dir string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// isSearchCall reports whether a tool call is a filesystem search (used for
// the slow-search reminder).
func isSearchCall(tool string, raw []byte) bool {
	switch tool {
	case "Grep", "Glob", "ListDirectory":
		return true
	case "Bash":
		m := decodeRawObject(raw)
		cmd := rawString(m, "command")
		return len(bashSearches(cmd)) > 0 || isBashShellSearch(cmd)
	}
	return false
}

// isBroadSearch reports whether a call widens a search over a shallow path
// outside the workspace. Broad searches are budgeted; targeted searches in a
// named project (depth >= 5) are not.
func isBroadSearch(tool string, raw []byte, cwd string) bool {
	m := decodeRawObject(raw)
	switch tool {
	case "Grep", "Glob", "ListDirectory":
		p := rawString(m, "path")
		if p == "" || !filepath.IsAbs(p) {
			return false
		}
		clean := filepath.Clean(p)
		if isWithin(clean, cwd) {
			return false
		}
		if unboundedPath(clean) {
			return true
		}
		return pathDepth(clean) <= 4
	case "Bash":
		for _, s := range bashSearches(rawString(m, "command")) {
			for _, p := range s.paths {
				if !filepath.IsAbs(p) {
					continue
				}
				clean := filepath.Clean(p)
				if isWithin(clean, cwd) {
					continue
				}
				if unboundedPath(clean) || pathDepth(clean) <= 4 {
					return true
				}
			}
		}
	}
	return false
}

// bashShape normalizes a shell command to its command family so repeated
// failures with slightly changed arguments share a counter. Shell searches
// use their coarse pipeline signature; plain ls keeps the full invocation
// (so a failed diff/list command on one path does not block another path).
// Leading setup commands such as "cd dir &&" are skipped.
func bashShape(command string) string {
	if sig := bashSearchSignature(command); sig != "" {
		return "Bash|search:" + sig
	}
	fields := leadingCommand(command)
	if len(fields) == 0 {
		return "Bash|"
	}
	first := filepath.Base(fields[0])
	if first == "ls" {
		out := "Bash|" + strings.Join(fields, " ")
		if len(out) > 240 {
			out = out[:240]
		}
		return out
	}
	if isSearchCommand(first) {
		return "Bash|" + first
	}
	second := ""
	if len(fields) > 1 {
		second = fields[1]
	}
	return "Bash|" + first + " " + second
}
