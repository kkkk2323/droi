package jsonrender

import (
	"reflect"
	"strings"
	"testing"
)

const table = `{"root":"t","elements":{"t":{"type":"Table","props":{"columns":[{"header":"A","key":"a"}],"rows":[{"a":"1"}]},"children":[]}}}`

func kinds(segments []Segment) []SegmentKind {
	out := []SegmentKind{}
	for _, s := range segments {
		out = append(out, s.Kind)
	}
	return out
}

func TestSplitReply(t *testing.T) {
	t.Run("a reply without the tag is one Markdown segment", func(t *testing.T) {
		want := []Segment{{Kind: Markdown, Text: "Just **text**"}}
		if got := SplitReply("Just **text**"); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("the tag on its own line splits the reply around a drawn tree", func(t *testing.T) {
		segments := SplitReply("Before\n\n<json-render>" + table + "</json-render>\n\nAfter")
		if !reflect.DeepEqual(kinds(segments), []SegmentKind{Markdown, Render, Markdown}) {
			t.Fatalf("kinds = %v", kinds(segments))
		}
		if segments[0].Text != "Before\n" || segments[2].Text != "\nAfter" {
			t.Errorf("text = %q, %q", segments[0].Text, segments[2].Text)
		}
		if spec := segments[1].Spec; spec.Root != "t" || spec.Elements["t"].Type != "Table" {
			t.Errorf("spec = %+v", spec)
		}
	})

	t.Run("a tag mid-line and one spanning lines both split", func(t *testing.T) {
		got := kinds(SplitReply("See <json-render>" + table + "</json-render> below"))
		if !reflect.DeepEqual(got, []SegmentKind{Markdown, Render, Markdown}) {
			t.Errorf("mid-line: %v", got)
		}
		got = kinds(SplitReply("<json-render>\n" + table + "\n</json-render>"))
		if !reflect.DeepEqual(got, []SegmentKind{Render}) {
			t.Errorf("spanning: %v", got)
		}
	})

	t.Run("a tag inside a code fence is text about the format", func(t *testing.T) {
		text := "```html\n<json-render>{}</json-render>\n```"
		if got := SplitReply(text); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: text}}) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("a tag inside an inline code span is text about the format", func(t *testing.T) {
		text := "Script 显示和 `<json-render>` 渲染都做完了。\n\nMore"
		if got := SplitReply(text); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: text}}) {
			t.Errorf("got %+v", got)
		}
		got := kinds(SplitReply("``<json-render>`` then <json-render>" + table + "</json-render>"))
		if !reflect.DeepEqual(got, []SegmentKind{Markdown, Render}) {
			t.Errorf("double backticks: %v", got)
		}
	})

	t.Run("a tag still open is pending; JSON that does not parse is shown as code", func(t *testing.T) {
		segments := SplitReply("Here:\n<json-render>{\"root\":")
		if last := segments[len(segments)-1]; last.Kind != Pending || last.Raw != `{"root":` {
			t.Errorf("last = %+v", last)
		}
		want := []Segment{{Kind: Markdown, Text: "```json\n{oops}\n```"}}
		if got := SplitReply("<json-render>{oops}</json-render>"); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
	})
}

