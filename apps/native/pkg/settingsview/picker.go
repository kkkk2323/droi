package settingsview

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"github.com/kkkk2323/droi/apps/native/pkg/brands"
	"github.com/kkkk2323/droi/apps/native/pkg/defaults"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/models"
	"github.com/kkkk2323/droi/apps/native/pkg/prefs"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// PickerState is a model picker's own reactive state while it is open.
// Zero value is ready to use.
type PickerState struct {
	filter    *ui.Signal[models.PickerFilter]
	brand     *ui.Signal[models.Brand]
	query     *ui.Signal[string]
	highlight *ui.Signal[int]
}

func (st *PickerState) init() {
	if st.filter == nil {
		st.filter = ui.NewSignal(models.FilterAll)
	}
	if st.brand == nil {
		st.brand = ui.NewSignal(models.Brand(""))
	}
	if st.query == nil {
		st.query = ui.NewSignal("")
	}
	if st.highlight == nil {
		st.highlight = ui.NewSignal(0)
	}
}

func (st *PickerState) reset(filter models.PickerFilter) {
	st.filter.Set(filter)
	st.brand.Set("")
	st.query.Set("")
	st.highlight.Set(0)
}

// brandIcon is a provider's mark, or sparkles for the Auto router.
// A zero color inherits TextColor from its parent element.
func brandIcon(k *kit.Kit, b models.Brand, size float32, color s.Color) ui.Element {
	if svg := brands.Mark(string(b)); svg != nil {
		el := ui.Image(svg).Style(s.Width(k.Px(size)), s.Height(k.Px(size)), s.NoShrink(true))
		if color.IsSet() {
			el.Style(s.TextColor(color))
		}
		return el
	}
	return k.Icon("sparkles", size, color).Style(s.NoShrink(true))
}

// ToolModeChoice is the picker's Tools row, offered only for a Session
// about to start: the Daemon fixes the mode when it creates the Session.
// An empty Value leaves no choice checked.
type ToolModeChoice struct {
	Value    func() defaults.ToolMode
	OnChange func(defaults.ToolMode)
}

// ModelPicker is the ModelPicker: a quiet trigger naming the model and
// its effort, opening a panel with the brands' rail, a search, the models,
// the reasoning effort and, when tools is set, the tool mode. The starred
// models are kept in store.
func ModelPicker(k *kit.Kit, store *prefs.Store, open *ui.Signal[bool], st *PickerState, choices func() []models.Choice, value, effort func() string, onModel, onEffort func(string), tools *ToolModeChoice) {
	modelPickerAs(k, store, false, l10n.L("Model and reasoning effort"), nil, nil, false, open, st, choices, value, effort, onModel, onEffort, tools)
}

// ModelPickerCompact is the ModelPicker for a bar too narrow for the effort
// beside the model's name; the effort is in the panel and the tooltip.
func ModelPickerCompact(k *kit.Kit, store *prefs.Store, open *ui.Signal[bool], st *PickerState, choices func() []models.Choice, value, effort func() string, onModel, onEffort func(string), tools *ToolModeChoice) {
	modelPickerAs(k, store, false, l10n.L("Model and reasoning effort"), nil, nil, true, open, st, choices, value, effort, onModel, onEffort, tools)
}

// ModelField is the ModelPicker's field look, for settings rows: a framed
// trigger opening the panel downwards, without the reasoning effort.
func ModelField(k *kit.Kit, store *prefs.Store, label string, disabled func() bool, open *ui.Signal[bool], st *PickerState, choices func() []models.Choice, value func() string, onModel func(string)) {
	modelPickerAs(k, store, true, label, nil, disabled, false, open, st, choices, value, nil, onModel, nil, nil)
}

// ModelFieldOr is a ModelField whose list starts with fallback, a choice
// of no model of its own ("Inherit", "Same as main"): picking it calls
// onModel with "", and an empty value shows it.
func ModelFieldOr(k *kit.Kit, store *prefs.Store, label string, fallback func() string, disabled func() bool, open *ui.Signal[bool], st *PickerState, choices func() []models.Choice, value func() string, onModel func(string)) {
	modelPickerAs(k, store, true, label, fallback, disabled, false, open, st, choices, value, nil, onModel, nil, nil)
}

