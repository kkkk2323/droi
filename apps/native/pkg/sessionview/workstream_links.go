package sessionview

import (
	"math"
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/workstream"
)

// linkDotLook is the leading mark of a Workstream inline link: a filled dot or
// a hollow 1 DIP ring.
type linkDotLook struct {
	color  s.Color
	hollow bool
}

// linkLook is the visual and rebuild key of an inline Workstream link.
type linkLook struct {
	dot  linkDotLook
	text s.Color
	// step distinguishes states that share a text color. MyGo beta.12 rebuilds
	// a paragraph only when LinkColor's answer changes, while the dot comes
	// from LinkIcon; a 1–3/255 alpha step keeps the text visually identical
	// and makes the paragraph rebuild so its dot follows the state.
	step uint8
}

func (m *Markdown) agentInfo(id string) (AgentInfo, bool) {
	if m.Agent == nil {
		return AgentInfo{}, false
	}
	return m.Agent(id)
}

func (m *Markdown) taskInfo(id string) (TaskInfo, bool) {
	if m.Task == nil {
		return TaskInfo{}, false
	}
	return m.Task(id)
}

func (m *Markdown) touchWorkstreamRev() {
	if m.WorkstreamRev != nil {
		_ = m.WorkstreamRev()
	}
}

func normalizeAgentState(info AgentInfo) string {
	switch info.State {
	case AgentStateWorking, AgentStateWaiting, AgentStateIdle, AgentStateArchived:
		return info.State
	}
	if info.Waiting {
		return AgentStateWaiting
	}
	return AgentStateIdle
}

