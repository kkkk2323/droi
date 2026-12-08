package app

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/llmusage"
	"github.com/kkkk2323/droi/apps/native/pkg/dashkit"
	"github.com/kkkk2323/droi/apps/native/pkg/keypool"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// observeRefresh is how often the Observe page reads what the request log
// gained: it reads only the new lines.
const observeRefresh = 3 * time.Second

// observeState is the Observe page's reactive state, kept across mounts.
type observeState struct {
	log     *llmusage.RequestLog
	logPath string
	at      time.Time
	busy    bool

	dataSig       *ui.Signal[llmusage.Observation]
	loadedSig     *ui.Signal[bool]
	busySig       *ui.Signal[bool]
	errSig        *ui.Signal[string]
	querySig      *ui.Signal[llmusage.ObserveQuery]
	metricSig     *ui.Signal[llmusage.ObserveMetric]
	groupingSig   *ui.Signal[llmusage.Grouping]
	reqSelSig     *ui.Signal[string]
	detailOpenSig *ui.Signal[bool]
	modelOpenSig  *ui.Signal[bool]
	kindOpenSig   *ui.Signal[bool]
}

func (os *observeState) init() {
	if os.dataSig == nil {
		os.dataSig = ui.NewSignalFunc(llmusage.Observation{}, nil)
	}
	if os.loadedSig == nil {
		os.loadedSig = ui.NewSignal(false)
	}
	if os.busySig == nil {
		os.busySig = ui.NewSignal(false)
	}
	if os.errSig == nil {
		os.errSig = ui.NewSignal("")
	}
	if os.querySig == nil {
		os.querySig = ui.NewSignal(llmusage.ObserveQuery{})
	}
	if os.metricSig == nil {
		os.metricSig = ui.NewSignal(llmusage.ObserveMetric(0))
	}
	if os.groupingSig == nil {
		os.groupingSig = ui.NewSignal(llmusage.Grouping(0))
	}
	if os.reqSelSig == nil {
		os.reqSelSig = ui.NewSignal("")
	}
	if os.detailOpenSig == nil {
		os.detailOpenSig = ui.NewSignal(false)
	}
	if os.modelOpenSig == nil {
		os.modelOpenSig = ui.NewSignal(false)
	}
	if os.kindOpenSig == nil {
		os.kindOpenSig = ui.NewSignal(false)
	}
}

// loadObservation reads the request log's new lines and adds the period up
// again, at most every observeRefresh unless forced.
func (a *App) loadObservation(force bool) {
	os := &a.usage.observe
	os.init()
	if a.keyPool() == nil || os.busy || !force && !os.at.IsZero() && a.cfg.Now().Sub(os.at) < observeRefresh {
		return
	}
	os.busy = true
	os.busySig.Set(true)
	log, q := a.requestLog(), os.querySig.Peek()
	if a.cfg.Host != nil {
		llmusage.UseDroidModels(a.cfg.Host.DroidModels())
	}
	go func() {
		err := log.Refresh()
		o := log.Observe(q, time.Now())
		a.post(func() {
			os.busy = false
			os.busySig.Set(false)
			// The query changed while this one ran: what it found is not
			// what the page asks for now, so it asks again at once.
			if os.querySig.Peek() != q {
				os.at = time.Time{}
				a.loadObservation(true)
				return
			}
			os.at = a.cfg.Now()
			os.loadedSig.Set(true)
			os.dataSig.Set(o)
			if err != nil {
				os.errSig.Set(err.Error())
			} else {
				os.errSig.Set("")
			}
		})
	}()
}

// requestLog is the Key Pool's request log in memory, which the Observe page
// and the Session footer share; nil without a Key Pool.
func (a *App) requestLog() *llmusage.RequestLog {
	os := &a.usage.observe
	pool := a.keyPool()
	if pool == nil {
		return nil
	}
	if path := pool.RequestLog(); os.log == nil || os.logPath != path {
		os.log, os.logPath = llmusage.NewRequestLog(path), path
	}
	return os.log
}

// changeQuery asks the log again at once.
func (a *App) changeQuery(fn func(q *llmusage.ObserveQuery)) {
	os := &a.usage.observe
	os.init()
	q := os.querySig.Peek()
	fn(&q)
	os.querySig.Set(q)
	os.reqSelSig.Set("")
	os.detailOpenSig.Set(false)
	if os.busy {
		os.at = time.Time{}
		return
	}
	a.loadObservation(true)
}

