package sessionview

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

//go:embed assets/d3.v7.9.0.min.js.gz
var d3MinGz []byte

var (
	d3Once sync.Once
	d3JS   string
)

func d3RuntimeScript() string {
	d3Once.Do(func() {
		r, err := gzip.NewReader(bytes.NewReader(d3MinGz))
		if err != nil {
			return
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		if err != nil {
			return
		}
		d3JS = string(b)
	})
	return d3JS
}

const (
	visHeightTitlePrefix = "__droi_vis_h:"
	visDefaultHeight     = 220
	visMinHeight         = 64
	visMaxHeight         = 2400
)

var (
	visD3PlaceholderRe = regexp.MustCompile(`(?is)<script\b[^>]*\bdata-runtime\s*=\s*["']?d3["']?[^>]*>\s*</script\s*>`)
	visScriptCloseRe   = regexp.MustCompile(`(?i)</script`)
)

// Factory visualization categorical palette (12 slots, light & dark).
var visSlotsLight = [12]string{
	"#e85200", "#2e86c1", "#009e73", "#b8860b", "#0072b2", "#b25c8c",
	"#c25400", "#2f8577", "#8e3480", "#7a716b", "#d72d17", "#4f8f41",
}

var visSlotsDark = [12]string{
	"#ff5a00", "#56b4e9", "#1fbf95", "#f0e442", "#3d9be0", "#d98cb8",
	"#f26a15", "#4fc4b0", "#c160b0", "#9a928c", "#f0442e", "#6fae5d",
}

func cssColor(c s.Color) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	alpha := float64(c.A) / 255.0
	return fmt.Sprintf("rgba(%d, %d, %d, %.3f)", c.R, c.G, c.B, alpha)
}

func visThemeTokens(t *theme.Tokens, sansFont string) map[string]string {
	slots := visSlotsLight
	if t.Dark {
		slots = visSlotsDark
	}
	font := `ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif`
	if sansFont != "" {
		font = strconv.Quote(sansFont) + ", " + font
	}
	tokens := map[string]string{
		"--vis-text":           cssColor(t.Foreground),
		"--vis-text-secondary": cssColor(t.MutedForeground),
		"--vis-text-tertiary":  cssColor(t.MutedForeground.Alpha(0.75)),
		"--vis-surface":        cssColor(t.Card),
		"--vis-surface-raised": cssColor(t.Popover),
		"--vis-hover":          cssColor(t.Muted),
		"--vis-border":         cssColor(t.Border),
		"--vis-border-inner":   cssColor(t.Border),
		"--vis-border-strong":  cssColor(t.Input),
		"--vis-accent":         cssColor(t.Tint),
		"--vis-accent-ink":     cssColor(t.OnFill),
		"--vis-code-bg":        cssColor(t.CodeBg),
		"--vis-success":        cssColor(t.Success),
		"--vis-warning":        cssColor(t.AttentionForeground),
		"--vis-error":          cssColor(t.DestructiveForeground),
		"--vis-font-sans":      font,
	}
	for i, c := range slots {
		tokens[fmt.Sprintf("--vis-slot-%d", i+1)] = c
	}
	return tokens
}

func visAccentStepsCSS() string {
	var b strings.Builder
	for i := 0; i < 5; i++ {
		pct := 25 + (75*i)/4
		fmt.Fprintf(&b, "--vis-accent-%d:color-mix(in oklab,var(--vis-accent) %d%%,var(--vis-surface));", i+1, pct)
	}
	return b.String()
}

func visSlotHelpersCSS() string {
	var b strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&b, ".vis-fill-%d{fill:var(--vis-slot-%d);}.vis-stroke-%d{stroke:var(--vis-slot-%d);}.vis-bg-%d{background:var(--vis-slot-%d);}\n", i, i, i, i, i, i)
	}
	return b.String()
}

func visTokenVarsCSS(tokens map[string]string) string {
	keys := []string{
		"--vis-text", "--vis-text-secondary", "--vis-text-tertiary",
		"--vis-surface", "--vis-surface-raised", "--vis-hover",
		"--vis-border", "--vis-border-inner", "--vis-border-strong",
		"--vis-accent", "--vis-accent-ink", "--vis-code-bg",
		"--vis-success", "--vis-warning", "--vis-error", "--vis-font-sans",
	}
	for i := 1; i <= 12; i++ {
		keys = append(keys, fmt.Sprintf("--vis-slot-%d", i))
	}
	var b strings.Builder
	for _, k := range keys {
		if v, ok := tokens[k]; ok {
			fmt.Fprintf(&b, "%s:%s;", k, v)
		}
	}
	return b.String()
}