// ModelEffortField is a ModelFieldOr with the reasoning effort: the
// trigger shows it and the panel picks it, except while the fallback (value
// "") is chosen, which has no effort to pick. A nil fallback or one returning
// "" offers no choice of no model of its own.
func ModelEffortField(k *kit.Kit, store *prefs.Store, label string, fallback func() string, disabled func() bool, open *ui.Signal[bool], st *PickerState, choices func() []models.Choice, value, effort func() string, onModel, onEffort func(string)) {
	modelPickerAs(k, store, true, label, fallback, disabled, false, open, st, choices, value, effort, onModel, onEffort, nil)
}

func choiceEqual(a, b *models.Choice) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID &&
		a.Label == b.Label &&
		a.Provider == b.Provider &&
		a.Disabled == b.Disabled &&
		slices.Equal(a.ReasoningEfforts, b.ReasoningEfforts)
}

func multiplierEqual(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func rowsEqual(a, b []models.Row) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Label != b[i].Label ||
			a[i].Brand != b[i].Brand ||
			a[i].Provider != b[i].Provider ||
			a[i].Disabled != b[i].Disabled ||
			!multiplierEqual(a[i].Multiplier, b[i].Multiplier) {
			return false
		}
	}
	return true
}

func rowKey(r models.Row) string {
	if r.ID == "" {
		return "fallback"
	}
	return r.ID
}

func modelPickerAs(k *kit.Kit, store *prefs.Store, field bool, name string, fallback func() string, disabled func() bool, compact bool, open *ui.Signal[bool], st *PickerState, choices func() []models.Choice, value, effort func() string, onModel, onEffort func(string), tools *ToolModeChoice) {
	if open == nil {
		open = ui.NewSignal(false)
	}
	if st == nil {
		st = &PickerState{}
	}
	st.init()
	t := k.T

	curChoices := func() []models.Choice {
		if choices == nil {
			return nil
		}
		return choices()
	}
	curValue := func() string {
		if value == nil {
			return ""
		}
		return value()
	}
	curEffort := func() string {
		if effort == nil {
			return ""
		}
		return effort()
	}
	curFallback := func() string {
		if fallback == nil {
			return ""
		}
		return fallback()
	}

	currentChoice := ui.NewMemoFunc(func() *models.Choice {
		val := curValue()
		cs := curChoices()
		for i := range cs {
			if cs[i].ID == val {
				c := cs[i]
				return &c
			}
		}
		return nil
	}, choiceEqual)

	levels := ui.NewMemoFunc(func() []string {
		ef := curEffort()
		var lv []string
		if cur := currentChoice.Get(); cur != nil {
			lv = cur.ReasoningEfforts
		} else if ef != "" {
			lv = []string{ef}
		}
		if ef != "" && !slices.Contains(lv, ef) {
			lv = append([]string{ef}, lv...)
		}
		return lv
	}, slices.Equal)

	var tr ui.Element
	size, lh := float32(13), float32(19.5)
	if field {
		size, lh = 14, 20
		// A field may hold a long model name and its effort beside the mark
		// and chevron: it gives way within its row instead of pushing past it.
		tr = ui.ButtonBase().Label(name).Expanded(open.Get).BaseStyle(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
			s.Height(k.Px(32)), s.MinWidth(k.Px(128)), s.MaxWidth(k.Px(280)), s.Gap(k.Px(6)), s.PaddingX(k.Px(10)),
			s.Radius(k.Px(10)), theme.Border(t.Border), s.Background(t.Background), s.TextColor(t.Foreground),
			s.Hover(s.Background(t.Muted.Alpha(0.6))),
		).Style(s.When(open.Get, s.Background(t.Muted.Alpha(0.6))))
	} else {
		maxW := k.Px(256)
		if compact {
			maxW = k.Px(168)
		}
		tr = k.QuietTrigger(name, open).Style(
			s.MaxWidth(maxW),
			s.TextColor(t.Foreground.Alpha(0.75)),
			s.Hover(s.Background(t.Muted), s.TextColor(t.Foreground)),
			s.When(open.Get, s.TextColor(t.Foreground)),
		)
	}

	tr.Disabled(func() bool {
		return (disabled != nil && disabled()) || len(curChoices()) == 0
	})

	type brandIconKey struct {
		has   bool
		brand models.Brand
	}
	triggerLabel := func() string {
		if cur := currentChoice.Get(); cur != nil && cur.Label != "" {
			return cur.Label
		}
		if val := curValue(); val != "" {
			return val
		}
		if fb := curFallback(); fb != "" {
			return fb
		}
		if field {
			return name
		}
		return l10n.L("Model")
	}

	tr.Children(func() {
		ui.DynamicOn(func() brandIconKey {
			if cur := currentChoice.Get(); cur != nil {
				return brandIconKey{has: true, brand: cur.Brand()}
			}
			return brandIconKey{}
		}, func(bk brandIconKey) {
			if bk.has {
				brandIcon(k, bk.brand, 14, s.Color{})
			}
		})
		l := kit.TextOf(k, triggerLabel, size, lh).Style(s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		if field {
			l.Style(s.Grow(1))
		}
		// A field names no effort a model only has as "none", such as Auto's.
		if !compact {
			ui.Show(func() bool {
				ef := curEffort()
				return ef != "" && len(levels.Get()) > 0 && !(field && ef == "none")
			}, func() {
				kit.TextOf(k, func() string { return EffortLabel(curEffort()) }, size, lh).
					Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
			})
		}
		if tools != nil && tools.Value != nil {
			ui.Show(func() bool {
				v := tools.Value()
				return v != "" && v != defaults.DirectOnly
			}, func() {
				kit.TextOf(k, func() string { return l10n.T(defaults.ToolModeLabels[tools.Value()]) }, size, lh).
					Style(s.TextColor(t.MutedForeground), s.NoShrink(true))
			})
		}
		k.Icon("chevron-down", 12, s.Color{}).Style(s.Opacity(0.6), s.NoShrink(true))
	})

	tr.Tooltip(func() string {
		label := triggerLabel()
		if ef := curEffort(); ef != "" && len(levels.Get()) > 0 && !(field && ef == "none") {
			label += " · " + EffortLabel(ef)
		}
		return label
	})

	tr.OnClick(func() {
		next := !open.Peek()
		if next {
			// Open where the current model lives: Magpie's models are not in
			// the list the picker opens on, so a Session on one would look
			// like it had none. Otherwise the starred models, when the Daemon
			// offers any of them, are the ones picked most.
			val := ui.Untrack(curValue)
			cs := ui.Untrack(curChoices)
			var favs []string
			if store != nil {
				favs = prefs.FavoriteModels.Get(store)
			}
			filter := models.FilterAll
			switch {
			case models.IsMagpie(val):
				filter = models.FilterMagpie
			case len(models.VisibleModels(cs, favs, models.FilterFavorites, "")) > 0:
				filter = models.FilterFavorites
			}
			st.reset(filter)
		}
		open.Set(next)
	})

	pick := func(id string) {
		if id != ui.Untrack(curValue) && onModel != nil {
			onModel(id)
		}
		open.Set(false)
	}

	if k.Phone {
		modelSheet(k, store, open, st, curChoices, curValue, curEffort, curFallback, levels, onEffort, tools, pick)
		return
	}

	place := ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: k.Px(6)}
	if field {
		place = ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: k.Px(4)}
	}
	ui.PopoverBase(tr, open, func(p ui.Element) {
		modelPopoverContent(p, k, store, field, st, curChoices, curValue, curEffort, curFallback, levels, onEffort, tools, pick)
	}, place)
}

