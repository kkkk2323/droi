package sessionview

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

const diffWhitespaceOnlySample = "```diff file=notes.txt\n" +
	"diff --git a/notes.txt b/notes.txt\n" +
	"--- a/notes.txt\n" +
	"+++ b/notes.txt\n" +
	"@@ -1,3 +1,3 @@\n" +
	" line one\n" +
	"-\told value\n" +
	"+  old value\n" +
	" line three\n" +
	"```"

const diffMixedWhitespaceSample = "```diff file=src/app.go\n" +
	"diff --git a/src/app.go b/src/app.go\n" +
	"--- a/src/app.go\n" +
	"+++ b/src/app.go\n" +
	"@@ -1,4 +1,4 @@\n" +
	" func main() {\n" +
	"-\treturn oldValue\n" +
	"+  return oldValue\n" +
	"-\treturn 1\n" +
	"+\treturn 2\n" +
	" }\n" +
	"```"

func TestIgnoreWhitespacePatch(t *testing.T) {
	patch := editor.FilePatch{Hunks: []editor.PatchHunk{{
		OldStart: 1, OldLines: 3, NewStart: 1, NewLines: 3,
		Lines: []string{" keep", "-\told value", "+  old value", " tail"},
	}}}
	got, changes := diffIgnoreWhitespacePatch(patch)
	if changes {
		t.Fatalf("whitespace-only patch still reports changes: %+v", got.Hunks[0].Lines)
	}
	want := []string{" keep", "   old value", " tail"}
	if strings.Join(got.Hunks[0].Lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("filtered lines = %q, want %q", got.Hunks[0].Lines, want)
	}
	if patch.Hunks[0].Lines[1] != "-\told value" || patch.Hunks[0].Lines[2] != "+  old value" {
		t.Fatal("filter mutated the original patch")
	}

	mixed := editor.FilePatch{Hunks: []editor.PatchHunk{{
		OldStart: 1, OldLines: 4, NewStart: 1, NewLines: 4,
		Lines: []string{" func main() {", "-\treturn oldValue", "+  return oldValue", "-\treturn 1", "+\treturn 2", " }"},
	}}}
	got, changes = diffIgnoreWhitespacePatch(mixed)
	if !changes {
		t.Fatal("mixed patch lost its real change")
	}
	want = []string{" func main() {", "   return oldValue", "-\treturn 1", "+\treturn 2", " }"}
	if strings.Join(got.Hunks[0].Lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("mixed filtered lines = %q, want %q", got.Hunks[0].Lines, want)
	}

	// A newline-at-EOF marker difference is not whitespace-only.
	markers := editor.FilePatch{Hunks: []editor.PatchHunk{{
		OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1,
		Lines: []string{"-old", `\ No newline at end of file`, "+old"},
	}}}
	got, changes = diffIgnoreWhitespacePatch(markers)
	if !changes || len(got.Hunks[0].Lines) != 3 {
		t.Fatalf("marker mismatch was hidden: changes=%v lines=%q", changes, got.Hunks[0].Lines)
	}
}

