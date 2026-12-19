package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// blockKind tracks the open transcript turn so the "Anneal" caption appears
// once per assistant turn instead of on every block.
type blockKind int

const (
	turnNone blockKind = iota
	turnUser
	turnAssistant
)

// turnCaption is the small muted speaker label above a turn.
func turnCaption(text string, accent bool) fyne.CanvasObject {
	lbl := newThemedText(text, colorMuted)
	lbl.bold = true
	lbl.size = theme.SizeNameCaptionText
	if !accent {
		return container.New(&padLayout{l: 0, r: 0, t: 0, b: 0}, lbl)
	}
	dot := newStatusDot()
	dot.setToken(theme.ColorNamePrimary)
	return container.New(&rowLayout{gap: spaceXS}, dot, lbl)
}

// selectableLabel is the transcript's text primitive: wrapping, selectable,
// optionally monospace.
func selectableLabel(text string, mono bool) *widget.Label {
	lbl := widget.NewLabel(text)
	lbl.Wrapping = fyne.TextWrapWord
	lbl.Selectable = true
	if mono {
		lbl.TextStyle = fyne.TextStyle{Monospace: true}
	}
	return lbl
}

// userBlock renders one user turn: caption + raised card.
func (s *shell) userBlock(text string) fyne.CanvasObject {
	return s.userBlockWithFooter(text, nil)
}

// userBlockWithFooter adds an optional status line under the message text
// (delivery state: sending / queued / picked up / stopped).
func (s *shell) userBlockWithFooter(text string, footer fyne.CanvasObject) fyne.CanvasObject {
	body := selectableLabel(text, false)
	parts := []fyne.CanvasObject{body}
	if footer != nil {
		parts = append(parts, footer)
	}
	card := newSurface(colorRaised,
		container.New(&padLayout{l: spaceM, r: spaceM, t: spaceS, b: spaceS},
			container.NewVBox(parts...))).
		border(colorBorder, 1)
	return container.NewVBox(
		container.New(&padLayout{l: spaceXS, r: 0, t: 0, b: 2}, turnCaption("You", false)),
		card,
	)
}

// markdownBlock renders one assistant segment; code and tables get a code
// surface so their alignment survives.
func (s *shell) markdownBlock(seg mdSegment) fyne.CanvasObject {
	lbl := selectableLabel(seg.text, seg.mono)
	if !seg.mono {
		return lbl
	}
	return newSurface(colorCode,
		container.New(&padLayout{l: spaceM, r: spaceM, t: spaceS, b: spaceS}, lbl)).
		border(colorBorder, 1)
}

// outcomeBlock explains a stopped turn (time limit, provider error, step
// limit) and offers Continue, which resumes from the recorded history.
func (s *shell) outcomeBlock(out map[string]any) fyne.CanvasObject {
	title := newThemedText("Turn stopped", colorWarn)
	title.bold = true
	body := selectableLabel(str(out["summary"]), false)
	cont := widget.NewButtonWithIcon("Continue", theme.MediaPlayIcon(), func() { s.b.continueRun() })
	cont.Importance = widget.HighImportance

	// Details expand inline instead of opening a modal dialog: Fyne's modal
	// popup uses a GPU blur overlay, which crashed the GUI on this AMD/Wayland
	// setup (amdgpu gfx ring timeout) when clicked.
	detailLbl := selectableLabel("", true)
	detailPanel := newSurface(colorCode,
		container.New(&padLayout{l: spaceM, r: spaceM, t: spaceS, b: spaceS}, detailLbl)).
		border(colorBorder, 1)
	detailPanel.Hide()
	box := container.NewVBox(title, body, detailPanel)
	var details *widget.Button
	details = widget.NewButton("Details", func() {
		if detailPanel.Visible() {
			detailPanel.Hide()
			details.SetText("Details")
		} else {
			detailLbl.SetText(outcomeDetails(out))
			detailPanel.Show()
			details.SetText("Hide details")
		}
		box.Refresh()
	})
	details.Importance = widget.LowImportance
	actions := container.New(&rowLayout{gap: spaceS}, details, cont)
	box.Add(vgap(spaceXS))
	box.Add(actions)
	panel := newSurface(colorWarnWash,
		container.New(&padLayout{l: spaceM, r: spaceM, t: spaceS, b: spaceS}, box)).
		border(colorWarn, 1)
	bar := newThemedRect(colorWarn, 3, 0)
	return container.NewBorder(nil, nil,
		container.New(&padLayout{l: 0, r: 0, t: 0, b: 0}, bar), nil, panel)
}

