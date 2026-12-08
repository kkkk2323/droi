package kit

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// AreaStyle is how a TextArea looks: its padding (top, right, bottom,
// left), font size and line height, and the lines it grows between.
type AreaStyle struct {
	Pad        [4]float32
	Size, Line float32
	Mono       bool
	// MinLines and MaxLines are the lines it grows between; it grows
	// without end when MaxLines is 0.
	MinLines, MaxLines int
	Color              s.Color
}

// TextArea is a text area as high as its text, as CSS's field-sizing:
// content makes the web Client's, from MinLines up to MaxLines, where it
// scrolls. It returns *ui.TextAreaElement so callers can chain OnSubmit,
// OnPaste, OnTextKey, TextRanges, or TrackLines before Style.
func (k *Kit) TextArea(value *ui.Signal[string], label, placeholder string, st AreaStyle) *ui.TextAreaElement {
	return k.wrapTextArea(func() *ui.TextAreaElement { return ui.TextAreaBase(value) }, label, placeholder, st)
}

// TextAreaBuffer is TextArea backed by a *ui.TextBuffer for rich editing.
func (k *Kit) TextAreaBuffer(buf *ui.TextBuffer, label, placeholder string, st AreaStyle) *ui.TextAreaElement {
	return k.wrapTextArea(func() *ui.TextAreaElement { return ui.TextAreaBufferBase(buf) }, label, placeholder, st)
}

func (k *Kit) wrapTextArea(makeArea func() *ui.TextAreaElement, label, placeholder string, st AreaStyle) *ui.TextAreaElement {
	font := k.Sans
	if st.Mono {
		font = k.Mono
	}
	most := st.MaxLines
	if most <= 0 {
		most = math.MaxInt32
	}
	var in *ui.TextAreaElement
	ui.Box().BaseStyle(s.Grow(1), s.MinWidth(0)).Children(func() {
		in = makeArea().Placeholder(placeholder).Lines(max(st.MinLines, 1), most)
		in.Label(label).BaseStyle(
			s.Cursor(s.CursorText),
			s.Width(s.Fill),
			s.Padding(k.Px(st.Pad[0]), k.Px(st.Pad[1]), k.Px(st.Pad[2]), k.Px(st.Pad[3])),
			s.Font(font),
			s.FontSize(k.Px(st.Size)),
			s.FixedLineHeight(k.Px(st.Line)),
			s.TextColor(st.Color),
		)
	})
	return in
}