func TestParseSpec(t *testing.T) {
	t.Run("fills in missing props and children, drops elements without a type", func(t *testing.T) {
		got := ParseSpec(`{"root":"a","elements":{"a":{"type":"Text"},"b":{"props":{}}}}`)
		want := &Spec{Root: "a", Elements: map[string]Element{"a": {Type: "Text", Props: map[string]any{}, Children: []string{}}}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("a root that is not among the elements draws nothing", func(t *testing.T) {
		if ParseSpec(`{"root":"x","elements":{}}`) != nil || ParseSpec("[]") != nil {
			t.Error("expected nil")
		}
	})
}

func TestChildrenOf(t *testing.T) {
	spec := ParseSpec(`{"root":"a","elements":{"a":{"type":"Box","children":["b","zz","a"]},"b":{"type":"Text"}}}`)
	if got := ChildrenOf(spec, "a", map[string]bool{"a": true}); !reflect.DeepEqual(got, []string{"b"}) {
		t.Errorf("got %v", got)
	}
}

func TestToneOf(t *testing.T) {
	for in, want := range map[string]Tone{"green": ToneSuccess, "Warning": ToneWarning, "red": ToneError, "magenta": ToneDefault} {
		if got := ToneOf(in); got != want {
			t.Errorf("ToneOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPropReaders(t *testing.T) {
	props := map[string]any{"s": "x", "n": 2.5, "ns": " 4 ", "b": true, "list": []any{"a", 1.0, true}, "obj": map[string]any{"k": 1.0}}
	if Str(props, "n") != "2.5" || Str(props, "b") != "true" || Str(props, "missing") != "" {
		t.Error("Str")
	}
	if n, ok := Num(props, "ns"); !ok || n != 4 {
		t.Error("Num of a numeric string")
	}
	if _, ok := Num(props, "s"); ok {
		t.Error("Num of text")
	}
	if got := Strings(props, "list"); !reflect.DeepEqual(got, []string{"a", "1"}) {
		t.Errorf("Strings = %v", got)
	}
	if got := Cell(props["obj"]); got != `{"k":1}` {
		t.Errorf("Cell = %q", got)
	}
	if Cell(nil) != "" || Cell(3.0) != "3" {
		t.Error("Cell")
	}
	if Fraction(5, 0) != 0 || Fraction(5, 2) != 1 || Fraction(-1, 2) != 0 || Fraction(1, 4) != 0.25 {
		t.Error("Fraction")
	}
}

func TestSplitReplyVisualizations(t *testing.T) {
	const visHTML = "<div class=\"vis-card vis-stack\">\n<div class=\"vis-title\">Top-1 &amp; Top-3</div>\n<div id=\"chart\"></div>\n</div>\n<script>const x = 1;</script>"

	t.Run("splits a multiline visualization block with surrounding prose", func(t *testing.T) {
		reply := "Before\n\n<droid-visualization>\n" + visHTML + "\n</droid-visualization>\n\nAfter"
		segments := SplitReply(reply)
		if !reflect.DeepEqual(kinds(segments), []SegmentKind{Markdown, Visualization, Markdown}) {
			t.Fatalf("kinds = %v", kinds(segments))
		}
		if segments[1].HTML != visHTML {
			t.Errorf("html = %q, want %q", segments[1].HTML, visHTML)
		}
		if segments[1].Title != "Top-1 & Top-3" {
			t.Errorf("title = %q, want %q", segments[1].Title, "Top-1 & Top-3")
		}
	})

	t.Run("streams an unclosed visualization as pending and reads a closed title", func(t *testing.T) {
		reply := "Intro\n<droid-visualization>\n<div class=\"vis-card\"><div class=\"vis-title\">Live chart</div>"
		segments := SplitReply(reply)
		if !reflect.DeepEqual(kinds(segments), []SegmentKind{Markdown, VisualizationPending}) {
			t.Fatalf("kinds = %v", kinds(segments))
		}
		if segments[1].Title != "Live chart" {
			t.Errorf("title = %q, want %q", segments[1].Title, "Live chart")
		}
	})

	t.Run("ignores visualization tags inside code fences, code spans, or prose", func(t *testing.T) {
		fenced := "```html\n<droid-visualization><div>x</div></droid-visualization>\n```"
		if got := SplitReply(fenced); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: fenced}}) {
			t.Errorf("fenced = %+v", got)
		}
		inline := "Use `<droid-visualization>` to render charts."
		if got := SplitReply(inline); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: inline}}) {
			t.Errorf("inline = %+v", got)
		}
		prose := "Mention <droid-visualization> in plain prose without HTML."
		if got := SplitReply(prose); len(got) != 1 || got[0].Kind != Markdown {
			t.Errorf("prose = %+v", got)
		}
	})

	t.Run("does not split json-render tags nested inside a visualization", func(t *testing.T) {
		reply := "<droid-visualization><div><json-render>" + table + "</json-render></div></droid-visualization>"
		segments := SplitReply(reply)
		if !reflect.DeepEqual(kinds(segments), []SegmentKind{Visualization}) {
			t.Fatalf("kinds = %v", kinds(segments))
		}
	})

	t.Run("strips visualization blocks while keeping surrounding prose", func(t *testing.T) {
		reply := "Before\n\n<droid-visualization>\n" + visHTML + "\n</droid-visualization>\n\nAfter"
		if got := StripVisualizationTags(reply); got != "Before\n\nAfter" {
			t.Errorf("StripVisualizationTags = %q, want %q", got, "Before\n\nAfter")
		}
	})
}