func subscribeFavorites(store *prefs.Store) *ui.Signal[[]string] {
	if store == nil {
		return ui.NewSignalFunc([]string(nil), slices.Equal)
	}
	return kit.Subscribe(func() []string { return prefs.FavoriteModels.Get(store) }, store.OnChange, slices.Equal)
}

func buildPickerRows(st *PickerState, choices func() []models.Choice, favorites *ui.Signal[[]string], fallback func() string) *ui.Memo[[]models.Row] {
	return ui.NewMemoFunc(func() []models.Row {
		f := st.filter.Get()
		if b := st.brand.Get(); b != "" {
			f = models.PickerFilter(b)
		}
		q := st.query.Get()
		rows := models.VisibleModels(choices(), favorites.Get(), f, q)
		fb := fallback()
		// The picker opens on the Magpie tab for a Magpie model: keep the
		// fallback there too, so Inherit is one click away from leaving it.
		if fb != "" && q == "" && (f == models.FilterAll || f == models.FilterFavorites || f == models.FilterMagpie) {
			rows = append([]models.Row{{Choice: models.Choice{Label: fb}}}, rows...)
		}
		return rows
	}, rowsEqual)
}

func modelPopoverContent(p ui.Element, k *kit.Kit, store *prefs.Store, field bool, st *PickerState, choices func() []models.Choice, value, effort, fallback func() string, levels *ui.Memo[[]string], onEffort func(string), tools *ToolModeChoice, pick func(string)) {
	t := k.T
	favorites := subscribeFavorites(store)
	rows := buildPickerRows(st, choices, favorites, fallback)
	active := ui.NewMemo(func() int {
		return min(st.highlight.Get(), max(len(rows.Get())-1, 0))
	})
	activeKey := ui.NewMemo(func() string {
		rs := rows.Get()
		idx := active.Get()
		if idx < 0 || idx >= len(rs) {
			return ""
		}
		return rowKey(rs[idx])
	})
	activeSel := ui.NewSelector(activeKey)
	selectedSel := ui.NewSelector(ui.NewMemo(value))
	brandList := ui.NewMemoFunc(func() []models.Brand { return models.BrandsOf(choices()) }, slices.Equal)

	p.Label(l10n.L("Choose a model")).Style(
		s.Width(k.Px(480)), s.Height(k.Px(352)), s.Direction(s.Horizontal), s.Align(s.Stretch),
		theme.Surface(t.Popover, t.Border, k.Px(12)), s.TextColor(t.PopoverForeground),
		s.Overflow(s.Clip),
		s.Shadow(s.BoxShadow{Y: k.Px(20), Blur: k.Px(25), Spread: -k.Px(5), Color: t.Shadow}),
	)

	// The rail scrolls: the Daemon can offer more brands than its height holds.
	ui.ScrollView().Style(
		s.Width(k.Px(56)), s.NoShrink(true), s.MinHeight(0),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(t.Border), s.Background(t.Sidebar),
	).Children(func() {
		ui.Column().Role(ui.RoleToolbar).Label(l10n.L("Filter models")).Style(
			s.Width(s.Fill), s.Gap(k.Px(8)), s.Padding(k.Px(12), k.Px(8)), s.Align(s.Center),
		).Children(func() {
			rail := func(label string, pressed func() bool, onClick func(), icon func()) {
				ui.ButtonBase().Label(label).Tooltip(label).Checked(pressed).BaseStyle(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
					s.Width(k.Px(36)), s.Height(k.Px(36)), s.Radius(k.Px(8)),
					s.NoShrink(true), s.Cursor(s.CursorPointer),
					s.TextColor(t.MutedForeground),
					s.Hover(s.Background(t.SidebarAccent.Alpha(0.6)), s.TextColor(t.Foreground)),
					s.Checked(s.Background(t.SidebarAccent), s.TextColor(t.Foreground)),
				).OnClick(onClick).Children(icon)
			}
			rail(l10n.L("Favorites"), func() bool {
				return st.filter.Get() == models.FilterFavorites && st.brand.Get() == "" && st.query.Get() == ""
			}, func() {
				fav := st.filter.Peek() == models.FilterFavorites && st.brand.Peek() == ""
				st.brand.Set("")
				if fav {
					st.filter.Set(models.FilterAll)
				} else {
					st.filter.Set(models.FilterFavorites)
				}
				st.highlight.Set(0)
			}, func() { k.Icon("star", 14, s.Color{}) })

			ui.Box().Style(s.Width(k.Px(20)), s.Height(1), s.Margin(k.Px(4), 0), s.Background(t.Border), s.NoShrink(true))

			// Magpie's models have a tab of their own: the gateway serves
			// models named like the Daemon's own, and beside them the list
			// reads as one crowd.
			ui.Show(func() bool { return models.HasMagpie(choices()) }, func() {
				rail(l10n.L("Magpie"), func() bool {
					return st.filter.Get() == models.FilterMagpie && st.brand.Get() == "" && st.query.Get() == ""
				}, func() {
					pressed := st.filter.Peek() == models.FilterMagpie && st.brand.Peek() == ""
					st.brand.Set("")
					if pressed {
						st.filter.Set(models.FilterAll)
					} else {
						st.filter.Set(models.FilterMagpie)
					}
					st.highlight.Set(0)
				}, func() { k.Icon("plug", 14, s.Color{}) })
				ui.Box().Style(s.Width(k.Px(20)), s.Height(1), s.Margin(k.Px(4), 0), s.Background(t.Border), s.NoShrink(true))
			})

			ui.For(brandList, func(b models.Brand) models.Brand { return b }, func(b models.Brand) {
				brand := b
				rail(l10n.T(models.BrandLabels[brand]), func() bool {
					return st.brand.Get() == brand && st.query.Get() == ""
				}, func() {
					pressed := st.brand.Peek() == brand
					st.filter.Set(models.FilterAll)
					if pressed {
						st.brand.Set("")
					} else {
						st.brand.Set(brand)
					}
					st.highlight.Set(0)
				}, func() { brandIcon(k, brand, 14, s.Color{}) })
			})
		})
	})

	ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
		ui.Row().Style(
			s.Gap(k.Px(8)), s.PaddingX(k.Px(12)),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(t.Border),
		).Children(func() {
			k.Icon("search", 14, t.MutedForeground)
			ui.TextInputBase(st.query).
				Placeholder(l10n.L("Search models…")).
				OnChange(func() { st.highlight.Set(0) }).
				OnSubmit(func() {
					rs := rows.Peek()
					idx := active.Peek()
					if idx >= 0 && idx < len(rs) && !rs[idx].Disabled {
						pick(rs[idx].ID)
					}
				}).
				OnTextKey(func(tk ui.TextKey) bool {
					if tk.Mods != 0 {
						return false
					}
					switch tk.Key {
					case ui.KeyDown:
						if rs := rows.Peek(); len(rs) > 0 {
							st.highlight.Set(min(active.Peek()+1, len(rs)-1))
						}
						return true
					case ui.KeyUp:
						st.highlight.Set(max(active.Peek()-1, 0))
						return true
					}
					return false
				}).
				Label(l10n.L("Search models")).AutoFocus().
				Style(s.Height(k.Px(40)), s.Grow(1), s.MinWidth(0), s.FontSize(k.Px(14)), s.TextColor(t.Foreground))
		})

		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Role(ui.RoleList).Label(l10n.L("Models")).Style(s.Padding(k.Px(6))).Children(func() {
				ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
					msg := func() string {
						switch {
						case st.query.Get() != "":
							return l10n.L("No models match.")
						case st.filter.Get() == models.FilterFavorites && st.brand.Get() == "":
							return l10n.L("Star a model to keep it here.")
						default:
							return l10n.L("No models.")
						}
					}
					ui.Box().Style(s.Height(k.Px(240)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						kit.TextOf(k, msg, 12, 16).Style(s.TextColor(t.MutedForeground))
					})
				})

				ui.For(rows, rowKey, func(r models.Row) {
					row := r
					key := rowKey(row)
					hover := func() {
						if idx := slices.IndexFunc(rows.Peek(), func(it models.Row) bool { return rowKey(it) == key }); idx >= 0 {
							st.highlight.Set(idx)
						}
					}
					if row.ID == "" {
						fallbackRow(k, fallback, func() bool { return activeSel.Is(key) }, func() bool { return selectedSel.Is("") }, hover, func() { pick("") })
						return
					}
					modelRow(k, store, row,
						func() bool { return activeSel.Is(key) },
						func() bool { return selectedSel.Is(row.ID) },
						func() bool { return slices.Contains(favorites.Get(), row.ID) },
						false, hover,
						func() {
							if !row.Disabled {
								pick(row.ID)
							}
						})
				})
			})
		})

		showEffort := func() bool {
			if onEffort == nil {
				return false
			}
			ls := levels.Get()
			return len(ls) > 0 && !(field && len(ls) == 1 && ls[0] == "none")
		}
		ui.Show(func() bool { return showEffort() || tools != nil }, func() {
			ui.Column().Style(
				s.Gap(k.Px(6)), s.Padding(k.Px(8), k.Px(12)),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border),
			).Children(func() {
				ui.Show(showEffort, func() {
					effortOpts := func() []kit.Option {
						ls := levels.Get()
						opts := make([]kit.Option, len(ls))
						for i, l := range ls {
							opts[i] = kit.Option{Value: l, Label: EffortLabel(l)}
						}
						return opts
					}
					ui.Row().Style(s.Gap(k.Px(12)), s.Align(s.Center)).Children(func() {
						k.Text(l10n.L("Reasoning"), 12, 16).Style(s.TextColor(t.MutedForeground), s.Width(k.Px(64)), s.NoShrink(true))
						k.SegmentedWith(l10n.L("Reasoning effort"), effort, effortOpts, onEffort)
					})
				})
				if tools != nil && tools.Value != nil {
					toolOpts := make([]kit.Option, len(defaults.ToolModes))
					for i, m := range defaults.ToolModes {
						toolOpts[i] = kit.Option{Value: string(m), Label: l10n.T(defaults.ToolModeLabels[m])}
					}
					ui.Row().Style(s.Gap(k.Px(12)), s.Align(s.Center)).Children(func() {
						k.Text(l10n.L("Tools"), 12, 16).Style(s.TextColor(t.MutedForeground), s.Width(k.Px(64)), s.NoShrink(true))
						k.SegmentedWith(l10n.L("Tool calls"), func() string { return string(tools.Value()) }, func() []kit.Option { return toolOpts }, func(v string) {
							if tools.OnChange != nil {
								tools.OnChange(defaults.ToolMode(v))
							}
						})
					})
				}
			})
		})
	})
}