// contrastRatio is the WCAG 2 contrast ratio of two opaque colors.
func contrastRatio(a, b s.Color) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func relativeLuminance(c s.Color) float64 {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// statusDot picks the preferred status color when it has at least 3:1 contrast
// against the theme's page, else the stronger fallback (Light Attention is
// below 3:1 for the 6px waiting dot).
func statusDot(t *theme.Tokens, preferred, fallback s.Color) s.Color {
	if contrastRatio(preferred, t.Background) >= 3 {
		return preferred
	}
	return fallback
}

func agentLinkLook(k *kit.Kit, info AgentInfo, found bool) linkLook {
	t := k.T
	if !found {
		return linkLook{
			dot:  linkDotLook{color: t.MutedForeground.Alpha(0.5), hollow: true},
			text: t.MutedForeground,
			step: 1,
		}
	}
	switch normalizeAgentState(info) {
	case AgentStateWorking:
		return linkLook{
			dot:  linkDotLook{color: statusDot(t, t.Info, t.InfoForeground)},
			text: t.Foreground,
		}
	case AgentStateWaiting:
		return linkLook{
			dot:  linkDotLook{color: statusDot(t, t.Attention, t.AttentionForeground)},
			text: t.Foreground,
			step: 1,
		}
	case AgentStateArchived:
		return linkLook{
			dot:  linkDotLook{color: t.MutedForeground.Alpha(0.75), hollow: true},
			text: t.MutedForeground,
		}
	default:
		return linkLook{
			dot:  linkDotLook{color: t.MutedForeground.Alpha(0.7)},
			text: t.Foreground,
			step: 2,
		}
	}
}

func taskLinkLook(k *kit.Kit, info TaskInfo, found bool) linkLook {
	t := k.T
	if !found {
		return linkLook{
			dot:  linkDotLook{color: t.MutedForeground.Alpha(0.5), hollow: true},
			text: t.MutedForeground,
			step: 1,
		}
	}
	switch info.Status {
	case "in_progress":
		return linkLook{
			dot:  linkDotLook{color: statusDot(t, t.Info, t.InfoForeground)},
			text: t.Foreground,
			step: 1,
		}
	case "in_review":
		return linkLook{
			dot:  linkDotLook{color: statusDot(t, t.Attention, t.AttentionForeground)},
			text: t.Foreground,
			step: 2,
		}
	case "done":
		return linkLook{
			dot:  linkDotLook{color: t.MutedForeground.Alpha(0.7)},
			text: t.Foreground,
			step: 3,
		}
	case "canceled":
		return linkLook{
			dot:  linkDotLook{color: t.MutedForeground.Alpha(0.5), hollow: true},
			text: t.MutedForeground,
		}
	default: // todo and unknown statuses
		return linkLook{
			dot:  linkDotLook{color: t.MutedForeground.Alpha(0.75), hollow: true},
			text: t.Foreground,
		}
	}
}

func encodedLinkColor(c s.Color, step uint8) s.Color {
	if c.A > step {
		c.A -= step
	}
	return c
}

// linkIcon paints the leading mark of an inline Workstream or ordinary link:
// a 6px status dot for agent:// and task://, and the V3-A micro badge for
// document:// and ordinary local/web links.
func (m *Markdown) linkIcon(k *kit.Kit, dest string, size float32) (markdown.InlineObject, bool) {
	if kind, target, ok := workstream.ParseLink(dest); ok {
		switch kind {
		case workstream.LinkAgent:
			info, found := m.agentInfo(target)
			look := agentLinkLook(k, info, found)
			return dotObject(k.Px(6), size, look.dot.color, look.dot.hollow), true
		case workstream.LinkTask:
			info, found := m.taskInfo(target)
			look := taskLinkLook(k, info, found)
			return dotObject(k.Px(6), size, look.dot.color, look.dot.hollow), true
		case workstream.LinkDocument:
			return badgeIconObject(k, "file-text", size), true
		}
	}
	return m.ordinaryLinkIcon(k, dest, size)
}

// dotObject paints a 6px status dot of diameter d, centered in the same
// side + gap slot as a V3-A badge so Workstream link text aligns with local
// and web rows. Its Height puts the dot's center on inkCenterAboveBaseline of
// the text size above the baseline.
func dotObject(d, size float32, c s.Color, hollow bool) markdown.InlineObject {
	slot, gap, _ := badgeMetrics(size)
	center := float32(0)
	if size > 0 {
		center = size * inkCenterAboveBaseline
	}
	height := max(d, 2*center)
	return markdown.InlineObject{
		Width: slot + gap, Height: height,
		Draw: func(p *ui.Painter, r ui.Rect) {
			box := ui.Rect{
				X: r.X + (slot-d)/2,
				Y: r.Y + (r.H-d)/2,
				W: d, H: d,
			}
			if hollow {
				p.Border(box, c, 1, d/2)
			} else {
				p.Fill(box, c, d/2)
			}
		},
	}
}

// linkColor gives Workstream links their neutral foreground, archived and
// canceled links the muted one, missing or remote-only local links the muted
// foreground, and leaves other links to Theme.Link.
func (m *Markdown) linkColor(k *kit.Kit, dest string) (s.Color, bool) {
	t := k.T
	if kind, target, ok := workstream.ParseLink(dest); ok {
		m.touchWorkstreamRev()
		switch kind {
		case workstream.LinkAgent:
			info, found := m.agentInfo(target)
			look := agentLinkLook(k, info, found)
			return encodedLinkColor(look.text, look.step), true
		case workstream.LinkDocument:
			return t.Foreground, true
		case workstream.LinkTask:
			info, found := m.taskInfo(target)
			look := taskLinkLook(k, info, found)
			return encodedLinkColor(look.text, look.step), true
		}
		return s.Color{}, false
	}
	if link, ok := m.resolveLocalLink(dest); ok && (!link.localMode || !link.exists) {
		return t.MutedForeground, true
	}
	return s.Color{}, false
}

// linkPreview returns MyGo's rich tooltip for a Workstream link. Unknown
// destinations return nil so the ordinary link tooltip stays untouched.
func (m *Markdown) linkPreview(k *kit.Kit, dest string) func(tip ui.Element) {
	if kind, target, ok := workstream.ParseLink(dest); ok {
		return func(tip ui.Element) {
			switch kind {
			case workstream.LinkAgent:
				m.agentPreview(k, target, tip)
			case workstream.LinkDocument:
				m.documentPreview(k, target, tip)
			case workstream.LinkTask:
				m.taskPreview(k, target, tip)
			}
		}
	}
	return m.ordinaryLinkPreview(k, dest)
}

func styleLinkTip(k *kit.Kit, t *theme.Tokens, tip ui.Element) {
	tip.Style(
		s.Padding(k.Px(8), k.Px(10)),
		s.Gap(k.Px(2)),
		s.MaxWidth(k.Px(320)),
		theme.Surface(t.Popover, t.Border, k.Px(8)),
		s.Shadow(s.BoxShadow{Y: k.Px(2), Blur: k.Px(8), Color: t.Shadow}),
	)
}

func linkTipHeader(k *kit.Kit, t *theme.Tokens, dot *linkDotLook, icon, line1 string) {
	ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
		if icon != "" {
			k.Icon(icon, 12, t.MutedForeground)
		} else if dot != nil {
			st := s.Of(s.Width(k.Px(6)), s.Height(k.Px(6)), s.Radius(k.Px(3)), s.NoShrink(true))
			if dot.hollow {
				st = s.Of(st, s.BorderWidth(1), s.BorderColor(dot.color))
			} else {
				st = s.Of(st, s.Background(dot.color))
			}
			ui.Box().Style(st)
		}
		k.Text(line1, 12, 16).Style(
			s.FontWeight(s.Semibold), s.TextColor(t.Foreground),
			s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
		)
	})
}