func TestDiffIgnoreWhitespaceEmptyStateAndOriginalPatch(t *testing.T) {
	withLanguage(t, "en", "en-US")
	src := ui.NewSignal(diffWhitespaceOnlySample)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 420)
	if tt.Checked("Ignore whitespace") {
		t.Fatal("ignore whitespace starts on")
	}
	if tt.HasText("No changes after ignoring whitespace") || tt.HasText("Whitespace-only changes are hidden. Line counts and copied patch still use the original diff.") {
		t.Fatalf("off state shows ignore-whitespace copy: %q", tt.Texts())
	}
	if !tt.HasText("+1") || !tt.HasText("−1") {
		t.Fatalf("original counts missing: %q", tt.Texts())
	}
	info, ok := tt.AccessByRole(ui.RoleToggleButton, "Ignore whitespace")
	if !ok || info.Checked || info.Description != "Ignore whitespace changes" {
		t.Fatalf("toggle accessibility = %+v, ok=%v", info, ok)
	}
	if err := tt.Click("Ignore whitespace"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	info, ok = tt.AccessByRole(ui.RoleToggleButton, "Ignore whitespace")
	if !ok || !info.Checked {
		t.Fatalf("toggle not pressed after click: %+v, ok=%v", info, ok)
	}
	if !tt.HasText("No changes after ignoring whitespace") {
		t.Fatalf("missing explicit empty state: %q", tt.Texts())
	}
	if !tt.HasText("Whitespace-only changes are hidden. Line counts and copied patch still use the original diff.") {
		t.Fatalf("missing explanatory note: %q", tt.Texts())
	}
	if !tt.HasText("+1") || !tt.HasText("−1") {
		t.Fatalf("counts changed with ignore whitespace: %q", tt.Texts())
	}
	if err := tt.Click("Copy patch"); err != nil {
		t.Fatal(err)
	}
	got := tt.Clipboard()
	if !strings.Contains(got, "-\told value") || !strings.Contains(got, "+  old value") {
		t.Fatalf("copied patch changed with ignore whitespace: %q", got)
	}
	// Keyboard toggles it back off and the original diff returns.
	if err := tt.Focus("Ignore whitespace"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if tt.Checked("Ignore whitespace") {
		t.Fatal("Enter did not toggle ignore whitespace off")
	}
	if tt.HasText("No changes after ignoring whitespace") || tt.HasText("Whitespace-only changes are hidden. Line counts and copied patch still use the original diff.") {
		t.Fatalf("off state kept ignore-whitespace copy: %q", tt.Texts())
	}
	if err := tt.Focus("Ignore whitespace"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	tt.Frame()
	if !tt.Checked("Ignore whitespace") {
		t.Fatal("Space did not toggle ignore whitespace on")
	}
}

func TestDiffIgnoreWhitespaceIsPerCardAndSurvivesStreaming(t *testing.T) {
	withLanguage(t, "en", "en-US")
	both := diffMixedWhitespaceSample + "\n\n" + diffWhitespaceOnlySample
	src := ui.NewSignal(both)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 900)
	toggles := 0
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleToggleButton && a.Name == "Ignore whitespace" {
			toggles++
		}
	}
	if toggles != 2 {
		t.Fatalf("toggle buttons = %d, want 2: %+v", toggles, tt.AccessAll())
	}
	// Click the first card's toggle only.
	var first ui.AccessInfo
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleToggleButton && a.Name == "Ignore whitespace" {
			first = a
			break
		}
	}
	tt.ClickAt(first.Bounds.Center())
	tt.Frame()
	tt.Frame()
	checked := 0
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleToggleButton && a.Name == "Ignore whitespace" && a.Checked {
			checked++
		}
	}
	if checked != 1 {
		t.Fatalf("checked toggles = %d, want 1", checked)
	}
	note := "Whitespace-only changes are hidden. Line counts and copied patch still use the original diff."
	count := 0
	for _, text := range tt.Texts() {
		if text == note {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("note shown %d times, want 1: %q", count, tt.Texts())
	}
	// Streaming the first card keeps its toggle on.
	src.Set(both + "\n\n```diff file=extra.txt\n--- a/extra.txt\n+++ b/extra.txt\n@@ -1 +1 @@\n-a\n+b\n```")
	tt.Frame()
	tt.Frame()
	checked = 0
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleToggleButton && a.Name == "Ignore whitespace" && a.Checked {
			checked++
		}
	}
	if checked != 1 {
		t.Fatalf("checked toggles after streaming = %d, want 1", checked)
	}
}

