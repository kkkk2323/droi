package app

import (
	"cmp"
	pathpkg "path"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/gitprovider"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// taskStatusOrder is the order tasks are grouped in, list and board alike.
var taskStatusOrder = []string{"in_progress", "in_review", "todo", "done", "canceled"}

type statusDotKind uint8

const (
	dotWorking statusDotKind = iota
	dotWaiting
	dotIdle
	dotHollow
)

// attentionDot is the amber status dot: Attention in the dark theme, and the
// darker AttentionForeground in the light themes, where Attention itself is
// under 3:1 against the page.
func attentionDot(t *theme.Tokens) s.Color {
	if t.Dark {
		return t.Attention
	}
	return t.AttentionForeground
}

// statusDot draws the 6px status mark: solid for working, waiting and idle,
// a hollow ring for todo, canceled and archived.
func statusDot(k *kit.Kit, t *theme.Tokens, kind statusDotKind, label string) ui.Element {
	var dot ui.Element
	switch kind {
	case dotWorking:
		dot = kit.Dot(k.Px(6), t.Info)
	case dotWaiting:
		dot = kit.Dot(k.Px(6), attentionDot(t))
	case dotIdle:
		dot = kit.Dot(k.Px(6), t.MutedForeground.Alpha(0.7))
	default:
		dot = ui.Box().BaseStyle(
			s.Width(k.Px(6)), s.Height(k.Px(6)), s.Radius(k.Px(3)),
			s.BorderWidth(1), s.BorderColor(t.MutedForeground.Alpha(0.75)),
			s.NoShrink(true),
		)
	}
	if label != "" {
		dot = dot.Role(ui.RoleImage).Label(label)
	}
	return dot
}

func taskStatusDotKind(status string) statusDotKind {
	switch status {
	case "in_progress":
		return dotWorking
	case "in_review":
		return dotWaiting
	case "done":
		return dotIdle
	}
	return dotHollow
}

func agentGroupDotKind(group string) statusDotKind {
	switch group {
	case "working":
		return dotWorking
	case "waiting":
		return dotWaiting
	case "idle":
		return dotIdle
	}
	return dotHollow
}

func agentGroupTitle(group string) string {
	switch group {
	case "waiting":
		return L("Waiting on you")
	case "working":
		return L("Working")
	case "idle":
		return L("Idle")
	case "archived":
		return L("Archived")
	}
	return L("Unknown")
}

func taskGroupLabel(title string, n int) string {
	if n == 1 {
		return L("%s, 1 task", title)
	}
	return L("%s, %d tasks", title, n)
}

func looksLikeSessionID(v string) bool {
	if len(v) < 24 {
		return false
	}
	for _, r := range v {
		switch {
		case r == '-':
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f':
		case r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

type taskAgentRef struct {
	key      string
	sid      string
	name     string
	group    string
	activity string
	resolved bool
}

func (a *App) taskAgentRef(wsID, value, label string) taskAgentRef {
	raw := strings.TrimSpace(value)
	label = strings.TrimSpace(label)
	ref := taskAgentRef{key: raw, name: cmp.Or(label, raw)}
	if raw == "" {
		return ref
	}
	if w := a.workstreamReactive(wsID); w != nil {
		for _, ag := range w.Agents {
			resolvedID := a.resolve(ag.SessionID)
			if ag.SessionID == raw || resolvedID == raw || (ag.Title != "" && strings.EqualFold(ag.Title, raw)) {
				group, how := a.agentStatus(ag)
				return taskAgentRef{
					key:      ag.SessionID,
					sid:      ag.SessionID,
					name:     cmp.Or(label, trimOr(ag.Title, L("Agent"))),
					group:    group,
					activity: a.agentActivity(resolvedID, group, how),
					resolved: true,
				}
			}
		}
	}
	if looksLikeSessionID(ref.name) {
		ref.name = L("Agent")
	}
	return ref
}

func taskOwnerValues(tk gateway.WorkstreamTask) []string {
	var out []string
	if tk.Fields == nil {
		return out
	}
	for _, fk := range []string{"owner_agent", "assignee"} {
		if v, ok := tk.Fields[fk].(string); ok && strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

func (a *App) taskAgentRefs(wsID string, tk gateway.WorkstreamTask) []taskAgentRef {
	var refs []taskAgentRef
	seen := map[string]bool{}
	add := func(ref taskAgentRef) {
		if ref.key == "" || seen[ref.key] {
			return
		}
		seen[ref.key] = true
		refs = append(refs, ref)
	}
	for _, ln := range tk.Links {
		if ln.Type == "session" || ln.Type == "session_id" {
			add(a.taskAgentRef(wsID, ln.Value, ln.Label))
		}
	}
	if len(refs) == 0 {
		for _, v := range taskOwnerValues(tk) {
			add(a.taskAgentRef(wsID, v, ""))
			break
		}
	}
	return refs
}

type taskAgentOption struct {
	key, label string
}

func (a *App) taskAgentOptions(wsID string, tasks []gateway.WorkstreamTask) []taskAgentOption {
	seen := map[string]bool{}
	var out []taskAgentOption
	for _, tk := range tasks {
		for _, ref := range a.taskAgentRefs(wsID, tk) {
			if ref.key == "" || seen[ref.key] {
				continue
			}
			seen[ref.key] = true
			out = append(out, taskAgentOption{key: ref.key, label: ref.name})
		}
	}
	slices.SortFunc(out, func(x, y taskAgentOption) int {
		return cmp.Compare(strings.ToLower(x.label), strings.ToLower(y.label))
	})
	return out
}

func (a *App) taskMatches(wsID string, tk gateway.WorkstreamTask, query, status, agentKey string) bool {
	if status != "" && tk.Status != status {
		return false
	}
	if query != "" {
		if !strings.Contains(strings.ToLower(tk.Title), query) && !strings.Contains(strings.ToLower(tk.ID), query) {
			return false
		}
	}
	if agentKey != "" {
		found := false
		for _, ref := range a.taskAgentRefs(wsID, tk) {
			if ref.key == agentKey {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func samePRURL(a, b string) bool {
	a, b = normalizePRURL(a), normalizePRURL(b)
	return a != "" && a == b
}

type taskPRRef struct {
	url      string
	number   int
	state    string
	title    string
	provider gitprovider.ProviderID
	reason   gitprovider.Reason
	stale    bool
}

func (a *App) taskPRRef(wsID, raw, label string) taskPRRef {
	u := strings.TrimSpace(raw)
	norm := normalizePRURL(u)
	if norm == "" {
		norm = u
	}
	ref := taskPRRef{url: cmp.Or(norm, u), number: prNumberFromURL(norm), provider: prProviderOf(norm)}
	ws := &a.workstreams
	if snap := ws.prsSig.Get(); snap.wsID == wsID {
		for _, pr := range snap.list {
			if samePRURL(pr.URL, norm) {
				ref.number = pr.Number
				ref.state = pr.State
				ref.title = pr.Title
				ref.provider = pr.Provider
				ref.reason = pr.Reason
				ref.stale = pr.Stale
				break
			}
		}
	}
	if ref.number == 0 {
		if n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(label), "#")); err == nil {
			ref.number = n
		}
	}
	return ref
}

type taskDocRef struct {
	path string
	name string
}

func newTaskDocRef(ln gateway.WorkstreamTaskLink) taskDocRef {
	p := strings.TrimSpace(ln.Value)
	clean := strings.TrimRight(p, "/")
	name := pathpkg.Base(clean)
	if name == "." || name == "/" || name == "" {
		name = cmp.Or(strings.TrimSpace(ln.Label), p)
	}
	return taskDocRef{path: p, name: name}
}

type taskChipKind uint8

const (
	taskChipAgent taskChipKind = iota
	taskChipPR
	taskChipDocument
)

type taskChip struct {
	kind  taskChipKind
	agent taskAgentRef
	pr    taskPRRef
	doc   taskDocRef
}

func (a *App) taskChips(wsID string, tk gateway.WorkstreamTask) []taskChip {
	var chips []taskChip
	hasAgent := false
	for _, ln := range tk.Links {
		switch ln.Type {
		case "session", "session_id":
			hasAgent = true
			chips = append(chips, taskChip{kind: taskChipAgent, agent: a.taskAgentRef(wsID, ln.Value, ln.Label)})
		case "pr", "pr_url":
			chips = append(chips, taskChip{kind: taskChipPR, pr: a.taskPRRef(wsID, ln.Value, ln.Label)})
		case "document":
			chips = append(chips, taskChip{kind: taskChipDocument, doc: newTaskDocRef(ln)})
		}
	}
	if !hasAgent {
		for _, v := range taskOwnerValues(tk) {
			chips = append([]taskChip{{kind: taskChipAgent, agent: a.taskAgentRef(wsID, v, "")}}, chips...)
			break
		}
	}
	return chips
}

func taskChipShell(k *kit.Kit, t *theme.Tokens, maxW float32) s.Attr {
	return s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.Height(k.Px(k.Dense(18, 19))), s.PaddingX(k.Px(k.Dense(5, 6))),
		s.Gap(k.Px(4)), s.Radius(k.Px(5)), s.MaxWidth(maxW),
		s.Shrink(1), s.MinWidth(0),
		s.Background(t.Muted.Alpha(0.55)), s.BorderWidth(1), s.BorderColor(t.Border.Alpha(0.6)),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(t.Muted), s.BorderColor(t.Border)),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}),
	)
}

func taskChipText(k *kit.Kit, t *theme.Tokens, text string, color s.Color) ui.Element {
	return k.Text(text, k.Dense(11, 12), k.Dense(15, 16)).Style(
		s.FontWeight(s.Medium), s.TextColor(color), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
	)
}

func (a *App) renderTaskChip(wsID string, ch taskChip) {
	k, t := a.kit, a.kit.T
	c := ui.Current()
	switch ch.kind {
	case taskChipAgent:
		ref := ch.agent
		statusWord := agentGroupTitle(ref.group)
		nameColor := t.Foreground
		if ref.group == "archived" {
			nameColor = t.MutedForeground
		}
		tip := statusWord + " · " + ref.name
		switch {
		case ref.activity != "":
			tip += "\n" + ref.activity
		case ref.resolved:
			tip += "\n" + L("Click to open the agent tab")
		}
		maxW := k.Px(k.Dense(150, 174))
		if !ref.resolved || ref.sid == "" {
			ui.Row().Role(ui.RoleStatus).Label(ref.name).Tooltip(tip).Style(taskChipShell(k, t, maxW), s.Cursor(s.CursorDefault)).Children(func() {
				statusDot(k, t, agentGroupDotKind(ref.group), "")
				taskChipText(k, t, ref.name, nameColor)
			})
			return
		}
		sid := ref.sid
		label := L("Open agent %s, %s", ref.name, statusWord)
		ui.ButtonBase().Label(label).Tooltip(tip).Style(taskChipShell(k, t, maxW)).OnClick(func() {
			a.openAgent(wsID, sid)
		}).Children(func() {
			statusDot(k, t, agentGroupDotKind(ref.group), "")
			taskChipText(k, t, ref.name, nameColor)
		})
	case taskChipPR:
		pr := ch.pr
		icon, color, statusLabel := "git-pull-request", t.MutedForeground, L("Status unknown")
		if pr.provider == gitprovider.Unknown {
			icon, color, statusLabel = "globe", t.MutedForeground, L("Link only")
		} else if pr.reason != "" {
			if ic, col, lbl := prReasonVisual(t, pr.reason); lbl != "" {
				icon, color, statusLabel = ic, col, lbl
			}
		} else if pr.state != "" {
			icon, color, statusLabel = prStatusVisual(t, pr.state)
		}
		if pr.stale {
			statusLabel += " · " + L("Stale")
		}
		num := L("PR")
		if pr.number > 0 {
			if prefix := gitprovider.Info(pr.provider).Prefix; prefix != "" {
				num = prefix + strconv.Itoa(pr.number)
			} else if pr.provider == gitprovider.Unknown {
				num = L("Link")
			}
		}
		label := L("Open PR %s, %s", num, statusLabel)
		second := L("Click to open")
		if pr.title != "" {
			second = pr.title + " · " + second
		}
		tip := L("PR %s · %s", num, statusLabel) + "\n" + second
		url := pr.url
		ui.ButtonBase().Label(label).Tooltip(tip).Style(taskChipShell(k, t, k.Px(180))).OnClick(func() {
			if url != "" {
				c.OpenURL(url)
			}
		}).Children(func() {
			k.Icon(icon, 11, color)
			k.Text(num, k.Dense(11, 12), k.Dense(15, 16)).Style(
				s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.Foreground),
				s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			)
		})
	case taskChipDocument:
		doc := ch.doc
		label := L("Open document %s", doc.name)
		second := L("Click to open")
		if doc.path != "" && doc.path != doc.name {
			second = doc.path + " · " + second
		}
		tip := L("Shared file · %s", doc.name) + "\n" + second
		path := doc.path
		ui.ButtonBase().Label(label).Tooltip(tip).Style(taskChipShell(k, t, k.Px(k.Dense(148, 168)))).OnClick(func() {
			a.openRemoteFilePreview(wsID, path)
		}).Children(func() {
			k.Icon("file-text", 10, t.MutedForeground)
			taskChipText(k, t, doc.name, t.Foreground)
		})
	}
}

// taskCard is one task's card: a meta row with its status dot, id, stage and
// edit button, the title on its own lines, then the chips of its links and
// its experiments.
func (a *App) taskCard(wsID string, tk gateway.WorkstreamTask) {
	k, t := a.kit, a.kit.T

	ui.Column().Key("task:"+tk.ID).Role(ui.RoleListItem).Group().Style(
		s.Padding(k.Px(k.Dense(7, 8)), k.Px(10), k.Px(k.Dense(8, 9)), k.Px(10)),
		s.Gap(k.Px(4)), s.Radius(k.Px(8)),
		s.Background(t.Card), s.BorderWidth(1), s.BorderColor(t.Border),
		s.Hover(s.Background(t.Muted.Alpha(0.55)), s.BorderColor(t.Input)),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6)), s.MinWidth(0)).Children(func() {
			statusDot(k, t, taskStatusDotKind(tk.Status), taskStatusTitle(tk.Status))
			k.Text(tk.ID, k.Dense(10, 11), k.Dense(14, 16)).Style(
				s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.NoShrink(true),
			)
			if tk.Stage != "" {
				ui.Box().Style(
					s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center),
					s.Radius(k.Px(4)), s.Background(t.Muted.Alpha(0.55)),
					s.Shrink(1), s.MinWidth(0),
				).Children(func() {
					k.Text(tk.Stage, k.Dense(9.5, 10), k.Dense(14, 15)).Style(
						s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.SingleLine(true),
					)
				})
			}
			ui.Box().Style(s.Grow(1), s.MinWidth(0))
			editTk := tk
			k.IconButton("pencil", L("Edit task %s", tk.ID), 22).Style(
				s.Opacity(0.45),
				s.GroupHover(s.Opacity(1), s.TextColor(t.Foreground)),
				s.GroupFocusWithin(s.Opacity(1), s.TextColor(t.Foreground)),
			).OnClick(func() {
				a.openEditTaskDialog(wsID, editTk)
			})
		})

		k.Text(tk.Title, k.Dense(12.5, 13.5), k.Dense(18, 19.5)).Tooltip(tk.Title).Style(
			s.FontWeight(s.Medium), s.TextColor(t.Foreground),
			s.MaxLines(2), s.MinWidth(0), s.Grow(1),
		)

		if chips := a.taskChips(wsID, tk); len(chips) > 0 {
			ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(k.Dense(4, 5))), s.Wrap(true), s.MinWidth(0)).Children(func() {
				for _, ch := range chips {
					a.renderTaskChip(wsID, ch)
				}
			})
		}

		if experimentLinks(tk) > 0 {
			a.experimentsSection(wsID, tk)
		}
	})
}

