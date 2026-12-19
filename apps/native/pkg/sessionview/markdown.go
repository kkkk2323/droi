package sessionview

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/attachments"
	"github.com/kkkk2323/droi/apps/native/pkg/jsonrender"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
)

// MarkdownStyle is how a kind of Markdown reads: its text size, in px of
// the default text size, at the Compact density and (Roomy, when set) the
// Comfortable one, and its color.
type MarkdownStyle struct {
	Size  float32
	Roomy float32
	Muted bool
	Err   bool
	// Wide lets a table wider than the reading column grow past it, as
	// far as Markdown.SetRoom allows.
	Wide bool
}

var (
	mdReply    = MarkdownStyle{Size: 13, Roomy: 15, Wide: true}
	mdError    = MarkdownStyle{Size: 13, Roomy: 15, Err: true, Wide: true}
	mdThinking = MarkdownStyle{Size: 13, Roomy: 14, Muted: true}
	mdReport   = MarkdownStyle{Size: 13}
)

type mdRoom struct {
	textW, wideW float32
}

// Markdown holds the Markdown options and loaded images of a page.
type Markdown struct {
	// Load reads an image a reply names; nil shows images as their
	// descriptions.
	Load func(url string) (ui.ImageSource, error)
	// Enlarge, with Load, makes the images Load read clickable: a click
	// hands the image and its description to Enlarge.
	Enlarge func(bm *ui.Bitmap, label string)
	// OnLink handles link clicks when set.
	OnLink func(url string)
	// CodeLink turns inline-code spans into links when set.
	CodeLink func(code string) (string, bool)
	// Agent tells of the Workstream agent whose Session is id, for agent://
	// links; nil leaves them plain links.
	Agent func(id string) (AgentInfo, bool)
	// Task tells of the Workstream task whose id is target, for task:// links
	// and TASK-n references; nil leaves them without task details.
	Task func(id string) (TaskInfo, bool)
	// WorkstreamRev, optional, returns the Workstream's agent/task revision.
	// LinkColor reads it in MyGo's reactive effect so links rebuild when the
	// state behind their dots changes.
	WorkstreamRev func() uint64
	// Local reports whether the Daemon runs on this computer, where local
	// file and folder links may be opened; nil means the same computer.
	Local func() bool
	// Cwd returns the Session's working directory for relative local links.
	Cwd func() string
	// OpenLocal opens a path with the system's default application; nil uses
	// the platform's opener. Tests inject it to record paths.
	OpenLocal func(path string) error
	// RevealLocal shows a path in the system's file manager; nil uses the
	// platform's revealer. Tests inject it to record paths.
	RevealLocal func(path string) error
	// Own gives each view its own selection and context menu, for text
	// outside the transcript's selectable rows.
	Own bool

	appearance kit.Appearance
	opts       map[MarkdownStyle]*markdown.Options
	images     sync.Map // url → ui.ImageSource
	roomSig    *ui.Signal[mdRoom]

	statMu    sync.Mutex
	statCache map[string]localStatEntry
	// statFn is an optional existence check for tests; nil uses os.Stat.
	statFn func(path string) (exists, isDir bool)
}

const (
	// wideTableMax is how wide, in px of the default text size, a table
	// grows past the reading column at most.
	wideTableMax = 1200
	// wideTableMargin is the room, in px of the default text size, a
	// table past the column keeps from the transcript list's sides,
	// clear of what Env.Overlay draws along them (Droi's TurnRail).
	wideTableMargin = 40
	// tableMinColumn is the narrowest, in ems, a column's text wraps at
	// for its table to fit: narrower, the table scrolls sideways instead.
	tableMinColumn = 10
)

func (m *Markdown) room() *ui.Signal[mdRoom] {
	if m.roomSig == nil {
		m.roomSig = ui.NewSignal(mdRoom{})
	}
	return m.roomSig
}

// SetRoom sets the width the reading column's text takes and how wide a
// table may grow past it, centered on it; a table stays in the column
// while wide is not the larger.
func (m *Markdown) SetRoom(text, wide float32) {
	m.room().Set(mdRoom{textW: text, wideW: wide})
}

