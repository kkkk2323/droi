package sessionview

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/mdblocks"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// diffBlock mounts a diff code block: a placeholder while a stream is still
// its first bytes, a native DiffView card once unified diff structure is
// present, and a plain code block for text that is not a diff.
func (m *Markdown) diffBlock(k *kit.Kit, b *markdown.CodeBlockView) {
	info := b.Info
	dataMemo := ui.NewMemoFunc(func() mdblocks.DiffData {
		return mdblocks.ParseDiff(info, b.Code())
	}, mdblocks.EqualDiff)
	stateMemo := ui.NewMemo(func() int {
		d := dataMemo.Get()
		if d.Recognized {
			return 2
		}
		if strings.TrimSpace(b.Code()) == "" || b.Open() {
			return 0
		}
		return 1
	})
	lang := mdblocks.MetaString(mdblocks.ParseMeta(info), "lang", "")
	ui.DynamicOn(stateMemo.Get, func(st int) {
		switch st {
		case 0:
			diffPlaceholder(k, b)
		case 1:
			markdown.DefaultCodeBlock(b)
		case 2:
			m.diffCard(k, dataMemo, b, lang)
		}
	})
}

func diffPlaceholder(k *kit.Kit, b *markdown.CodeBlockView) {
	t := k.T
	meta := mdblocks.ParseMeta(b.Info)
	name := mdblocks.MetaString(meta, "file", "")
	if name == "" {
		name = mdblocks.MetaString(meta, "title", "")
	}
	if name == "" {
		name = l10n.L("Diff")
	}
	card := ui.Column().Role(ui.RoleGroup).Label(l10n.L("Diff")).Style(
		theme.Surface(t.Card, t.Border, k.Px(10)), s.Overflow(s.Clip), s.MinWidth(0), s.AlignSelf(s.Stretch),
	)
	card.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(6)), s.Padding(k.Px(8), k.Px(10))).Children(func() {
			k.Icon("file-text", 14, t.MutedForeground)
			k.Text(name, 13, 18).Style(s.FontWeight(s.Semibold), s.TextColor(t.Foreground), s.MinWidth(0))
		})
		ui.Box().Style(theme.Hairline(t.Border))
		ui.Column().Style(s.Padding(k.Px(12)), s.Gap(k.Px(7))).Children(func() {
			for i, w := range []float32{220, 300, 170} {
				_ = i
				ui.Box().Style(
					s.Height(k.Px(6)), s.Width(s.Fill), s.MaxWidth(k.Px(w)),
					s.Radius(k.Px(3)), s.Background(t.Muted),
				)
			}
			kit.TextOf(k, func() string {
				if b.Open() {
					return l10n.L("Loading diff…")
				}
				return l10n.L("No diff")
			}, 11, 16).Style(s.TextColor(t.MutedForeground))
		})
	})
}