// sessionNames are the titles of the sessions the sidebar lists, by ID.
func (a *App) sessionNames() map[string]string {
	listed := a.allListed()
	names := make(map[string]string, len(listed))
	for _, x := range listed {
		if x.Title != "" {
			names[x.SessionID] = x.Title
		}
	}
	return names
}

func (a *App) observePage(u usageLook, st func() keypool.State) {
	p := u.P
	os := &a.usage.observe
	os.init()

	// Load on mount (via Post so view body writes no signals) and refresh periodically.
	ui.Current().Post(func() { a.loadObservation(false) })
	tick := kit.Clock(observeRefresh)
	ui.Watch(tick.Get, func(_, _ time.Time) {
		a.loadObservation(false)
	})

	viewMemo := ui.NewMemoFunc(func() llmusage.ObserveView {
		data := os.dataSig.Get()
		metric := os.metricSig.Get()
		grouping := os.groupingSig.Get()
		names := a.sessionNames()
		return llmusage.BuildObserve(data, metric, grouping, func(id string) string { return names[id] })
	}, nil)

	// Open detail dialog when a request row is selected; clear selection when closed.
	ui.Watch(os.reqSelSig.Get, func(id, prev string) {
		if id != "" && id != prev {
			os.detailOpenSig.Set(true)
		}
	})
	ui.Watch(os.detailOpenSig.Get, func(open, prev bool) {
		if !open && prev {
			os.reqSelSig.Set("")
		}
	})

	u.page(func() {
		ui.Row().Style(s.Gap(u.Px(10)), s.Padding(0, u.Px(4)), s.Align(s.Center)).Children(func() {
			periodLabels := make([]string, len(llmusage.Periods))
			for i, period := range llmusage.Periods {
				periodLabels[i] = llmusage.PeriodLabel(period)
			}
			periodIdx := ui.NewSignal(max(0, slices.Index(llmusage.Periods, os.querySig.Peek().Period)))
			ui.Watch(func() int {
				return max(0, slices.Index(llmusage.Periods, os.querySig.Get().Period))
			}, func(idx, _ int) {
				periodIdx.Set(idx)
			})
			u.Segmented(periodIdx, periodLabels, L("Period"), "", false, func(sel int) {
				if sel >= 0 && sel < len(llmusage.Periods) {
					a.changeQuery(func(q *llmusage.ObserveQuery) { q.Period = llmusage.Periods[sel] })
				}
			})
			ui.Show(os.loadedSig, func() {
				ui.Text(func() string { return viewMemo.Get().Range }).BaseStyle(u.TextStyle(12)).Style(
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.NoWrap(true),
				)
			})
			ui.Show(os.busySig, func() {
				ui.Spinner().Label(L("Reading"))
			})
			ui.Spacer()
			ui.Show(os.loadedSig, func() {
				ui.Text(func() string { return viewMemo.Get().Source }).BaseStyle(u.TextStyle(11)).Style(
					s.TextColor(p.Tertiary),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.Shrink(1),
				)
			})
		})

		ui.Show(func() bool { return os.errSig.Get() != "" }, func() {
			ui.Row().Role(ui.RoleStatus).Style(s.Gap(u.Px(8)), s.Padding(0, u.Px(4)), s.Align(s.Center)).Children(func() {
				u.Icon(dashkit.IconWarning, 13, p.Danger)
				ui.Text(func() string { return L("Could not read the request log: %s", os.errSig.Get()) }).
					BaseStyle(u.TextStyle(12)).Selectable().Style(s.TextColor(p.Danger), s.Shrink(1))
			})
		})

		ui.Show(os.loadedSig, func() {
			ui.Dynamic(func() {
				v := viewMemo.Get()
				u.MetricStrip(v.Summary)
			})
			ui.Show(func() bool { return viewMemo.Get().Empty }, func() {
				u.Card().Style(s.Height(u.Px(180))).Children(func() {
					ui.Dynamic(func() {
						v := viewMemo.Get()
						cur := st()
						desc := v.EmptyText
						if !cur.Running && cur.Err != "" {
							desc = cur.Err
						}
						u.Unavailable(dashkit.IconWaveform, L("Nothing in this period"), desc, nil)
					})
				})
			}, func() {
				ui.Box().Style(s.Height(u.Px(4)))
				metricLabels := make([]string, len(llmusage.ObserveMetrics))
				for i, m := range llmusage.ObserveMetrics {
					metricLabels[i] = m.Label()
				}
				metricIdx := ui.NewSignal(int(os.metricSig.Peek()))
				ui.Watch(func() int { return int(os.metricSig.Get()) }, func(idx, _ int) { metricIdx.Set(idx) })

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(u.Px(10))).Children(func() {
					u.Caps(L("Trend"))
					ui.Text(func() string { return viewMemo.Get().Trend.Peak }).BaseStyle(u.TextStyle(11)).Style(
						s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
					)
					ui.Spacer()
					u.Segmented(metricIdx, metricLabels, L("What the trend and the heat map count"), "", false, func(sel int) {
						if sel >= 0 && sel < len(llmusage.ObserveMetrics) {
							os.metricSig.Set(llmusage.ObserveMetrics[sel])
						}
					})
				})
				u.Card().Style(s.Padding(u.Px(12), u.Px(16), u.Px(12)), s.Gap(u.Px(10))).Children(func() {
					ui.Dynamic(func() {
						v := viewMemo.Get()
						u.Text(v.Trend.About, 11).Style(s.TextColor(p.Secondary))
						u.TrendChart(v.Trend, 168)
						if v.Trend.Stacked {
							u.Legend(v.Trend.Legend)
						}
					})
				})

				ui.Box().Style(s.Height(u.Px(4)))
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(u.Px(10))).Children(func() {
					u.Caps(L("Active hours"))
					ui.Text(func() string { return viewMemo.Get().Heat.Note }).BaseStyle(u.TextStyle(11)).Style(
						s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
					)
				})
				u.Card().Style(s.Padding(u.Px(12), u.Px(16))).Children(func() {
					ui.Dynamic(func() { u.HeatMap(viewMemo.Get().Heat) })
				})

				ui.Box().Style(s.Height(u.Px(4)))
				groupingLabels := make([]string, len(llmusage.Groupings))
				for i, g := range llmusage.Groupings {
					groupingLabels[i] = llmusage.GroupingLabel(g)
				}
				groupIdx := ui.NewSignal(int(os.groupingSig.Peek()))
				ui.Watch(func() int { return int(os.groupingSig.Get()) }, func(idx, _ int) { groupIdx.Set(idx) })

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(u.Px(10))).Children(func() {
					u.Caps(L("Breakdown"))
					ui.Text(func() string { return viewMemo.Get().GroupsNote }).BaseStyle(u.TextStyle(11)).Style(
						s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
					)
					ui.Spacer()
					u.Segmented(groupIdx, groupingLabels, L("Group by"), "", false, func(sel int) {
						if sel >= 0 && sel < len(llmusage.Groupings) {
							os.groupingSig.Set(llmusage.Groupings[sel])
						}
					})
				})
				a.groupTable(u, viewMemo)
				ui.Box().Style(s.Height(u.Px(4)))
				a.observeList(u, viewMemo)
			})
		}, func() {
			u.Card().Style(s.Height(u.Px(160))).Children(func() {
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(u.Px(8))).Children(func() {
					ui.Spinner()
					u.Text(L("Reading the request log…"), 12).Style(s.TextColor(p.Secondary))
				})
			})
		})
	})
}