func TestSplitReplyTabs(t *testing.T) {
	t.Run("prose around a closed tabs container", func(t *testing.T) {
		reply := "Before\n\n:::tabs\n:::tab[One]\nFirst\n:::tab[Two]\nSecond\n:::\n\nAfter"
		segs := SplitReply(reply)
		if !reflect.DeepEqual(kinds(segs), []SegmentKind{Markdown, Tabs, Markdown}) {
			t.Fatalf("kinds = %v: %+v", kinds(segs), segs)
		}
		if segs[0].Text != "Before\n" || segs[2].Text != "\nAfter" {
			t.Errorf("markdown = %q, %q", segs[0].Text, segs[2].Text)
		}
		tab := segs[1].Tabs
		if tab == nil || tab.Open || len(tab.Tabs) != 2 || tab.Tabs[0].Label != "One" || tab.Tabs[0].Content != "First" || tab.Tabs[1].Content != "Second" {
			t.Errorf("tabs = %+v", tab)
		}
	})
	t.Run("unclosed container and label while streaming", func(t *testing.T) {
		segs := SplitReply(":::tabs\n:::tab[Sum\nPartial line")
		if !reflect.DeepEqual(kinds(segs), []SegmentKind{Tabs}) {
			t.Fatalf("kinds = %v", kinds(segs))
		}
		tab := segs[0].Tabs
		if !tab.Open || len(tab.Tabs) != 1 || tab.Tabs[0].Label != "Sum" || tab.Tabs[0].Content != "Partial line" {
			t.Errorf("tabs = %+v", tab)
		}
	})
	t.Run("nested tabs stay in the outer tab content", func(t *testing.T) {
		reply := ":::tabs\n:::tab[Outer]\n:::tabs\n:::tab[Inner]\nNested\n:::\n:::\n"
		segs := SplitReply(reply)
		if !reflect.DeepEqual(kinds(segs), []SegmentKind{Tabs}) {
			t.Fatalf("kinds = %v", kinds(segs))
		}
		outer := segs[0].Tabs
		if len(outer.Tabs) != 1 || !strings.Contains(outer.Tabs[0].Content, ":::tab[Inner]") {
			t.Fatalf("outer = %+v", outer)
		}
		inner := SplitReply(outer.Tabs[0].Content)
		if !reflect.DeepEqual(kinds(inner), []SegmentKind{Tabs}) || len(inner[0].Tabs.Tabs) != 1 || inner[0].Tabs.Tabs[0].Content != "Nested" {
			t.Fatalf("inner = %+v", inner)
		}
	})
	t.Run("fences and code spans keep tabs literal", func(t *testing.T) {
		fenced := "```md\n:::tabs\n:::tab[One]\ninside\n:::\n```"
		if got := SplitReply(fenced); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: fenced}}) {
			t.Errorf("fenced = %+v", got)
		}
		inline := "Use `:::tabs` and `:::tab[One]` in a reply."
		if got := SplitReply(inline); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: inline}}) {
			t.Errorf("inline = %+v", got)
		}
		inside := ":::tabs\n:::tab[One]\n```md\n:::tab[Not a tab]\n:::\n```\n:::\n"
		segs := SplitReply(inside)
		if !reflect.DeepEqual(kinds(segs), []SegmentKind{Tabs}) || len(segs[0].Tabs.Tabs) != 1 || !strings.Contains(segs[0].Tabs.Tabs[0].Content, ":::tab[Not a tab]") {
			t.Errorf("inside = %+v", segs)
		}
	})
	t.Run("render tags inside a tab stay in its content and split recursively", func(t *testing.T) {
		reply := ":::tabs\n:::tab[Tree]\n<json-render>" + table + "</json-render>\n:::\n"
		segs := SplitReply(reply)
		if !reflect.DeepEqual(kinds(segs), []SegmentKind{Tabs}) {
			t.Fatalf("kinds = %v", kinds(segs))
		}
		inner := SplitReply(segs[0].Tabs.Tabs[0].Content)
		if !reflect.DeepEqual(kinds(inner), []SegmentKind{Render}) || inner[0].Spec.Root != "t" {
			t.Fatalf("inner = %+v", inner)
		}
	})
}