// Options are the options of style st for kit k, rebuilt when k's Appearance
// changes (the theme, the font, the text size, the density or the zoom).
func (m *Markdown) Options(k *kit.Kit, st MarkdownStyle) *markdown.Options {
	app := ui.Untrack(k.Appearance)
	if m.opts == nil || m.appearance != app {
		m.appearance = app
		m.opts = map[MarkdownStyle]*markdown.Options{}
	}
	if o := m.opts[st]; o != nil {
		return o
	}
	t := k.T
	color := t.Foreground
	switch {
	case st.Err:
		color = t.DestructiveForeground
	case st.Muted:
		color = t.MutedForeground
	}
	size := st.Size
	if st.Roomy > 0 {
		size = k.Dense(st.Size, st.Roomy)
	}
	math := &inlineMath{font: k.Sans, color: color}
	onLink := m.OnLink
	if onLink == nil && (m.Local != nil || m.OpenLocal != nil || m.RevealLocal != nil || m.Cwd != nil) {
		onLink = m.openLink
	}
	o := &markdown.Options{
		Theme: &markdown.Theme{
			FontSize: k.Px(size), Font: k.Sans, CodeFont: k.Mono,
			Text: color, Strong: color, Code: t.Code,
			Link:       t.Foreground.Mix(t.Tint, 0.55),
			LinkWeight: s.Medium,
		},
		Extensions: mathExtensions,
		InlineMath: math.object,
		OnLink:     onLink,
		CodeLink:   m.CodeLink,
		LinkIcon: func(dest string, size float32) (markdown.InlineObject, bool) {
			return m.linkIcon(k, dest, size)
		},
		LinkColor: func(dest string) (s.Color, bool) {
			return m.linkColor(k, dest)
		},
		Preview: func(dest string) func(tip ui.Element) {
			return m.linkPreview(k, dest)
		},
		LinkMenu:       m.linkMenu,
		LoadImage:      m.Load,
		ShareSelection: !m.Own,
	}
	em := o.Theme.FontSize
	o.Code = map[string]func(b *markdown.CodeBlockView){
		"mermaid": func(b *markdown.CodeBlockView) { m.mermaidBlock(k, b, em) },
	}
	images := m.Load != nil && m.Enlarge != nil
	if images || st.Wide {
		o.Block = func(d *parser.Document, i int) bool {
			switch b := d.Block(i); {
			case st.Wide && b.Kind == parser.Table:
				return m.wideTable(k, d, i, st, o)
			case images && b.Kind == parser.Paragraph && imagesOnly(d.Inlines(i)):
				m.imageRow(k, d.Inlines(i), em, o)
				return true
			}
			return false
		}
	}
	m.opts[st] = o
	return o
}

