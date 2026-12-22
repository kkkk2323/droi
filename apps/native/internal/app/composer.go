package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/internal/slash"
	"github.com/kkkk2323/droi/apps/native/pkg/attachments"
	"github.com/kkkk2323/droi/apps/native/pkg/dashkit"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/pasted"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
	"github.com/kkkk2323/droi/apps/native/pkg/sessionview"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// compactCommand is `/compact [instructions]`, which the composer runs
// itself.
var compactCommand = regexp.MustCompile(`^/compact(?:\s+([\s\S]*))?$`)

// composerState is the InputBar's reactive state for one Session: the text and
// attachments typed, the slash menu, model picker, and cached Daemon metadata.
type composerState struct {
	textSig      *ui.Signal[string]
	fieldSig     *ui.Signal[string]
	imagesSig    *ui.Signal[[]attachments.Image]
	pastedSig    *ui.Signal[[]pasted.Text]
	menu         slashMenu
	modelOpenSig *ui.Signal[bool]
	picker       pickerState

	budgetSig *ui.Signal[*protocol.GetContextBreakdownResult]
	slashSig  *ui.Signal[[]slash.Item]
	resolving map[string]bool

	// Guarded by mu: coordinates background fetches.
	mu      sync.Mutex
	budgetM string // the model the budget was requested for
	slashAt time.Time
}

func (cs *composerState) init(text string, images []attachments.Image, texts []pasted.Text) {
	if cs.textSig == nil {
		cs.textSig = ui.NewSignal(text)
	}
	if cs.fieldSig == nil {
		cs.fieldSig = ui.NewSignal(text)
	}
	if cs.imagesSig == nil {
		cs.imagesSig = ui.NewSignalFunc(images, nil)
	}
	if cs.pastedSig == nil {
		cs.pastedSig = ui.NewSignalFunc(texts, nil)
	}
	if cs.modelOpenSig == nil {
		cs.modelOpenSig = ui.NewSignal(false)
	}
	if cs.budgetSig == nil {
		cs.budgetSig = ui.NewSignalFunc[*protocol.GetContextBreakdownResult](nil, nil)
	}
	if cs.slashSig == nil {
		cs.slashSig = ui.NewSignalFunc[[]slash.Item](nil, nil)
	}
	cs.menu.init()
}

// composerArea is everything under the transcript: the shelf, the
// composer or the Prompts standing in for it (queued question sets above
// it), and the footer row.
func (v *sessionView) composerArea() {
	a := v.a
	k := a.kit
	v.composer.init("", nil, nil)
	v.watchTodoFallback()

	// Send any message handed over from the New session page once loaded.
	ui.Watch(v.loaded, func(loaded, _ bool) {
		if loaded {
			if sess := v.Session(); sess != nil {
				v.takePending(sess)
			}
		}
	})

	waits := func() bool {
		return sessionview.WaitsOnUser(v.Permissions(), v.AskUsers())
	}
	running := func() bool {
		_ = v.metaRevSig.Get()
		sess := v.Session()
		return (sess != nil && sess.WorkingState() != protocol.DroidWorkingStateIdle) || v.Compacting()
	}

	// Reset composer focus flag when prompts take focus so the composer takes
	// focus back once the user answers them.
	ui.Watch(waits, func(w, _ bool) {
		if w {
			v.focused = false
		}
	})

	// Escape interrupts a running turn when no prompt is waiting on the user.
	ui.Shortcut(0, ui.KeyEscape, func() {
		if ui.Untrack(running) && !ui.Untrack(waits) {
			v.Interrupt()
		}
	})

	ui.Show(func() bool { return v.Session() != nil }, func() {
		sessionview.Column(k).Style(
			s.NoShrink(true),
			s.Padding(0, k.Px(20), k.Px(8), k.Px(20)),
		).Children(func() {
			// Queued question sets alone leave the composer to the user, above
			// the shelf tucked against its top edge.
			ui.Show(func() bool { return !waits() && len(v.AskUsers()) > 0 }, func() {
				ui.Box().Key("queued-asks").Style(s.MarginBottom(k.Px(8))).Children(func() {
					v.Prompts(func() []controller.Permission { return nil }, v.AskUsers)
				})
			})
			ui.Show(func() bool {
				ws := v.wsSig.Get()
				return ws != nil && !ws.agentShown
			}, func() {
				if ws := v.wsSig.Peek(); ws != nil {
					a.workstreamBanners(ws)
				}
			})
			v.shelf()
			ui.Show(waits, func() {
				v.Prompts(v.Permissions, v.AskUsers)
			}, func() {
				v.inputBar(running)
			})
			v.footer()
		})
	})
}

// takePending sends the message typed on the New session page once the
// Session can take it.
func (v *sessionView) takePending(sess *session.Session) {
	p, ok := v.a.pending.Take(v.id)
	if !ok {
		return
	}
	trimmed := strings.TrimSpace(p.Text)
	if trimmed == "" && len(p.Images) == 0 {
		return
	}
	restore := func() {
		cs := &v.composer
		cs.init("", nil, nil)
		if strings.TrimSpace(cs.textSig.Peek()) == "" && len(cs.imagesSig.Peek()) == 0 {
			text, texts := pasted.Split(p.Text)
			cs.textSig.Set(text)
			cs.fieldSig.Set(text)
			cs.imagesSig.Set(p.Images)
			cs.pastedSig.Set(pastedTexts(texts))
			v.saveDraft()
		}
	}
	if m := compactCommand.FindStringSubmatch(trimmed); m != nil && len(p.Images) == 0 {
		if !v.send(sess, p.Text, p.Images, "") {
			restore()
		}
		return
	}
	if m := loopCommand.FindStringSubmatch(trimmed); m != nil && len(p.Images) == 0 {
		if !v.loop(sess, m[1]) {
			restore()
		}
		return
	}
	v.SendWithFailure(p.Text, p.Images, "", restore)
}

// send sends a message, or queues it with placement while a turn runs;
// `/compact` and `/loop` it runs itself. It reports whether it took the
// message: a `/loop` it cannot run stays in the composer.
func (v *sessionView) send(sess *session.Session, text string, images []attachments.Image, placement protocol.QueuePlacement) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" && len(images) == 0 {
		return false
	}
	if m := compactCommand.FindStringSubmatch(trimmed); m != nil && len(images) == 0 {
		if placement != "" || v.Compacting() {
			return false
		}
		v.SetCompacting(true)
		runID := v.a.compactions.StartRun(v.id)
		go v.compact(m[1], runID)
		return true
	}
	if m := loopCommand.FindStringSubmatch(trimmed); m != nil && len(images) == 0 {
		return v.loop(sess, m[1])
	}
	v.Send(text, images, placement)
	return true
}

// compact runs `/compact`: in place on a newer Daemon, else as a handoff
// to a child Session, which this Client tags as the continuation and shows.
func (v *sessionView) compact(instructions string, runID uint64) {
	a := v.a
	defer a.post(func() { v.SetCompacting(false) })
	cl, err := a.ctl.Client()
	var res *protocol.CompactSessionResult
	if err == nil {
		res, err = cl.CompactSession(a.ctx, protocol.CompactSessionParams{SessionID: v.id, CustomInstructions: strings.TrimSpace(instructions)})
	}
	if err != nil {
		a.compactions.FailRun(runID, v.id)
		v.Fail(err)
		return
	}
	if res.NewSessionID != v.id {
		_, _ = a.ctl.LoadSession(a.ctx, protocol.LoadSessionParams{SessionID: res.NewSessionID})
		var inherited []sessions.Tag
		if st := a.ctl.Store().Session(v.id); st != nil {
			for _, tg := range st.Settings().Tags {
				inherited = append(inherited, sessions.Tag{Name: tg.Name, Metadata: tg.Metadata})
			}
		}
		tags := sessions.ContinuationTags(v.id, inherited)
		pt := make([]protocol.SessionTag, len(tags))
		for i, tg := range tags {
			pt[i] = protocol.SessionTag{Name: tg.Name, Metadata: tg.Metadata}
		}
		if cl, err := a.ctl.Client(); err == nil {
			_, _ = cl.UpdateSessionSettings(a.ctx, protocol.UpdateSessionSettingsParams{SessionID: res.NewSessionID, Tags: pt})
		}
		a.refreshList()
	}
	a.compactions.FinishRun(runID, v.id, res.NewSessionID, int(res.RemovedCount), time.Now().UnixMilli())
	if res.NewSessionID != v.id {
		a.post(func() {
			r := a.routeSig.Peek()
			if r.Name == "session" && r.SessionID == v.id {
				a.Go(Route{Name: "session", SessionID: res.NewSessionID})
			}
		})
	}
}