// outcomeNotice is the replay form (no Continue button: the turn is history).
func (s *shell) outcomeNotice(text string) fyne.CanvasObject {
	lbl := selectableLabel("Turn stopped · "+text, false)
	return newSurface(colorWarnWash,
		container.New(&padLayout{l: spaceM, r: spaceM, t: 2, b: 2}, lbl)).
		border(colorWarn, 1)
}

func outcomeDetails(out map[string]any) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Reason: %s\nNext: %s\n", str(out["reason"]), str(out["next"]))
	if e := str(out["error"]); e != "" {
		fmt.Fprintf(&sb, "Error: %s\n", e)
	}
	sb.WriteString("\n" + str(out["summary"]))
	if calls, ok := out["tool_calls"].([]any); ok && len(calls) > 0 {
		sb.WriteString("\n\nTool calls:")
		for _, raw := range calls {
			c := obj(raw)
			fmt.Fprintf(&sb, "\n- %s: %s", str(c["name"]), str(c["state"]))
		}
	}
	return sb.String()
}

// actionBlock is a warn-washed notice with one action button (used for
// "gortex is not tracking this project").
func (s *shell) actionBlock(title, text, label string, fn func()) fyne.CanvasObject {
	t := newThemedText(title, colorWarn)
	t.bold = true
	body := selectableLabel(text, false)
	btn := widget.NewButton(label, fn)
	btn.Importance = widget.HighImportance
	panel := newSurface(colorWarnWash,
		container.New(&padLayout{l: spaceM, r: spaceM, t: spaceS, b: spaceS},
			container.NewVBox(t, body, vgap(spaceXS), btn))).
		border(colorWarn, 1)
	bar := newThemedRect(colorWarn, 3, 0)
	return container.NewBorder(nil, nil,
		container.New(&padLayout{l: 0, r: 0, t: 0, b: 0}, bar), nil, panel)
}

// trackGortex runs the consent action off the UI thread.
func (s *shell) trackGortex() {
	s.notice(noticeInfo, "Tracking this project in gortex…")
	go func() {
		err := s.b.trackGortex()
		fyne.Do(func() {
			if err != nil {
				s.notice(noticeWarn, "gortex track: "+err.Error())
			}
		})
	}()
}

// noticeKind selects the marker and color of a system line.
type noticeKind int

const (
	noticeInfo noticeKind = iota
	noticeSuccess
	noticeWarn
	noticeError
	noticeProgress
)

func noticeMarker(k noticeKind) (string, fyne.ThemeColorName) {
	switch k {
	case noticeSuccess:
		return "✔", colorOK
	case noticeWarn:
		return "⚠", colorWarn
	case noticeError:
		return "✖", colorErr
	case noticeProgress:
		return "●", theme.ColorNamePrimary
	default:
		return "", colorMuted
	}
}

// noticeBlock renders a muted system line with an optional marker.
func (s *shell) noticeBlock(k noticeKind, text string) fyne.CanvasObject {
	marker, token := noticeMarker(k)
	txt := selectableLabel(text, false)
	if k == noticeError {
		txt.Importance = widget.DangerImportance
	} else {
		txt.Importance = widget.LowImportance
	}
	if marker == "" {
		return container.New(&padLayout{l: spaceS, r: 0, t: 2, b: 2}, txt)
	}
	mark := newThemedText(marker, token)
	mark.bold = true
	return container.NewBorder(nil, nil,
		container.New(&padLayout{l: 0, r: spaceS, t: 0, b: 0}, mark), nil,
		container.New(&padLayout{l: 0, r: 0, t: 2, b: 2}, txt))
}