const visBaseCSS = `
*,*::before,*::after{box-sizing:border-box;}
html,body{margin:0;padding:0;background:transparent;overflow:hidden;}
body{display:flow-root;
  color:var(--vis-text);
  font-family:var(--vis-font-sans);font-size:13px;line-height:1.45;
  -webkit-font-smoothing:antialiased;}
svg{display:block;max-width:100%;overflow:visible;}
.vis-card{
  padding:12px;
  background:var(--vis-surface);
  border:1px solid var(--vis-border);border-radius:8px;}
.vis-title{margin:0 0 4px;font-size:12px;font-weight:500;color:var(--vis-text);}
.vis-subtitle{margin:0 0 12px;font-size:12px;color:var(--vis-text-secondary);}
.vis-stack{display:flex;flex-direction:column;gap:8px;}
.vis-row{display:flex;flex-wrap:wrap;align-items:center;gap:8px;}
.vis-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(160px,1fr));gap:8px;}
.vis-kpi-label{font-size:11px;color:var(--vis-text-tertiary);}
.vis-kpi-value{font-size:26px;font-weight:300;color:var(--vis-text);}
.vis-num{font-variant-numeric:tabular-nums;}
.vis-muted{color:var(--vis-text-secondary);}
.vis-faint{color:var(--vis-text-tertiary);}
.vis-up{color:var(--vis-slot-12);}
.vis-down{color:var(--vis-slot-11);}
.vis-chart{width:100%;font-family:var(--vis-font-sans);font-size:11px;font-variant-numeric:tabular-nums;}
.vis-chart text{fill:var(--vis-text-secondary);}
.vis-axis path,.vis-axis line{stroke:var(--vis-text-tertiary);stroke-width:1px;}
.vis-axis text{fill:var(--vis-text-tertiary);font-family:var(--vis-font-sans);font-size:11px;}
.vis-gridline,.vis-gridlines line{stroke:var(--vis-border-inner);stroke-opacity:.4;stroke-width:1px;}
.vis-gridlines path{display:none;}
.vis-legend{display:flex;flex-wrap:wrap;gap:4px 12px;margin-top:8px;
  font-size:11px;color:var(--vis-text-secondary);}
.vis-legend-item{display:inline-flex;align-items:center;gap:6px;}
.vis-swatch{display:inline-block;width:8px;height:8px;flex:none;border-radius:1px;background:var(--swatch,var(--vis-slot-1));}
.vis-table{width:100%;border-collapse:collapse;font-size:12px;}
.vis-table th{padding:6px 8px;text-align:left;font-weight:500;color:var(--vis-text-secondary);
  border-bottom:1px solid var(--vis-border-inner);}
.vis-table td{padding:6px 8px;border-bottom:1px solid var(--vis-border);}
.vis-table td.vis-num,.vis-table th.vis-num{text-align:right;}
.vis-badge{display:inline-flex;align-items:center;padding:1px 6px;
  font-size:11px;color:var(--vis-text-secondary);
  border:1px solid var(--vis-border-inner);border-radius:3px;}
.vis-badge-success{color:var(--vis-success);border-color:currentColor;}
.vis-badge-warning{color:var(--vis-warning);border-color:currentColor;}
.vis-badge-error{color:var(--vis-error);border-color:currentColor;}
.vis-node{fill:var(--vis-surface);stroke:var(--vis-border-strong);stroke-width:1px;}
.vis-node-active{stroke:var(--vis-accent);}
.vis-node-optional{stroke-dasharray:4 3;}
.vis-node-label{fill:var(--vis-text);font-family:var(--vis-font-sans);font-size:12px;}
.vis-edge{fill:none;stroke:var(--vis-text-tertiary);stroke-width:1px;}
.vis-edge-primary{stroke:var(--vis-accent);}
.vis-edge-optional{stroke-dasharray:4 3;}
.vis-edge-label{fill:var(--vis-text-secondary);font-family:var(--vis-font-sans);font-size:11px;}
.vis-arrowhead{fill:var(--vis-text-tertiary);}
.vis-empty{padding:24px;text-align:center;font-size:12px;color:var(--vis-text-tertiary);}
.vis-tooltip{position:fixed;z-index:10;max-width:280px;padding:6px 8px;
  pointer-events:none;white-space:pre-line;
  font-size:11px;color:var(--vis-text);
  background:var(--vis-surface-raised);
  border:1px solid var(--vis-border);border-radius:6px;
  box-shadow:0 4px 12px rgba(0,0,0,.12);}
.vis-tooltip[hidden]{display:none;}
.vis-error{padding:8px 12px;font-size:12px;color:var(--vis-error);
  border:1px solid var(--vis-border);border-radius:6px;}
`