// slashStale resets the slash command/skill cache timer and refreshes from
// the Daemon immediately when loaded.
func (v *sessionView) slashStale() {
	cs := &v.composer
	cs.mu.Lock()
	cs.slashAt = time.Time{}
	cs.mu.Unlock()
	if ui.Untrack(v.loaded) {
		v.fetchSlashItems()
	}
}

// fetchSlashItems loads the Session's commands and skills once loaded, and
// again a minute later. A failed read retries 5 seconds later.
func (v *sessionView) fetchSlashItems() {
	cs := &v.composer
	cs.mu.Lock()
	if time.Since(cs.slashAt) <= time.Minute || v.a.ctl == nil {
		cs.mu.Unlock()
		return
	}
	cs.slashAt = time.Now()
	cs.mu.Unlock()
	failed := func() {
		cs.mu.Lock()
		cs.slashAt = time.Now().Add(5*time.Second - time.Minute)
		cs.mu.Unlock()
	}
	go func() {
		cl, err := v.a.ctl.Client()
		if err != nil {
			failed()
			return
		}
		cmds, err1 := cl.ListCommands(v.a.ctx, protocol.ListCommandsParams{SessionID: v.id})
		sk, err2 := cl.ListSkills(v.a.ctx, protocol.ListSkillsParams{SessionID: v.id})
		if err1 != nil || err2 != nil {
			failed()
			return
		}
		items := slash.FromDaemon(cmds.Commands, v.a.skillsOf(v.id, sk.Skills))
		v.a.post(func() { cs.slashSig.Set(items) })
	}()
}

