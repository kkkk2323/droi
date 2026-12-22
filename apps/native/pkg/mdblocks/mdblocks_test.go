package mdblocks

import (
	"math"
	"reflect"
	"testing"
)

func TestParseMeta(t *testing.T) {
	meta := ParseMeta("plot title=\"API latency\" subtitle='p50 edge' unit=ms height=220 smooth type=bar")
	if meta["title"] != "API latency" || meta["subtitle"] != "p50 edge" || meta["unit"] != "ms" || meta["height"] != "220" || meta["smooth"] != "true" || meta["type"] != "bar" {
		t.Fatalf("meta = %#v", meta)
	}
	// An unclosed quote keeps the rest of the info string while streaming.
	if got := ParseMeta(`plot title="Still typing`)["title"]; got != "Still typing" {
		t.Errorf("unclosed title = %q", got)
	}
	if got := MetaFloat(meta, "height", 0); got != 220 {
		t.Errorf("height = %v", got)
	}
	if got := MetaString(meta, "missing", "fallback"); got != "fallback" {
		t.Errorf("fallback = %q", got)
	}
}

func TestParsePlotFormats(t *testing.T) {
	t.Run("json object array", func(t *testing.T) {
		p := ParsePlot("plot title=Sales", `[{"month":"Jan","web":10,"api":4},{"month":"Feb","web":14,"api":7}]`)
		if p.Title != "Sales" || !reflect.DeepEqual(p.Labels, []string{"Jan", "Feb"}) || len(p.Series) != 2 || p.Series[0].Name != "api" || p.Series[1].Values[1] != 14 {
			t.Fatalf("plot = %+v", p)
		}
	})
	t.Run("structured object with meta override", func(t *testing.T) {
		p := ParsePlot("plot type=area unit=ms", `{"type":"line","title":"Latency","x":["a","b","c"],"series":[{"name":"p50","values":[1,2,3]},{"name":"p95","values":[4,null,6]}]}`)
		if p.Type != "area" || p.Title != "Latency" || p.Unit != "ms" || len(p.Labels) != 3 || len(p.Series) != 2 || !math.IsNaN(p.Series[1].Values[1]) {
			t.Fatalf("plot = %+v", p)
		}
	})
	t.Run("labels and data aliases", func(t *testing.T) {
		p := ParsePlot("plot", `{"labels":["x","y"],"data":[{"v":3},{"v":5}]}`)
		if len(p.Series) != 1 || p.Series[0].Name != "v" || p.Series[0].Values[1] != 5 {
			t.Fatalf("plot = %+v", p)
		}
	})
	t.Run("ndjson", func(t *testing.T) {
		p := ParsePlot("plot", "{\"x\":\"Mon\",\"a\":1}\n{\"x\":\"Tue\",\"a\":2}\n{\"x\":\"Wed\",\"a\":3")
		if len(p.Labels) != 2 || p.Series[0].Values[1] != 2 {
			t.Fatalf("plot = %+v", p)
		}
	})
	t.Run("csv and tsv", func(t *testing.T) {
		csv := ParsePlot("plot", "day,p50,p95\nMon,40,120\nTue,38,110\nWed,42\n")
		if !reflect.DeepEqual(csv.Labels, []string{"Mon", "Tue", "Wed"}) || len(csv.Series) != 2 || csv.Series[0].Values[2] != 42 || !math.IsNaN(csv.Series[1].Values[2]) {
			t.Fatalf("csv = %+v", csv)
		}
		tsv := ParsePlot("plot", "day\tp50\nMon\t40\nTue\t38\n")
		if len(tsv.Series) != 1 || tsv.Series[0].Name != "p50" || tsv.Series[0].Values[1] != 38 {
			t.Fatalf("tsv = %+v", tsv)
		}
	})
	t.Run("streaming truncated array and structured object", func(t *testing.T) {
		p := ParsePlot("plot", `[{"x":"Mon","a":1},{"x":"Tue","a":2},{"x":"Wed","a":`)
		if len(p.Labels) != 2 || p.Series[0].Values[1] != 2 {
			t.Fatalf("array prefix = %+v", p)
		}
		p = ParsePlot("plot", `{"type":"line","title":"Live","x":["a","b","c"],"series":[{"name":"p50","values":[1,2,3]},{"name":"p95","values":[4,5`)
		if p.Title != "Live" || len(p.Series) != 2 || p.Series[1].Values[1] != 5 {
			t.Fatalf("structured prefix = %+v", p)
		}
	})
	t.Run("pie rows and scalar array", func(t *testing.T) {
		p := ParsePlot("plot type=pie", `[{"name":"A","value":10},{"name":"B","value":30}]`)
		if len(p.Series) != 1 || p.Series[0].Values[1] != 30 || p.Labels[0] != "A" {
			t.Fatalf("pie = %+v", p)
		}
		p = ParsePlot("plot", `[3,4,5]`)
		if len(p.Series) != 1 || p.Series[0].Values[2] != 5 {
			t.Fatalf("scalar = %+v", p)
		}
	})
}

