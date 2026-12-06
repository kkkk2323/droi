package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/internal/slash"
)

// slashMenu is a composer's "/" suggestions: the builtins that run in that
// composer and the Daemon's commands and skills, narrowed to the "/word"
// typed, moved through with the arrows, picked with Tab or Enter and closed
// with Escape. The Session's composer and the New session page's both
// offer theirs through it, so that one cannot lose what the other has.
// Zero value is ready to use.
type slashMenu struct {
	highlightSig *ui.Signal[int]
	// dismissedSig is the text Escape closed the suggestions for.
	dismissedSig *ui.Signal[string]
}

func (m *slashMenu) init() {
	if m.highlightSig == nil {
		m.highlightSig = ui.NewSignal(0)
	}
	if m.dismissedSig == nil {
		m.dismissedSig = ui.NewSignal("")
	}
}

func (m *slashMenu) resetHighlight() {
	m.init()
	m.highlightSig.Set(0)
}

// shown merges builtins and fromDaemon and filters them to what text offers
// when "/" suggestions are open, returning (all, filtered, activeIndex).
func (m *slashMenu) shown(text string, builtins, fromDaemon []slash.Item) (all, filtered []slash.Item, active int) {
	m.init()
	all = slash.Merge(builtins, fromDaemon)
	if q, ok := slash.Query(text, len(text)); ok && m.dismissedSig.Get() != text {
		filtered = slash.Filter(all, q, slash.DefaultLimit)
	}
	active = min(m.highlightSig.Get(), max(len(filtered)-1, 0))
	return all, filtered, active
}

// key takes a key of the text area holding text while suggestions show,
// and reports whether it did.
func (m *slashMenu) key(key ui.TextKey, text string, shown []slash.Item, pick func(slash.Item)) bool {
	m.init()
	n := len(shown)
	if n == 0 {
		return false
	}
	active := min(m.highlightSig.Peek(), n-1)
	switch {
	case key.Key == ui.KeyDown:
		m.highlightSig.Set((active + 1) % n)
	case key.Key == ui.KeyUp:
		m.highlightSig.Set((active - 1 + n) % n)
	case key.Key == ui.KeyTab || key.Key == ui.KeyEnter && key.Mods&ui.Shift == 0:
		m.highlightSig.Set(0)
		pick(shown[active])
	case key.Key == ui.KeyEscape:
		m.dismissedSig.Set(text)
	default:
		return false
	}
	return true
}

// view shows the suggestions over the composer's card.
func (m *slashMenu) view(a *App, card ui.Element, shown func() []slash.Item, pick func(slash.Item)) {
	m.init()
	active := func() int {
		items := shown()
		return min(m.highlightSig.Get(), max(len(items)-1, 0))
	}
	ui.Show(func() bool { return len(shown()) > 0 }, func() {
		a.suggestionList(card, shown, active, func(i int) { m.highlightSig.Set(i) }, func(item slash.Item) {
			m.highlightSig.Set(0)
			pick(item)
		})
	})
}