// inputBar is the InputBar: attachments and text in a rounded card, the
// settings and the send button in its footer row. Enter sends,
// Shift+Enter breaks the line; while a turn runs Enter queues and Cmd+Enter
// hands the message to the running turn.
func (v *sessionView) inputBar(running func() bool) {
	a := v.a
	k, t := a.kit, a.kit.T
	cs := &v.composer

	// Fetch slash commands/skills when loaded (and refresh periodically).
	slashTick := kit.Clock(15 * time.Second)
	type slashTrigger struct {
		loaded bool
		tick   time.Time
	}
	ui.Watch(func() slashTrigger {
		return slashTrigger{loaded: v.loaded(), tick: slashTick.Get()}
	}, func(tr, _ slashTrigger) {
		if tr.loaded {
			v.fetchSlashItems()
		}
	})

	type pickedTag struct {
		item   slash.Item
		prefix string
		rest   string
		ok     bool
	}
	allItemsMemo := ui.NewMemoFunc(func() []slash.Item {
		return slash.Merge(slash.Builtins, cs.slashSig.Get())
	}, nil)
	shownMemo := ui.NewMemoFunc(func() []slash.Item {
		_, filtered, _ := cs.menu.shown(cs.textSig.Get(), slash.Builtins, cs.slashSig.Get())
		return filtered
	}, nil)
	pickedMemo := ui.NewMemo(func() pickedTag {
		text := cs.textSig.Get()
		item, rest, ok := slash.Picked(text, allItemsMemo.Get())
		prefix := ""
		if ok {
			prefix = text[:len(text)-len(rest)]
		}
		return pickedTag{item: item, prefix: prefix, rest: rest, ok: ok}
	})

	// Keep TextArea's fieldSig synchronized whenever full textSig or tag split changes.
	ui.Watch(func() string {
		pt := pickedMemo.Get()
		if pt.ok {
			return pt.rest
		}
		return cs.textSig.Get()
	}, func(want, _ string) {
		if cs.fieldSig.Peek() != want {
			cs.fieldSig.Set(want)
		}
	})

	ready := func() bool { return v.loaded() || v.Ready() }
	canSend := func() bool {
		return ready() && (strings.TrimSpace(cs.textSig.Get()) != "" || len(cs.imagesSig.Get())+len(cs.pastedSig.Get()) > 0)
	}
	submit := func(placement protocol.QueuePlacement) bool {
		sess := ui.Untrack(v.Session)
		if sess == nil || !ui.Untrack(ready) {
			return false
		}
		full := pickedMemo.Peek().prefix + cs.fieldSig.Peek()
		cs.textSig.Set(full)
		imgs := cs.imagesSig.Peek()
		pts := cs.pastedSig.Peek()
		if strings.TrimSpace(full) == "" && len(imgs)+len(pts) == 0 {
			return false
		}
		isRunning := ui.Untrack(running)
		if isRunning && placement == "" {
			placement = protocol.QueuePlacementEndOfLoop
		}
		if !isRunning {
			placement = ""
		}
		if !v.send(sess, pasted.Join(full, pts), imgs, placement) {
			return false
		}
		cs.textSig.Set("")
		cs.fieldSig.Set("")
		cs.imagesSig.Set(nil)
		cs.pastedSig.Set(nil)
		v.saveDraft()
		return true
	}
	accept := func(item slash.Item) {
		cs.textSig.Set("/" + item.Name + " ")
		v.saveDraft()
	}

	dragOverSig := ui.NewSignal(false)
	var card ui.Element
	var areaEl ui.Element

	// Imperatively focus the composer when focusComposer() / quote / inline / editQueued requests it.
	ui.Effect(func() {
		if v.focusReqSig.Get() > 0 && areaEl.Valid() {
			areaEl.Focus()
		}
	})

	ui.Column().Key("composer").Role(ui.RoleGroup).Label(L("Message composer")).Style(s.Gap(k.Px(6))).Children(func() {
		ui.Show(func() bool { return v.Err() != "" }, func() {
			kit.TextOf(k, v.Err, 12, 16).Role(ui.RoleStatus).Style(
				s.TextColor(t.DestructiveForeground),
				s.PaddingX(k.Px(4)),
			)
		})

		card = ui.Column().Key("card").Ref(&card).
			OnDataDragOver(func(_ transfer.Offer, over bool) { dragOverSig.Set(over) }).
			OnDataDrop(dropOptions, func(d transfer.Drop) {
				dragOverSig.Set(false)
				v.drop(readDrop(d.Data))
			}).
			Style(
				s.Radius(k.Px(18)),
				theme.Border(t.Input),
				s.Background(t.Card),
				s.When(dragOverSig, s.BorderColor(t.Primary.Alpha(0.6)), s.Background(t.Primary.Alpha(0.05))),
			)

		card.Children(func() {
			ui.Show(func() bool { return len(cs.imagesSig.Get())+len(cs.pastedSig.Get()) > 0 }, func() {
				v.attachmentList()
			})

			ui.Row().Key("field").Style(s.Align(s.Start)).Children(func() {
				ui.Show(func() bool { return pickedMemo.Get().ok }, func() {
					a.slashTag(func() slash.Item { return pickedMemo.Get().item }, func() {
						cs.textSig.Set(pickedMemo.Peek().rest)
						v.saveDraft()
					})
				})

				placeholder := func() string {
					pt := pickedMemo.Get()
					isRunning := running()
					switch {
					case !isRunning && !pt.ok && v.workstreamPlaceholder() != "":
						return v.workstreamPlaceholder()
					case isRunning:
						return L("Queue a message… (⌘↩ inserts it now)")
					case pt.ok && pt.item.ArgumentHint != "":
						return l10n.T(pt.item.ArgumentHint)
					}
					_ = v.settingsRevSig.Get()
					if sess := v.Session(); sess != nil && sess.Settings().InteractionMode == protocol.DroidInteractionModeSpec {
						return L("Describe what to build; Droid plans it with you first")
					}
					return L("Ask anything")
				}

				in := k.TextArea(cs.fieldSig, L("Message"), "", kit.AreaStyle{
					Pad:      [4]float32{14, 16, 6, 16},
					Size:     k.Dense(13, 14),
					Line:     k.Dense(22, 24),
					MinLines: 2,
					MaxLines: 8,
					Color:    t.Foreground,
				}).
					Placeholder(placeholder).
					OnChange(func() {
						pt := pickedMemo.Peek()
						cs.textSig.Set(pt.prefix + cs.fieldSig.Peek())
						cs.menu.resetHighlight()
						v.saveDraft()
					}).
					OnPaste(func(str string) bool { return v.pasteImage() || v.pasteText(str) }).
					OnTextKey(func(key ui.TextKey) bool {
						pt := pickedMemo.Peek()
						full := pt.prefix + key.Text()
						if cs.menu.key(key, full, shownMemo.Peek(), accept) {
							return true
						}
						if pt.ok && key.Key == ui.KeyBackspace && key.Text() == "" {
							cs.textSig.Set(pt.rest)
							v.saveDraft()
							return true
						}
						if key.Key == ui.KeyEnter && key.Mods&ui.Shift == 0 {
							cs.fieldSig.Set(key.Text())
							placement := protocol.QueuePlacement("")
							if key.Mods&ui.Cmd != 0 {
								placement = protocol.QueuePlacementEndOfTurn
							}
							if submit(placement) {
								key.SetText("")
							}
							return true
						}
						return false
					})

				in.Key("message").Ref(&areaEl).Disabled(func() bool { return !ready() }).Style(
					s.PaddingLeft(func() float32 {
						if pickedMemo.Get().ok {
							return k.Px(8)
						}
						return k.Px(16)
					}),
				)
				c := ui.Current()
				ui.Watch(ready, func(isReady, _ bool) {
					if !isReady || v.focused {
						return
					}
					v.focused = true
					if a.cfg.Phone {
						return
					}
					// The composer appears a moment after its Session opens, when a
					// click may have put the focus in the sidebar's search.
					// A phone's keyboard would cover the transcript just opened.
					c.Post(func() {
						if a.sidebar.searchBox.Valid() && a.sidebar.searchBox.Focused() {
							return
						}
						if areaEl.Valid() {
							areaEl.Focus()
						}
					})
				})
			})

			cs.menu.view(a, card, shownMemo.Get, accept)

			narrowBar := ui.NewMemo(func() bool { return a.composerCompact(v) })

			ui.Row().Style(
				s.Gap(k.Px(4)),
				s.Padding(k.Px(4), k.Px(8), k.Px(8), k.Px(8)),
				s.Align(s.Center),
			).Children(func() {
				k.Button(kit.Ghost, 32, true, L("Add image")).
					Disabled(func() bool { return !ready() }).
					OnClick(func() { go v.chooseImages() }).
					Style(s.Radius(k.Px(16))).
					Children(func() { k.Icon("plus", 16, t.MutedForeground) })

				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Gap(k.Px(2)), s.Align(s.Center)).Children(func() {
					v.settingsBar(narrowBar.Get)
					ui.Show(func() bool {
						ws := v.wsSig.Get()
						return ws != nil && !ws.agentShown
					}, func() {
						a.orchestratorChip(narrowBar.Get)
					})
				})

				v.toolsButton(v.loaded)

				ui.Row().Style(s.Gap(k.Px(4)), s.PaddingLeft(k.Px(4)), s.NoShrink(true), s.Align(s.Center)).Children(func() {
					ui.Show(running, func() {
						k.Button(kit.Secondary, 32, true, L("Cancel")).
							OnClick(func() { v.Interrupt() }).
							Style(s.Radius(k.Px(16))).
							Children(func() {
								ui.Box().Style(s.Width(k.Px(10)), s.Height(k.Px(10)), s.Radius(k.Px(2)), s.Background(t.SecondaryForeground))
							})
						ui.Show(canSend, func() {
							k.Button(kit.Primary, 32, true, L("Queue")).
								Tooltip(L("Send after this turn (↩); ⌘↩ hands it to the running turn")).
								OnClick(func() { submit("") }).
								// A finger held on it hands the message to the running turn,
								// as ⌘↩ does.
								OnLongPress(func() { submit(protocol.QueuePlacementEndOfTurn) }).
								Style(s.Radius(k.Px(16))).
								Children(func() { k.Icon("arrow-up", 16, t.PrimaryForeground) })
						})
					}, func() {
						k.Button(kit.Primary, 32, true, L("Send")).
							Disabled(func() bool { return !canSend() }).
							OnClick(func() { submit("") }).
							Style(s.Radius(k.Px(16))).
							Children(func() { k.Icon("arrow-up", 16, t.PrimaryForeground) })
					})
				})
			})
		})
	})
}

// workstreamPlaceholder is what the empty composer of a Session on a
// Workstream's page says, who it talks to; "" off such a page.
func (v *sessionView) workstreamPlaceholder() string {
	ws := v.wsSig.Get()
	switch {
	case ws == nil:
		return ""
	case ws.agentShown:
		return L("Message this agent…")
	}
	return L("Message the orchestrator…")
}

func (v *sessionView) saveDraft() {
	cs := &v.composer
	v.a.drafts.Save(v.id, draftOf(cs.textSig.Peek(), cs.imagesSig.Peek(), cs.pastedSig.Peek()))
	v.a.notifyDrafts()
}

// pasteText takes a long text as a card instead of the text area, which
// would take seconds over it; a short one the text area pastes itself.
func (v *sessionView) pasteText(str string) bool {
	if !pasted.Long(str) {
		return false
	}
	cs := &v.composer
	cs.pastedSig.Set(append(slices.Clone(cs.pastedSig.Peek()), pasted.New(str)))
	v.saveDraft()
	return true
}

// pasteImage attaches the clipboard's image, as the web Client takes one
// pasted; with none it lets the text area paste the text. Files copied in
// the Finder go as addFiles takes them: the clipboard also holds their icon
// as a picture, which is not what was copied.
func (v *sessionView) pasteImage() bool {
	if paths := v.a.clipboardFiles(); len(paths) > 0 {
		v.addFiles(paths)
		return true
	}
	if v.a.cfg.ReadImage == nil {
		return false
	}
	data := v.a.cfg.ReadImage()
	if len(data) == 0 {
		return false
	}
	img, ok, err := attachments.FromBytes(data, "Pasted image.png", uuid.NewString())
	switch {
	case err != nil:
		v.SetErr(err.Error())
	case ok:
		cs := &v.composer
		cs.imagesSig.Set(append(slices.Clone(cs.imagesSig.Peek()), img))
		v.saveDraft()
	}
	return ok || err != nil
}

// addFiles attaches the images of files; other files go in as their paths,
// except for another computer, which cannot read this one's.
func (v *sessionView) addFiles(paths []string) {
	cs := &v.composer
	text := cs.textSig.Peek()
	imgs := slices.Clone(cs.imagesSig.Peek())
	if err := attachFiles(&text, &imgs, paths, v.a.following()); err != nil {
		v.SetErr(err.Error())
	}
	cs.textSig.Set(text)
	cs.imagesSig.Set(imgs)
	v.saveDraft()
}