func TestParseMetrics(t *testing.T) {
	d := ParseMetrics("metrics title=Health", `[{"label":"Requests","value":1240000,"delta":"+12.4%","trend":"up","tone":"success","note":"24h"},{"label":"Errors","value":"0.18%","trend":"down"}]`)
	if d.Title != "Health" || len(d.Items) != 2 || d.Items[0].Value != "1240000" || d.Items[0].Tone != "success" || d.Items[1].Trend != "down" {
		t.Fatalf("metrics = %+v", d)
	}
	obj := ParseMetrics("cards", `{"title":"Summary","cards":[{"label":"A","value":1}]}`)
	if obj.Title != "Summary" || len(obj.Items) != 1 || obj.Items[0].Value != "1" {
		t.Fatalf("object = %+v", obj)
	}
	nd := ParseMetrics("metrics", "{\"label\":\"A\",\"value\":1}\n{\"label\":\"B\",\"value\":2")
	if len(nd.Items) != 1 || nd.Items[0].Label != "A" {
		t.Fatalf("ndjson = %+v", nd)
	}
	trunc := ParseMetrics("metrics", `[{"label":"A","value":1},{"label":"B","value":`)
	if len(trunc.Items) != 1 || trunc.Items[0].Label != "A" {
		t.Fatalf("truncated = %+v", trunc)
	}
	objTrunc := ParseMetrics("metrics", `{"title":"Live","items":[{"label":"A","value":1},{"label":"B"`)
	if objTrunc.Title != "Live" || len(objTrunc.Items) != 1 {
		t.Fatalf("object truncated = %+v", objTrunc)
	}
}

const testDiff = `diff --git a/greet.go b/greet.go
index 3b18e51..a2e8f0c 100644
--- a/greet.go
+++ b/greet.go
@@ -1,5 +1,6 @@ package main
 package main

-func greet() string {
-	return "hello"
+// greet greets.
+func greet(name string) string {
+	return "hello " + name
 }
diff --git a/old.txt b/new.txt
similarity 90%
rename from old.txt
rename to new.txt
--- a/old.txt
+++ b/new.txt
@@ -1 +1 @@
-a
+b
diff --git a/added.md b/added.md
new file mode 100644
--- /dev/null
+++ b/added.md
@@ -0,0 +1,2 @@
+# Title
+text
`