func TestHasUIBlocksAndNeedsSplit(t *testing.T) {
	if HasUIBlocks("plain reply") || NeedsSplit("plain reply") {
		t.Error("plain reply reported UI blocks")
	}
	plot := "```plot title=x\n[1,2,3]\n```"
	if !HasUIBlocks(plot) {
		t.Error("plot fence not reported by HasUIBlocks")
	}
	if NeedsSplit(plot) {
		t.Error("a plot fence should stay in its Markdown segment")
	}
	if !NeedsSplit(":::tabs\n:::tab[A]\nhi\n:::") {
		t.Error("tabs should need splitting")
	}
	for _, lang := range []string{"diff", "metrics", "cards"} {
		if !HasUIBlocks("```" + lang + "\n{}") {
			t.Errorf("%s fence not reported", lang)
		}
	}
}

func TestNeedsSplitPlainDoesNotAllocate(t *testing.T) {
	plain := strings.Repeat("A normal paragraph line of plain Markdown reply text.\n", 100)
	if NeedsSplit(plain) || HasUIBlocks(plain) {
		t.Fatal("plain reply reported UI")
	}
	if got := testing.AllocsPerRun(100, func() { NeedsSplit(plain) }); got != 0 {
		t.Fatalf("NeedsSplit(plain) allocated %v times, want 0", got)
	}
	if got := testing.AllocsPerRun(100, func() { HasUIBlocks(plain) }); got != 0 {
		t.Fatalf("HasUIBlocks(plain) allocated %v times, want 0", got)
	}
}

func BenchmarkNeedsSplitPlain(b *testing.B) {
	plain := strings.Repeat("A normal paragraph line of plain Markdown reply text.\n", 100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if NeedsSplit(plain) {
			b.Fatal("plain reply needed a split")
		}
	}
}

