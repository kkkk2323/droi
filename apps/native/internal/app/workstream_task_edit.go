package app

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

type editTaskState struct {
	wsID      string
	taskID    string
	version   int
	titleSig  *ui.Signal[string]
	statusSig *ui.Signal[string]
	stageSig  *ui.Signal[string]
	notesSig  *ui.Signal[string]
	saving    bool
	err       string
}

func (a *App) openEditTaskDialog(wsID string, task gateway.WorkstreamTask) {
	ws := &a.workstreams
	ws.ensure()
	ws.editTask = &editTaskState{
		wsID:      wsID,
		taskID:    task.ID,
		version:   task.Version,
		titleSig:  ui.NewSignal(task.Title),
		statusSig: ui.NewSignal(task.Status),
		stageSig:  ui.NewSignal(task.Stage),
		notesSig:  ui.NewSignal(task.Notes),
	}
	ws.editTaskVerSig.Set(ws.editTaskVerSig.Peek() + 1)
	ws.editTaskOpenSig.Set(true)
}

func (a *App) submitEditTask() {
	ws := &a.workstreams
	ws.ensure()
	st := ws.editTask
	gw := a.cfg.Gateway
	if st == nil || st.saving || gw == nil {
		return
	}
	title := strings.TrimSpace(st.titleSig.Peek())
	if title == "" {
		st.err = L("Enter a task title.")
		ws.editTaskVerSig.Set(ws.editTaskVerSig.Peek() + 1)
		return
	}
	status := strings.TrimSpace(st.statusSig.Peek())
	stage := strings.TrimSpace(st.stageSig.Peek())
	notes := st.notesSig.Peek()
	req := gateway.UpdateWorkstreamTaskRequest{
		WorkstreamID: st.wsID,
		TaskID:       st.taskID,
		Version:      st.version,
		Title:        &title,
		Status:       &status,
		Stage:        &stage,
		Notes:        &notes,
	}
	st.saving = true
	st.err = ""
	ws.editTaskVerSig.Set(ws.editTaskVerSig.Peek() + 1)

	go func() {
		updated, err := gw.UpdateWorkstreamTask(a.ctx, req)
		var latestList []gateway.WorkstreamTask
		var latestErr error
		var conflict *gateway.ConflictError
		var statusErr *gateway.StatusError
		isConflict := err != nil && (errors.As(err, &conflict) || (errors.As(err, &statusErr) && statusErr.Status == http.StatusConflict))
		if isConflict {
			latestList, latestErr = gw.WorkstreamTasks(a.ctx, req.WorkstreamID)
		}
		a.post(func() {
			cur := ws.editTask
			if cur != st {
				return
			}
			cur.saving = false
			if err != nil {
				switch {
				case isConflict:
					if latestErr == nil {
						ws.tasks.wsID = req.WorkstreamID
						ws.tasks.have = true
						ws.tasks.unavail = false
						ws.tasks.err = ""
						ws.tasks.at = a.cfg.Now()
						ws.tasks.list = latestList
						ws.tasksSig.Set(tasksSnapshot{
							wsID: req.WorkstreamID, have: true, reading: ws.tasks.reading, list: latestList,
						})
						foundLatest := false
						for _, tk := range latestList {
							if tk.ID == req.TaskID {
								cur.version = tk.Version
								cur.titleSig.Set(tk.Title)
								cur.statusSig.Set(tk.Status)
								cur.stageSig.Set(tk.Stage)
								cur.notesSig.Set(tk.Notes)
								foundLatest = true
								break
							}
						}
						if foundLatest {
							cur.err = L("This task changed while you were editing it. Reloaded the latest version.")
						} else {
							ws.editTask = nil
							ws.editTaskOpenSig.Set(false)
							return
						}
					} else {
						cur.err = L("This task changed while you were editing it. Close and reopen to reload.")
					}
				case errors.Is(err, gateway.ErrNotFound):
					cur.err = L("The computer this workstream runs on has an older Droi that cannot edit tasks. Update Droi there to edit them.")
				default:
					cur.err = L("Could not save the task: %s", err)
				}
				ws.editTaskVerSig.Set(ws.editTaskVerSig.Peek() + 1)
				return
			}
			if ws.tasks.wsID == req.WorkstreamID {
				next := slices.Clone(ws.tasks.list)
				replaced := false
				for i := range next {
					if next[i].ID == updated.ID {
						next[i] = updated
						replaced = true
						break
					}
				}
				if replaced {
					ws.tasks.list = next
					ws.tasksSig.Set(tasksSnapshot{
						wsID: ws.tasks.wsID, have: ws.tasks.have, reading: ws.tasks.reading,
						unavail: ws.tasks.unavail, err: ws.tasks.err, list: next,
					})
				}
			}
			ws.editTask = nil
			ws.editTaskOpenSig.Set(false)
			a.loadTasks(req.WorkstreamID, true)
		})
	}()
}

