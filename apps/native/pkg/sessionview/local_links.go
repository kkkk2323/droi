package sessionview

import (
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/kkkk2323/droi/apps/native/pkg/icons"
	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/workstream"
)

const localStatTTL = 2500 * time.Millisecond

type localStatEntry struct {
	exists bool
	isDir  bool
	at     time.Time
}

// localTarget is a parsed local filesystem link.
type localTarget struct {
	Path     string
	DirHint  bool
	Relative bool
}

// localLink is a local link with the state needed for its icon, tooltip,
// menu and click.
type localLink struct {
	target    localTarget
	exists    bool
	isDir     bool
	localMode bool
}

func (m *Markdown) isLocal() bool {
	return m.Local == nil || m.Local()
}

// statPath reports whether path exists and is a directory, caching the answer
// for localStatTTL so paragraph rebuilds do not hit the disk every frame.
func (m *Markdown) statPath(path string) (exists, isDir bool) {
	m.statMu.Lock()
	if e, ok := m.statCache[path]; ok && time.Since(e.at) < localStatTTL {
		m.statMu.Unlock()
		return e.exists, e.isDir
	}
	m.statMu.Unlock()
	if m.statFn != nil {
		exists, isDir = m.statFn(path)
	} else if info, err := os.Stat(path); err == nil {
		exists, isDir = true, info.IsDir()
	}
	m.statMu.Lock()
	if m.statCache == nil || len(m.statCache) >= 256 {
		m.statCache = map[string]localStatEntry{}
	}
	m.statCache[path] = localStatEntry{exists: exists, isDir: isDir, at: time.Now()}
	m.statMu.Unlock()
	return exists, isDir
}

func statOS(path string) (bool, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return false, false
	}
	return true, info.IsDir()
}

func isASCIISchemeChar(c byte, first bool) bool {
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
		return true
	}
	if first {
		return false
	}
	return c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'
}

func hasURIScheme(s string) bool {
	i := strings.IndexByte(s, ':')
	if i <= 0 {
		return false
	}
	for j := 0; j < i; j++ {
		if !isASCIISchemeChar(s[j], j == 0) {
			return false
		}
	}
	return true
}

