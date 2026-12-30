package sessionview

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func eventActionLabel(action string) string {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "merged":
		return l10n.L("Merged")
	case "opened", "open":
		return l10n.L("Opened")
	case "reopened", "reopen":
		return l10n.L("Reopened")
	case "closed", "close":
		return l10n.L("Closed")
	case "synchronize", "push_update":
		return l10n.L("New commits")
	case "ready_for_review":
		return l10n.L("Ready for review")
	case "comment":
		return l10n.L("New comment")
	default:
		return strings.TrimSpace(action)
	}
}

func eventIcon(m transcript.EventMessage) string {
	if !m.HasData {
		return "webhook"
	}
	switch strings.ToLower(strings.TrimSpace(m.Data.Action)) {
	case "merged":
		return "git-merge"
	case "opened", "open", "closed", "close", "reopened", "reopen",
		"synchronize", "push_update", "ready_for_review":
		return "git-pull-request"
	case "comment":
		return "message-square"
	default:
		return "webhook"
	}
}

func eventRepoShort(m transcript.EventMessage) string {
	if name := strings.TrimSpace(m.Data.RepoName); name != "" {
		return name
	}
	repo := strings.TrimRight(strings.TrimSpace(m.Data.Repo), "/")
	if i := strings.LastIndexByte(repo, '/'); i >= 0 {
		repo = repo[i+1:]
	}
	if repo != "" {
		return repo
	}
	if name := strings.TrimSpace(m.Name); name != "" {
		return name
	}
	return l10n.L("Webhook event")
}

func eventPRHeadline(repo, symbol string, number int) string {
	return repo + " " + symbol + strconv.Itoa(number)
}

func eventHeadline(m transcript.EventMessage) string {
	action := eventActionLabel(m.Data.Action)
	if m.HasData && m.Data.PRNumber > 0 {
		symbol := "#"
		if strings.EqualFold(strings.TrimSpace(m.Data.Platform), "codeup") {
			symbol = "!"
		}
		head := eventPRHeadline(eventRepoShort(m), symbol, m.Data.PRNumber)
		if action != "" {
			return head + " · " + action
		}
		return head
	}
	title := strings.TrimSpace(m.Data.Title)
	if title == "" {
		title = strings.TrimSpace(m.Data.Summary)
	}
	if title == "" {
		title = l10n.L("Webhook event")
	}
	if action != "" {
		return title + " · " + action
	}
	return title
}

func eventHTTPURL(raw string) bool {
	raw = strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

func eventRepoDisplay(d transcript.EventData) string {
	if strings.Contains(d.Repo, "/") {
		return strings.TrimSpace(d.Repo)
	}
	if name := strings.TrimSpace(d.RepoName); name != "" {
		return name
	}
	return strings.TrimSpace(d.Repo)
}

// eventMessageCard renders one webhook wake event as a folded card in the
// same family as agentMessageCard. The prompt sent to the model is unchanged;
// only what the user sees is folded here.
func (v *View) eventMessageCard(key string, m transcript.EventMessage) {
	k, t := v.look()
	open := v.flag("eventmsg:"+key, false)
	heading := l10n.L("Webhook event from %s", m.Name)
	headline := eventHeadline(m)
	v.column().Role(ui.RoleGroup).Label(heading).Style(s.PaddingY(k.Px(12))).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), theme.Surface(t.Card.Alpha(0.6), t.Border, k.Px(12)), s.Overflow(s.Clip),
		).Children(func() {
			var p *ui.CollapsibleParts
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				p = ui.CollapsibleBase(open)
				p.Trigger.Label(heading).OnChange(func() { v.hold() }).Style(
					s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(k.Px(10)),
					s.Padding(k.Px(8), k.Px(10)), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(t.Muted.Alpha(0.6))),
				).Children(func() {
					ui.Box().Style(
						s.Width(k.Px(28)), s.Height(k.Px(28)), s.Radius(k.Px(8)),
						s.Background(t.Muted), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					).Children(func() {
						k.Icon(eventIcon(m), 14, t.MutedForeground)
					})
					ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
						k.Text(headline, 13, 19.5).Style(
							s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true),
						)
						ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center), s.MinWidth(0)).Children(func() {
							k.Text(m.Name, 12, 18).Style(
								s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
							)
							if m.Instructions != "" {
								ui.Row().Style(
									s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.NoShrink(true),
									theme.Border(t.Border), s.Radius(k.Px(4)),
								).Children(func() {
									k.Text(l10n.L("Instructions"), 10, 14).Style(
										s.FontWeight(s.Medium), s.TextColor(t.MutedForeground),
									)
								})
							}
							if m.Data.Title != "" {
								k.Text("·", 12, 18).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
								k.Text(m.Data.Title, 12, 18).Style(
									s.TextColor(t.MutedForeground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
								)
							}
						})
					})
					v.chevron(open, 14, t.MutedForeground)
				})
				if eventHTTPURL(m.Data.URL) {
					url := strings.TrimSpace(m.Data.URL)
					k.IconButton("arrow-up-right", l10n.L("Open %s", headline), 28).Style(
						s.MarginRight(k.Px(8)),
					).OnClick(func() {
						ui.Current().OpenURL(url)
					})
				}
			})
			p.Panel(func(ui.Element) {
				ui.Column().Style(
					s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
					s.Padding(k.Px(10), k.Px(14), k.Px(12), k.Px(14)), s.Gap(k.Px(10)),
				).Children(func() {
					v.eventMessagePanel(key, m)
				})
			})
		})
	})
}