// wideTable lays out a top-level table wider than the reading column:
// past the column, centered on it, as wide as its columns ask up to the
// room there is. Where they ask for more, its widest columns wrap
// sooner, down to tableMinColumn ems, and beyond that it scrolls
// sideways, faded at the edges that hide more of it.
func (m *Markdown) wideTable(k *kit.Kit, d *parser.Document, i int, st MarkdownStyle, base *markdown.Options) bool {
	b := d.Block(i)
	if b.Parent != 0 {
		return false
	}
	src := tableSource(d, b)
	open := b.Open
	l := measureTable(d, i, base.Theme)
	colCap := k.Px(ColumnWidth) - 2*k.Px(24)
	if cur := m.room().Peek(); cur.textW > 0 && l.width(l.maxCol) <= min(cur.textW, colCap) {
		return false
	}

	type widePlan struct {
		wide bool
		colQ int
		room int
	}
	plan := ui.NewMemo(func() widePlan {
		rm := m.room().Get()
		if rm.textW <= 0 || l.width(l.maxCol) <= rm.textW {
			return widePlan{}
		}
		room := max(rm.textW, rm.wideW)
		col := l.fit(room)
		return widePlan{
			wide: true,
			colQ: int(col * 4),
			room: int(math.Floor(float64(room))),
		}
	})

	ui.DynamicOn(plan.Get, func(p widePlan) {
		if !p.wide {
			o := m.tableOptions(base, open, l.maxCol)
			if open {
				markdown.Stream(src, false, o)
			} else {
				markdown.View(src, o)
			}
			return
		}
		col := float32(p.colQ) / 4
		w := l.width(col)
		rm := m.room().Peek()
		room := max(rm.textW, rm.wideW)
		o := m.tableOptions(base, open, col)
		show := func() {
			if open {
				markdown.Stream(src, false, o)
			} else {
				markdown.View(src, o)
			}
		}
		ui.Column().Style(s.Width(min(w, room)), s.NoShrink(true), s.AlignSelf(s.Center)).Children(func() {
			if w <= room {
				show()
				return
			}
			sc := ui.NewScrollState()
			ui.ScrollView().TrackScroll(sc).Style(
				s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill),
			).Children(func() {
				ui.Column().Style(s.Width(w), s.NoShrink(true)).Children(show)
			})
			bg, fade := k.T.Background, k.Px(32)
			ui.Show(func() bool { return sc.X() > 0 }, func() {
				ui.Box().PassThrough(true).Style(
					s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Width(fade),
					ui.GradientFill(ui.LinearGradient{From: bg, To: bg.Alpha(0), Angle: 90}),
				)
			})
			ui.Show(func() bool { return sc.X() < sc.MaxX() }, func() {
				ui.Box().PassThrough(true).Style(
					s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(0), s.Width(fade),
					ui.GradientFill(ui.LinearGradient{From: bg.Alpha(0), To: bg, Angle: 90}),
				)
			})
		})
	})
	return true
}

// tableSource is table b's source for a view of its own. A table at the
// end of a source stays open, its columns only growing, as while it is
// written: one that is done ends in a blank line, so that its columns
// narrow again when the room does.
func tableSource(d *parser.Document, b *parser.Block) string {
	src := d.Source()
	if b.Open {
		return src[b.Start:b.End]
	}
	end := b.End
	for end < len(src) && end < b.End+2 && src[end] == '\n' {
		end++
	}
	if strings.HasSuffix(src[b.Start:end], "\n\n") {
		return src[b.Start:end]
	}
	return strings.TrimRight(src[b.Start:end], "\n") + "\n\n"
}

func (m *Markdown) tableOptions(base *markdown.Options, open bool, col float32) *markdown.Options {
	th := *base.Theme
	th.TableMaxColumn = col
	o := &markdown.Options{
		Theme:          &th,
		Extensions:     base.Extensions,
		InlineMath:     base.InlineMath,
		OnLink:         base.OnLink,
		CodeLink:       m.CodeLink,
		LinkIcon:       base.LinkIcon,
		LinkColor:      base.LinkColor,
		Preview:        base.Preview,
		LinkMenu:       base.LinkMenu,
		LoadImage:      m.Load,
		ShareSelection: !m.Own,
	}
	if open {
		o.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	}
	return o
}

// tableLayout is how markdown.View lays a table's columns out: the width
// of the widest cell's text in each, and the room around a column's text,
// in DIPs; em is the theme's, and maxCol its TableMaxColumn.
type tableLayout struct {
	text       []float32
	pad        float32
	em, maxCol float32
}

// width is the table's width with its columns' text wrapping at col ems,
// inside its border.
func (l tableLayout) width(col float32) float32 {
	w := float32(2)
	for _, t := range l.text {
		w += min(t, col*l.em) + l.pad
	}
	return w
}

// fit is the widest, in quarter ems, that the columns' text may be for the
// table to fit in room, from maxCol down to tableMinColumn.
func (l tableLayout) fit(room float32) float32 {
	for col := l.maxCol; col > tableMinColumn; col -= 0.25 {
		if l.width(col) <= room {
			return col
		}
	}
	return tableMinColumn
}