// groupColumn is a column of the breakdown, width 0 for the one that takes
// the room left.
type groupColumn struct {
	title string
	width float32
	end   bool
}

// groupTable is the breakdown. A model's or a type's row lists only its
// requests below, and a second click lists them all again; the row in
// force is tinted, whatever period or grouping comes between.
func (a *App) groupTable(u usageLook, viewMemo *ui.Memo[llmusage.ObserveView]) {
	p := u.P
	os := &a.usage.observe
	rowsFn := func() []llmusage.GroupRowView { return viewMemo.Get().Groups }

	u.Card().Style(s.Height(func() s.Length {
		shown := min(len(rowsFn()), 8)
		return s.Px(u.Px(float32(33 + 30*max(shown, 1))))
	})).Children(func() {
		ui.Show(func() bool { return len(rowsFn()) > 0 }, func() {
			ui.DynamicOn(os.groupingSig.Get, func(grouping llmusage.Grouping) {
				filters := grouping == llmusage.ByModel || grouping == llmusage.ByKind
				columns := []groupColumn{
					{llmusage.GroupingLabel(grouping), 0, false},
					{L("Calls"), 52, true},
					{L("Failed"), 52, true},
					{L("Share"), 76, false},
					{L("Input"), 64, true},
					{L("Output"), 60, true},
					{L("Cache"), 52, true},
					{L("Credits"), 72, true},
					{L("First token"), 78, true},
					{L("Output speed"), 72, true},
				}
				cell := func(col groupColumn, fn func()) {
					st := []s.Attr{s.Gap(u.Px(6)), s.PaddingX(u.Px(10)), s.Align(s.Center), s.NoShrink(true)}
					if col.width > 0 {
						st = append(st, s.Width(u.Px(col.width)))
					} else {
						st = append(st, s.Grow(1), s.Shrink(1), s.MinWidth(u.Px(110)))
					}
					if col.end {
						st = append(st, s.Justify(s.End))
					}
					ui.Row().Style(st...).Children(fn)
				}
				numeric := func(v llmusage.Cell) {
					ui.Text(v.Text).Tooltip(v.Help).Style(
						s.TextColor(u.Tone(v.Tone)),
						s.FontFeatures("tnum"),
						s.SingleLine(true),
					)
				}

				ui.Row().Style(s.Height(u.Px(32)), s.NoShrink(true), s.Align(s.Stretch)).Children(func() {
					for _, col := range columns {
						cell(col, func() {
							ui.Text(col.title).Style(s.FontWeight(s.Semibold), s.TextColor(p.Secondary), s.SingleLine(true))
						})
					}
				})
				u.Hairline()

				inForce := func() string {
					q := os.querySig.Get()
					if grouping == llmusage.ByKind {
						return q.Kind
					}
					return q.Model
				}

				ui.List(rowsFn, func(r llmusage.GroupRowView) string { return r.ID }, func(r llmusage.GroupRowView, _ ui.ListRow) {
					on := func() bool { return filters && r.Filter == inForce() }
					var row ui.Element
					if filters {
						row = ui.ButtonBase().Role(ui.RoleToggleButton).Checked(on).Label(r.Name).OnClick(func() {
							filter := r.Filter
							if on() {
								filter = ""
							}
							byModel := grouping == llmusage.ByModel
							a.changeQuery(func(q *llmusage.ObserveQuery) {
								if byModel {
									q.Model = filter
								} else {
									q.Kind = filter
								}
							})
						}).BaseStyle(
							s.Direction(s.Horizontal),
							s.Justify(s.Start),
							s.Align(s.Stretch),
							s.Height(u.Px(30)),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(p.Hover)),
						).Style(s.When(on, s.Background(p.Accent.Alpha(0.1))))
					} else {
						row = ui.Row().Style(s.Height(u.Px(30)), s.Align(s.Stretch))
					}
					row.Children(func() {
						cell(columns[0], func() {
							ui.Show(on, func() {
								u.Icon(dashkit.IconTick, 12, p.Accent)
							})
							nameStyle := []s.Attr{s.SingleLine(true), s.Shrink(1), s.When(on, s.FontWeight(s.Semibold))}
							if r.Mono {
								nameStyle = append(nameStyle, s.Font(u.K.Mono), s.FontSize(u.Px(11)))
							}
							u.Text(r.Name, 12).Tooltip(r.Help).Style(nameStyle...)
						})
						cell(columns[1], func() { ui.Text(r.Calls).Style(s.FontFeatures("tnum")) })
						cell(columns[2], func() { numeric(r.Failed) })
						cell(columns[3], func() {
							u.Meter(r.Share, llmusage.ToneAccent, 4, -1)
							u.Text(r.ShareText, 11).Style(
								s.TextColor(p.Secondary),
								s.FontFeatures("tnum"),
								s.Width(u.Px(34)),
								s.TextAlign(s.End),
								s.NoWrap(true),
							)
						})
						cell(columns[4], func() { numeric(r.Input) })
						cell(columns[5], func() { numeric(r.Output) })
						cell(columns[6], func() { numeric(r.Cache) })
						cell(columns[7], func() { numeric(r.Credits) })
						cell(columns[8], func() { numeric(r.TTFT) })
						cell(columns[9], func() { numeric(r.Speed) })
					})
				}).RowHeight(u.Px(30)).Label(L("Breakdown")).Style(s.Grow(1))
			})
		}, func() {
			u.Unavailable(dashkit.IconList, L("Nothing to group"), L("No call in this period names its session."), nil)
		})
	})
}