func isWindowsDrivePath(s string) bool {
	if len(s) < 3 || s[1] != ':' || (s[2] != '/' && s[2] != '\\') {
		return false
	}
	c := s[0]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func trimTrailingSep(s string) string {
	if s == "" || s == "/" || (isWindowsDrivePath(s) && len(s) == 3) {
		return s
	}
	t := strings.TrimRight(s, `/\`)
	if t == "" {
		return "/"
	}
	return t
}

func looksLikeRelativePath(s string) bool {
	if s == "" || s == "." || s == ".." || strings.HasPrefix(s, "//") || strings.HasPrefix(s, `\\`) {
		return false
	}
	if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, `.\`) || strings.HasPrefix(s, `..\`) {
		return true
	}
	if strings.ContainsAny(s, `/\`) {
		return true
	}
	return len(pathExt(s)) > 1
}

// pathExt returns s's extension including its dot, treating both / and \ as
// separators so Windows paths parse the same way on every platform.
func pathExt(s string) string {
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.LastIndexByte(s, '.'); i > 0 {
		return s[i:]
	}
	return ""
}

func parseFileURL(raw string) (localTarget, bool) {
	rest := raw[len("file:"):]
	if strings.HasPrefix(rest, "//") {
		rest = rest[2:]
		if !isWindowsDrivePath(rest) {
			if i := strings.IndexAny(rest, `/\`); i >= 0 {
				host := rest[:i]
				if host != "" && !strings.EqualFold(host, "localhost") {
					rest = "//" + rest
				} else {
					rest = rest[i:]
				}
			} else {
				return localTarget{}, false
			}
		}
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	if decoded, err := url.PathUnescape(rest); err == nil {
		rest = decoded
	}
	if rest == "" {
		return localTarget{}, false
	}
	dirHint := strings.HasSuffix(rest, "/") || strings.HasSuffix(rest, `\`)
	switch {
	case strings.HasPrefix(rest, "/") && isWindowsDrivePath(rest[1:]):
		rest = rest[1:]
	case isWindowsDrivePath(rest):
	case strings.HasPrefix(rest, "/"):
		if strings.HasPrefix(rest, "//") {
			// UNC path from a non-local host.
		}
	default:
		return localTarget{}, false
	}
	return localTarget{Path: trimTrailingSep(rest), DirHint: dirHint || strings.HasSuffix(rest, "/") || strings.HasSuffix(rest, `\`)}, true
}

// parseLocalPath parses a local filesystem destination from Markdown: file://
// URLs, ~/ paths, Unix absolute paths, Windows drive paths, and relative paths
// that look like paths and exist under cwd. stat supplies the existence check
// used for relative paths so callers can cache it.
func parseLocalPath(raw, cwd string, stat func(string) (bool, bool)) (localTarget, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "#") {
		return localTarget{}, false
	}
	if stat == nil {
		stat = statOS
	}
	if strings.HasPrefix(strings.ToLower(s), "file:") {
		return parseFileURL(s)
	}
	if s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return localTarget{}, false
		}
		if s == "~" {
			return localTarget{Path: filepath.Clean(home), DirHint: true}, true
		}
		dirHint := strings.HasSuffix(s, "/") || strings.HasSuffix(s, `\`)
		rest := filepath.FromSlash(strings.ReplaceAll(s[2:], `\`, "/"))
		p := filepath.Join(home, rest)
		return localTarget{Path: trimTrailingSep(filepath.Clean(p)), DirHint: dirHint}, true
	}
	if isWindowsDrivePath(s) {
		dirHint := strings.HasSuffix(s, "/") || strings.HasSuffix(s, `\`)
		return localTarget{Path: trimTrailingSep(s), DirHint: dirHint}, true
	}
	if strings.HasPrefix(s, "/") {
		if strings.HasPrefix(s, "//") {
			return localTarget{}, false
		}
		dirHint := strings.HasSuffix(s, "/")
		return localTarget{Path: trimTrailingSep(s), DirHint: dirHint}, true
	}
	if hasURIScheme(s) {
		return localTarget{}, false
	}
	if cwd == "" || !looksLikeRelativePath(s) {
		return localTarget{}, false
	}
	rel := filepath.FromSlash(strings.ReplaceAll(s, `\`, "/"))
	p := filepath.Join(cwd, rel)
	exists, isDir := stat(p)
	if !exists {
		return localTarget{}, false
	}
	dirHint := isDir || strings.HasSuffix(s, "/") || strings.HasSuffix(s, `\`)
	return localTarget{Path: trimTrailingSep(filepath.Clean(p)), DirHint: dirHint, Relative: true}, true
}

func (m *Markdown) resolveLocalLink(raw string) (localLink, bool) {
	cwd := ""
	if m.Cwd != nil {
		cwd = strings.TrimSpace(m.Cwd())
	}
	target, ok := parseLocalPath(raw, cwd, m.statPath)
	if !ok {
		return localLink{}, false
	}
	exists, isDir := m.statPath(target.Path)
	if target.DirHint {
		isDir = true
	}
	return localLink{target: target, exists: exists, isDir: isDir, localMode: m.isLocal()}, true
}

func isWebLink(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isOpenableExternalLink(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:")
}

// openLink opens web/mailto links in the browser and existing local files or
// folders with the system's default application, only while this computer is
// the one running the Session.
func (m *Markdown) openLink(raw string) {
	u := strings.TrimSpace(raw)
	if isOpenableExternalLink(u) {
		if c := ui.Current(); c != nil {
			c.OpenURL(u)
		}
		return
	}
	link, ok := m.resolveLocalLink(u)
	if !ok || !link.localMode || !link.exists {
		return
	}
	fn := m.OpenLocal
	if fn == nil {
		fn = openLocalPath
	}
	_ = fn(link.target.Path)
}

func (m *Markdown) revealLocal(path string) {
	if !m.isLocal() {
		return
	}
	exists, _ := m.statPath(path)
	if !exists {
		return
	}
	fn := m.RevealLocal
	if fn == nil {
		fn = revealLocalPath
	}
	_ = fn(path)
}

func (m *Markdown) ordinaryLinkIcon(k *kit.Kit, dest string, size float32) (markdown.InlineObject, bool) {
	if isWebLink(dest) {
		return badgeIconObject(k, "globe", size), true
	}
	link, ok := m.resolveLocalLink(dest)
	if !ok {
		return markdown.InlineObject{}, false
	}
	iconName := "file-text"
	if link.isDir {
		iconName = "folder"
	}
	return badgeIconObject(k, iconName, size), true
}

// inkCenterAboveBaseline is the measured center of link text ink above the
// baseline, in ems. It places the badge on the visual middle of the adjacent
// CJK or Latin glyphs instead of the baseline.
const inkCenterAboveBaseline = 0.36

// badgeMetrics returns the V3-A micro badge's side, trailing gap and Lucide
// icon size in DIPs for text of size DIPs. The box follows the text size, so
// Comfortable 15px gets an 18px box with a 12px icon and Compact 13px gets a
// 16px box with an 11px icon.
func badgeMetrics(size float32) (side, gap, icon float32) {
	side = float32(math.Round(float64(size) * 1.2))
	side = max(15, min(22, side))
	gap = float32(math.Round(float64(size) / 3))
	gap = max(3, min(8, gap))
	icon = float32(math.Round(float64(side) * 2 / 3))
	return side, gap, icon
}

// badgeIconObject paints the V3-A micro badge: a neutral rounded square
// followed by breathing room before the link text. Its Height and Depth place
// the square's middle at inkCenterAboveBaseline of the text size above the
// baseline.
func badgeIconObject(k *kit.Kit, name string, size float32) markdown.InlineObject {
	t := k.T
	side, gap, iconSize := badgeMetrics(size)
	radius := k.Px(4)
	svg := icons.Stroked(name, 2)
	center := float32(0) // above baseline
	if size > 0 {
		center = size * inkCenterAboveBaseline
	}
	height := center + side/2
	depth := side - height
	if depth < 0 {
		depth = 0
		height = side
	}
	return markdown.InlineObject{
		Width: side + gap, Height: height, Depth: depth,
		Draw: func(p *ui.Painter, r ui.Rect) {
			box := ui.Rect{X: r.X, Y: r.Y + (r.H-side)/2, W: side, H: side}
			p.Fill(box, t.Muted.Alpha(0.85), radius)
			p.Border(box, t.Border.Alpha(0.55), 1, radius)
			iconRect := ui.Rect{
				X: box.X + (side-iconSize)/2,
				Y: box.Y + (side-iconSize)/2,
				W: iconSize, H: iconSize,
			}
			p.Icon(svg, iconRect, t.MutedForeground)
		},
	}
}

func localBaseName(p string) string {
	trimmed := strings.TrimRight(p, `/\`)
	if trimmed == "" {
		return p
	}
	if i := strings.LastIndexAny(trimmed, `/\`); i >= 0 {
		name := trimmed[i+1:]
		if name == "" {
			return trimmed
		}
		return name
	}
	return trimmed
}

func shortenHomePath(p, home string) string {
	if home == "" {
		return p
	}
	home = strings.TrimRight(home, `/\`)
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+"/") || strings.HasPrefix(p, home+`\`) {
		return "~" + p[len(home):]
	}
	return p
}

// compactDisplayPath shortens a long path in the middle so the tooltip's
// action stays visible beside it.
func compactDisplayPath(p string) string {
	const maxRunes = 42
	r := []rune(p)
	if len(r) <= maxRunes {
		return p
	}
	const head = 14
	tail := maxRunes - head - 1
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

func compactWebURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.TrimSpace(raw)
	}
	s := u.Host
	if p := strings.TrimSuffix(u.Path, "/"); p != "" {
		s += p
	}
	if u.RawQuery != "" {
		s += "?" + u.RawQuery
	}
	return s
}

func (m *Markdown) ordinaryLinkPreview(k *kit.Kit, dest string) func(tip ui.Element) {
	if isWebLink(dest) {
		return func(tip ui.Element) {
			t := k.T
			host := compactWebURL(dest)
			if u, err := url.Parse(strings.TrimSpace(dest)); err == nil && u.Host != "" {
				host = u.Host
			}
			styleLinkTip(k, t, tip)
			linkTipHeader(k, t, nil, "globe", host)
			linkTipLine2(k, t, compactWebURL(dest)+" · "+l10n.L("Click to open in browser"))
		}
	}
	if _, ok := m.resolveLocalLink(dest); !ok {
		return nil
	}
	return func(tip ui.Element) {
		link, ok := m.resolveLocalLink(dest)
		if !ok {
			return
		}
		t := k.T
		name := localBaseName(link.target.Path)
		icon := "file-text"
		if link.isDir {
			icon = "folder"
		}
		styleLinkTip(k, t, tip)
		linkTipHeader(k, t, nil, icon, name)
		home, _ := os.UserHomeDir()
		short := compactDisplayPath(shortenHomePath(link.target.Path, home))
		var line2 string
		switch {
		case !link.localMode:
			line2 = short + " · " + l10n.L("Only available on this computer")
		case !link.exists:
			if link.isDir {
				line2 = short + " · " + l10n.L("Folder not found")
			} else {
				line2 = short + " · " + l10n.L("File not found")
			}
		case link.isDir:
			line2 = short + " · " + l10n.L("Click to open folder")
		default:
			line2 = short + " · " + l10n.L("Click to open")
		}
		linkTipLine2(k, t, line2)
	}
}

// linkMenu builds the context menu of a link: Open/Show in Folder/Copy path for
// local files, Open link/Copy link for web links, and the view's own menu for
// Workstream links and others.
func (m *Markdown) linkMenu(menu *ui.Menu, dest string) {
	if _, _, ok := workstream.ParseLink(dest); ok {
		return
	}
	if isWebLink(dest) {
		menu.Item(l10n.L("Open link")).OnClick(func() { m.openLink(dest) })
		menu.Item(l10n.L("Copy link")).OnClick(func() {
			if c := ui.Current(); c != nil {
				c.WriteClipboard(dest)
			}
		})
		menu.Separator()
		menu.EditItems()
		return
	}
	link, ok := m.resolveLocalLink(dest)
	if !ok {
		return
	}
	if link.localMode && link.exists {
		menu.Item(l10n.L("Open")).OnClick(func() { m.openLink(dest) })
		menu.Item(l10n.L("Show in Folder")).OnClick(func() { m.revealLocal(link.target.Path) })
	}
	menu.Item(l10n.L("Copy path")).OnClick(func() {
		if c := ui.Current(); c != nil {
			c.WriteClipboard(link.target.Path)
		}
	})
	menu.Separator()
	menu.EditItems()
}