func (m *Markdown) diffCard(k *kit.Kit, dataMemo *ui.Memo[mdblocks.DiffData], b *markdown.CodeBlockView, lang string) {
	t := k.T
	c := ui.Current()
	layout := ui.NewSignal(0)
	ignoreWhitespace := ui.NewSignal(false)
	narrow := ui.NewSignal(false)
	effectiveLayout := ui.NewMemo(func() int {
		if narrow.Get() {
			return 0
		}
		return layout.Get()
	})
	collapsedFiles := ui.NewSignalFunc(map[int]bool{}, maps.Equal)
	root := ui.Column().Role(ui.RoleGroup).Label(l10n.L("Diff")).Style(
		theme.Surface(t.Card, t.Border, k.Px(10)), s.Overflow(s.Clip), s.MinWidth(0), s.AlignSelf(s.Stretch),
	)
	root.Draw(func(_ *ui.Painter, r ui.Rect) {
		isNarrow := r.W > 0 && r.W < k.Px(620)
		if isNarrow != narrow.Peek() {
			c.Post(func() { narrow.Set(isNarrow) })
		}
	})
	root.Children(func() {
		diffHeader(k, dataMemo, layout, narrow, ignoreWhitespace, func() {
			c.WriteClipboard(b.Code())
			c.Toast(l10n.L("Copied patch"))
		})
		ui.Show(ignoreWhitespace.Get, func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, k.Px(10), k.Px(6), k.Px(10))).Children(func() {
				kit.TextOf(k, func() string {
					return l10n.L("Whitespace-only changes are hidden. Line counts and copied patch still use the original diff.")
				}, 11, 16).Style(s.TextColor(t.MutedForeground))
			})
		})
		ui.Box().Style(theme.Hairline(t.Border))
		filesMemo := ui.NewMemoFunc(func() []mdblocks.DiffFile {
			return dataMemo.Get().Files
		}, func(a, b []mdblocks.DiffFile) bool {
			if len(a) != len(b) {
				return false
			}
			for i := range a {
				if a[i].Key != b[i].Key || a[i].Index != b[i].Index {
					return false
				}
			}
			return true
		})
		// Slots depend only on how many files there are, so appending hunks
		// never remakes a file section or loses its fold state.
		slotsMemo := ui.NewMemoFunc(func() []diffFileSlot {
			files := dataMemo.Get().Files
			slots := make([]diffFileSlot, len(files))
			for i := range files {
				slots[i] = diffFileSlot{Index: i}
			}
			return slots
		}, slices.Equal)
		ui.Show(func() bool { return len(filesMemo.Get()) == 0 }, func() {
			diffEmptyBody(k, nil, nil)
		})
		ui.For(slotsMemo, func(sl diffFileSlot) string { return strconv.Itoa(sl.Index) }, func(sl diffFileSlot) {
			idx := sl.Index
			fileAt := func() mdblocks.DiffFile {
				files := dataMemo.Get().Files
				if idx >= 0 && idx < len(files) {
					return files[idx]
				}
				return mdblocks.DiffFile{Index: idx}
			}
			diffFileSection(k, filesMemo, idx, fileAt, effectiveLayout, ignoreWhitespace, lang, collapsedFiles)
		})
	})
}

// diffFileSlot is the stable ui.For item of a diff file: only its index,
// never its changing hunks, so streaming updates keep the section mounted.
type diffFileSlot struct{ Index int }

func diffHeader(k *kit.Kit, dataMemo *ui.Memo[mdblocks.DiffData], layout *ui.Signal[int], narrow *ui.Signal[bool], ignoreWhitespace *ui.Signal[bool], copyPatch func()) {
	t := k.T
	row := ui.Row().Style(s.Align(s.Center), s.Gap(k.Px(8)), s.Padding(k.Px(8), k.Px(10)), s.Wrap(true), s.MinWidth(0))
	row.Children(func() {
		k.Icon("file-text", 14, t.MutedForeground)
		kit.TextOf(k, func() string {
			d := dataMemo.Get()
			if len(d.Files) == 1 {
				if n := d.Files[0].DisplayName(); n != "" {
					return n
				}
			}
			if d.Title != "" {
				return d.Title
			}
			return l10n.L("Diff")
		}, 13, 18).Style(s.FontWeight(s.Semibold), s.TextColor(t.Foreground), s.MinWidth(0))
		ui.Show(func() bool {
			d := dataMemo.Get()
			return len(d.Files) == 1 && d.Title != "" && d.Title != d.Files[0].DisplayName()
		}, func() {
			kit.TextOf(k, func() string { return dataMemo.Get().Title }, 12, 18).Style(s.TextColor(t.MutedForeground), s.MinWidth(0))
		})
		kit.TextOf(k, func() string { return fmt.Sprintf("+%d", dataMemo.Get().Added) }, 11, 16).Style(
			s.TextColor(t.AddedForeground), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.NoShrink(true),
		)
		kit.TextOf(k, func() string { return fmt.Sprintf("−%d", dataMemo.Get().Deleted) }, 11, 16).Style(
			s.TextColor(t.RemovedForeground), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.NoShrink(true),
		)
		ui.Spacer()
		ui.Show(func() bool { return !narrow.Get() }, func() {
			seg := ui.Segmented(layout, l10n.L("Unified"), l10n.L("Split"))
			seg.Label(l10n.L("Diff layout")).Style(
				s.Height(k.Px(24)), s.Padding(k.Px(2)), s.Radius(k.Px(6)), s.NoShrink(true),
			)
			for i := 0; i < 2; i++ {
				seg.Choice(i).Style(s.Padding(k.Px(2), k.Px(8)), s.Radius(k.Px(4)), s.FontSize(k.Px(11)))
			}
		})
		ignoreBtn := ui.ButtonBase().Role(ui.RoleToggleButton).
			Label(l10n.L("Ignore whitespace")).
			Tooltip(l10n.L("Ignore whitespace changes")).
			Checked(ignoreWhitespace.Get).
			OnClick(func() { ignoreWhitespace.Set(!ignoreWhitespace.Peek()) })
		ignoreBtn.Style(
			s.Width(k.Px(24)), s.Height(k.Px(24)), s.Radius(k.Px(6)),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(t.Muted)), s.NoShrink(true),
			s.When(ignoreWhitespace.Get, s.Background(t.Accent), s.TextColor(t.AccentForeground)),
		)
		ignoreBtn.Children(func() { k.Icon("space", 14, s.Color{}) })
		btn := ui.ButtonBase().Role(ui.RoleButton).Label(l10n.L("Copy patch")).Tooltip(l10n.L("Copy patch")).OnClick(copyPatch)
		btn.Style(
			s.Width(k.Px(24)), s.Height(k.Px(24)), s.Radius(k.Px(6)),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(t.Muted)), s.NoShrink(true),
		)
		btn.Children(func() { k.Icon("copy", 14, t.MutedForeground) })
	})
}