// attachFiles attaches the images among paths and adds the other files to
// text as their paths, which the agent reads itself; err is the last file
// that could not be read. With picturesOnly (another computer, which cannot
// open this computer's paths) other files are refused instead.
func attachFiles(text *string, images *[]attachments.Image, paths []string, picturesOnly bool) (err error) {
	var others []string
	for _, p := range paths {
		img, ok, e := attachments.ReadFile(p, uuid.NewString())
		switch {
		case e != nil:
			err = readError(p, e)
		case ok:
			*images = append(*images, img)
		default:
			others = append(others, p)
		}
	}
	if len(others) > 0 && picturesOnly {
		return errors.New(L("Only pictures can be attached to another computer."))
	}
	if len(others) > 0 {
		quoted := make([]string, len(others))
		for i, p := range others {
			quoted[i] = p
			if strings.ContainsAny(p, " \t") {
				quoted[i] = strconv.Quote(p)
			}
		}
		*text = appendWords(*text, strings.Join(quoted, " "))
	}
	return err
}

// readError is why the file at path could not be attached. macOS keeps
// what a sandboxed app stores in its container from other apps, and a
// picture dragged out of such an app (WeChat) brings only its path, no
// access to it: the system's own error would not tell what to do.
func readError(path string, err error) error {
	if runtime.GOOS == "darwin" && errors.Is(err, fs.ErrPermission) &&
		(strings.Contains(path, "/Library/Containers/") || strings.Contains(path, "/Library/Group Containers/")) {
		return errors.New(L("macOS does not let Droi open %s, which another app keeps in its own data. Save it to a folder such as Downloads first, then add it from there, or give Droi Full Disk Access in System Settings › Privacy & Security.", filepath.Base(path)))
	}
	return err
}

func (a *App) clipboardFiles() []string {
	if a.cfg.ReadFiles == nil {
		return nil
	}
	return a.cfg.ReadFiles()
}

// quote adds text to the message as a Markdown quote and puts the
// keyboard focus back in the composer.
func (v *sessionView) quote(text string) {
	cs := &v.composer
	cs.textSig.Set(sessionview.QuoteText(cs.textSig.Peek(), text))
	v.focusComposer()
	v.saveDraft()
}

// drop adds what was dropped on the composer.
func (v *sessionView) drop(d dropped) {
	cs := &v.composer
	switch {
	case len(d.files) > 0:
		v.addFiles(d.files)
	case d.image != nil:
		img, ok, err := attachments.FromBytes(d.image, "Dropped image.png", uuid.NewString())
		switch {
		case err != nil:
			v.SetErr(err.Error())
		case ok:
			cs.imagesSig.Set(append(slices.Clone(cs.imagesSig.Peek()), img))
			v.saveDraft()
		}
	case pasted.Long(d.text):
		cs.pastedSig.Set(append(slices.Clone(cs.pastedSig.Peek()), pasted.New(d.text)))
		v.saveDraft()
	case d.text != "":
		cs.textSig.Set(appendWords(cs.textSig.Peek(), d.text))
		v.saveDraft()
	}
}

func (v *sessionView) chooseImages() {
	paths, err := v.a.pickImages()
	if err != nil || len(paths) == 0 {
		return
	}
	v.a.post(func() { v.addFiles(paths) })
}

func (v *sessionView) attachmentList() {
	cs := &v.composer
	v.a.attachmentList(cs.imagesSig, cs.pastedSig, v.attached, v.saveDraft, func(text string) {
		cs.textSig.Set(appendLines(cs.textSig.Peek(), text))
		v.focusComposer()
	})
}

// attachmentList shows the images and pasted texts about to be sent, each
// with a button that removes it; changed is called after one is removed or
// inlined. A pasted text can go back into the text area, through inline.
func (a *App) attachmentList(
	images *ui.Signal[[]attachments.Image],
	texts *ui.Signal[[]pasted.Text],
	bitmaps map[string]*ui.Bitmap,
	changed func(),
	inline func(string),
) {
	k, t := a.kit, a.kit.T
	ui.Row().Role(ui.RoleList).Label(L("Attachments")).Style(
		s.Wrap(true),
		s.Gap(k.Px(8)),
		s.Padding(k.Px(12), k.Px(12), 0, k.Px(12)),
	).Children(func() {
		ui.For(images, func(img attachments.Image) string { return img.ID }, func(img attachments.Image) {
			id := img.ID
			ui.Box().Key(id).Style(s.Width(k.Px(64)), s.Height(k.Px(64)), s.Position(s.Relative)).Children(func() {
				if bm := sessionview.CachedBitmap(bitmaps, "att:"+id, attachmentImage(img)); bm != nil {
					ui.Image(bm).Fit(ui.Cover).Label(img.Name).Style(
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Radius(k.Px(8)),
						theme.Border(t.Border),
					)
				}
				x := ui.ButtonBase().Label(L("Remove %s", img.Name)).
					OnClick(func() {
						images.Set(slices.DeleteFunc(slices.Clone(images.Peek()), func(i attachments.Image) bool { return i.ID == id }))
						if changed != nil {
							changed()
						}
					}).
					BaseStyle(
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Width(k.Px(20)),
						s.Height(k.Px(20)),
						s.Radius(k.Px(10)),
						theme.Border(t.Border),
						s.Background(t.Background),
						s.Position(s.Absolute),
						s.Top(-k.Px(6)),
						s.Right(-k.Px(6)),
						s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: t.ShadowFaint}),
						s.Cursor(s.CursorPointer),
						s.TextColor(t.MutedForeground),
						s.Hover(s.TextColor(t.Foreground)),
					)
				x.Children(func() { k.Icon("x", 12, s.Color{}) })
			})
		})
		ui.For(texts, func(p pasted.Text) string { return p.ID }, func(p pasted.Text) {
			id, body := p.ID, p.Text
			var action func() string
			if pasted.Editable(body) {
				action = func() string { return L("Show in text field") }
			}
			removeCard := func() {
				texts.Set(slices.DeleteFunc(slices.Clone(texts.Peek()), func(q pasted.Text) bool { return q.ID == id }))
				if changed != nil {
					changed()
				}
			}
			ui.Box().Key(id).Style(s.MaxWidth(s.Percent(100))).Children(func() {
				sessionview.PastedCard(k, sessionview.PastedCardOptions{
					Text:   body,
					Action: action,
					OnAction: func() {
						removeCard()
						if inline != nil {
							inline(body)
						}
					},
					Remove:   L("Remove pasted text"),
					OnRemove: removeCard,
				})
			})
		})
	})
}

// appendLines is text with more on a line of its own.
func appendLines(text, more string) string {
	if text == "" || strings.HasSuffix(text, "\n") {
		return text + more
	}
	return text + "\n" + more
}