// progressLine is one live status line (improve/review) that updates in place
// instead of appending a new notice per step.
type progressLine struct {
	marker *themedText
	text   *themedText
	object fyne.CanvasObject
}

func newProgressLine(text string) *progressLine {
	p := &progressLine{
		marker: newThemedText("●", theme.ColorNamePrimary),
		text:   newThemedText(text, colorMuted),
	}
	p.marker.bold = true
	p.object = container.NewBorder(nil, nil,
		container.New(&padLayout{l: 0, r: spaceS, t: 0, b: 0}, p.marker), nil,
		container.New(&padLayout{l: 0, r: 0, t: 2, b: 2}, p.text))
	return p
}

func (p *progressLine) update(text string, k noticeKind) {
	p.text.SetText(text)
	marker, token := noticeMarker(k)
	if k == noticeProgress {
		token = theme.ColorNamePrimary
	}
	p.marker.token = token
	if marker == "" {
		marker = "●"
	}
	p.marker.SetText(marker)
	p.marker.Refresh()
	p.text.Refresh()
	p.object.Refresh()
}

// toolRow is one compact tool call: marker, name, argument summary, elapsed
// time, and a click-to-expand result preview. tool.result updates it in place
// instead of appending a second transcript line.
type toolRow struct {
	widget.BaseWidget
	name    string
	summary string
	started time.Time
	marker  *themedText
	nameLbl *themedText
	args    *themedText
	elapsed *themedText
	caret   *themedText
	preview *widget.Label
	body    *fyne.Container
	detail  *surface
	content *fyne.Container
	done    bool
	expand  bool
}

func newToolRow(name, summary string) *toolRow {
	r := &toolRow{
		name:    name,
		summary: summary,
		started: time.Now(),
		marker:  newThemedText("…", colorWarn),
		nameLbl: newThemedText(toolDisplayName(name), theme.ColorNameForeground),
		args:    newThemedText(summary, colorMuted),
		elapsed: newThemedText("", colorMuted),
		caret:   newThemedText("", colorMuted),
	}
	r.marker.bold = true
	r.nameLbl.bold = true
	header := container.NewBorder(nil, nil,
		container.New(&rowLayout{gap: spaceS}, r.marker, r.nameLbl, r.args),
		container.New(&rowLayout{gap: spaceS},
			container.New(&padLayout{l: spaceS, r: 0, t: 0, b: 0}, r.elapsed), r.caret), nil)
	r.body = container.New(&padLayout{l: 0, r: 0, t: 3, b: 3}, header)
	r.content = container.NewVBox(r.body)
	r.ExtendBaseWidget(r)
	return r
}

// finish marks the row done and stores the result preview.
func (r *toolRow) finish(preview string, isErr bool, took time.Duration) {
	r.done = true
	if isErr {
		r.marker.token = colorErr
		r.marker.SetText("✖")
	} else {
		r.marker.token = colorOK
		r.marker.SetText("✔")
	}
	r.marker.Refresh()
	if took >= 2*time.Millisecond {
		r.elapsed.SetText(formatElapsed(took))
	}
	if strings.TrimSpace(preview) != "" {
		r.preview = selectableLabel(preview, true)
		r.detail = newSurface(colorCode,
			container.New(&padLayout{l: spaceM, r: spaceM, t: spaceS, b: spaceS}, r.preview)).
			border(colorBorder, 1)
		r.detail.Hide()
		r.caret.SetText("▸")
		r.content.Add(r.detail)
		r.Refresh()
	}
	r.content.Refresh()
}

func (r *toolRow) setExpanded(open bool) {
	r.expand = open
	if r.detail == nil {
		return
	}
	if open {
		if r.preview == nil {
			return
		}
		r.detail.Show()
		r.caret.SetText("▾")
	} else {
		r.detail.Hide()
		r.caret.SetText("▸")
	}
	r.caret.Refresh()
	r.Refresh()
}

func (r *toolRow) Tapped(*fyne.PointEvent) {
	if !r.done || r.detail == nil {
		return
	}
	r.setExpanded(!r.expand)
}