// measureTable measures each cell's text in the fonts markdown.View draws
// it with: the header's and strong text bold, code in the code font, with
// the room its background takes past the glyphs.
func measureTable(d *parser.Document, i int, th *markdown.Theme) tableLayout {
	em := th.FontSize
	maxCol, padX, code := th.TableMaxColumn, th.TableCellPadding[0], th.CodeSize
	if maxCol == 0 {
		maxCol = 24
	}
	if padX == 0 {
		padX = 0.6
	}
	if code == 0 {
		code = 0.875
	}
	l := tableLayout{text: make([]float32, len(d.Block(i).Align)), pad: 2*em*padX + 1, em: em, maxCol: maxCol}
	var spans []ui.Span
	for r := i + 1; r < d.Block(i).Next; r = d.Block(r).Next {
		weight := s.Regular
		if d.Block(r).Header {
			weight = s.Semibold
		}
		col := 0
		for cell := r + 1; cell < d.Block(r).Next && col < len(l.text); cell = d.Block(cell).Next {
			spans = spans[:0]
			slack := float32(1)
			in := d.Inlines(cell)
			// strongTo is the end of the strong text the inlines are in: a
			// node's children follow it, up to its Next.
			strongTo := 0
			for j := range in {
				n := &in[j]
				if n.Kind == parser.Strong {
					strongTo = max(strongTo, n.Next)
				}
				wt := weight
				if j < strongTo {
					wt = s.Semibold
				}
				switch n.Kind {
				case parser.Text, parser.HTML, parser.Math, parser.Mention, parser.Reference:
					spans = append(spans, ui.Span{Text: n.Text, Style: s.Of(s.Font(th.Font), s.FontSize(em), s.FontWeight(wt))})
				case parser.Code:
					spans = append(spans, ui.Span{Text: n.Text, Style: s.Of(s.Font(th.CodeFont), s.FontSize(em*code), s.FontWeight(wt))})
					slack += em * 0.3
				case parser.SoftBreak, parser.LineBreak:
					spans = append(spans, ui.Span{Text: " ", Style: s.Of(s.Font(th.Font), s.FontSize(em), s.FontWeight(wt))})
				}
			}
			var tw float32
			if len(spans) > 0 {
				layout := ui.ShapeRichText(spans, s.Attr{}, 0)
				tw = layout.Width
			}
			l.text[col] = max(l.text[col], tw+slack)
			col++
		}
	}
	return l
}

// imageRow shows a paragraph of images alone as markdown.View does, each
// at most as wide as the view, its description until it loads, but each
// one a button that enlarges it.
func (m *Markdown) imageRow(k *kit.Kit, in []parser.Inline, em float32, o *markdown.Options) {
	ui.Row().Style(s.Wrap(true), s.Gap(em*0.5), s.AlignSelf(s.Stretch)).Children(func() {
		for j := 0; j < len(in); j = in[j].Next {
			n := &in[j]
			if n.Kind != parser.Image {
				continue
			}
			alt := parser.PlainText(in[j+1 : n.Next])
			dest, title, pending := n.Dest, n.Title, n.Pending
			m.enlargeableImage(k, dest, alt, title, pending, em, o)
		}
	})
}

func (m *Markdown) enlargeableImage(k *kit.Kit, url, alt, title string, pending bool, em float32, o *markdown.Options) {
	placeholder := func() {
		label := alt
		if label == "" {
			label = l10n.L("Image")
		}
		ui.Row().Role(ui.RoleImage).Label(alt).Style(
			s.Padding(em*0.5, em*0.75), s.Radius(em*0.3), s.Background(k.T.Foreground.Alpha(0.07)),
		).Children(func() {
			ui.Text(label).Style(s.TextColor(k.T.MutedForeground), s.FontSize(em*0.875))
		})
	}
	if pending || url == "" {
		placeholder()
		return
	}
	loaded := ui.NewAsync(func() string { return url }, func(_ context.Context, u string) (*ui.Bitmap, error) {
		if cached, ok := m.images.Load(u); ok {
			bm, _ := cached.(*ui.Bitmap)
			return bm, nil
		}
		src, err := m.Load(u)
		if err != nil {
			m.images.Store(u, (*ui.Bitmap)(nil))
			return nil, nil
		}
		bm, _ := src.(*ui.Bitmap)
		m.images.Store(u, bm)
		if bm != nil && o != nil {
			// Share the decoded bitmap with MyGo's markdown image cache so mixed
			// paragraphs referencing the same URL render without reloading.
			o.SetImage(u, bm)
		}
		return bm, nil
	})
	ui.DynamicOn(func() *ui.Bitmap { return loaded.Get() }, func(bm *ui.Bitmap) {
		if bm == nil {
			placeholder()
			return
		}
		w, h := bm.Size()
		tip := title
		if tip == "" {
			tip = l10n.L("Click to enlarge")
		}
		st := s.Of(s.Cursor(s.CursorPointer), s.Radius(em*0.3), s.MaxWidth(s.Percent(100)))
		if w > 0 && h > 0 {
			st = s.Of(st, s.Height(s.Auto), s.AspectRatio(float32(w)/float32(h)))
		}
		ui.Image(bm).Label(alt).Role(ui.RoleButton).Focusable().Tooltip(tip).Style(st).OnClick(func() {
			m.Enlarge(bm, alt)
		})
	})
}

