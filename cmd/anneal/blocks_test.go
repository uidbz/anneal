package main

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

func findButton(obj fyne.CanvasObject, label string) *widget.Button {
	switch v := obj.(type) {
	case *widget.Button:
		if v.Text == label {
			return v
		}
	case *fyne.Container:
		for _, child := range v.Objects {
			if b := findButton(child, label); b != nil {
				return b
			}
		}
	case *surface:
		return findButton(v.content, label)
	}
	return nil
}

func findLabelContaining(obj fyne.CanvasObject, text string) *widget.Label {
	switch v := obj.(type) {
	case *widget.Label:
		if strings.Contains(v.Text, text) {
			return v
		}
	case *fyne.Container:
		for _, child := range v.Objects {
			if l := findLabelContaining(child, text); l != nil {
				return l
			}
		}
	case *surface:
		return findLabelContaining(v.content, text)
	}
	return nil
}

func TestOutcomeDetailsExpandInline(t *testing.T) {
	sh := newTestShell(t)
	obj := sh.outcomeBlock(map[string]any{
		"reason":  "hook_abort",
		"next":    "input",
		"error":   "blocked: repeated call shape",
		"summary": "Stopped by the application · not run: Bash",
		"tool_calls": []any{
			map[string]any{"name": "Bash", "state": "not_started"},
		},
	})
	btn := findButton(obj, "Details")
	if btn == nil {
		t.Fatal("Details button not found")
	}
	btn.OnTapped()
	if btn.Text != "Hide details" {
		t.Fatalf("button after expand = %q", btn.Text)
	}
	lbl := findLabelContaining(obj, "Tool calls:")
	if lbl == nil || !strings.Contains(lbl.Text, "Reason: hook_abort") ||
		!strings.Contains(lbl.Text, "Bash: not_started") {
		t.Fatalf("inline details not populated: %+v", lbl)
	}
	btn.OnTapped()
	if btn.Text != "Details" {
		t.Fatalf("button after collapse = %q", btn.Text)
	}
}

func TestToolResultUpdatesRowByID(t *testing.T) {
	sh := newTestShell(t)
	sh.handleEvent(normalizeEvent(map[string]any{
		"type": "tool.start", "run": 1, "id": "t1", "name": "Read",
		"input": `{"file_path":"core/app.go"}`,
	}))
	row := sh.toolRows["t1"]
	if row == nil {
		t.Fatal("tool row not tracked")
	}
	before := len(sh.chatBox.Objects)
	sh.handleEvent(normalizeEvent(map[string]any{
		"type": "tool.result", "run": 1, "id": "t1", "name": "Read",
		"error": false, "preview": "package app",
	}))
	if len(sh.chatBox.Objects) != before {
		t.Fatalf("result appended a block: %d -> %d", before, len(sh.chatBox.Objects))
	}
	if row.marker.Text() != "✔" {
		t.Fatalf("marker = %q", row.marker.Text())
	}
	if row.preview == nil || row.preview.Text != "package app" {
		t.Fatalf("preview = %+v", row.preview)
	}
	if !row.detail.Hidden {
		t.Fatal("result preview should start collapsed")
	}
	row.setExpanded(true)
	if row.detail.Hidden {
		t.Fatal("preview did not expand")
	}
}

func TestToolReplayPairsResults(t *testing.T) {
	sh := newTestShell(t)
	sh.renderBlock(map[string]any{"kind": "tool", "text": "", "name": "Read", "input": `{"file_path":"a.go"}`, "error": false})
	sh.renderBlock(map[string]any{"kind": "toolres", "text": "contents of a", "name": "", "input": "", "error": false})
	// One caption+row object and one assistant caption only when the first
	// tool block opens the turn.
	if len(sh.pendingTools) != 0 {
		t.Fatalf("replay left %d pending tool rows", len(sh.pendingTools))
	}
	if len(sh.chatBox.Objects) != 1 {
		t.Fatalf("blocks = %d", len(sh.chatBox.Objects))
	}
}

func TestImproveProgressUsesOneLine(t *testing.T) {
	sh := newTestShell(t)
	base := len(sh.chatBox.Objects)
	sh.handleEvent(normalizeEvent(map[string]any{"type": "improve.start", "run": "r1"}))
	sh.handleEvent(normalizeEvent(map[string]any{"type": "improve.propose", "kind": "skills"}))
	sh.handleEvent(normalizeEvent(map[string]any{"type": "improve.probe", "kind": "skills", "steps": 12, "duration_s": 34}))
	if got := len(sh.chatBox.Objects) - base; got != 1 {
		t.Fatalf("progress appended %d blocks, want 1", got)
	}
	line := sh.progressLines["improve"]
	if line == nil || !strings.Contains(line.text.Text(), "probing skills") {
		t.Fatalf("progress text = %+v", line)
	}
	sh.handleEvent(normalizeEvent(map[string]any{"type": "improve.done", "ok": true, "successor": true}))
	if sh.progressLines["improve"] != nil {
		t.Fatal("finished progress line still tracked")
	}
	if got := len(sh.chatBox.Objects) - base; got != 1 {
		t.Fatalf("finish appended a block: %d", got)
	}
}