// observeList is the period's requests, newest first, with the filters
// above them and the chosen one's details below.
func (a *App) observeList(u usageLook, viewMemo *ui.Memo[llmusage.ObserveView]) {
	p := u.P
	os := &a.usage.observe
	rowsFn := func() []llmusage.RequestRowView { return viewMemo.Get().Rows }

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(u.Px(10))).Children(func() {
		u.Caps(L("Requests"))
		ui.Text(func() string { return viewMemo.Get().ListNote }).BaseStyle(u.TextStyle(11)).Style(
			s.TextColor(p.Tertiary), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(1),
		)
		ui.Spacer()
		u.DropdownWith(os.modelOpenSig, L("Model"),
			func() string { return os.querySig.Get().Model },
			func() []dashkit.Option { return viewMemo.Get().Models },
			func(model string) {
				a.changeQuery(func(q *llmusage.ObserveQuery) { q.Model = model })
			})
		u.DropdownWith(os.kindOpenSig, L("Type"),
			func() string { return os.querySig.Get().Kind },
			func() []dashkit.Option { return viewMemo.Get().Kinds },
			func(kind string) {
				a.changeQuery(func(q *llmusage.ObserveQuery) { q.Kind = kind })
			})
		ui.Row().Style(s.Gap(u.Px(6)), s.Align(s.Center)).Children(func() {
			u.Text(L("Failed only"), 12).Style(s.TextColor(p.Secondary), s.NoWrap(true))
			a.kit.ToggleWith(L("Failed only"), func() bool { return os.querySig.Get().FailedOnly }, nil, func() {
				a.changeQuery(func(q *llmusage.ObserveQuery) { q.FailedOnly = !q.FailedOnly })
			})
		})
	})
	u.Card().Style(s.Height(u.Px(420))).Children(func() {
		ui.Show(func() bool { return len(rowsFn()) > 0 }, func() {
			a.requestsTable(u, rowsFn, os.reqSelSig)
		}, func() {
			u.Unavailable(dashkit.IconArrows, L("No requests match"), L("Choose another model or type, or turn off Failed only."), nil)
		})
	})
	a.requestDetailSheet(u, viewMemo)
}