// modelSheet is the picker on a phone: a sheet from the bottom of the screen
// rather than a popover a pointer aims at, which a phone's width cuts off.
// Its search waits for a tap, as the keyboard would cover half of it; the
// brands are chips above the list instead of a rail beside it, and the
// effort and tools wrap as chips rather than run off a segmented row.
func modelSheet(k *kit.Kit, store *prefs.Store, open *ui.Signal[bool], st *PickerState, choices func() []models.Choice, value, effort, fallback func() string, levels *ui.Memo[[]string], onEffort func(string), tools *ToolModeChoice, pick func(string)) {
	t := k.T
	// One height: at a lower detent the panel's bottom, with the effort, would
	// rest below the screen.
	mobile.Sheet(open, mobile.SheetOptions{
		Detents:    []float32{0.86},
		Background: t.Popover,
		Label:      l10n.L("Choose a model"),
	}, func() {
		favorites := subscribeFavorites(store)
		rows := buildPickerRows(st, choices, favorites, fallback)
		selectedSel := ui.NewSelector(ui.NewMemo(value))
		brandList := ui.NewMemoFunc(func() []models.Brand { return models.BrandsOf(choices()) }, slices.Equal)

		chip := func(key, label string, on func() bool, onClick func(), icon func()) ui.Element {
			return ui.ButtonBase().Key(key).Label(label).Checked(on).BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
				s.Height(k.Px(36)), s.Gap(k.Px(6)), s.PaddingX(k.Px(12)),
				s.Radius(k.Px(8)), theme.Border(t.Border), s.NoShrink(true),
				s.TextColor(t.Foreground),
				s.Checked(s.Background(t.Accent)),
			).OnClick(onClick).Children(func() {
				if icon != nil {
					icon()
				}
				k.Text(label, 13, 18).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.SingleLine(true))
			})
		}

		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Gap(k.Px(8)), s.TextColor(t.PopoverForeground)).Children(func() {
			// The sheet is modal, which gives the focus to what is first in
			// it: the title takes it, not the search.
			k.Text(l10n.L("Choose a model"), 15, 22).Role(ui.RoleHeading).TabStop(false).AutoFocus().
				Style(s.FontWeight(s.Semibold), s.PaddingX(k.Px(16)))

			ui.Row().Style(
				s.Gap(k.Px(8)), s.Margin(0, k.Px(16), 0, k.Px(16)), s.PaddingX(k.Px(12)),
				s.Height(k.Px(40)), s.Radius(k.Px(10)), s.Background(t.Muted),
				s.Align(s.Center), s.NoShrink(true),
			).Children(func() {
				k.Icon("search", 14, t.MutedForeground)
				ui.TextInputBase(st.query).
					Placeholder(l10n.L("Search models…")).
					Label(l10n.L("Search models")).
					Style(s.Grow(1), s.MinWidth(0), s.FontSize(k.Px(16)), s.TextColor(t.Foreground))
			})

			ui.Row().Role(ui.RoleToolbar).Label(l10n.L("Filter models")).Style(
				s.Wrap(true), s.Gap(k.Px(6)), s.PaddingX(k.Px(16)), s.NoShrink(true),
			).Children(func() {
				chip("favorites", l10n.L("Favorites"), func() bool {
					return st.filter.Get() == models.FilterFavorites && st.brand.Get() == "" && st.query.Get() == ""
				}, func() {
					fav := st.filter.Peek() == models.FilterFavorites && st.brand.Peek() == ""
					st.brand.Set("")
					if fav {
						st.filter.Set(models.FilterAll)
					} else {
						st.filter.Set(models.FilterFavorites)
					}
				}, func() { k.Icon("star", 14, t.Foreground) })

				ui.Show(func() bool { return models.HasMagpie(choices()) }, func() {
					chip("magpie", l10n.L("Magpie"), func() bool {
						return st.filter.Get() == models.FilterMagpie && st.brand.Get() == "" && st.query.Get() == ""
					}, func() {
						on := st.filter.Peek() == models.FilterMagpie && st.brand.Peek() == ""
						st.brand.Set("")
						if on {
							st.filter.Set(models.FilterAll)
						} else {
							st.filter.Set(models.FilterMagpie)
						}
					}, func() { k.Icon("plug", 14, t.Foreground) })
				})

				ui.For(brandList, func(b models.Brand) models.Brand { return b }, func(b models.Brand) {
					brand := b
					chip(string(brand), l10n.T(models.BrandLabels[brand]), func() bool {
						return st.brand.Get() == brand && st.query.Get() == ""
					}, func() {
						on := st.brand.Peek() == brand
						st.filter.Set(models.FilterAll)
						if on {
							st.brand.Set("")
						} else {
							st.brand.Set(brand)
						}
					}, func() { brandIcon(k, brand, 14, t.Foreground) })
				})
			})

			ui.ScrollView().Style(
				s.Grow(1), s.MinHeight(0), s.BorderWidth(1, 0, 1, 0), s.BorderColor(t.Border),
			).Children(func() {
				ui.Column().Role(ui.RoleList).Label(l10n.L("Models")).Style(s.Padding(k.Px(6), k.Px(8))).Children(func() {
					ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
						msg := func() string {
							switch {
							case st.query.Get() != "":
								return l10n.L("No models match.")
							case st.filter.Get() == models.FilterFavorites && st.brand.Get() == "":
								return l10n.L("Star a model to keep it here.")
							default:
								return l10n.L("No models.")
							}
						}
						ui.Box().Style(s.Height(k.Px(160)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							kit.TextOf(k, msg, 13, 18).Style(s.TextColor(t.MutedForeground))
						})
					})

					never := func() bool { return false }
					ui.For(rows, rowKey, func(r models.Row) {
						row := r
						if row.ID == "" {
							fallbackRow(k, fallback, never, func() bool { return selectedSel.Is("") }, nil, func() { pick("") })
							return
						}
						modelRow(k, store, row,
							never,
							func() bool { return selectedSel.Is(row.ID) },
							func() bool { return slices.Contains(favorites.Get(), row.ID) },
							true, nil,
							func() {
								if !row.Disabled {
									pick(row.ID)
								}
							})
					})
				})
			})

			choose := func(title, name string, cur func() string, opts func() []kit.Option, onChange func(string)) {
				ui.Column().Style(s.Gap(k.Px(6)), s.PaddingX(k.Px(16)), s.NoShrink(true)).Children(func() {
					k.Text(title, 12, 16).Style(s.TextColor(t.MutedForeground))
					ui.Row().Role(ui.RoleRadioGroup).Label(name).Style(s.Wrap(true), s.Gap(k.Px(6))).Children(func() {
						ui.For(opts, func(o kit.Option) string { return o.Value }, func(o kit.Option) {
							opt := o
							chip(opt.Value, opt.Label, func() bool { return cur() == opt.Value }, func() {
								if ui.Untrack(cur) != opt.Value && onChange != nil {
									onChange(opt.Value)
								}
							}, nil).Role(ui.RoleRadio)
						})
					})
				})
			}

			ui.Show(func() bool { return len(levels.Get()) > 0 && onEffort != nil }, func() {
				effortOpts := func() []kit.Option {
					ls := levels.Get()
					opts := make([]kit.Option, len(ls))
					for i, l := range ls {
						opts[i] = kit.Option{Value: l, Label: EffortLabel(l)}
					}
					return opts
				}
				choose(l10n.L("Reasoning"), l10n.L("Reasoning effort"), effort, effortOpts, onEffort)
			})
			if tools != nil && tools.Value != nil {
				toolOpts := make([]kit.Option, len(defaults.ToolModes))
				for i, m := range defaults.ToolModes {
					toolOpts[i] = kit.Option{Value: string(m), Label: l10n.T(defaults.ToolModeLabels[m])}
				}
				choose(l10n.L("Tools"), l10n.L("Tool calls"), func() string { return string(tools.Value()) }, func() []kit.Option { return toolOpts }, func(v string) {
					if tools.OnChange != nil {
						tools.OnChange(defaults.ToolMode(v))
					}
				})
			}
			ui.Box().Style(s.Height(k.Px(4)), s.NoShrink(true))
		})
	})
}