// imagesOnly reports whether the inlines are images, and the spaces
// between them, alone: the paragraphs markdown.View shows as images.
func imagesOnly(in []parser.Inline) bool {
	n := 0
	for j := 0; j < len(in); j = in[j].Next {
		switch in[j].Kind {
		case parser.Image:
			n++
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(in[j].Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	return n > 0
}

// markdownText mounts Markdown once: as markdown.Stream for a streaming
// reply's entire lifetime (flipping done from false to true when complete),
// or markdown.View for already-complete Markdown.
func markdownText(src func() string, done func() bool, o *markdown.Options, startStreaming bool) *markdown.ViewElement {
	if startStreaming {
		return markdown.Stream(src, done, o)
	}
	return markdown.View(src, o)
}

type replySegItem struct {
	index int
	key   string
	kind  jsonrender.SegmentKind
	html  string
	title string
}

// replyRow mounts a reactive transcript text block ONCE. When no <json-render>
// or <droid-visualization> tag is present, markdown.Stream/View stays mounted
// across all streaming deltas. When tags are present, ui.For keys each segment
// stably so completed visualizations keep their mounted WebView while trailing
// Markdown continues to stream in.
func (v *View) replyRow(slot *rowSlot, style MarkdownStyle) {
	k := v.kit()
	o := v.md.Options(k, style)
	textFn := func() string {
		r := slot.data.Get()
		if r.e == nil || r.block < 0 || r.block >= len(r.e.Blocks) {
			return ""
		}
		return r.e.Blocks[r.block].Text
	}
	doneFn := func() bool { return !slot.data.Get().streaming }
	hasRender := ui.NewMemo(func() bool { return jsonrender.HasRenderTag(textFn()) })
	ui.Show(hasRender, func() {
		segsMemo := ui.NewMemoFunc(func() []jsonrender.Segment {
			return jsonrender.SplitReply(textFn())
		}, nil)
		itemsMemo := ui.NewMemoFunc(func() []replySegItem {
			segs := segsMemo.Get()
			items := make([]replySegItem, len(segs))
			for i, seg := range segs {
				item := replySegItem{index: i, kind: seg.Kind, html: seg.HTML, title: seg.Title}
				switch seg.Kind {
				case jsonrender.Markdown:
					item.key = fmt.Sprintf("md:%d", i)
				case jsonrender.Render:
					item.key = fmt.Sprintf("jr:%d", i)
				case jsonrender.Pending:
					item.key = fmt.Sprintf("pending:%d", i)
				case jsonrender.Visualization:
					item.key = fmt.Sprintf("vis:%d:%s", i, visContentHash(seg.HTML))
				case jsonrender.VisualizationPending:
					item.key = fmt.Sprintf("vis-pending:%d", i)
				}
				items[i] = item
			}
			return items
		}, slices.Equal)
		ui.Column().Style(s.Gap(k.Px(12))).Children(func() {
			ui.For(itemsMemo, func(it replySegItem) string { return it.key }, func(it replySegItem) {
				idx := it.index
				switch it.kind {
				case jsonrender.Markdown:
					segText := func() string {
						segs := segsMemo.Get()
						if idx >= 0 && idx < len(segs) && segs[idx].Kind == jsonrender.Markdown {
							return segs[idx].Text
						}
						return ""
					}
					segDone := func() bool {
						if doneFn() {
							return true
						}
						segs := segsMemo.Get()
						return idx < len(segs)-1
					}
					startStreaming := slot.data.Peek().streaming && idx == len(segsMemo.Peek())-1
					markdownText(segText, segDone, o, startStreaming)
				case jsonrender.Render:
					ui.DynamicOn(func() *jsonrender.Spec {
						segs := segsMemo.Get()
						if idx >= 0 && idx < len(segs) && segs[idx].Kind == jsonrender.Render {
							return segs[idx].Spec
						}
						return nil
					}, func(spec *jsonrender.Spec) {
						if spec != nil {
							renderTree(k, spec)
						}
					})
				case jsonrender.Pending:
					k.Text(l10n.L("Rendering…"), 13, 19.5).Style(s.TextColor(k.T.MutedForeground))
				case jsonrender.Visualization:
					v.visualizationBlock(it.html, it.title)
				case jsonrender.VisualizationPending:
					visualizationPending(k, func() string {
						segs := segsMemo.Get()
						if idx >= 0 && idx < len(segs) && segs[idx].Kind == jsonrender.VisualizationPending {
							return segs[idx].Title
						}
						return ""
					})
				}
			})
		})
	}, func() {
		markdownText(textFn, doneFn, o, slot.data.Peek().streaming)
	})
}

// reply draws a static text block (Markdown with optional json-render and
// droid-visualization blocks).
func (v *View) reply(text string, style MarkdownStyle) {
	k := v.kit()
	o := v.md.Options(k, style)
	if !jsonrender.HasRenderTag(text) {
		markdown.View(text, o)
		return
	}
	v.replySegments(text, o, false)
}

func (v *View) replySegments(text string, o *markdown.Options, streaming bool) {
	k := v.kit()
	segs := jsonrender.SplitReply(text)
	ui.Column().Style(s.Gap(k.Px(12))).Children(func() {
		for i, seg := range segs {
			switch seg.Kind {
			case jsonrender.Markdown:
				if streaming && i == len(segs)-1 {
					markdown.Stream(seg.Text, false, o)
				} else {
					markdown.View(seg.Text, o)
				}
			case jsonrender.Render:
				renderTree(k, seg.Spec)
			case jsonrender.Pending:
				k.Text(l10n.L("Rendering…"), 13, 19.5).Style(s.TextColor(k.T.MutedForeground))
			case jsonrender.Visualization:
				v.visualizationBlock(seg.HTML, seg.Title)
			case jsonrender.VisualizationPending:
				title := seg.Title
				visualizationPending(k, func() string { return title })
			}
		}
	})
}

var errNotLocalImage = errors.New("not an image on the computer")

// loadImage reads an image a reply names by its path on the computer
// through the Daemon, so a reply's screenshot shows over any connection
// to it. Other images stay their descriptions.
func (v *View) loadImage(url string) (ui.ImageSource, error) {
	if v.env.LoadImage != nil {
		if src, err := v.env.LoadImage(url); err == nil && src != nil {
			return src, nil
		}
	}
	path := attachments.LocalImagePath(url)
	ctl := v.env.Controller
	if path == "" || ctl == nil {
		return nil, errNotLocalImage
	}
	cl, err := ctl.Client()
	if err != nil {
		return nil, err
	}
	f, err := cl.GetWorkspaceFileContent(v.env.Ctx, protocol.GetWorkspaceFileContentParams{
		SessionID: v.id,
		FilePath:  path,
		Encoding:  protocol.GetWorkspaceFileContentParamsEncodingBase64,
	})
	if err != nil {
		return nil, err
	}
	if f.Encoding != protocol.GetWorkspaceFileContentParamsEncodingBase64 || !strings.HasPrefix(f.MimeType, "image/") {
		return nil, errNotLocalImage
	}
	data, err := base64.StdEncoding.DecodeString(f.Content)
	if err != nil {
		return nil, err
	}
	bm, err := ui.DecodeBitmap(data)
	if err != nil {
		return nil, err
	}
	return bm, nil
}