// requestDetailSheet is everything the log knows of the request chosen in
// the list. Closing it lets the row go, so that a click on it opens it
// again.
func (a *App) requestDetailSheet(u usageLook, viewMemo *ui.Memo[llmusage.ObserveView]) {
	p := u.P
	os := &a.usage.observe
	t := a.kit.T
	ui.Dialog(os.detailOpenSig, func(panel ui.Element) {
		panel.Label(L("Request details")).BaseStyle(
			s.Padding(u.Px(20)),
			theme.Surface(t.Popover, t.Border, u.Px(12)),
			s.TextColor(t.PopoverForeground),
		)
		ui.Dynamic(func() {
			selID := os.reqSelSig.Get()
			v := viewMemo.Get()
			listed := os.dataSig.Get().Listed
			idx := slices.IndexFunc(v.Rows, func(r llmusage.RequestRowView) bool { return r.ID == selID })
			if idx < 0 || idx >= len(listed) {
				return
			}
			names := a.sessionNames()
			lines := llmusage.RequestDetail(listed[idx], func(id string) string { return names[id] })
			ui.Column().Style(s.Width(u.Px(540)), s.Gap(u.Px(10))).Children(func() {
				u.Text(L("Request details"), 14).Role(ui.RoleHeading).Style(s.FontWeight(s.Semibold))
				ui.Column().Style(s.Gap(u.Px(6))).Children(func() {
					for i, l := range lines {
						ui.Row().Key(i).Style(s.Gap(u.Px(12)), s.Align(s.Start)).Children(func() {
							u.Text(l.Label, 12).Style(s.TextColor(p.Tertiary), s.Width(u.Px(88)), s.NoWrap(true))
							u.Text(l.Value, 12).Selectable().Style(
								s.FontFeatures("tnum"),
								s.Grow(1),
								s.Shrink(1),
								s.MinWidth(0),
							)
						})
					}
				})
				ui.Row().Children(func() {
					ui.Spacer()
					u.PushButton(L("Close"), "", false, func() {
						os.detailOpenSig.Set(false)
					})
				})
			})
		})
	})
}