func (r *toolRow) CreateRenderer() fyne.WidgetRenderer {
	return &toolRowRenderer{row: r}
}

type toolRowRenderer struct{ row *toolRow }

func (r *toolRowRenderer) Layout(size fyne.Size) {
	r.row.content.Move(fyne.NewPos(0, 0))
	r.row.content.Resize(size)
}

func (r *toolRowRenderer) MinSize() fyne.Size { return r.row.content.MinSize() }

func (r *toolRowRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.row.content}
}

func (r *toolRowRenderer) Refresh() {
	r.row.args.SetText(r.row.summary)
	r.row.content.Refresh()
}

func (r *toolRowRenderer) Destroy() {}

// humanBytes renders a streamed tool-call size compactly.
func humanBytes(n float64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", n/(1<<20))
	case n >= 1024:
		return fmt.Sprintf("%.1f kB", n/1024)
	default:
		return fmt.Sprintf("%d B", int(n))
	}
}

func formatElapsed(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	default:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
}

// toolDisplayName shortens MCP tool names (mcp__server__tool → server.tool).
func toolDisplayName(name string) string {
	if strings.HasPrefix(name, "mcp__") {
		parts := strings.Split(strings.TrimPrefix(name, "mcp__"), "__")
		if len(parts) == 2 {
			return parts[0] + "." + parts[1]
		}
	}
	return name
}

// toolSummary extracts the most useful single argument from a tool call for
// the compact transcript row.
func toolSummary(input string) string {
	var m map[string]any
	if json.Unmarshal([]byte(input), &m) != nil {
		return oneLine(input)
	}
	for _, key := range []string{"command", "file_path", "pattern", "query", "url", "path", "name"} {
		if v, ok := m[key]; ok {
			if s, ok := v.(string); ok && s != "" {
				return oneLine(s)
			}
		}
	}
	for _, v := range m {
		if s, ok := v.(string); ok && s != "" {
			return oneLine(s)
		}
	}
	return oneLine(input)
}

// taskRow is one todo line: a status marker whose top edge lines up with the
// first text line, and a selectable label that wraps in the remaining width.
type taskRow struct {
	widget.BaseWidget
	marker  *themedText
	label   *widget.Label
	markerW float32
	padTop  float32
}

func newTaskRow(glyph string, token fyne.ThemeColorName, content string, status string) *taskRow {
	r := &taskRow{
		marker:  newThemedText(glyph, token),
		label:   selectableLabel(content, false),
		markerW: theme.Size(theme.SizeNameText) + spaceS,
		padTop:  (theme.Size(theme.SizeNameText) - theme.Size(theme.SizeNameCaptionText)) / 2,
	}
	r.marker.bold = true
	switch status {
	case "done", "cancelled":
		r.label.Importance = widget.LowImportance
	case "in_progress":
		r.label.TextStyle = fyne.TextStyle{Bold: true}
	}
	r.ExtendBaseWidget(r)
	return r
}

func (r *taskRow) CreateRenderer() fyne.WidgetRenderer {
	r.marker.Resize(r.marker.MinSize())
	return &taskRowRenderer{row: r}
}

type taskRowRenderer struct{ row *taskRow }

func (r *taskRowRenderer) Layout(size fyne.Size) {
	r.row.marker.Move(fyne.NewPos(0, r.row.padTop))
	r.row.marker.Resize(r.row.marker.MinSize())
	r.row.label.Move(fyne.NewPos(r.row.markerW, 0))
	r.row.label.Resize(fyne.NewSize(size.Width-r.row.markerW, size.Height))
}

func (r *taskRowRenderer) MinSize() fyne.Size {
	ms := r.row.label.MinSize()
	return fyne.NewSize(r.row.markerW+ms.Width, ms.Height)
}

func (r *taskRowRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.row.marker, r.row.label}
}

func (r *taskRowRenderer) Refresh() {
	r.row.marker.Refresh()
	r.row.label.Refresh()
}

func (r *taskRowRenderer) Destroy() {}