const visCSP = "default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval'; style-src 'unsafe-inline'; img-src data: blob:; media-src data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none'; form-action 'none'; base-uri 'none'"

const visBootstrapJS = `
(function () {
  var g = (function () { return this; })() || window;
  try {
    Object.getOwnPropertyNames(g).forEach(function (name) {
      if (!/^(?:webkit|moz)?RTC/.test(name)) return;
      try { Object.defineProperty(g, name, { value: void 0, writable: false, configurable: false }); }
      catch (_) { try { delete g[name]; } catch (_) {} }
    });
  } catch (_) {}

  document.addEventListener("click", function (ev) {
    if (ev.target && ev.target.closest && ev.target.closest("a[href]")) ev.preventDefault();
  }, true);
  document.addEventListener("submit", function (ev) { ev.preventDefault(); }, true);

  var tooltip;
  function tooltipEl() {
    if (!tooltip) {
      tooltip = document.createElement("div");
      tooltip.className = "vis-tooltip";
      tooltip.hidden = true;
      document.body.appendChild(tooltip);
    }
    return tooltip;
  }
  function placeTooltip(ev) {
    var el = tooltipEl();
    var x = ev.clientX + 12, y = ev.clientY + 12;
    var r = el.getBoundingClientRect();
    if (x + r.width > window.innerWidth) x = Math.max(0, ev.clientX - r.width - 12);
    if (y + r.height > window.innerHeight) y = Math.max(0, ev.clientY - r.height - 12);
    el.style.left = x + "px";
    el.style.top = y + "px";
  }
  document.addEventListener("pointermove", function (ev) {
    var target = ev.target && ev.target.closest ? ev.target.closest("[data-tooltip]") : null;
    if (target) {
      var el = tooltipEl();
      el.textContent = target.getAttribute("data-tooltip") || "";
      el.hidden = false;
      placeTooltip(ev);
    } else if (tooltip) {
      tooltip.hidden = true;
    }
  });
  document.addEventListener("pointerleave", function () { if (tooltip) tooltip.hidden = true; });

  function showError(err) {
    var msg = err && err.message ? err.message : String(err);
    var el = document.querySelector(".vis-error");
    if (!el) {
      el = document.createElement("div");
      el.className = "vis-error";
      if (document.body) document.body.insertBefore(el, document.body.firstChild);
    }
    if (el) el.textContent = "Visualization error: " + msg;
    reportHeight();
  }
  window.addEventListener("error", function (ev) { showError(ev.error || ev.message); });
  window.addEventListener("unhandledrejection", function (ev) { showError(ev.reason); });

  var lastHeight = 0;
  function measureHeight() {
    var body = document.body;
    if (!body) return 0;
    return Math.ceil(Math.max(body.scrollHeight, body.getBoundingClientRect().height));
  }
  function reportHeight() {
    var h = measureHeight();
    if (h > 0 && h !== lastHeight) {
      lastHeight = h;
      document.title = "__droi_vis_h:" + h;
    }
  }
  window.__droiMeasureHeight = measureHeight;
  window.__droiApplyTheme = function (scheme, tokens) {
    var root = document.documentElement;
    root.setAttribute("data-theme", scheme);
    root.style.colorScheme = scheme;
    if (tokens) {
      Object.keys(tokens).forEach(function (k) {
        root.style.setProperty(k, tokens[k]);
      });
    }
    reportHeight();
  };

  function observe() {
    reportHeight();
    if (typeof ResizeObserver !== "undefined" && document.body) {
      new ResizeObserver(reportHeight).observe(document.body);
    }
    if (typeof MutationObserver !== "undefined" && document.body) {
      new MutationObserver(reportHeight).observe(document.body, { childList: true, subtree: true, attributes: true });
    }
    requestAnimationFrame(reportHeight);
    setTimeout(reportHeight, 60);
    setTimeout(reportHeight, 250);
  }
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", observe, { once: true });
  } else {
    observe();
  }
  window.addEventListener("load", reportHeight);
})();
`