func (v *View) eventMessagePanel(key string, m transcript.EventMessage) {
	k, t := v.look()
	d := m.Data
	if title := strings.TrimSpace(d.Title); title != "" {
		k.Text(title, 13, 19.5).Selectable().Style(
			s.FontWeight(s.Medium), s.TextColor(t.Foreground),
		)
	}
	type fieldRow struct {
		label string
		build func()
	}
	var rows []fieldRow
	if repo := eventRepoDisplay(d); repo != "" {
		rows = append(rows, fieldRow{l10n.L("Repo"), func() {
			k.Text(repo, 12, 18).Selectable().Style(
				s.TextColor(t.Foreground), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
		}})
	}
	if strings.TrimSpace(d.SourceBranch) != "" || strings.TrimSpace(d.TargetBranch) != "" {
		src, tgt := strings.TrimSpace(d.SourceBranch), strings.TrimSpace(d.TargetBranch)
		rows = append(rows, fieldRow{l10n.L("Branch"), func() {
			ui.Row().Style(s.Gap(k.Px(4)), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				if src != "" {
					k.Text(src, 12, 18).Selectable().Style(
						s.TextColor(t.Foreground), s.Shrink(1), s.MinWidth(0),
					)
				}
				if src != "" && tgt != "" {
					k.Text("→", 12, 18).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
				}
				if tgt != "" {
					k.Text(tgt, 12, 18).Selectable().Style(
						s.TextColor(t.Foreground), s.Shrink(1), s.MinWidth(0),
					)
				}
			})
		}})
	}
	if author := strings.TrimSpace(d.Author); author != "" {
		rows = append(rows, fieldRow{l10n.L("Author"), func() {
			k.Text(author, 12, 18).Selectable().Style(
				s.TextColor(t.Foreground), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
		}})
	}
	if sha := strings.TrimSpace(d.HeadSHA); sha != "" {
		short := sha
		if len(short) > 8 {
			short = short[:8]
		}
		rows = append(rows, fieldRow{l10n.L("Commit"), func() {
			k.Text(short, 11.5, 18).Selectable().Tooltip(sha).Style(
				s.Font(k.Mono), s.TextColor(t.Foreground),
			)
		}})
	}
	if len(d.Labels) > 0 {
		labels := append([]string(nil), d.Labels...)
		rows = append(rows, fieldRow{l10n.L("Labels"), func() {
			ui.Row().Style(s.Wrap(true), s.Gap(k.Px(4)), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				for _, label := range labels {
					ui.Row().Style(
						s.Height(k.Px(16)), s.PaddingX(k.Px(5)), s.Align(s.Center), s.NoShrink(true),
						theme.Border(t.Border), s.Radius(k.Px(4)),
					).Children(func() {
						k.Text(label, 10, 14).Style(
							s.FontWeight(s.Medium), s.TextColor(t.MutedForeground), s.SingleLine(true),
						)
					})
				}
			})
		}})
	}
	if len(d.ChangedPaths) > 0 {
		paths := append([]string(nil), d.ChangedPaths...)
		joined := strings.Join(paths, ", ")
		rows = append(rows, fieldRow{l10n.L("Changed files"), func() {
			k.Text(joined, 11, 18).Selectable().Tooltip(joined).Style(
				s.Font(k.Mono), s.TextColor(t.MutedForeground),
				s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
		}})
	}
	if len(rows) > 0 {
		ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
			for _, row := range rows {
				row := row
				ui.Row().Style(s.Gap(k.Px(12)), s.Align(s.Start), s.MinWidth(0)).Children(func() {
					k.Text(row.label, 11.5, 18).Style(
						s.TextColor(t.MutedForeground), s.Width(k.Px(64)), s.NoShrink(true),
					)
					row.build()
				})
			}
		})
	}
	if comment := strings.TrimSpace(d.Comment); comment != "" {
		eventBlockLabel(k, t, "message-square", l10n.L("Triggering comment"))
		ui.ScrollView().Style(s.MaxHeight(k.Px(140))).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Background(t.Muted.Alpha(0.5)), s.Radius(k.Px(8)),
				s.Padding(k.Px(8), k.Px(10)),
			).Children(func() {
				k.Text(comment, 12.5, 19).Selectable().Style(s.TextColor(t.Foreground))
			})
		})
	}
	if instructions := strings.TrimSpace(m.Instructions); instructions != "" {
		eventBlockLabel(k, t, "zap", l10n.L("Instructions"))
		ui.ScrollView().Style(s.MaxHeight(k.Px(140))).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Background(t.Muted.Alpha(0.5)), s.Radius(k.Px(8)),
				s.Padding(k.Px(8), k.Px(10)),
			).Children(func() {
				v.reply(instructions, mdReply)
			})
		})
	}
	if payload := strings.TrimSpace(d.Payload); payload != "" {
		rawOpen := v.flag("eventraw:"+key, false)
		raw := ui.CollapsibleBase(rawOpen)
		raw.Trigger.Label(l10n.L("Raw payload")).OnChange(func() { v.hold() }).Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.AlignSelf(s.Start),
			s.Gap(k.Px(4)), s.Radius(k.Px(6)), s.Cursor(s.CursorPointer),
			s.TextColor(t.MutedForeground), s.Hover(s.TextColor(t.Foreground)),
		).Children(func() {
			v.chevron(rawOpen, 12, s.Color{})
			k.Text(l10n.L("Raw payload"), 11.5, 16).Style(s.FontWeight(s.Medium))
		})
		raw.Panel(func(ui.Element) {
			ui.ScrollView().Style(s.MaxHeight(k.Px(240)), s.MarginTop(k.Px(6))).Children(func() {
				k.Text(payload, 11.5, 20).Selectable().Style(
					s.Font(k.Mono), s.TextColor(t.MutedForeground),
					s.Background(t.Card.Alpha(0.6)), s.BorderWidth(1), s.BorderColor(t.Border),
					s.Radius(k.Px(6)), s.Padding(k.Px(6), k.Px(10)),
				)
			})
		})
	}
}