func TestParseDiff(t *testing.T) {
	d := ParseDiff("diff file=fallback.go title=Greeting", testDiff)
	if !d.Recognized || len(d.Files) != 3 || d.Title != "Greeting" || d.Files[0].DisplayName() != "greet.go" {
		t.Fatalf("diff = %+v", d)
	}
	if d.Files[0].Added != 3 || d.Files[0].Deleted != 2 || d.Added != 6 || d.Deleted != 3 {
		t.Fatalf("stats = %+v total +%d -%d", d.Files[0], d.Added, d.Deleted)
	}
	if d.Files[1].DisplayName() != "old.txt → new.txt" || d.Files[2].OldName != "" || d.Files[2].NewName != "added.md" {
		t.Fatalf("names = %+v %+v", d.Files[1], d.Files[2])
	}
	// Offset hunk numbers stay the patch's own.
	offset := ParseDiff("diff", "--- a/x.go\n+++ b/x.go\n@@ -40,2 +40,3 @@\n e()\n+f()\n }\n")
	if len(offset.Files) != 1 || offset.Files[0].Hunks[0].NewStart != 40 || offset.Files[0].Added != 1 {
		t.Fatalf("offset = %+v", offset)
	}
	// A stream that stops mid-hunk keeps the lines already complete.
	partial := ParseDiff("diff", "--- a/x.go\n+++ b/x.go\n@@ -10,3 +10,3 @@\n a()\n-b()\n+c")
	if !partial.Recognized || len(partial.Files) != 1 || len(partial.Files[0].Hunks) != 1 || len(partial.Files[0].Hunks[0].Lines) != 3 {
		t.Fatalf("partial = %+v", partial)
	}
	// Non-diff prose is not recognized, while a simple +/- block is.
	if non := ParseDiff("diff", "This is just prose\nwithout changes"); non.Recognized {
		t.Fatalf("prose recognized: %+v", non)
	}
	simple := ParseDiff("diff file=a.txt", "-old\n+new\n")
	if !simple.Recognized || simple.Files[0].DisplayName() != "a.txt" || simple.Added != 1 || simple.Deleted != 1 {
		t.Fatalf("simple = %+v", simple)
	}
	if LooksLikeDiff("just text") || !LooksLikeDiff("+a\n-b\n") || !LooksLikeDiff("@@ -1 +1 @@") {
		t.Error("LooksLikeDiff")
	}
}

func TestParsePlotMalformedStructuredDoesNotPanic(t *testing.T) {
	cases := []string{
		`{"data":[1]}`,
		`{"rows":[1]}`,
		`{"data":["x"]}`,
		`{"rows":[true]}`,
		`{"data":[[1,2]]}`,
		`{"rows":[[]]}`,
		`{"data":[null]}`,
		`{"rows":[{"x":"Mon","a":1}]}`,
		`{"data":[{"x":"Mon","a":1},2]}`,
		`{"data":[]}`,
		`{"rows":[]}`,
	}
	for _, code := range cases {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("ParsePlot(%s) panicked: %v", code, r)
				}
			}()
			_ = ParsePlot("plot", code)
		}()
	}
	if p := ParsePlot("plot", `{"rows":[{"x":"Mon","a":1}]}`); !p.HasData() || p.Series[0].Name != "a" || p.Series[0].Values[0] != 1 {
		t.Errorf("rows of objects = %+v", p)
	}
	if p := ParsePlot("plot", `{"data":[{"x":"Mon","a":1},2]}`); !p.HasData() || p.Labels[0] != "Mon" {
		t.Errorf("mixed data = %+v", p)
	}
}

func TestParsePlotSingleLineRowWithX(t *testing.T) {
	p := ParsePlot("plot", `{"x":"Mon","a":1}`)
	if !reflect.DeepEqual(p.Labels, []string{"Mon"}) || len(p.Series) != 1 || p.Series[0].Name != "a" || p.Series[0].Values[0] != 1 {
		t.Fatalf("single-line row = %+v", p)
	}
	p = ParsePlot("plot", "{\"x\":\"Mon\",\"a\":1}\n{\"x\":\"Tue\",\"a\":2}")
	if !reflect.DeepEqual(p.Labels, []string{"Mon", "Tue"}) || p.Series[0].Values[1] != 2 {
		t.Fatalf("two-line NDJSON = %+v", p)
	}
}

