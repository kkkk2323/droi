// Sandboxed HTML document builder for `<droid-visualization>` fragments.
// Shared by the Phone App (React Native WebView on iOS and sandboxed iframe on web).

export interface VisualizationThemeTokens {
  scheme: 'light' | 'dark'
  text: string
  textSecondary: string
  textTertiary?: string
  surface: string
  surfaceRaised: string
  hover: string
  border: string
  borderStrong: string
  accent: string
  accentInk: string
  codeBg: string
  success: string
  warning: string
  error: string
}

export interface VisualizationDocumentOptions {
  id: string
  theme: VisualizationThemeTokens
  d3Script?: string
}

export const VIS_HEIGHT_MSG = 'droi:vis-height'
export const VIS_THEME_MSG = 'droi:vis-theme'
export const VIS_DEFAULT_HEIGHT = 220
export const VIS_MIN_HEIGHT = 64
export const VIS_MAX_HEIGHT = 2400

const VIS_SLOTS_LIGHT = [
  '#e85200',
  '#2e86c1',
  '#009e73',
  '#b8860b',
  '#0072b2',
  '#b25c8c',
  '#c25400',
  '#2f8577',
  '#8e3480',
  '#7a716b',
  '#d72d17',
  '#4f8f41',
] as const

const VIS_SLOTS_DARK = [
  '#ff5a00',
  '#56b4e9',
  '#1fbf95',
  '#f0e442',
  '#3d9be0',
  '#d98cb8',
  '#f26a15',
  '#4fc4b0',
  '#c160b0',
  '#9a928c',
  '#f0442e',
  '#6fae5d',
] as const

const VIS_D3_PLACEHOLDER = /<script\b[^>]*\bdata-runtime\s*=\s*["']?d3["']?[^>]*>\s*<\/script\s*>/gi
const VIS_SCRIPT_CLOSE = /<\/script/gi

const VIS_CSP = [
  "default-src 'none'",
  "script-src 'unsafe-inline' 'unsafe-eval'",
  "style-src 'unsafe-inline'",
  'img-src data: blob:',
  'media-src data: blob:',
  "connect-src 'none'",
  "frame-src 'none'",
  "worker-src 'none'",
  "form-action 'none'",
  "base-uri 'none'",
].join('; ')

const VIS_BASE_CSS = `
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

export function clampVisualizationHeight(height: number): number {
  if (!Number.isFinite(height) || height <= 0) return VIS_DEFAULT_HEIGHT
  return Math.max(VIS_MIN_HEIGHT, Math.min(VIS_MAX_HEIGHT, Math.ceil(height)))
}

export function visualizationNeedsD3(fragment: string): boolean {
  VIS_D3_PLACEHOLDER.lastIndex = 0
  return VIS_D3_PLACEHOLDER.test(fragment)
}

export function visualizationTokenMap(theme: VisualizationThemeTokens): Record<string, string> {
  const slots = theme.scheme === 'dark' ? VIS_SLOTS_DARK : VIS_SLOTS_LIGHT
  const tokens: Record<string, string> = {
    '--vis-text': theme.text,
    '--vis-text-secondary': theme.textSecondary,
    '--vis-text-tertiary': theme.textTertiary ?? theme.textSecondary,
    '--vis-surface': theme.surface,
    '--vis-surface-raised': theme.surfaceRaised,
    '--vis-hover': theme.hover,
    '--vis-border': theme.border,
    '--vis-border-inner': theme.border,
    '--vis-border-strong': theme.borderStrong,
    '--vis-accent': theme.accent,
    '--vis-accent-ink': theme.accentInk,
    '--vis-code-bg': theme.codeBg,
    '--vis-success': theme.success,
    '--vis-warning': theme.warning,
    '--vis-error': theme.error,
    '--vis-font-sans': 'ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif',
  }
  slots.forEach((color, idx) => {
    tokens[`--vis-slot-${idx + 1}`] = color
  })
  return tokens
}

function accentStepsCss(): string {
  return Array.from({ length: 5 }, (_, idx) => {
    const pct = Math.round(25 + (75 * idx) / 4)
    return `--vis-accent-${idx + 1}:color-mix(in oklab,var(--vis-accent) ${pct}%,var(--vis-surface));`
  }).join('')
}

function slotHelpersCss(): string {
  return Array.from({ length: 12 }, (_, idx) => {
    const n = idx + 1
    return `.vis-fill-${n}{fill:var(--vis-slot-${n});}.vis-stroke-${n}{stroke:var(--vis-slot-${n});}.vis-bg-${n}{background:var(--vis-slot-${n});}`
  }).join('\n')
}

function bootstrapScript(id: string): string {
  return `
(function () {
  var VIS_ID = ${JSON.stringify(id)};
  var HEIGHT_TYPE = ${JSON.stringify(VIS_HEIGHT_MSG)};
  var THEME_TYPE = ${JSON.stringify(VIS_THEME_MSG)};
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

  function postHeight(height) {
    var payload = { type: HEIGHT_TYPE, id: VIS_ID, height: height };
    if (window.ReactNativeWebView && typeof window.ReactNativeWebView.postMessage === "function") {
      try { window.ReactNativeWebView.postMessage(JSON.stringify(payload)); } catch (_) {}
    }
    if (window.parent && window.parent !== window) {
      try { window.parent.postMessage(payload, "*"); } catch (_) {}
    }
  }

  var lastHeight = 0;
  function reportHeight() {
    var body = document.body;
    if (!body) return;
    var h = Math.ceil(Math.max(body.scrollHeight, body.getBoundingClientRect().height));
    if (h > 0 && h !== lastHeight) {
      lastHeight = h;
      postHeight(h);
    }
  }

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

  window.addEventListener("message", function (ev) {
    var data = ev.data;
    if (!data || data.type !== THEME_TYPE) return;
    var root = document.documentElement;
    if (data.scheme === "light" || data.scheme === "dark") {
      root.setAttribute("data-theme", data.scheme);
      root.style.colorScheme = data.scheme;
    }
    if (data.tokens && typeof data.tokens === "object") {
      Object.keys(data.tokens).forEach(function (k) {
        root.style.setProperty(k, data.tokens[k]);
      });
    }
    reportHeight();
  });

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
}

export function buildVisualizationDocument(
  fragment: string,
  options: VisualizationDocumentOptions,
): string {
  const { id, theme, d3Script } = options
  const tokens = visualizationTokenMap(theme)
  const rootVars = Object.entries(tokens)
    .map(([k, v]) => `${k}:${v};`)
    .join('')

  let body = fragment
  if (d3Script && visualizationNeedsD3(body)) {
    const safeD3 = d3Script.replace(VIS_SCRIPT_CLOSE, '<\\/script')
    VIS_D3_PLACEHOLDER.lastIndex = 0
    body = body.replace(VIS_D3_PLACEHOLDER, () => `<script>${safeD3}</script>`)
  }

  return [
    '<!DOCTYPE html>',
    `<html data-theme="${theme.scheme}"><head><meta charset="utf-8">`,
    '<meta name="viewport" content="width=device-width, initial-scale=1">',
    `<meta http-equiv="Content-Security-Policy" content="${VIS_CSP}">`,
    `<style>:root{${rootVars}${accentStepsCss()}--vis-rest:color-mix(in oklab,var(--vis-slot-10) 45%,var(--vis-surface));color-scheme:${theme.scheme};}${VIS_BASE_CSS}${slotHelpersCss()}</style>`,
    `<script>${bootstrapScript(id)}</script>`,
    `</head><body>${body}</body></html>`,
  ].join('')
}