// slashTag is the command or skill the message will run, before its text;
// its × calls remove.
func (a *App) slashTag(item func() slash.Item, remove func()) {
	k, t := a.kit, a.kit.T
	label := func() string {
		it := item()
		if it.Kind == slash.Skill {
			return L("Skill %s", it.Name)
		}
		return L("Command %s", it.Name)
	}
	removeLabel := func() string {
		it := item()
		if it.Kind == slash.Skill {
			return L("Remove skill %s", it.Name)
		}
		return L("Remove command %s", it.Name)
	}
	ui.Row().Role(ui.RoleGroup).Label(label).Tooltip(func() string { return l10n.T(item().Description) }).Style(
		s.Height(k.Px(24)),
		s.Gap(k.Px(4)),
		s.Margin(k.Px(14), 0, 0, k.Px(12)),
		s.Padding(0, k.Px(2), 0, k.Px(6)),
		s.Radius(k.Px(6)),
		s.Background(t.Info.Alpha(0.1)),
		s.NoShrink(true),
		s.Align(s.Center),
	).Children(func() {
		k.DynamicIcon(func() string {
			if item().Kind == slash.Skill {
				return "sparkles"
			}
			return "square-slash"
		}, 14, t.InfoForeground)
		kit.TextOf(k, func() string { return item().Name }, 13, 19.5).Style(
			s.FontWeight(s.Medium),
			s.TextColor(t.InfoForeground),
			s.SingleLine(true),
		)
		x := ui.ButtonBase().Label(removeLabel).OnClick(remove).BaseStyle(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Width(k.Px(20)),
			s.Height(k.Px(20)),
			s.Radius(k.Px(4)),
			s.Cursor(s.CursorPointer),
			s.Opacity(0.6),
			s.Hover(s.Opacity(1)),
		)
		x.Children(func() { k.Icon("x", 12, t.InfoForeground) })
	})
}

// suggestionList is the commands and skills "/" offers, over the composer's
// card; the row under the pointer becomes the highlight.
func (a *App) suggestionList(card ui.Element, shown func() []slash.Item, active func() int, onHover func(int), accept func(slash.Item)) {
	k, t := a.kit, a.kit.T
	cardSize := card.Size()
	ui.AttachTo(card, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: k.Px(8)}, func(panel ui.Element) {
		panel.Role(ui.RoleList).Label(L("Commands and skills")).Style(
			s.Width(func() s.Length { return s.Px(max(0, cardSize.Get().Width-k.Px(16))) }),
			s.MarginLeft(k.Px(8)),
			s.MaxHeight(k.Px(288)),
			s.Padding(k.Px(4)),
			theme.Surface(t.Popover, t.Border, k.Px(12)),
			s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
			s.Overflow(s.Scroll),
		)
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			type indexedSlash struct {
				index int
				item  slash.Item
			}
			indexed := ui.NewMemoFunc(func() []indexedSlash {
				list := shown()
				out := make([]indexedSlash, len(list))
				for i, it := range list {
					out[i] = indexedSlash{index: i, item: it}
				}
				return out
			}, nil)
			ui.For(indexed.Get, func(x indexedSlash) string { return x.item.Name }, func(x indexedSlash) {
				it := x.item
				idxFn := func() int {
					for i, cur := range shown() {
						if cur.Name == it.Name {
							return i
						}
					}
					return x.index
				}
				isActive := func() bool { return idxFn() == active() }
				icon, kind := "square-slash", L("Command")
				if it.Kind == slash.Skill {
					icon, kind = "sparkles", L("Skill")
				}
				ui.Row().Key(it.Name).Role(ui.RoleListItem).Label("/"+it.Name).
					AccessSelected(isActive).
					OnHover(func(in bool) {
						if in && onHover != nil {
							onHover(ui.Untrack(idxFn))
						}
					}).
					OnClick(func() { accept(it) }).
					Style(
						s.Gap(k.Px(10)),
						s.Padding(k.Px(6), k.Px(10)),
						s.Radius(k.Px(8)),
						s.Align(s.Center),
						s.Cursor(s.CursorPointer),
						s.TextColor(t.PopoverForeground),
						s.When(isActive, s.Background(t.Accent), s.TextColor(t.AccentForeground)),
					).
					Children(func() {
						k.Icon(icon, 14, t.MutedForeground)
						k.Text("/"+it.Name, 13, 19.5).Style(s.FontWeight(s.Medium), s.NoShrink(true))
						if it.ArgumentHint != "" {
							k.Text(l10n.T(it.ArgumentHint), 11, 16.5).Style(s.Font(k.Mono), s.TextColor(t.MutedForeground), s.NoShrink(true))
						}
						k.Text(l10n.T(it.Description), 13, 19.5).Style(s.TextColor(t.MutedForeground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
						k.Text(kind, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
					})
			})
		})
	})
}

// footer is the row under the composer: the Workspace, a finished
// `/compact`, the model's speed and the context meter.
func (v *sessionView) footer() {
	a := v.a
	k, t := a.kit, a.kit.T

	compTick := kit.Clock(time.Second)
	compRev := ui.NewSignal[uint64](0)
	kit.OnEvent(func(notify func()) func() {
		return a.compactions.Subscribe(notify)
	}, func() {
		compRev.Update(func(n uint64) uint64 { return n + 1 })
	})

	compactedText := ui.NewMemo(func() string {
		_ = compRev.Get()
		done, ok := a.compactions.Snapshot().Finished[v.id]
		if !ok {
			return ""
		}
		// Only subscribe to the 1s clock while a finished notice exists.
		_ = compTick.Get()
		if !done.NoticeShown(time.Now().UnixMilli()) {
			return ""
		}
		if done.RemovedCount == 1 {
			return L("Compacted, %d message summarised", done.RemovedCount)
		}
		return L("Compacted, %d messages summarised", done.RemovedCount)
	})

	ui.Row().Style(s.Height(k.Px(28)), s.Gap(k.Px(12)), s.PaddingX(k.Px(8)), s.Align(s.Center)).Children(func() {
		ui.Show(func() bool { return v.workspace() != "" }, func() {
			ui.Row().Tooltip(v.workspace).Style(s.Gap(k.Px(6)), s.MinWidth(0), s.Align(s.Center)).Children(func() {
				k.Icon("folder", 14, t.MutedForeground)
				kit.TextOf(k, func() string { return workspaceName(v.workspace()) }, 12, 16).Style(
					s.TextColor(t.MutedForeground),
					s.SingleLine(true),
				)
			})
		})
		ui.Show(func() bool { return compactedText.Get() != "" }, func() {
			ui.Row().Role(ui.RoleStatus).Style(s.Gap(k.Px(4)), s.MinWidth(0), s.Align(s.Center)).Children(func() {
				k.Icon("check", 12, t.Success)
				kit.TextOf(k, compactedText, 12, 16).Style(s.TextColor(t.Success), s.SingleLine(true))
			})
		})
		ui.Spacer()
		// A Session the Daemon cleaned up keeps its figures until the next
		// message loads it again.
		ui.Show(func() bool { return v.loaded() || v.Ready() }, func() {
			v.creditsMeter()
			v.speedMeter()
			v.contextMeter()
		})
	})
}