func escapeInlineScript(js string) string {
	return visScriptCloseRe.ReplaceAllString(js, `<\/script`)
}

// buildVisualizationDocument wraps a `<droid-visualization>` HTML fragment in a
// sandboxed HTML document carrying Droi's theme tokens, Factory's `.vis-*` CSS
// kit, tooltip handling, height reporting, and an optional inline d3 runtime.
func buildVisualizationDocument(fragment string, t *theme.Tokens, sansFont string) string {
	scheme := "light"
	if t.Dark {
		scheme = "dark"
	}
	tokens := visThemeTokens(t, sansFont)
	body := fragment
	if visD3PlaceholderRe.MatchString(body) {
		if d3 := d3RuntimeScript(); d3 != "" {
			inlineD3 := "<script>" + escapeInlineScript(d3) + "</script>"
			body = visD3PlaceholderRe.ReplaceAllStringFunc(body, func(string) string { return inlineD3 })
		}
	}

	var b strings.Builder
	b.Grow(len(body) + len(visBaseCSS) + len(visBootstrapJS) + 1024)
	b.WriteString("<!DOCTYPE html>\n<html data-theme=\"")
	b.WriteString(scheme)
	b.WriteString("\"><head><meta charset=\"utf-8\">")
	b.WriteString(`<meta name="viewport" content="width=device-width, initial-scale=1">`)
	b.WriteString(`<meta http-equiv="Content-Security-Policy" content="`)
	b.WriteString(visCSP)
	b.WriteString(`"><style>:root{`)
	b.WriteString(visTokenVarsCSS(tokens))
	b.WriteString(visAccentStepsCSS())
	b.WriteString("--vis-rest:color-mix(in oklab,var(--vis-slot-10) 45%,var(--vis-surface));color-scheme:")
	b.WriteString(scheme)
	b.WriteString(";}")
	b.WriteString(visBaseCSS)
	b.WriteString(visSlotHelpersCSS())
	b.WriteString("</style><script>")
	b.WriteString(visBootstrapJS)
	b.WriteString("</script></head><body>")
	b.WriteString(body)
	b.WriteString("</body></html>")
	return b.String()
}

func visThemeUpdateJS(t *theme.Tokens, sansFont string) string {
	scheme := "light"
	if t.Dark {
		scheme = "dark"
	}
	tokJSON, err := json.Marshal(visThemeTokens(t, sansFont))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("window.__droiApplyTheme && window.__droiApplyTheme(%q, %s)", scheme, string(tokJSON))
}

func parseVisHeightTitle(title string) (float32, bool) {
	raw, ok := strings.CutPrefix(title, visHeightTitlePrefix)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0, false
	}
	return clampVisHeight(float32(n)), true
}

func clampVisHeight(h float32) float32 {
	if h < visMinHeight {
		return visMinHeight
	}
	if h > visMaxHeight {
		return visMaxHeight
	}
	return h
}

func visContentHash(html string) string {
	sum := sha256.Sum256([]byte(html))
	return hex.EncodeToString(sum[:8])
}

// visualizationPending draws a calm placeholder while a `<droid-visualization>`
// block is still streaming in.
func visualizationPending(k *kit.Kit, titleFn func() string) {
	t := k.T
	ui.Row().Role(ui.RoleStatus).Label(l10n.L("Rendering chart…")).Style(
		s.Width(s.Fill),
		s.Padding(k.Px(10), k.Px(12)),
		s.Gap(k.Px(8)),
		s.Align(s.Center),
		s.Radius(k.Px(8)),
		s.Background(t.Card),
		s.BorderWidth(1),
		s.BorderColor(t.Border),
	).Children(func() {
		k.Icon("chart-column", 14, t.MutedForeground)
		kit.TextOf(k, func() string {
			if title := titleFn(); title != "" {
				return title + " — " + l10n.L("Rendering chart…")
			}
			return l10n.L("Rendering chart…")
		}, 12, 18).Style(s.TextColor(t.MutedForeground), s.Shrink(1))
	})
}