func TestSplitReplyCommonMarkFences(t *testing.T) {
	t.Run("four-backtick fence hides plot and tabs", func(t *testing.T) {
		text := "````markdown\n```plot\n:::tabs\n:::tab[Fake]\nbody\n:::\n```\n````"
		if got := SplitReply(text); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: text}}) {
			t.Fatalf("got %+v", got)
		}
		if HasUIBlocks(text) || NeedsSplit(text) {
			t.Errorf("a 4-backtick example was detected as UI: HasUIBlocks=%v NeedsSplit=%v", HasUIBlocks(text), NeedsSplit(text))
		}
	})
	t.Run("three-backtick fence with info does not close on inner plot fence", func(t *testing.T) {
		text := "```markdown\n```plot\n:::tabs\n:::tab[Fake]\nbody\n:::\n```"
		if got := SplitReply(text); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: text}}) {
			t.Fatalf("got %+v", got)
		}
		if HasUIBlocks(text) || NeedsSplit(text) {
			t.Errorf("inner plot fence was detected: %v %v", HasUIBlocks(text), NeedsSplit(text))
		}
	})
	t.Run("four-backtick fence hides render tags", func(t *testing.T) {
		text := "````markdown\n```html\n<json-render>{\"root\":\"x\",\"elements\":{}}</json-render>\n```\n````"
		if got := SplitReply(text); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: text}}) {
			t.Fatalf("got %+v", got)
		}
		if HasUIBlocks(text) || NeedsSplit(text) {
			t.Errorf("render tag in fence was detected")
		}
	})
	t.Run("four-backtick fence inside tab content stays literal recursively", func(t *testing.T) {
		reply := ":::tabs\n:::tab[A]\n````markdown\n```plot\n:::tabs\n:::tab[Fake]\nbody\n:::\n```\n````\n:::"
		segs := SplitReply(reply)
		if !reflect.DeepEqual(kinds(segs), []SegmentKind{Tabs}) || len(segs[0].Tabs.Tabs) != 1 {
			t.Fatalf("outer = %+v", segs)
		}
		content := segs[0].Tabs.Tabs[0].Content
		if got := SplitReply(content); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: content}}) {
			t.Fatalf("recursive content = %+v", got)
		}
		if HasUIBlocks(content) {
			t.Errorf("recursive content reported UI blocks")
		}
	})
	t.Run("closing fence must have no info string", func(t *testing.T) {
		text := "```markdown\n:::tabs\n```plot\n:::tab[Fake]\nbody\n:::\n```"
		if got := SplitReply(text); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: text}}) {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("tilde fence length is respected", func(t *testing.T) {
		text := "~~~~\n```plot\n:::tabs\n:::tab[Fake]\nbody\n:::\n~~~\n~~~~"
		if got := SplitReply(text); !reflect.DeepEqual(got, []Segment{{Kind: Markdown, Text: text}}) {
			t.Fatalf("got %+v", got)
		}
		if HasUIBlocks(text) || NeedsSplit(text) {
			t.Errorf("tilde example was detected")
		}
	})
	t.Run("four-backtick plot fence itself is a UI block", func(t *testing.T) {
		text := "````plot\n[1,2]\n````"
		if !HasUIBlocks(text) {
			t.Error("4-backtick plot fence not detected")
		}
		if NeedsSplit(text) {
			t.Error("plot fence should not need splitting")
		}
	})
}

func TestStripVisualizationTagsKeepsTabs(t *testing.T) {
	vis := "<droid-visualization><div>x</div></droid-visualization>"
	tabs := ":::tabs\n:::tab[A]\nhello\n:::"
	if got := StripVisualizationTags(tabs); got != tabs {
		t.Fatalf("tabs without visualization changed: %q", got)
	}
	got := StripVisualizationTags(tabs + "\n\n" + vis)
	if !strings.Contains(got, tabs) || strings.Contains(got, "droid-visualization") {
		t.Fatalf("tabs plus visualization = %q", got)
	}
	mixed := StripVisualizationTags("Before\n\n" + tabs + "\n\n" + vis + "\n\nAfter")
	for _, want := range []string{"Before", tabs, "After"} {
		if !strings.Contains(mixed, want) {
			t.Errorf("mixed lost %q: %q", want, mixed)
		}
	}
	if strings.Contains(mixed, "droid-visualization") {
		t.Errorf("mixed kept visualization: %q", mixed)
	}
	inner := ":::tabs\n:::tab[A]\nhello\n" + vis + "\nworld\n:::"
	gotInner := StripVisualizationTags(inner)
	if !strings.Contains(gotInner, ":::tabs") || !strings.Contains(gotInner, "hello") || !strings.Contains(gotInner, "world") || strings.Contains(gotInner, "droid-visualization") {
		t.Errorf("visualization inside tab = %q", gotInner)
	}
}