func eventBlockLabel(k *kit.Kit, t *theme.Tokens, icon, label string) {
	ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
		k.Icon(icon, 12, t.MutedForeground)
		k.Text(label, 11.5, 16).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
	})
}

func (v *View) eventNoticeRow(raw string, n transcript.EventNotice) {
	k, t := v.look()
	icon := "zap"
	if n.Kind == transcript.EventNoticeAutomation {
		icon = "clock"
	}
	summary := n.Summary
	if n.Kind == transcript.EventNoticeEvent {
		if platform, repo, pr, action, ok := transcript.ParseEventSummary(n.Summary); ok {
			symbol := "#"
			if platform == "codeup" {
				symbol = "!"
			}
			summary = eventPRHeadline(repo, symbol, pr)
			if label := eventActionLabel(action); label != "" {
				summary += " · " + label
			}
		}
	}
	ui.Row().Role(ui.RoleStatus).Tooltip(raw).Style(
		s.Gap(k.Px(6)), s.Align(s.Center), s.MinWidth(0), s.PaddingY(k.Px(6)),
	).Children(func() {
		k.Icon(icon, 12, t.MutedForeground)
		k.Text(n.Name, 12, 18).Style(
			s.FontWeight(s.Medium), s.TextColor(t.MutedForeground),
			s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
		)
		if summary != "" {
			k.Text("·", 12, 18).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
			k.Text(summary, 12, 18).Style(
				s.TextColor(t.MutedForeground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0),
			)
		}
	})
}