// visualizationFallback draws a native card when no host WebView factory is
// available (for example, in headless Tester runs or hosts without WebView).
func visualizationFallback(k *kit.Kit, title string) {
	t := k.T
	label := title
	if label == "" {
		label = l10n.L("Interactive visualization")
	}
	ui.Column().Role(ui.RoleRegion).Label(label).Style(
		s.Width(s.Fill),
		s.Padding(k.Px(10), k.Px(12)),
		s.Gap(k.Px(4)),
		s.Radius(k.Px(8)),
		s.Background(t.Card),
		s.BorderWidth(1),
		s.BorderColor(t.Border),
	).Children(func() {
		ui.Row().Style(s.Gap(k.Px(6)), s.Align(s.Center)).Children(func() {
			k.Icon("chart-column", 14, t.MutedForeground)
			k.Text(label, 13, 18).Style(s.FontWeight(s.Medium), s.TextColor(t.Foreground), s.Shrink(1))
		})
		k.Text(l10n.L("Visualization requires a desktop window to render."), 12, 17).Style(s.TextColor(t.MutedForeground))
	})
}

// visualizationBlock mounts a sandboxed embedded system WebView for one
// `<droid-visualization>` fragment, syncing height and theme reactively and
// destroying the WebView on unmount.
func (v *View) visualizationBlock(html string, title string) {
	k := v.kit()
	if v.env.NewWebView == nil {
		visualizationFallback(k, title)
		return
	}

	t0 := k.T
	wv, err := v.env.NewWebView(mygo.WebViewOptions{
		BackgroundColor:   cssColor(t0.Background),
		Transparent:       true,
		ScrollToContainer: true,
		Page: mygo.PageOptions{
			Untrusted: true,
		},
	})
	if err != nil || wv == nil {
		visualizationFallback(k, title)
		return
	}

	heightSig := ui.NewSignal[float32](visDefaultHeight)
	post := v.postUI
	destroyed := false
	loadedInitial := false

	pg := wv.Page()
	pg.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions {
		return nil
	})
	offNav := pg.OnWillNavigate(func(ev *mygo.NavigateEvent) {
		if loadedInitial && ev.URL != "" && ev.URL != "about:blank" {
			ev.PreventDefault()
		}
	})
	offTitle := pg.OnPageTitleUpdated(func(ev *mygo.TitleEvent) {
		if h, ok := parseVisHeightTitle(ev.Title); ok {
			post(func() {
				if !destroyed {
					heightSig.Set(h)
				}
			})
		}
	})
	offLoad := pg.OnDidFinishLoad(func() {
		loadedInitial = true
		go func() {
			res, err := pg.Eval("window.__droiMeasureHeight ? window.__droiMeasureHeight() : Math.ceil(document.body ? document.body.scrollHeight : 0)")
			if err != nil {
				return
			}
			if f, ok := res.(float64); ok && f > 0 {
				h := clampVisHeight(float32(f))
				post(func() {
					if !destroyed {
						heightSig.Set(h)
					}
				})
			}
		}()
	})

	doc := buildVisualizationDocument(html, t0, k.Sans)
	pg.LoadHTML(doc, "")

	ui.Watch(func() theme.Name {
		return v.kit().T.Name
	}, func(next, prev theme.Name) {
		if destroyed || next == prev {
			return
		}
		cur := v.kit()
		_ = wv.SetBackgroundColor(cssColor(cur.T.Background))
		if js := visThemeUpdateJS(cur.T, cur.Sans); js != "" {
			go func() { _, _ = pg.Eval(js) }()
		}
	})

	if v.env.Suspended != nil {
		ui.Watch(v.env.Suspended.Get, func(suspended, prev bool) {
			if destroyed || suspended == prev {
				return
			}
			if suspended {
				pg.Suspend(nil)
			} else {
				pg.Resume()
			}
		})
	}

	ui.OnCleanup(func() {
		destroyed = true
		offNav()
		offTitle()
		offLoad()
		wv.Destroy()
	})

	label := title
	if label == "" {
		label = l10n.L("Interactive visualization")
	}
	ui.WebView(wv).Label(label).Style(
		s.Width(s.Fill),
		s.Radius(k.Px(8)),
		s.Height(func() s.Length { return s.Px(heightSig.Get()) }),
	)
}