// contextMeter is the context window's fill as a ring and figures: what
// the last model call sent, over the budget of the model's breakdown.
// The breakdown is read only while loaded: a call about a Session the
// Daemon cleaned up loads it again.
func (v *sessionView) contextMeter() {
	a := v.a
	k, t := a.kit, a.kit.T
	cs := &v.composer

	type budgetTrigger struct {
		loaded bool
		model  string
	}
	ui.Watch(func() budgetTrigger {
		_ = v.settingsRevSig.Get()
		sess := v.Session()
		model := ""
		if sess != nil {
			model = sess.Settings().ModelID
		}
		return budgetTrigger{loaded: v.loaded(), model: model}
	}, func(tr, _ budgetTrigger) {
		if !tr.loaded {
			return
		}
		cs.mu.Lock()
		need := cs.budgetM != tr.model || (cs.budgetSig.Peek() == nil && cs.budgetM == "")
		if need {
			cs.budgetM = tr.model
		}
		cs.mu.Unlock()
		if !need {
			return
		}
		go func() {
			cl, err := a.ctl.Client()
			if err != nil {
				cs.mu.Lock()
				if cs.budgetM == tr.model {
					cs.budgetM = ""
				}
				cs.mu.Unlock()
				return
			}
			res, err := cl.GetContextBreakdown(a.ctx, protocol.GetContextBreakdownParams{SessionID: v.id})
			if err != nil {
				cs.mu.Lock()
				if cs.budgetM == tr.model {
					cs.budgetM = ""
				}
				cs.mu.Unlock()
				return
			}
			a.post(func() {
				cs.mu.Lock()
				match := cs.budgetM == tr.model
				cs.mu.Unlock()
				if match {
					cs.budgetSig.Set(res)
				}
			})
		}()
	})

	type ctxStats struct {
		ok      bool
		used    float64
		budget  float64
		ratio   float64
		percent int
	}
	statsMemo := ui.NewMemo(func() ctxStats {
		_ = v.statsRevSig.Get()
		b := cs.budgetSig.Get()
		if b == nil {
			return ctxStats{}
		}
		used := b.UsedTokens
		if sess := v.Session(); sess != nil {
			if last := sess.Usage().LastCall; last != nil {
				used = last.InputTokens + last.CacheReadTokens
			}
		}
		ratio := 0.0
		if b.ContextBudget > 0 {
			ratio = math.Min(1, used/b.ContextBudget)
		}
		return ctxStats{
			ok:      true,
			used:    used,
			budget:  b.ContextBudget,
			ratio:   ratio,
			percent: int(math.Round(ratio * 100)),
		}
	})

	ui.Show(func() bool { return statsMemo.Get().ok }, func() {
		tip := func() string {
			st := statsMemo.Get()
			return L("%s / %s tokens", groupDigits(st.used), groupDigits(st.budget))
		}
		label := func() string {
			st := statsMemo.Get()
			return formatTokens(st.used) + " / " + formatTokens(st.budget) + " · " + strconv.Itoa(st.percent) + "%"
		}
		ui.Row().Role(ui.RoleMeter).Label(L("Context used")).Tooltip(tip).Style(
			s.Gap(k.Px(6)),
			s.NoShrink(true),
			s.Align(s.Center),
		).Children(func() {
			var ring ui.Element
			ring = ui.Box().Ref(&ring).Style(s.Width(k.Px(14)), s.Height(k.Px(14))).Draw(func(p *ui.Painter, r ui.Rect) {
				st := statsMemo.Peek()
				color := t.Foreground.Alpha(0.6)
				switch {
				case st.ratio > 0.9:
					color = t.Destructive
				case st.ratio > 0.7:
					color = t.Attention
				}
				scale := r.W / 14
				dashkit.DrawRing(p, r.X+7*scale, r.Y+7*scale, 5.5*scale, 2*scale, st.ratio, t.Border, color)
			})
			ui.Effect(func() {
				_ = statsMemo.Get()
				ring.Repaint()
			})
			kit.TextOf(k, label, 12, 16).Style(s.TextColor(t.MutedForeground), s.FontFeatures("tnum"))
		})
	})
}

// speedMeter is the Session's average model speed, or the speed of the call
// streaming now; a click opens the details. With the Key Pool, they are what
// it measured of each call; without, what the Session's notifications show:
// that call's first token and output, and the Session's means and time in
// the model and in tools.
func (v *sessionView) speedMeter() {
	k, t := v.a.kit, v.a.kit.T
	liveTick := kit.Clock(liveRefresh)

	type speedView struct {
		visible  bool
		measured bool
		rate     float64
		sections []speedSection
	}
	sameSpeedView := func(a, b speedView) bool {
		if !a.visible && !b.visible {
			return true
		}
		if a.visible != b.visible || a.measured != b.measured || a.rate != b.rate || len(a.sections) != len(b.sections) {
			return false
		}
		for i := range a.sections {
			if a.sections[i].title != b.sections[i].title || !slices.Equal(a.sections[i].rows, b.sections[i].rows) {
				return false
			}
		}
		return true
	}
	speedMemo := ui.NewMemoFunc(func() speedView {
		_ = v.statsRevSig.Get()
		sess := v.Session()
		if sess == nil {
			return speedView{}
		}
		st := sess.Stats()
		calls, live, measured := v.a.modelCalls(v.id)
		if (st.Calls == 0 || st.Last == nil) && !measured {
			return speedView{}
		}
		now := v.a.cfg.Now()
		if live != nil {
			_ = liveTick.Get()
			now = v.a.cfg.Now()
		}
		rate := st.TokensPerSecond()
		switch {
		case liveRate(live, now) > 0:
			rate = liveRate(live, now)
		case calls.TokensPerSecond() > 0:
			rate = calls.TokensPerSecond()
		}
		var sections []speedSection
		if measured {
			sections = speedSections(calls, live, st, now)
		} else {
			last := *st.Last
			sections = []speedSection{
				{L("Last model call"), []speedRow{
					{L("First token after"), formatSeconds(last.TTFTMs)},
					{L("Speed"), formatRate(last.TokensPerSecond()) + " tok/s"},
					{L("Output tokens"), groupDigits(last.OutputTokens)},
				}},
				{L("This Session"), []speedRow{
					{L("Model calls"), itoa(st.Calls)},
					{L("First token after, on average"), formatSeconds(st.MeanTTFTMs())},
					{L("Average speed"), formatRate(st.TokensPerSecond()) + " tok/s"},
					{L("Time in the model"), formatSpan(st.ModelMs)},
					{L("Time in tools"), formatSpan(st.ToolMs)},
				}},
			}
		}
		return speedView{visible: true, measured: measured, rate: rate, sections: sections}
	}, sameSpeedView)

	ui.Show(func() bool { return speedMemo.Get().visible }, func() {
		b := ui.ButtonBase().Label(L("Model speed")).Expanded(v.speedOpenSig).
			OnClick(func() { v.speedOpenSig.Set(!v.speedOpenSig.Peek()) }).
			BaseStyle(
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Height(k.Px(24)),
				s.PaddingX(k.Px(6)),
				s.Radius(k.Px(6)),
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				s.TextColor(t.MutedForeground),
				s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
			).
			Style(s.When(v.speedOpenSig, s.Background(t.Muted), s.TextColor(t.Foreground)))
		b.Children(func() {
			kit.TextOf(k, func() string { return formatRate(speedMemo.Get().rate) + " tok/s" }, 12, 16).Style(
				s.FontFeatures("tnum"),
				s.SingleLine(true),
			)
		})
		ui.PopoverBase(b, v.speedOpenSig, func(p ui.Element) {
			p.Role(ui.RoleDialog).Label(L("Model speed")).Style(
				s.Width(k.Px(280)),
				s.Padding(k.Px(10), k.Px(12)),
				theme.Surface(t.Popover, t.Border, k.Px(8)),
				s.TextColor(t.PopoverForeground),
				s.Shadow(s.BoxShadow{Y: k.Px(10), Blur: k.Px(15), Spread: -k.Px(3), Color: t.Shadow}),
			)
			ui.Dynamic(func() {
				sv := speedMemo.Get()
				ui.Column().Style(s.Width(s.Fill), s.Gap(k.Px(4))).Children(func() {
					for i, sec := range sv.sections {
						if i > 0 {
							ui.Box().Style(s.Height(k.Px(6)))
						}
						k.Text(sec.title, 12, 16).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
						for _, r := range sec.rows {
							ui.Row().Style(s.Width(s.Fill), s.Gap(k.Px(8))).Children(func() {
								k.Text(r.label, 13, 18).Style(s.SingleLine(true), s.Grow(1), s.MinWidth(0))
								k.Text(r.value, 13, 18).Style(s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
							})
						}
					}
					if sv.measured {
						ui.Box().Style(s.Height(k.Px(4)))
						k.Text(L("Measured by the Key Pool since it started."), 12, 16).Style(s.TextColor(t.MutedForeground))
						open := ui.ButtonBase().Role(ui.RoleLink).Label(L("Open Usage")).
							OnClick(func() {
								v.speedOpenSig.Set(false)
								v.a.OpenUsage()
							}).
							BaseStyle(s.AlignSelf(s.Start), s.Cursor(s.CursorPointer))
						open.Children(func() {
							k.Text(L("Open Usage"), 12, 16).Style(s.FontWeight(s.Medium), s.Underline(true))
						})
					}
				})
			})
		}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: k.Px(6)})
	})
}