func TestWelcomeState(t *testing.T) {
	sh := newTestShell(t)
	if sh.welcome == nil || !sh.welcome.Visible() {
		t.Fatal("welcome not visible in an empty session")
	}
	sh.addUser("hello")
	if sh.welcome.Visible() {
		t.Fatal("welcome still visible after the first block")
	}
	sh.resetChat()
	if !sh.welcome.Visible() {
		t.Fatal("welcome not restored by resetChat")
	}
}

func TestSpeakerCaptionsOncePerTurn(t *testing.T) {
	sh := newTestShell(t)
	sh.addUser("hi")
	sh.addMarkdown("first answer")
	sh.addMarkdown("second block of the same turn")
	sh.addTool("t1", "Read", `{"file_path":"x"}`)
	sh.addMarkdown("after the tool")
	if sh.turn != turnAssistant {
		t.Fatalf("turn = %v", sh.turn)
	}
	// Two user/assistant turns' worth of captions: check the assistant
	// caption appears exactly once by walking the first block's VBox.
	first := sh.visible[1].(*fyne.Container)
	if len(first.Objects) != 2 {
		t.Fatalf("first assistant block objects = %d", len(first.Objects))
	}
}

func TestToolSummaryKeepsPrimaryArgument(t *testing.T) {
	cases := map[string]string{
		`{"file_path":"core/app.go"}`:         "core/app.go",
		`{"command":"go test ./..."}`:         "go test ./...",
		`{"pattern":"func Split","path":"x"}`: "func Split",
		`not json`:                            "not json",
	}
	for in, want := range cases {
		if got := toolSummary(in); got != want {
			t.Errorf("toolSummary(%q) = %q, want %q", in, got, want)
		}
	}
	if got := toolDisplayName("mcp__gortex__search"); got != "gortex.search" {
		t.Fatalf("toolDisplayName = %q", got)
	}
}

// TestComposingIndicatorReplacedByToolRow: while a big tool call is being
// written the UI shows a live "Composing" line, which must turn into exactly
// one tool row (not a leftover progress block).
func TestComposingIndicatorReplacedByToolRow(t *testing.T) {
	sh := newTestShell(t)
	sh.handleEvent(normalizeEvent(map[string]any{
		"type": "tool.composing", "run": 1, "name": "Write", "bytes": 4096,
	}))
	if _, ok := sh.progressLines["compose"]; !ok {
		t.Fatal("no composing progress line")
	}
	if len(sh.visible) != 1 {
		t.Fatalf("blocks after composing = %d", len(sh.visible))
	}
	sh.handleEvent(normalizeEvent(map[string]any{
		"type": "tool.start", "run": 1, "id": "t1", "name": "Write", "input": `{"file_path":"x"}`,
	}))
	if _, ok := sh.progressLines["compose"]; ok {
		t.Fatal("composing line survived tool.start")
	}
	if len(sh.visible) != 1 || sh.toolRows["t1"] == nil {
		t.Fatalf("blocks after tool.start = %d (rows=%v)", len(sh.visible), sh.toolRows)
	}
}

// TestTurnOutcomeShown: a stopped turn explains what happened and offers
// Continue instead of an opaque "context deadline exceeded".
func TestTurnOutcomeShown(t *testing.T) {
	sh := newTestShell(t)
	sh.handleEvent(normalizeEvent(map[string]any{"type": "run.started", "run": 1}))
	before := len(sh.visible)
	sh.handleEvent(normalizeEvent(map[string]any{
		"type": "run.stopping", "mode": "soft",
	}))
	if !strings.Contains(sh.status.Text(), "Stopping after this step") {
		t.Fatalf("stopping status = %q", sh.status.Text())
	}
	sh.handleEvent(normalizeEvent(map[string]any{
		"type": "run.finished", "run": 1, "ok": false, "stopped": true,
		"outcome": map[string]any{
			"reason":  "budget",
			"next":    "continue",
			"summary": "Turn budget exhausted · 2 step(s) completed · not run: Write",
		},
	}))
	if len(sh.visible) != before+1 {
		t.Fatalf("outcome block not appended (%d -> %d)", before, len(sh.visible))
	}
	if sh.status.Text() != "Time limit reached" {
		t.Fatalf("status = %q", sh.status.Text())
	}
}
