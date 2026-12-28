package sessionview

import (
	"cmp"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

// JobOutputLines is how much of a background command's output its preview shows.
const JobOutputLines = 20

// jobsRead is how often a View checks running background processes and tails
// local command output files.
const jobsRead = 2 * time.Second

type bgWorkState struct {
	n         int
	known     bool
	procCount int
}

// jobsState is what a View knows of its Session's background jobs.
type jobsState struct {
	reader transcript.JobReader
	list   []transcript.Job
	byID   map[string]int
	// count and at track when list was last read while messages stream into
	// the last message; syncedWithNotice is true when reader was last fed the
	// exact same ReadMessages snapshot as View.noticeReader.
	count            int
	at               time.Time
	syncedWithNotice bool
	// gone are the commands whose process is no longer on this computer:
	// the Daemon's record of the end may never come when it stopped first.
	gone    map[string]bool
	checked time.Time
}

func (js *jobsState) rebuildIndex() {
	if js.byID == nil {
		js.byID = make(map[string]int, len(js.list))
	} else if len(js.byID) > 0 {
		clear(js.byID)
	}
	for i, j := range js.list {
		js.byID[j.ID] = i
	}
}

func (v *View) local() bool { return v.env.Local != nil && v.env.Local() }

func (v *View) jobsSnapshot() []transcript.Job {
	if v.jobsSig == nil {
		return nil
	}
	return v.jobsSig.Peek()
}

func (v *View) jobMapSnapshot() map[string]transcript.Job {
	jobs := v.jobsSnapshot()
	if len(jobs) == 0 {
		return nil
	}
	out := make(map[string]transcript.Job, len(jobs))
	for _, j := range jobs {
		out[j.ID] = j
	}
	return out
}

func sameJobs(a, b []transcript.Job) bool {
	return slices.EqualFunc(a, b, sameJob)
}

// setJobs updates the job signal and reports whether the list changed.
func (v *View) setJobs(list []transcript.Job) bool {
	if v.jobsSig == nil {
		return false
	}
	if sameJobs(v.jobsSig.Peek(), list) {
		return false
	}
	// syncJobs mutates js.list in place when a local process is gone; the
	// signal must own its slice so that write is detected as a change.
	v.jobsSig.Set(slices.Clone(list))
	return true
}

// jobsChanged re-cuts the rows when a job's state changed so a late end or
// failure reaches the Thinking State instead of leaving a stale cached row.
func (v *View) jobsChanged(changed bool) {
	if !changed {
		return
	}
	v.rowsGen++
	if v.rowCache.entries == nil || len(v.rowSlots) == 0 {
		// Not mounted yet: the next cut sees the bumped rowsGen and rebuilds.
		return
	}
	v.syncRows(0, false)
}

// syncJobs refreshes background job signals from the Store on the UI thread.
func (v *View) syncJobs(msgsChanged bool) {
	ctl := v.env.Controller
	if ctl == nil {
		v.jobsChanged(v.setJobs(nil))
		v.bgWorkSig.Set(bgWorkState{})
		return
	}
	sess := ctl.Store().Session(v.id)
	if sess == nil {
		v.jobsChanged(v.setJobs(nil))
		v.bgWorkSig.Set(bgWorkState{})
		return
	}
	js := &v.jobs
	now := v.env.Now()
	count := sess.MessageCount()
	if js.byID == nil || (msgsChanged && (count != js.count || now.Sub(js.at) >= jobsRead)) {
		js.count, js.at = count, now
		js.syncedWithNotice = false
		sess.ReadMessages(func(msgs []protocol.FactoryDroidMessage) { js.list = js.reader.Read(msgs) })
		js.rebuildIndex()
	}
	if v.local() && transcript.RunningJobs(js.list) > 0 && now.Sub(js.checked) >= jobsRead {
		js.checked = now
		for _, j := range js.list {
			if !j.Done && !j.Script && j.PID > 0 && !processAlive(j.PID) {
				if js.gone == nil {
					js.gone = map[string]bool{}
				}
				js.gone[j.ID] = true
			}
		}
	}
	for i := range js.list {
		if js.gone[js.list[i].ID] {
			js.list[i].Done = true
		}
	}
	procs := sess.BackgroundProcesses()
	bgN, bgKnown := sess.BackgroundWork()
	v.bgWorkSig.Set(bgWorkState{n: bgN, known: bgKnown, procCount: len(procs)})
	combined := withProcesses(js.list, js.byID, js.gone, procs)
	v.jobsChanged(v.setJobs(combined))
}

func sameJob(a, b transcript.Job) bool {
	if a.ID != b.ID || a.Summary != b.Summary || a.Command != b.Command || a.Script != b.Script || a.Background != b.Background ||
		a.PID != b.PID || a.ProcessID != b.ProcessID || a.OutputFile != b.OutputFile ||
		a.StartedAt != b.StartedAt || a.EndedAt != b.EndedAt || a.Done != b.Done || a.Status != b.Status {
		return false
	}
	if (a.ExitCode == nil) != (b.ExitCode == nil) {
		return false
	}
	return a.ExitCode == nil || *a.ExitCode == *b.ExitCode
}

// Jobs are the Session's background jobs, oldest first: commands an Execute
// left running and Scripts still going after their first answer. Reactive.
func (v *View) Jobs() []transcript.Job {
	if v.jobsSig == nil {
		return nil
	}
	return v.jobsSig.Get()
}

// withProcesses are jobs with the Daemon's list of the Session's background
// processes: a job it lists can be stopped, and one whose start is not among
// the messages read (a load brings only the last ones) is added.
func withProcesses(jobs []transcript.Job, byID map[string]int, gone map[string]bool, procs []protocol.SessionBackgroundProcess) []transcript.Job {
	if len(procs) == 0 {
		return jobs
	}
	out := slices.Clone(jobs)
	for _, p := range procs {
		id := cmp.Or(p.ToolUseID, p.ID)
		if i, ok := byID[id]; ok {
			if !out[i].Done {
				out[i].ProcessID = p.ID
			}
			continue
		}
		if gone[id] {
			continue
		}
		out = append(out, transcript.ProcessJob(p))
	}
	return out
}

// StopJob asks the Daemon to stop a background command it lists. UI thread.
func (v *View) StopJob(j transcript.Job) {
	ctl := v.env.Controller
	if ctl == nil || j.ProcessID == "" || v.jobsStopping.PeekHas(j.ID) {
		return
	}
	v.jobsStopping.Add(j.ID)
	go func() {
		cl, err := ctl.Client()
		var res *protocol.KillBackgroundProcessResult
		if err == nil {
			res, err = cl.KillBackgroundProcess(v.env.Ctx, protocol.KillBackgroundProcessParams{SessionID: v.id, ProcessID: j.ProcessID})
		}
		if err == nil && !res.Killed {
			err = errors.New(l10n.L("it is not running, or droid could not signal it"))
		}
		v.postUI(func() {
			v.jobsStopping.Delete(j.ID)
			if err != nil {
				v.SetErr(l10n.L("Could not stop %s: %s", j.Summary, err.Error()))
				return
			}
			// The Daemon tells the end as the process exits; until then
			// the job reads as ended, so it is not stopped twice.
			if v.jobs.gone == nil {
				v.jobs.gone = map[string]bool{}
			}
			v.jobs.gone[j.ID] = true
			v.syncJobs(false)
		})
	}()
}

// Stopping is whether StopJob waits on the Daemon for j. Reactive.
func (v *View) Stopping(j transcript.Job) bool { return v.jobsStopping.Has(j.ID) }

// BackgroundTasks are the Session's background work still running, oldest
// first: commands an Execute left running, and Scripts left running. Reactive.
func (v *View) BackgroundTasks() []transcript.Job {
	jobs := v.Jobs()
	var out []transcript.Job
	var scripts []transcript.Job
	for _, j := range jobs {
		switch {
		case j.Done:
		case j.Script:
			scripts = append(scripts, j)
		default:
			out = append(out, j)
		}
	}
	if len(scripts) == 0 {
		return out
	}
	if v.sessionSig.Get() == nil {
		return out
	}
	bg := v.bgWorkSig.Get()
	idle := v.workingSig.Get() == string(protocol.DroidWorkingStateIdle)
	room := 0
	if bg.known {
		room = bg.n - bg.procCount
	}
	for i := len(scripts) - 1; i >= 0; i-- {
		j := scripts[i]
		switch {
		case room > 0:
			room--
		case j.Background && (!bg.known || !idle):
		default:
			continue
		}
		out = append(out, j)
	}
	slices.SortStableFunc(out, func(a, b transcript.Job) int { return cmp.Compare(a.StartedAt, b.StartedAt) })
	return out
}

// lastNotification is the last notification the Script run told Droid. Reactive.
func (v *View) lastNotification(run string) (transcript.Notice, bool) {
	notices := v.noticesSig.Get()
	for i := len(notices) - 1; i >= 0; i-- {
		if n := notices[i]; n.Kind == transcript.ScriptNotified && n.Run == run {
			return n, true
		}
	}
	return transcript.Notice{}, false
}

// job is the background job a tool call started, if any. Reactive.
func (v *View) job(id string) (transcript.Job, bool) {
	if v.jobsSig == nil {
		return transcript.Job{}, false
	}
	for _, j := range v.jobsSig.Get() {
		if j.ID == id {
			return j, true
		}
	}
	return transcript.Job{}, false
}

// JobState is how a job reads: running for how long, or how it ended.
func (v *View) JobState(j transcript.Job) string {
	return v.jobStateAt(j, v.nowTime())
}

func (v *View) jobStateAt(j transcript.Job, now time.Time) string {
	if !j.Done {
		took := now.Sub(time.UnixMilli(int64(j.StartedAt)))
		return l10n.L("Running in background · %s", transcript.FormatDuration(float64(max(took, time.Second).Milliseconds())))
	}
	var state string
	switch {
	case j.Terminated():
		state = l10n.L("Terminated")
	case j.ExitCode != nil && *j.ExitCode != 0:
		state = l10n.L("Exited with code %d", *j.ExitCode)
	case j.Status == "failed":
		state = l10n.L("Failed")
	case j.Status == "cancelled":
		state = l10n.L("Cancelled")
	default:
		state = l10n.L("Finished")
	}
	if j.EndedAt > j.StartedAt && j.StartedAt > 0 {
		state += " · " + transcript.FormatDuration(j.EndedAt-j.StartedAt)
	}
	return state
}

// jobMark is a background job's mark at the end of its row: how it runs
// or ended, and for how long.
func (v *View) jobMark(getJob func() transcript.Job) {
	k, t := v.look()
	// Run a 1-second timer only while this job is running, stopping on unmount or completion.
	tick := ui.NewSignal(v.nowTime())
	c := ui.Current()
	done := ui.NewMemo(func() bool { return getJob().Done })
	ui.Effect(func() {
		if done.Get() {
			return
		}
		alive := true
		var cancel func()
		var schedule func()
		schedule = func() {
			cancel = c.After(time.Second, func() {
				if !alive {
					return
				}
				tick.Set(v.nowTime())
				if v.local() {
					v.syncJobs(false)
				}
				schedule()
			})
		}
		schedule()
		ui.OnCleanup(func() {
			alive = false
			if cancel != nil {
				cancel()
			}
		})
	})
	stateText := func() string {
		j := getJob()
		if !j.Done {
			return v.jobStateAt(j, tick.Get())
		}
		return v.jobStateAt(j, v.nowTime())
	}
	ui.Row().Role(ui.RoleStatus).Label(stateText).Style(s.Gap(k.Px(6)), s.NoShrink(true)).Children(func() {
		kit.TextOf(k, stateText, 11, 16.5).Style(
			s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.SingleLine(true),
		)
		ui.DynamicOn(func() int {
			j := getJob()
			if !j.Done {
				return 0
			}
			if j.Failed() {
				return 1
			}
			if j.Terminated() {
				return 3
			}
			return 2
		}, func(kind int) {
			switch kind {
			case 0:
				k.Spinner(14, t.Info)
			case 1:
				k.Icon("circle-x", 14, t.DestructiveForeground)
			case 3:
				k.Icon("circle-slash", 14, t.MutedForeground)
			default:
				k.Icon("check", 14, t.Success)
			}
		})
	})
}

// ShowsOutput is whether JobOutput draws anything for j. Reactive for Scripts.
func (v *View) ShowsOutput(j transcript.Job) bool {
	if j.Script {
		n, ok := v.lastNotification(j.ID)
		return ok && n.Text != ""
	}
	return j.OutputFile != "" && v.local()
}

// JobOutput mounts the last lines a background command wrote, read from its
// output file while the Daemon runs on this computer, or the last notification
// a Script told Droid; false draws nothing.
func (v *View) JobOutput(j transcript.Job) bool {
	if !ui.Untrack(func() bool { return v.ShowsOutput(j) }) {
		return false
	}
	k, t := v.look()
	if j.Script {
		ui.Column().Role(ui.RoleGroup).Label(l10n.L("Last notification")).Children(func() {
			ui.ScrollView().Style(s.MaxHeight(k.Px(240))).Children(func() {
				kit.TextOf(k, func() string {
					n, _ := v.lastNotification(j.ID)
					return n.Text
				}, 11.5, 20).Selectable().Style(
					s.Font(k.Mono), s.TextColor(t.MutedForeground), s.Padding(k.Px(6), k.Px(10)),
				)
			})
			kit.TextOf(k, func() string {
				n, _ := v.lastNotification(j.ID)
				return l10n.L("Last notification · %s", transcript.FormatTimestamp(n.CreatedAt, v.env.Now()))
			}, 10.5, 15.75).Style(
				s.TextColor(t.MutedForeground.Alpha(0.7)), s.SingleLine(true),
				s.Padding(0, k.Px(10), k.Px(6), k.Px(10)),
			)
		})
		return true
	}

	type tailState struct {
		text string
		read bool
	}
	tail := ui.NewSignal(tailState{})
	sc := kit.NewScope()
	c := ui.Current()
	path := j.OutputFile
	fetch := func() {
		go func() {
			txt := lastLines(path, JobOutputLines)
			sc.Post(func() { tail.Set(tailState{text: txt, read: true}) })
		}()
	}
	fetch()
	isDone := ui.NewMemo(func() bool {
		if cur, ok := v.job(j.ID); ok {
			return cur.Done
		}
		return j.Done
	})
	ui.Effect(func() {
		if isDone.Get() {
			return
		}
		alive := true
		var cancel func()
		var poll func()
		poll = func() {
			cancel = c.After(jobsRead, func() {
				if !alive {
					return
				}
				fetch()
				poll()
			})
		}
		poll()
		ui.OnCleanup(func() {
			alive = false
			if cancel != nil {
				cancel()
			}
		})
	})

	ui.Column().Role(ui.RoleGroup).Label(l10n.L("Output")).Children(func() {
		ui.ScrollView().Style(s.MaxHeight(k.Px(240))).Children(func() {
			kit.TextOf(k, func() string {
				st := tail.Get()
				if st.text != "" {
					return st.text
				}
				if !st.read {
					return l10n.L("Reading output…")
				}
				return l10n.L("No output yet")
			}, 11.5, 20).Selectable().Style(
				s.Font(k.Mono),
				s.TextColor(func() s.Color {
					if tail.Get().text == "" {
						return t.MutedForeground.Alpha(0.7)
					}
					return t.MutedForeground
				}),
				s.Padding(k.Px(6), k.Px(10)),
			)
		})
		k.Text(j.OutputFile, 10.5, 15.75).Tooltip(j.OutputFile).Style(
			s.Font(k.Mono), s.TextColor(t.MutedForeground.Alpha(0.7)), s.SingleLine(true),
			s.Padding(0, k.Px(10), k.Px(6), k.Px(10)),
		)
	})
	return true
}

// lastLines are a file's last n lines, from its last 32 KiB; "" when it
// cannot be read.
func lastLines(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const most = 32 << 10
	if st, err := f.Stat(); err == nil && st.Size() > most {
		_, _ = f.Seek(st.Size()-most, io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(f, most))
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