// fallbackRow is the list's choice of no model of its own.
func fallbackRow(k *kit.Kit, label func() string, highlighted, selected func() bool, hover, click func()) {
	t := k.T
	bg := func() s.Color {
		switch {
		case highlighted():
			return t.Accent
		case selected():
			return t.Muted
		default:
			return s.Transparent
		}
	}
	fg := func() s.Color {
		if highlighted() {
			return t.AccentForeground
		}
		return t.PopoverForeground
	}
	r := ui.Row().Key("fallback").Role(ui.RoleListItem).Label(label).AccessSelected(selected).Style(
		s.Padding(k.Px(8), k.Px(10)), s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		s.Background(bg),
	)
	if hover != nil {
		r.OnHover(func(in bool) {
			if in {
				hover()
			}
		})
	}
	r.OnClick(click).Children(func() {
		kit.TextOf(k, label, 13, 19.5).Style(s.FontWeight(s.Medium), s.TextColor(fg), s.SingleLine(true))
	})
}

// modelRow is a model of the list. On a touch screen (touch) it is taller,
// for a finger, and its star always shows: nothing hovers there.
func modelRow(k *kit.Kit, store *prefs.Store, row models.Row, highlighted, selected, starred func() bool, touch bool, hover, click func()) {
	t := k.T
	padY := k.Px(8)
	if touch {
		padY = k.Px(10)
	}
	bg := func() s.Color {
		switch {
		case highlighted():
			return t.Accent
		case selected():
			return t.Muted
		default:
			return s.Transparent
		}
	}
	fg := func() s.Color {
		if highlighted() {
			return t.AccentForeground
		}
		return t.PopoverForeground
	}
	r := ui.Row().Key(row.ID).Role(ui.RoleListItem).Label(row.Label).AccessSelected(selected).Style(
		s.Gap(k.Px(12)), s.Padding(padY, k.Px(10)), s.Radius(k.Px(8)), s.Cursor(s.CursorPointer),
		s.Background(bg),
	)
	if row.Disabled {
		r.Style(s.Opacity(0.5))
	}
	if hover != nil {
		r.OnHover(func(in bool) {
			if in {
				hover()
			}
		})
	}
	r.OnClick(click).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			k.Text(row.Label, 13, 19.5).Style(s.FontWeight(s.Medium), s.TextColor(fg), s.SingleLine(true))
			ui.Row().Style(s.Gap(k.Px(6))).Children(func() {
				brandIcon(k, row.Brand, 12, t.MutedForeground)
				source := l10n.T(models.BrandLabels[row.Brand])
				if row.Provider == "" {
					source = l10n.L("Router")
				}
				k.Text(source, 11, 16.5).Style(s.TextColor(t.MutedForeground), s.SingleLine(true))
			})
		})
		if row.Multiplier != nil {
			k.Text(models.FormatMultiplier(*row.Multiplier), 11, 16.5).Tooltip(l10n.L("Usage multiplier")).Style(
				s.Font(k.Mono), s.TextColor(t.MutedForeground), s.FontFeatures("tnum"), s.NoShrink(true),
			)
		}
		star := ui.ButtonBase().
			Label(func() string {
				if starred() {
					return l10n.L("Unstar %s", row.Label)
				}
				return l10n.L("Star %s", row.Label)
			}).
			Checked(starred).
			BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
				s.Width(k.Px(28)), s.Height(k.Px(28)), s.Radius(k.Px(6)),
				s.NoShrink(true), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(t.Background.Alpha(0.6))),
			).
			OnClick(func() {
				if store != nil {
					prefs.FavoriteModels.Toggle(store, row.ID)
				}
			})
		star.Style(
			s.TextColor(func() s.Color {
				if starred() {
					return t.Attention
				}
				return t.MutedForeground
			}),
			s.Opacity(func() float32 {
				if starred() || highlighted() || touch || star.Focused() {
					return 1
				}
				return 0
			}),
		)
		star.Children(func() {
			k.Icon("star", 16, s.Color{}).Label(func() string {
				if starred() {
					return l10n.L("Starred")
				}
				return ""
			})
		})
	})
}

// EffortLabel is how a reasoning effort reads, in English in every language.
func EffortLabel(e string) string {
	if l, ok := models.EffortLabels[e]; ok {
		return l
	}
	return e
}
