---
name: generative-ui
description: Use Droi's native Markdown UI blocks (plot, diff, metrics/cards, :::tabs) for charts, diffs, KPI cards and tabbed reports in replies; use <droid-visualization> only for custom interactive HTML/SVG.
---

# Generative UI in Droi

Droi draws a few reply blocks natively. Use them instead of HTML, images, or a `<droid-visualization>` whenever the block fits: they follow Light, Dark and Solarized, keep the reply selectable and copyable as Markdown, and stream cleanly.

| Need                                                                             | Use                                              |
| -------------------------------------------------------------------------------- | ------------------------------------------------ |
| Line, area, bar or pie chart of numbers                                          | a `plot` fence                                   |
| Unified diff to review                                                           | a `diff` fence                                   |
| KPI strip of numbers with deltas                                                 | a `metrics` fence (alias `cards`)                |
| Tabbed report with Markdown or other blocks inside                               | `:::tabs` with `:::tab[Label]`                   |
| Custom interactive controls (sliders, buttons), free HTML/SVG/canvas, bespoke D3 | `<droid-visualization>...</droid-visualization>` |

Do not wrap a native block in `<json-render>` or `<droid-visualization>`. Do not hand-draw a chart as ASCII or SVG when `plot` can show it.

## plot

```plot title="API latency" subtitle="p50 vs p95" type=line unit=ms height=220
{"x":["Mon","Tue","Wed","Thu","Fri"],"series":[{"name":"p50","values":[42,38,45,40,36]},{"name":"p95","values":[120,112,128,110,104]}]}
```

- `type`: `line` (default), `area`, `bar` or `pie`.
- Meta: `title`, `subtitle`, `type`, `unit`, `height` (100–600, default 220). Quote values with spaces.
- Data may also be a JSON array of objects (`[{"x":"Mon","p50":42,"p95":120}, ...]`), NDJSON, or CSV/TSV with a header row (first column x, numeric columns series). For pie, rows such as `[{"name":"Chrome","value":62}, ...]` work.
- Series are drawn with the theme's palette; readers can click legend pills to hide or show a series.

## diff

```diff file=src/auth.ts title="Refresh token"
--- a/src/auth.ts
+++ b/src/auth.ts
@@ -10,3 +10,4 @@ export async function refresh() {
-  const token = readToken()
+  const token = await readToken()
+  if (!token) throw new Error("missing token")
   return token
 }
```

- Meta: `file`, `title`, `lang` (the file name picks syntax highlighting when `lang` is omitted).
- Paste a real unified diff: `diff --git`, `---`/`+++` and `@@` hunks, or a simple `-old` / `+new` block. Multiple files render as collapsible sections.
- The card shows file names, `+added / −deleted` counts, Unified/Split switch (Unified automatically when narrow) and a Copy patch button.

## metrics / cards

```metrics title="Release health"
[
  {"label":"Requests","value":"1.24M","delta":"+12.4%","trend":"up","tone":"success","note":"Last 24 hours"},
  {"label":"P95 latency","value":"142ms","delta":"-32ms","trend":"down","tone":"success","note":"Edge region"},
  {"label":"Errors","value":"0.18%","delta":"+0.04%","trend":"up","tone":"warning","note":"5xx responses"}
]
```

- Meta: `title`. Data: a JSON array, NDJSON, or `{"title":"...","items":[...]}` (`metrics` and `cards` are accepted as the array key).
- Fields: `label`, `value`, optional `delta` (for example `+12.4%` or `-32ms`), `trend` (`up`, `down`, `flat`), `tone` (`success`, `warning`, `error`, `info`, `muted`) and `note` (or `subtitle`).
- Cards wrap to the available width. Keep 2–5 cards for a readable strip.

## :::tabs

````markdown
:::tabs
:::tab[Summary]

### Result

| Check | Status |
| ----- | ------ |
| Tests | Passed |

:::tab[Chart]

```plot title="Latency"
[{"x":"Mon","p95":120},{"x":"Tue","p95":110}]
```

:::tab[Notes]
Ordinary Markdown, lists and tables work here too.
:::
````

- `:::tabs` starts the container; each `:::tab[Label]` starts a tab; a line with only `:::` closes the container. The label may be plain text; keep it short.
- Tab content can be any Markdown: tables, `plot`, `diff`, `metrics`, `<json-render>` or nested `:::tabs`.
- Put `:::tabs` and `:::tab[...]` at the start of a line, outside code fences. Inside a code fence they stay literal text.
- Use tabs when the same answer has 2–4 distinct views (summary, chart, details); do not hide the main conclusion behind a tab.