func linkTipLine2(k *kit.Kit, t *theme.Tokens, text string) {
	if text == "" {
		return
	}
	k.Text(text, 11, 16).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
}

func agentStateLabel(state string) string {
	switch state {
	case AgentStateWorking:
		return l10n.L("Working")
	case AgentStateWaiting:
		return l10n.L("Waiting on you")
	case AgentStateArchived:
		return l10n.L("Archived")
	default:
		return l10n.L("Idle")
	}
}

func (m *Markdown) agentPreview(k *kit.Kit, target string, tip ui.Element) {
	t := k.T
	info, found := m.agentInfo(target)
	look := agentLinkLook(k, info, found)
	var line1, line2 string
	if !found {
		line1 = l10n.L("Unavailable")
		line2 = l10n.L("Not available for this workstream")
	} else {
		state := normalizeAgentState(info)
		line1 = agentStateLabel(state)
		if title := strings.TrimSpace(info.Title); title != "" {
			line1 += " · " + title
		}
		activity := strings.TrimSpace(info.Activity)
		switch {
		case activity != "":
			line2 = activity
		case state == AgentStateWaiting:
			line2 = l10n.L("Waiting for your response")
		default:
			line2 = l10n.L("Open agent")
		}
	}
	styleLinkTip(k, t, tip)
	linkTipHeader(k, t, &look.dot, "", line1)
	linkTipLine2(k, t, line2)
}

func (m *Markdown) documentPreview(k *kit.Kit, target string, tip ui.Element) {
	t := k.T
	name := path.Base(target)
	if name == "." || name == "/" || name == "" {
		name = target
	}
	styleLinkTip(k, t, tip)
	linkTipHeader(k, t, nil, "file-text", l10n.L("File")+" · "+name)
	linkTipLine2(k, t, l10n.L("Open document %s", name))
}

func taskStatusLabel(status string) string {
	switch status {
	case "todo":
		return l10n.L("Todo")
	case "in_progress":
		return l10n.L("In progress")
	case "in_review":
		return l10n.L("In review")
	case "done":
		return l10n.L("Done")
	case "canceled":
		return l10n.L("Canceled")
	}
	return ""
}

func (m *Markdown) taskPreview(k *kit.Kit, target string, tip ui.Element) {
	t := k.T
	info, found := m.taskInfo(target)
	look := taskLinkLook(k, info, found)
	id := target
	if found {
		if got := strings.TrimSpace(info.ID); got != "" {
			id = got
		}
	}
	line1 := l10n.L("Task") + " · " + id
	line2 := l10n.L("Open %s", id)
	if found {
		status := taskStatusLabel(info.Status)
		title := strings.TrimSpace(info.Title)
		switch {
		case status != "" && title != "":
			line2 = status + " · " + title
		case status != "":
			line2 = status
		case title != "":
			line2 = title
		}
	}
	styleLinkTip(k, t, tip)
	linkTipHeader(k, t, &look.dot, "", line1)
	linkTipLine2(k, t, line2)
}