func TestMetaFloatRejectsNonFinite(t *testing.T) {
	meta := map[string]string{"height": "NaN", "a": "Inf", "b": "-Inf", "ok": "240"}
	if got := MetaFloat(meta, "height", 220); got != 220 {
		t.Errorf("NaN height = %v", got)
	}
	if got := MetaFloat(meta, "a", 220); got != 220 {
		t.Errorf("Inf height = %v", got)
	}
	if got := MetaFloat(meta, "b", 220); got != 220 {
		t.Errorf("-Inf height = %v", got)
	}
	if got := MetaFloat(meta, "ok", 220); got != 240 {
		t.Errorf("finite height = %v", got)
	}
	if p := ParsePlot("plot height=NaN", `[{"x":"A","v":1}]`); p.Height != 220 || math.IsNaN(float64(p.Height)) {
		t.Errorf("plot height = %v", p.Height)
	}
}

func TestParseDiffHunkCountsAndHeaders(t *testing.T) {
	t.Run("trailing newline is not a context line", func(t *testing.T) {
		d := ParseDiff("diff", "--- a/x.go\n+++ b/x.go\n@@ -1,2 +1,2 @@\n-old\n+new\n")
		if len(d.Files) != 1 || len(d.Files[0].Hunks) != 1 {
			t.Fatalf("diff = %+v", d)
		}
		h := d.Files[0].Hunks[0]
		if !reflect.DeepEqual(h.Lines, []string{"-old", "+new"}) || d.Added != 1 || d.Deleted != 1 {
			t.Fatalf("hunk = %+v, stats +%d -%d", h, d.Added, d.Deleted)
		}
	})
	t.Run("blank context line and trailing context", func(t *testing.T) {
		d := ParseDiff("diff", "--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,3 @@\n a\n\n-b\n+c\n")
		h := d.Files[0].Hunks[0]
		if !reflect.DeepEqual(h.Lines, []string{" a", " ", "-b", "+c"}) || d.Added != 1 || d.Deleted != 1 {
			t.Fatalf("hunk = %+v", h)
		}
	})
	t.Run("hunk content starting with --- and +++ stays one file", func(t *testing.T) {
		d := ParseDiff("diff", "--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,3 @@\n keep\n--- old comment\n+++ new comment\n end\n")
		if len(d.Files) != 1 || d.Files[0].DisplayName() != "x.go" || len(d.Files[0].Hunks) != 1 {
			t.Fatalf("diff = %+v", d)
		}
		h := d.Files[0].Hunks[0]
		if !reflect.DeepEqual(h.Lines, []string{" keep", "--- old comment", "+++ new comment", " end"}) || d.Added != 1 || d.Deleted != 1 {
			t.Fatalf("hunk = %+v stats +%d -%d", h, d.Added, d.Deleted)
		}
	})
	t.Run("file headers with simple +/- and no hunk", func(t *testing.T) {
		d := ParseDiff("diff", "--- a/x.txt\n+++ b/x.txt\n-old\n+new\n")
		if !d.Recognized || len(d.Files) != 1 || len(d.Files[0].Hunks) != 1 || d.Added != 1 || d.Deleted != 1 {
			t.Fatalf("simple header diff = %+v", d)
		}
		if d.Files[0].DisplayName() != "x.txt" {
			t.Errorf("name = %q", d.Files[0].DisplayName())
		}
	})
	t.Run("multi-file simplified diff with diff --git", func(t *testing.T) {
		code := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n-old\n+new\n" +
			"diff --git a/b.txt b/b.txt\n--- a/b.txt\n+++ b/b.txt\n-remove\n+add\n"
		d := ParseDiff("diff", code)
		if len(d.Files) != 2 || d.Added != 2 || d.Deleted != 2 {
			t.Fatalf("multi-file git simple = %+v", d)
		}
		for i, want := range []struct {
			name   string
			lines  []string
			added  int
			delete int
		}{
			{"a.txt", []string{"-old", "+new"}, 1, 1},
			{"b.txt", []string{"-remove", "+add"}, 1, 1},
		} {
			f := d.Files[i]
			if f.DisplayName() != want.name || len(f.Hunks) != 1 || f.Added != want.added || f.Deleted != want.delete || !reflect.DeepEqual(f.Hunks[0].Lines, want.lines) {
				t.Errorf("file %d = %+v", i, f)
			}
		}
	})
	t.Run("multi-file simplified diff with header pairs only", func(t *testing.T) {
		code := "--- a/a.txt\n+++ b/a.txt\n-old\n+new\n--- a/b.txt\n+++ b/b.txt\n-remove\n+add\n"
		d := ParseDiff("diff", code)
		if len(d.Files) != 2 || d.Added != 2 || d.Deleted != 2 {
			t.Fatalf("multi-file header simple = %+v", d)
		}
		if d.Files[0].DisplayName() != "a.txt" || d.Files[1].DisplayName() != "b.txt" {
			t.Fatalf("names = %q, %q", d.Files[0].DisplayName(), d.Files[1].DisplayName())
		}
		if !reflect.DeepEqual(d.Files[0].Hunks[0].Lines, []string{"-old", "+new"}) ||
			!reflect.DeepEqual(d.Files[1].Hunks[0].Lines, []string{"-remove", "+add"}) {
			t.Errorf("hunks = %+v", d.Files)
		}
	})
	t.Run("single added or removed line with file headers", func(t *testing.T) {
		added := ParseDiff("diff", "--- a/x.txt\n+++ b/x.txt\n+new\n")
		if len(added.Files) != 1 || len(added.Files[0].Hunks) != 1 || added.Added != 1 || added.Deleted != 0 ||
			!reflect.DeepEqual(added.Files[0].Hunks[0].Lines, []string{"+new"}) {
			t.Fatalf("single add = %+v", added)
		}
		removed := ParseDiff("diff", "--- a/x.txt\n+++ b/x.txt\n-old\n")
		if len(removed.Files) != 1 || len(removed.Files[0].Hunks) != 1 || removed.Added != 0 || removed.Deleted != 1 ||
			!reflect.DeepEqual(removed.Files[0].Hunks[0].Lines, []string{"-old"}) {
			t.Fatalf("single remove = %+v", removed)
		}
	})
	t.Run("overrunning hunk counts stop at next diff --git file", func(t *testing.T) {
		code := "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,3 +1,3 @@\n-a\n+b\n" +
			"diff --git a/b.go b/b.go\n--- a/b.go\n+++ b/b.go\n@@ -1,1 +1,1 @@\n-x\n+y\n"
		d := ParseDiff("diff", code)
		if len(d.Files) != 2 || d.Added != 2 || d.Deleted != 2 {
			t.Fatalf("overrun git boundary = %+v", d)
		}
		if d.Files[0].DisplayName() != "a.go" || d.Files[1].DisplayName() != "b.go" ||
			!reflect.DeepEqual(d.Files[0].Hunks[0].Lines, []string{"-a", "+b"}) ||
			!reflect.DeepEqual(d.Files[1].Hunks[0].Lines, []string{"-x", "+y"}) {
			t.Errorf("files = %+v", d.Files)
		}
	})
	t.Run("overrunning hunk counts stop at next header pair", func(t *testing.T) {
		code := "--- a/a.go\n+++ b/a.go\n@@ -1,3 +1,3 @@\n-a\n+b\n--- a/b.go\n+++ b/b.go\n@@ -1,1 +1,1 @@\n-x\n+y\n"
		d := ParseDiff("diff", code)
		if len(d.Files) != 2 || d.Added != 2 || d.Deleted != 2 {
			t.Fatalf("overrun header boundary = %+v", d)
		}
		if d.Files[0].DisplayName() != "a.go" || d.Files[1].DisplayName() != "b.go" ||
			!reflect.DeepEqual(d.Files[0].Hunks[0].Lines, []string{"-a", "+b"}) ||
			!reflect.DeepEqual(d.Files[1].Hunks[0].Lines, []string{"-x", "+y"}) {
			t.Errorf("files = %+v", d.Files)
		}
	})
}