func TestDiffIgnoreWhitespaceRefreshesContextOnlyHunk(t *testing.T) {
	withLanguage(t, "en", "en-US")
	const sample = "```diff file=notes.txt\n" +
		"diff --git a/notes.txt b/notes.txt\n" +
		"--- a/notes.txt\n" +
		"+++ b/notes.txt\n" +
		"@@ -1,1 +1,1 @@\n" +
		" same\n" +
		"```"
	src := ui.NewSignal(sample)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 420)
	if !tt.HasText("No textual changes") {
		t.Fatalf("missing initial empty state: %q", tt.Texts())
	}
	if err := tt.Click("Ignore whitespace"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("No changes after ignoring whitespace") {
		t.Fatalf("empty state did not refresh after toggle: %q", tt.Texts())
	}
	if err := tt.Click("Ignore whitespace"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("No textual changes") || tt.HasText("No changes after ignoring whitespace") {
		t.Fatalf("empty state did not refresh after toggling off: %q", tt.Texts())
	}
}

type diffAccessLine struct {
	role       ui.AccessRole
	text, line string
}

// diffSideLines returns the lines of a split diff side as assistive
// technology reads them, with their line numbers.
func diffSideLines(tt *ui.Tester, side string) []diffAccessLine {
	var lines []diffAccessLine
	in := false
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleTextField {
			in = a.Name == side
			continue
		}
		if !in {
			continue
		}
		switch a.Role {
		case ui.RoleText, ui.RoleInsertion, ui.RoleDeletion:
			if strings.HasPrefix(a.Description, "Line ") || strings.HasPrefix(a.Description, "Old line ") {
				lines = append(lines, diffAccessLine{a.Role, strings.TrimSpace(a.Name), a.Description})
				continue
			}
		}
		in = false
	}
	return lines
}

func TestDiffIgnoreWhitespaceSplitLayout(t *testing.T) {
	withLanguage(t, "en", "en-US")
	src := ui.NewSignal(diffMixedWhitespaceSample)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 980, 560)
	if err := tt.Click("Split"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	beforeOld := diffSideLines(tt, "Old text")
	beforeNew := diffSideLines(tt, "New text")
	if len(beforeOld) != 4 || len(beforeNew) != 4 {
		t.Fatalf("split lines before toggle: old=%+v new=%+v", beforeOld, beforeNew)
	}
	if beforeOld[1].role != ui.RoleDeletion || beforeOld[1].line != "Line 2" ||
		beforeNew[1].role != ui.RoleInsertion || beforeNew[1].line != "Line 2" {
		t.Fatalf("whitespace-only split lines before toggle: old=%+v new=%+v", beforeOld, beforeNew)
	}
	if err := tt.Click("Ignore whitespace"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	// The whitespace-only pair becomes context while the real change stays,
	// with the original line numbers.
	oldLines := diffSideLines(tt, "Old text")
	newLines := diffSideLines(tt, "New text")
	wantOld := []diffAccessLine{
		{ui.RoleText, "func main() {", "Line 1"},
		{ui.RoleText, "return oldValue", "Line 2"},
		{ui.RoleDeletion, "return 1", "Line 3"},
		{ui.RoleText, "}", "Line 4"},
	}
	wantNew := []diffAccessLine{
		{ui.RoleText, "func main() {", "Line 1"},
		{ui.RoleText, "return oldValue", "Line 2"},
		{ui.RoleInsertion, "return 2", "Line 3"},
		{ui.RoleText, "}", "Line 4"},
	}
	if !slices.Equal(oldLines, wantOld) {
		t.Fatalf("split old lines after toggle = %+v, want %+v", oldLines, wantOld)
	}
	if !slices.Equal(newLines, wantNew) {
		t.Fatalf("split new lines after toggle = %+v, want %+v", newLines, wantNew)
	}
	if !tt.HasText("Unified") {
		t.Fatalf("split layout did not survive the toggle: %q", tt.Texts())
	}
}

func TestDiffIgnoreWhitespaceChineseCopy(t *testing.T) {
	withLanguage(t, "zh-Hans", "")
	src := ui.NewSignal(diffWhitespaceOnlySample)
	streaming := ui.NewSignal(false)
	tt := renderUIBlockReactive(t, theme.Light, src, streaming, 900, 420)
	if err := tt.Click("忽略空格"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("忽略空格后没有变更") {
		t.Fatalf("missing Chinese empty state: %q", tt.Texts())
	}
	if !tt.HasText("仅空格的改动已隐藏。增减行数和复制的补丁仍以原始差异为准。") {
		t.Fatalf("missing Chinese note: %q", tt.Texts())
	}
	if info, ok := tt.AccessByRole(ui.RoleToggleButton, "忽略空格"); !ok || info.Description != "忽略空格改动" || !info.Checked {
		t.Fatalf("Chinese toggle accessibility = %+v, ok=%v", info, ok)
	}
}