func diffEmptyBody(k *kit.Kit, file func() mdblocks.DiffFile, ignoredWhitespace func() bool) {
	t := k.T
	ui.Row().Style(s.Padding(k.Px(10), k.Px(12))).Children(func() {
		kit.TextOf(k, func() string {
			if file != nil && file().Binary {
				return l10n.L("Binary file")
			}
			if ignoredWhitespace != nil && ignoredWhitespace() && file != nil && len(file().Hunks) > 0 {
				return l10n.L("No changes after ignoring whitespace")
			}
			return l10n.L("No textual changes")
		}, 12, 18).Style(s.TextColor(t.MutedForeground))
	})
}

type diffFilePatch struct {
	key     string
	patch   editor.FilePatch
	changes bool
}

func filterDiffFile(f mdblocks.DiffFile, ignoreWhitespace bool) diffFilePatch {
	base := toEditorPatch(f)
	key := f.Key + "\x00" + strconv.FormatBool(ignoreWhitespace)
	if !ignoreWhitespace {
		changes := false
		for _, h := range base.Hunks {
			for _, l := range h.Lines {
				if len(l) > 0 && (l[0] == '-' || l[0] == '+') {
					changes = true
					break
				}
			}
			if changes {
				break
			}
		}
		return diffFilePatch{key: key, patch: base, changes: changes}
	}
	patch, changes := diffIgnoreWhitespacePatch(base)
	return diffFilePatch{key: key, patch: patch, changes: changes}
}