func (a *App) editTaskDialog() {
	ws := &a.workstreams
	ws.ensure()
	k, t := a.kit, a.kit.T
	c := ui.Current()

	ui.Watch(ws.editTaskOpenSig.Get, func(open, prev bool) {
		if prev && !open {
			ws.editTask = nil
		}
	})

	ui.DialogBase(ws.editTaskOpenSig, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(t.Scrim))
		panel.Role(ui.RoleDialog).Label(L("Edit task")).Style(
			s.Width(func() s.Length { return s.Px(min(k.Px(460), c.Size().Get().Width-k.Px(32))) }),
			s.Padding(k.Px(20)), theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.TextColor(t.PopoverForeground),
			s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
		)
		ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(10))).Children(func() {
			ui.DynamicOn(ws.editTaskVerSig.Get, func(_ uint64) {
				st := ws.editTask
				if st == nil {
					return
				}
				ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8))).Children(func() {
					k.Text(st.taskID, 11, 16).Style(s.Font(k.Mono), s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
					k.Text(L("Edit task"), k.Dense(14, 15), 22).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
				})

				ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
					k.Text(L("Title"), k.Dense(11, 12), 16).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
					a.kit.Field(st.titleSig, L("Task title"), "", false, false).OnSubmit(func() {
						a.submitEditTask()
					}).AutoFocus()
				})

				ui.Row().Style(s.Gap(k.Px(10))).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(4))).Children(func() {
						k.Text(L("Status"), k.Dense(11, 12), 16).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
						a.kit.FieldSelect(L("Task status"), st.statusSig, []kit.Option{
							{Value: "todo", Label: L("Todo")},
							{Value: "in_progress", Label: L("In progress")},
							{Value: "in_review", Label: L("In review")},
							{Value: "done", Label: L("Done")},
							{Value: "canceled", Label: L("Canceled")},
						})
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(k.Px(4))).Children(func() {
						k.Text(L("Stage"), k.Dense(11, 12), 16).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
						a.kit.Field(st.stageSig, L("Task stage"), L("Optional stage"), false, false)
					})
				})

				ui.Column().Style(s.Gap(k.Px(4))).Children(func() {
					k.Text(L("Notes"), k.Dense(11, 12), 16).Style(s.FontWeight(s.Medium), s.TextColor(t.MutedForeground))
					a.kit.TextArea(st.notesSig, L("Task notes"), L("Optional notes"), kit.AreaStyle{
						Pad:      [4]float32{8, 10, 8, 10},
						Size:     k.Dense(12, 13),
						Line:     k.Dense(18, 20),
						MinLines: 3,
						MaxLines: 8,
					}).Style(theme.Surface(t.Background, t.Input, k.Px(8)))
				})

				if st.err != "" {
					k.Text(st.err, k.Dense(12, 13), k.Dense(18, 20)).Role(ui.RoleStatus).Style(s.TextColor(t.DestructiveForeground))
				}

				ui.Row().Style(s.Gap(k.Px(8)), s.Justify(s.End), s.MarginTop(k.Px(4))).Children(func() {
					a.kit.SmallButton(kit.Outline, L("Cancel"), "").OnClick(func() { ws.editTaskOpenSig.Set(false) })
					a.kit.SmallButton(kit.Primary, L("Save"), "").
						Disabled(func() bool { return strings.TrimSpace(st.titleSig.Get()) == "" || st.saving }).
						OnClick(func() { a.submitEditTask() })
				})
			})
		})
	})
}