// formatSeconds is a latency: 0.8s, 12s; – when unknown.
func formatSeconds(ms float64) string {
	switch {
	case ms <= 0:
		return "–"
	case ms < 10_000:
		return strconv.FormatFloat(ms/1000, 'f', 1, 64) + "s"
	}
	return strconv.Itoa(int(math.Round(ms/1000))) + "s"
}

// formatRate is a tokens-per-second figure; – when unknown.
func formatRate(r float64) string {
	if r <= 0 {
		return "–"
	}
	return strconv.Itoa(int(math.Round(r)))
}

// formatSpan is a total time: 45s, 3m 12s, 1h 5m.
func formatSpan(ms float64) string {
	sec := int(math.Round(ms / 1000))
	switch {
	case sec < 60:
		return strconv.Itoa(sec) + "s"
	case sec < 3600:
		return strconv.Itoa(sec/60) + "m " + strconv.Itoa(sec%60) + "s"
	}
	return strconv.Itoa(sec/3600) + "h " + strconv.Itoa(sec%3600/60) + "m"
}

// groupDigits is n with thousands separators, as toLocaleString in en-US.
func groupDigits(f float64) string {
	str := strconv.FormatInt(int64(math.Round(f)), 10)
	var b strings.Builder
	for i, r := range str {
		if i > 0 && (len(str)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// shelf is the ComposerShelf: the Session's loops, the task list under
// way and the messages the Daemon holds, tucked against the composer's top
// edge.
func (v *sessionView) shelf() {
	a := v.a
	k, t := a.kit, a.kit.T

	todosFn := func() []session.TodoItem {
		_ = v.todosRevSig.Get()
		if sess := v.Session(); sess != nil {
			if todos := sess.Todos(); len(todos) > 0 {
				return todos
			}
		}
		return v.fallbackTodosSig.Get()
	}
	showTodos := func() bool {
		todos := todosFn()
		if len(todos) == 0 {
			return false
		}
		for _, td := range todos {
			if td.Status != session.TodoCompleted {
				return true
			}
		}
		return false
	}
	queuedFn := func() []session.QueuedMessage {
		_ = v.queuedRevSig.Get()
		if sess := v.Session(); sess != nil {
			return sess.QueuedMessages()
		}
		return nil
	}
	hasLoops := func() bool { return len(a.loopsForSession(v.id)) > 0 }
	hasQueued := func() bool { return len(queuedFn()) > 0 }

	ui.Show(func() bool { return hasLoops() || showTodos() || hasQueued() }, func() {
		ui.Box().Style(s.PaddingX(k.Px(14))).Children(func() {
			ui.Column().Style(
				s.Radius(k.Px(12), k.Px(12), 0, 0),
				s.BorderWidth(1, 1, 0, 1),
				s.BorderColor(t.Border),
				s.Background(t.Background),
				s.Overflow(s.Clip),
			).Children(func() {
				ui.Show(hasLoops, func() {
					v.loopList()
				})
				ui.Show(showTodos, func() {
					ui.Show(hasLoops, func() {
						ui.Box().Style(s.Height(1), s.Background(t.Border))
					})
					v.todoPanel(todosFn)
				})
				ui.Show(hasQueued, func() {
					ui.Show(func() bool { return hasLoops() || showTodos() }, func() {
						ui.Box().Style(s.Height(1), s.Background(t.Border))
					})
					v.queuedList(queuedFn)
				})
			})
		})
	})
}

func (v *sessionView) todoIcon(status session.TodoStatus) {
	k, t := v.a.kit, v.a.kit.T
	switch status {
	case session.TodoCompleted:
		k.Icon("circle-check", 12, t.Success).Label(L("Done"))
	case session.TodoInProgress:
		k.Spinner(12, t.Info).Label(L("In progress"))
	default:
		k.Icon("circle", 12, t.MutedForeground.Alpha(0.5)).Label(L("Pending"))
	}
}

func (v *sessionView) todoPanel(todosFn func() []session.TodoItem) {
	k, t := v.a.kit, v.a.kit.T
	open := v.Flag("todos", false)
	doneCount := func() int {
		done := 0
		for _, td := range todosFn() {
			if td.Status == session.TodoCompleted {
				done++
			}
		}
		return done
	}
	currentTodo := func() *session.TodoItem {
		todos := todosFn()
		for _, st := range []session.TodoStatus{session.TodoInProgress, session.TodoPending} {
			for i := range todos {
				if todos[i].Status == st {
					td := todos[i]
					return &td
				}
			}
		}
		return nil
	}

	ui.Column().Style(s.PaddingY(k.Px(4))).Children(func() {
		p := ui.CollapsibleBase(open)
		rot := ui.AnimateTo(func() float32 {
			if open.Get() {
				return 180
			}
			return 0
		}, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})

		p.Trigger.Label(func() string { return L("Tasks, %d of %d done", doneCount(), len(todosFn())) }).
			Style(
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Width(s.Fill),
				s.Height(k.Px(30)),
				s.Gap(k.Px(8)),
				s.Padding(0, k.Px(6), 0, k.Px(12)),
				s.Cursor(s.CursorPointer),
			).
			Children(func() {
				ui.Show(open, func() {
					k.Icon("list-checks", 12, t.MutedForeground)
					k.Text(L("Tasks"), 12.5, 18.75).Style(s.TextColor(t.MutedForeground), s.Grow(1))
				}, func() {
					ui.Dynamic(func() {
						if cur := currentTodo(); cur != nil {
							v.todoIcon(cur.Status)
							k.Text(cur.Content, 12.5, 18.75).Style(s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
						}
					})
				})
				kit.TextOf(k, func() string { return strconv.Itoa(doneCount()) + "/" + strconv.Itoa(len(todosFn())) }, 11, 16.5).Style(
					s.TextColor(t.MutedForeground),
					s.FontFeatures("tnum"),
					s.NoShrink(true),
				)
				ui.Box().Style(s.Width(k.Px(24)), s.Height(k.Px(24)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					k.Icon("chevron-down", 12, t.MutedForeground).Style(s.Rotate(rot.Get))
				})
			})

		p.Panel(func(_ ui.Element) {
			ui.Column().Role(ui.RoleList).Label(L("Tasks")).Style(s.PaddingBottom(k.Px(4))).Children(func() {
				ui.For(todosFn, func(td session.TodoItem) string { return td.ID }, func(td session.TodoItem) {
					color := t.Foreground
					if td.Status == session.TodoCompleted {
						color = t.MutedForeground
					}
					ui.Row().Key(td.ID).Style(
						s.Align(s.Start),
						s.MinHeight(k.Px(26)),
						s.Gap(k.Px(8)),
						s.Padding(k.Px(3), k.Px(12)),
					).Children(func() {
						ui.Row().Style(s.Height(k.Px(20)), s.Align(s.Center)).Children(func() { v.todoIcon(td.Status) })
						k.Text(td.Content, 12.5, 20).Style(s.TextColor(color), s.Grow(1), s.MinWidth(0))
					})
				})
			})
		})
	})
}

func queuedText(q session.QueuedMessage) string {
	var parts []string
	for _, b := range q.Content {
		switch b.Type {
		case protocol.ContentBlockTypeText:
			var tb struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(b.Raw, &tb)
			text, texts := pasted.Split(tb.Text)
			if text != "" {
				parts = append(parts, text)
			}
			for range texts {
				parts = append(parts, L("[pasted text]"))
			}
		case protocol.ContentBlockTypeImage:
			parts = append(parts, L("[image]"))
		}
	}
	return strings.Join(parts, " ")
}

// queuedContent is a queued message as the composer holds one: its text
// and its images.
func queuedContent(q session.QueuedMessage) (string, []attachments.Image) {
	var parts []string
	var images []attachments.Image
	for _, b := range q.Content {
		switch b.Type {
		case protocol.ContentBlockTypeText:
			var tb struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(b.Raw, &tb)
			if tb.Text != "" {
				parts = append(parts, tb.Text)
			}
		case protocol.ContentBlockTypeImage:
			var ib struct {
				Source protocol.Base64ImageSource `json:"source"`
			}
			_ = json.Unmarshal(b.Raw, &ib)
			if ib.Source.Data != "" {
				mt := string(ib.Source.MediaType)
				if mt == "" {
					mt = "image/png"
				}
				images = append(images, attachments.Image{ID: uuid.NewString(), Name: "Queued image." + strings.TrimPrefix(mt, "image/"), MediaType: mt, Data: ib.Source.Data})
			}
		}
	}
	return strings.Join(parts, "\n"), images
}

func isPaused(q session.QueuedMessage) bool { return q.Kind == session.KindLocalPausedAfterEsc }

func isSteering(q session.QueuedMessage) bool {
	return q.Kind == session.KindDaemonQueuedDiscardable || q.Kind == session.KindLocalDeferredAfterEsc
}

// queuedList is the messages waiting for the running turn: up to two as
// a list, more folded behind the one that goes out first.
func (v *sessionView) queuedList(queuedFn func() []session.QueuedMessage) {
	a := v.a
	k, t := a.kit, a.kit.T
	icon := func(q session.QueuedMessage) {
		switch {
		case isPaused(q):
			k.Icon("pause", 12, t.MutedForeground)
		case isSteering(q):
			k.Icon("corner-down-left", 12, t.MutedForeground)
		default:
			k.Icon("clock", 12, t.MutedForeground)
		}
	}
	remove := func(q session.QueuedMessage) {
		sess := ui.Untrack(v.Session)
		if sess == nil {
			return
		}
		if !q.Kind.DaemonBacked() {
			sess.ClearQueuedMessage(q.RequestID)
			return
		}
		cs := &v.composer
		if cs.resolving == nil {
			cs.resolving = map[string]bool{}
		}
		if cs.resolving[q.RequestID] {
			return
		}
		cs.resolving[q.RequestID] = true
		go func() {
			cl, err := a.ctl.Client()
			if err == nil {
				raw, _ := json.Marshal(map[string]any{"sessionId": v.id, "requestId": q.RequestID, "action": "delete"})
				_, err = cl.ResolveQueuedUserMessage(a.ctx, raw)
			}
			a.post(func() {
				delete(cs.resolving, q.RequestID)
				if err != nil {
					v.Fail(err)
					return
				}
				// The Daemon sends no notification for a delete; the Client drops it.
				sess.ClearQueuedMessage(q.RequestID)
			})
		}()
	}
	// edit takes the message out of the queue and puts it back in the
	// composer. One the Daemon holds comes back only once the Daemon has
	// deleted it: had it gone out already, it would be sent twice.
	edit := func(q session.QueuedMessage) {
		sess := ui.Untrack(v.Session)
		if sess == nil {
			return
		}
		text, images := queuedContent(q)
		text, texts := pasted.Split(text)
		restore := func() {
			cs := &v.composer
			curText := cs.textSig.Peek()
			if strings.TrimSpace(curText) != "" {
				text += "\n" + curText
			}
			cs.textSig.Set(text)
			cs.imagesSig.Set(append(images, cs.imagesSig.Peek()...))
			cs.pastedSig.Set(append(pastedTexts(texts), cs.pastedSig.Peek()...))
			v.focusComposer()
			v.saveDraft()
		}
		if !q.Kind.DaemonBacked() {
			sess.ClearQueuedMessage(q.RequestID)
			restore()
			return
		}
		cs := &v.composer
		if cs.resolving == nil {
			cs.resolving = map[string]bool{}
		}
		if cs.resolving[q.RequestID] {
			return
		}
		cs.resolving[q.RequestID] = true
		go func() {
			cl, err := a.ctl.Client()
			if err == nil {
				raw, _ := json.Marshal(map[string]any{"sessionId": v.id, "requestId": q.RequestID, "action": "delete"})
				_, err = cl.ResolveQueuedUserMessage(a.ctx, raw)
			}
			a.post(func() {
				delete(cs.resolving, q.RequestID)
				if err != nil {
					v.Fail(err)
					return
				}
				sess.ClearQueuedMessage(q.RequestID)
				restore()
			})
		}()
	}
	list := func() {
		ui.Column().Role(ui.RoleList).Label(L("Queued messages")).Children(func() {
			ui.For(queuedFn, func(q session.QueuedMessage) string { return q.RequestID }, func(q session.QueuedMessage) {
				msg := q
				state := L("Queued")
				switch {
				case isPaused(msg):
					state = L("Paused")
				case isSteering(msg):
					state = L("Next")
				}
				ui.Row().Key(msg.RequestID).Style(
					s.Height(k.Px(30)),
					s.Gap(k.Px(8)),
					s.Padding(0, k.Px(6), 0, k.Px(12)),
					s.Align(s.Center),
				).Children(func() {
					icon(msg)
					k.Text(queuedText(msg), 12.5, 18.75).Selectable().Style(
						s.TextColor(t.Foreground),
						s.SingleLine(true),
						s.Grow(1),
						s.Shrink(1),
						s.MinWidth(0),
					)
					k.Text(state, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
					k.IconButton("pencil", L("Edit queued message"), 24).OnClick(func() { edit(msg) })
					k.IconButton("x", L("Remove queued message"), 24).OnClick(func() { remove(msg) })
				})
			})
		})
	}
	ui.Column().Style(s.PaddingY(k.Px(4))).Children(func() {
		ui.Show(func() bool { return len(queuedFn()) <= 2 }, list, func() {
			open := v.Flag("queued", false)
			p := ui.CollapsibleBase(open)
			rot := ui.AnimateTo(func() float32 {
				if open.Get() {
					return 180
				}
				return 0
			}, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})

			nextQueued := func() session.QueuedMessage {
				list := queuedFn()
				if len(list) == 0 {
					return session.QueuedMessage{}
				}
				for _, q := range list {
					if isSteering(q) {
						return q
					}
				}
				return list[0]
			}
			p.Trigger.Label(func() string { return L("Queued messages, %d", len(queuedFn())) }).
				Style(
					s.Direction(s.Horizontal),
					s.Align(s.Center),
					s.Width(s.Fill),
					s.Height(k.Px(30)),
					s.Gap(k.Px(8)),
					s.Padding(0, k.Px(6), 0, k.Px(12)),
					s.Cursor(s.CursorPointer),
				).
				Children(func() {
					ui.Show(open, func() {
						k.Icon("clock", 12, t.MutedForeground)
						k.Text(L("Queued messages"), 12.5, 18.75).Style(s.TextColor(t.MutedForeground), s.Grow(1))
					}, func() {
						ui.Dynamic(func() {
							q := nextQueued()
							icon(q)
							k.Text(queuedText(q), 12.5, 18.75).Style(s.TextColor(t.Foreground), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
						})
					})
					kit.TextOf(k, func() string { return L("%d queued", len(queuedFn())) }, 11, 16.5).Style(
						s.TextColor(t.MutedForeground),
						s.FontFeatures("tnum"),
						s.NoShrink(true),
					)
					ui.Box().Style(s.Width(k.Px(24)), s.Height(k.Px(24)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
						k.Icon("chevron-down", 12, t.MutedForeground).Style(s.Rotate(rot.Get))
					})
				})
			p.Panel(func(_ ui.Element) { list() })
		})
	})
}