func diffFileSection(k *kit.Kit, filesMemo *ui.Memo[[]mdblocks.DiffFile], idx int, fileAt func() mdblocks.DiffFile, effectiveLayout *ui.Memo[int], ignoreWhitespace *ui.Signal[bool], lang string, collapsedFiles *ui.Signal[map[int]bool]) {
	t := k.T
	isCollapsed := func() bool {
		return collapsedFiles.Get()[idx]
	}
	setCollapsed := func(c bool) {
		next := maps.Clone(collapsedFiles.Peek())
		if next == nil {
			next = map[int]bool{}
		}
		if c {
			next[idx] = true
		} else {
			delete(next, idx)
		}
		collapsedFiles.Set(next)
	}
	state := &editor.DiffState{
		Layout:          editor.DiffUnified,
		FitContent:      true,
		ExpandUnchanged: true,
		Wrap:            true,
		NoScrollbars:    true,
		Font:            editor.Font{Family: k.Mono, Size: k.Px(12)},
		LineHeight:      1.5,
		TabSize:         4,
		Theme:           diffEditorTheme(k),
	}
	patchMemo := ui.NewMemoFunc(func() diffFilePatch {
		return filterDiffFile(fileAt(), ignoreWhitespace.Get())
	}, func(a, b diffFilePatch) bool { return a.key == b.key })
	ui.Watch(func() string { return patchMemo.Get().key }, func(_, _ string) {
		f := fileAt()
		if f.Key == "" {
			return
		}
		state.SetPatch(patchMemo.Get().patch)
		if l := diffLanguage(lang, f); l != nil {
			state.Old.SetLanguage(l)
			state.New.SetLanguage(l)
		}
	})
	ui.Show(func() bool { return len(filesMemo.Get()) > 1 }, func() {
		sub := ui.ButtonBase().Role(ui.RoleButton).Label(func() string {
			return l10n.L("Toggle %s", fileAt().DisplayName())
		}).Expanded(func() bool { return !isCollapsed() }).OnClick(func() {
			setCollapsed(!isCollapsed())
		})
		sub.Style(
			s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(k.Px(6)),
			s.Padding(k.Px(6), k.Px(10)), s.Background(s.Transparent),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(t.Muted)),
			s.Width(s.Fill), s.MinWidth(0),
		)
		if idx > 0 {
			sub.Style(s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border))
		}
		sub.Children(func() {
			ui.DynamicOn(isCollapsed, func(c bool) {
				name := "chevron-down"
				if c {
					name = "chevron-right"
				}
				k.Icon(name, 12, t.MutedForeground)
			})
			kit.TextOf(k, func() string { return fileAt().DisplayName() }, 12, 18).Style(
				s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.MinWidth(0),
			)
			kit.TextOf(k, func() string { return fmt.Sprintf("+%d", fileAt().Added) }, 11, 16).Style(
				s.TextColor(t.AddedForeground), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.NoShrink(true),
			)
			kit.TextOf(k, func() string { return fmt.Sprintf("−%d", fileAt().Deleted) }, 11, 16).Style(
				s.TextColor(t.RemovedForeground), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.NoShrink(true),
			)
			ui.Spacer()
		})
	})
	ui.Show(func() bool { return !isCollapsed() }, func() {
		ui.Show(func() bool { return patchMemo.Get().changes }, func() {
			ui.DynamicOn(effectiveLayout.Get, func(layout int) {
				if layout == 0 {
					state.Layout = editor.DiffUnified
				} else {
					state.Layout = editor.DiffSplit
				}
				editor.DiffView(state).Style(s.Width(s.Fill), s.Background(t.Card), s.MinWidth(0))
			})
		}, func() {
			diffEmptyBody(k, fileAt, ignoreWhitespace.Get)
		})
	})
}

// diffLanguage picks the syntax language: the lang meta when given, else
// the file name's extension.
func diffLanguage(kind string, f mdblocks.DiffFile) *editor.Language {
	if kind != "" {
		if l := editor.LanguageNamed(kind); l != nil {
			return l
		}
		if l := editor.LanguageFor(kind); l != nil {
			return l
		}
	}
	name := f.NewName
	if name == "" {
		name = f.OldName
	}
	if name == "" {
		name = f.FallbackName
	}
	if name == "" {
		return nil
	}
	return editor.LanguageFor(name)
}

func toEditorPatch(f mdblocks.DiffFile) editor.FilePatch {
	fp := editor.FilePatch{
		OldName: f.OldName, NewName: f.NewName,
		OldMode: f.OldMode, NewMode: f.NewMode,
		Binary: f.Binary,
	}
	for _, h := range f.Hunks {
		lines := make([]string, len(h.Lines))
		copy(lines, h.Lines)
		fp.Hunks = append(fp.Hunks, editor.PatchHunk{
			OldStart: h.OldStart, OldLines: h.OldLines,
			NewStart: h.NewStart, NewLines: h.NewLines,
			Section: h.Section, Lines: lines,
		})
	}
	return fp
}

func diffEditorTheme(k *kit.Kit) *editor.Theme {
	t := k.T
	th := editor.DefaultTheme(k.UITheme(nil))
	th.Background = t.Card
	th.Text = t.Foreground
	th.LineNumber = t.MutedForeground.Alpha(0.8)
	th.Added = t.Added
	th.Deleted = t.Removed
	th.Modified = t.Tint
	return th
}