func (a *App) taskGroupHeader(st string, count int) {
	k, t := a.kit, a.kit.T
	title := taskStatusTitle(st)
	ui.Row().Role(ui.RoleHeading).Label(taskGroupLabel(title, count)).Style(
		s.Height(k.Px(k.Dense(28, 30))), s.PaddingX(k.Px(6)), s.Gap(k.Px(6)), s.Align(s.Center),
	).Children(func() {
		statusDot(k, t, taskStatusDotKind(st), "")
		k.Text(title, k.Dense(12, 13), k.Dense(16, 18)).Style(
			s.FontWeight(s.Semibold), s.TextColor(t.Foreground), s.LetterSpacing(-k.Px(0.07)),
		)
		k.Text(strconv.Itoa(count), k.Dense(11, 12), k.Dense(16, 18)).Style(
			s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.FontFeatures("tnum"),
		)
	})
}

func (a *App) tasksListView(wsID string, tasks []gateway.WorkstreamTask) {
	k, t := a.kit, a.kit.T
	byStatus := map[string][]gateway.WorkstreamTask{}
	for _, tk := range tasks {
		byStatus[tk.Status] = append(byStatus[tk.Status], tk)
	}
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(k.Px(6), k.Px(8), k.Px(12), k.Px(8))).Children(func() {
		ui.Column().Role(ui.RoleList).Label(L("Tasks")).Style(s.Gap(0)).Children(func() {
			first := true
			for _, st := range taskStatusOrder {
				group := byStatus[st]
				if len(group) == 0 {
					continue
				}
				col := ui.Column().Key("task-group:" + st).Style(s.Gap(k.Px(k.Dense(7, 8))))
				if !first {
					col.Style(
						s.MarginTop(k.Px(8)), s.PaddingTop(k.Px(8)),
						s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border.Alpha(0.5)),
					)
				}
				first = false
				col.Children(func() {
					a.taskGroupHeader(st, len(group))
					for _, tk := range group {
						a.taskCard(wsID, tk)
					}
				})
			}
		})
	})
}

func (a *App) tasksBoardView(wsID string, tasks []gateway.WorkstreamTask) {
	k := a.kit
	byStatus := map[string][]gateway.WorkstreamTask{}
	for _, tk := range tasks {
		byStatus[tk.Status] = append(byStatus[tk.Status], tk)
	}
	ui.ScrollView().Style(
		s.Overflow(s.ScrollBoth), s.Grow(1), s.MinHeight(0),
		s.Padding(k.Px(6), k.Px(8), k.Px(12), k.Px(8)),
	).Children(func() {
		ui.Row().Role(ui.RoleList).Label(L("Tasks")).Style(s.Align(s.Start), s.Gap(k.Px(8))).Children(func() {
			for _, st := range taskStatusOrder {
				group := byStatus[st]
				ui.Column().Key("task-col:"+st).Style(
					s.Width(k.Px(k.Dense(260, 272))), s.NoShrink(true), s.Gap(k.Px(k.Dense(7, 8))),
				).Children(func() {
					a.taskGroupHeader(st, len(group))
					for _, tk := range group {
						a.taskCard(wsID, tk)
					}
				})
			}
		})
	})
}
