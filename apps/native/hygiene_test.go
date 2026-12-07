package main

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The desktop app builds with CGO_ENABLED=0 (AGENTS.md); only the iOS example
// under phone/ links with Xcode's clang.
func TestDesktopAppDoesNotImportCgo(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == "phone" || (path != "." && strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"C"` {
				t.Errorf("%s: desktop app must not import cgo (\"C\"); it builds with CGO_ENABLED=0", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

type colorExemption struct {
	file   string
	match  string
	reason string
}

// Views take their colours from theme.Tokens or dashkit.Palette (AGENTS.md),
// not raw s.Hex/s.RGB/s.RGBA/s.Oklch/color.RGBA calls or #rrggbb literals.
func TestViewsUseThemeTokensForColors(t *testing.T) {
	exemptions := []colorExemption{
		{
			file:   "internal/app/new_session.go",
			match:  `droiMarkSVG`,
			reason: "Droi brand mark SVG accent circle (#34c77b)",
		},
	}
	used := make([]bool, len(exemptions))

	rawColorRe := regexp.MustCompile(`\b(?:s|style)\.(?:Hex|ParseHex|RGB|RGBA|Oklch|P3|LightDark)\(|\bcolor\.(?:RGBA|NRGBA)\{|#[0-9a-fA-F]{6}\b`)
	dirs := []string{"internal/app", "pkg/sessionview", "pkg/settingsview"}

	for _, root := range dirs {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			slashPath := filepath.ToSlash(path)
			code := stripGoComments(src)
			for i, line := range strings.Split(code, "\n") {
				loc := rawColorRe.FindString(line)
				if loc == "" {
					continue
				}
				allowed := false
				for idx, ex := range exemptions {
					if ex.file == slashPath && strings.Contains(line, ex.match) {
						used[idx] = true
						allowed = true
						break
					}
				}
				if !allowed {
					t.Errorf("%s:%d: hardcoded colour %q in view; add a token in pkg/theme instead", slashPath, i+1, loc)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	for i, ex := range exemptions {
		if !used[i] {
			t.Errorf("stale colour exemption for %s (%s): remove it if no longer needed", ex.file, ex.reason)
		}
	}
}

func stripGoComments(src []byte) string {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, scanner.ScanComments)

	out := slices.Clone(src)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT {
			continue
		}
		start := file.Offset(pos)
		end := start + len(lit)
		for i := start; i < end && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	return string(out)
}

// Local checkouts (go work use <checkout> or local/droid-sdk-go replace in
// go.mod) are for local development only and must never be committed (AGENTS.md).
func TestGoWorkspaceAndModHaveNoLocalPins(t *testing.T) {
	workBytes, err := os.ReadFile("../../go.work")
	if err != nil {
		t.Fatalf("read go.work: %v", err)
	}
	uses, workReplaces := parseGoWork(string(workBytes))
	if !slices.Equal(uses, []string{"./apps/native"}) {
		t.Errorf("go.work must only use ./apps/native, got %v", uses)
	}
	if len(workReplaces) > 0 {
		t.Errorf("go.work must not contain replace directives, got %v", workReplaces)
	}

	modBytes, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	for _, rep := range parseGoModReplaces(string(modBytes)) {
		if rep.oldMod == "github.com/kkkk2323/droid-sdk-go" || strings.HasPrefix(rep.oldMod, "github.com/kkkk2323/droid-sdk-go/") {
			t.Errorf("go.mod must not replace droid-sdk-go (%s); tag droid-sdk-go and bump require instead", rep.raw)
		}
		if isLocalReplaceTarget(rep.newTarget, rep.newVersion) {
			t.Errorf("go.mod replace points to a local path (%s)", rep.raw)
		}
	}
}

type modReplace struct {
	oldMod     string
	newTarget  string
	newVersion string
	raw        string
}

func parseGoWork(src string) (uses []string, replaces []string) {
	inUse := false
	inReplace := false
	for _, rawLine := range strings.Split(src, "\n") {
		line := strings.TrimSpace(stripLineComment(rawLine))
		if line == "" {
			continue
		}
		if line == ")" {
			inUse = false
			inReplace = false
			continue
		}
		if line == "use (" {
			inUse = true
			continue
		}
		if line == "replace (" {
			inReplace = true
			continue
		}
		if strings.HasPrefix(line, "use ") {
			uses = append(uses, strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "use ")), `"`))
			continue
		}
		if strings.HasPrefix(line, "replace ") {
			replaces = append(replaces, line)
			continue
		}
		if inUse {
			uses = append(uses, strings.Trim(line, `"`))
		} else if inReplace {
			replaces = append(replaces, line)
		}
	}
	return uses, replaces
}

func parseGoModReplaces(src string) []modReplace {
	var out []modReplace
	inReplace := false
	for _, rawLine := range strings.Split(src, "\n") {
		line := strings.TrimSpace(stripLineComment(rawLine))
		if line == "" {
			continue
		}
		if line == ")" {
			inReplace = false
			continue
		}
		if line == "replace (" {
			inReplace = true
			continue
		}
		body := ""
		if strings.HasPrefix(line, "replace ") {
			body = strings.TrimSpace(strings.TrimPrefix(line, "replace "))
		} else if inReplace {
			body = line
		}
		if body == "" {
			continue
		}
		before, after, ok := strings.Cut(body, "=>")
		if !ok {
			continue
		}
		oldFields := strings.Fields(before)
		newFields := strings.Fields(after)
		rep := modReplace{raw: line}
		if len(oldFields) > 0 {
			rep.oldMod = strings.Trim(oldFields[0], `"`)
		}
		if len(newFields) > 0 {
			rep.newTarget = strings.Trim(newFields[0], `"`)
		}
		if len(newFields) > 1 {
			rep.newVersion = newFields[1]
		}
		out = append(out, rep)
	}
	return out
}

func isLocalReplaceTarget(target, version string) bool {
	if target == "." || target == ".." ||
		strings.HasPrefix(target, "./") ||
		strings.HasPrefix(target, "../") ||
		strings.HasPrefix(target, "/") ||
		strings.HasPrefix(target, "~") ||
		(len(target) >= 2 && target[1] == ':') {
		return true
	}
	return version == ""
}

func stripLineComment(s string) string {
	if i := strings.Index(s, "//"); i >= 0 {
		return s[:i]
	}
	return s
}

// Product UI and CLI help link directly to these headings in apps/native/README.md
// (internal/app/remote_view.go, internal/relay/cmd.go, and root README.md).
func TestNativeReadmeKeepsProdLinkedAnchors(t *testing.T) {
	src, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatalf("read apps/native/README.md: %v", err)
	}
	slugs := markdownHeadingSlugs(string(src))
	required := []string{
		"droi-host-on-linux",
		"a-relay-reaching-a-computer-from-anywhere",
		"behind-a-reverse-proxy",
	}
	for _, want := range required {
		if !slugs[want] {
			t.Errorf("apps/native/README.md is missing required heading anchor #%s (linked from shipped UI/CLI)", want)
		}
	}
}

var markdownHeadingRe = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
var markdownInlineLinkRe = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)

func markdownHeadingSlugs(src string) map[string]bool {
	slugs := make(map[string]bool)
	counts := make(map[string]int)
	var fence string

	for _, rawLine := range strings.Split(src, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			marker := trimmed[:3]
			if fence == "" {
				fence = marker
			} else if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		m := markdownHeadingRe.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		base := githubSlug(m[2])
		if base == "" {
			continue
		}
		n := counts[base]
		counts[base] = n + 1
		if n == 0 {
			slugs[base] = true
		} else {
			slugs[fmt.Sprintf("%s-%d", base, n)] = true
		}
	}
	return slugs
}

func githubSlug(heading string) string {
	heading = strings.TrimRight(heading, "# ")
	heading = markdownInlineLinkRe.ReplaceAllString(heading, "$1")
	heading = strings.ReplaceAll(heading, "`", "")
	heading = strings.ToLower(strings.TrimSpace(heading))

	var b strings.Builder
	for _, r := range heading {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

var (
	inlineCodeSpanRe = regexp.MustCompile("`[^`]*`")
	markdownLinkRe   = regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)
)

// Every relative Markdown link in the repository resolves to an existing file
// (and heading anchor, when present), every skill frontmatter uses standard
// keys with name == directory, and skills-lock.json matches .agents/skills/.
func TestMarkdownLinksAndSkillsAreConsistent(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	slugCache := make(map[string]map[string]bool)
	slugsFor := func(absPath string) (map[string]bool, error) {
		if s, ok := slugCache[absPath]; ok {
			return s, nil
		}
		b, err := os.ReadFile(absPath)
		if err != nil {
			return nil, err
		}
		s := markdownHeadingSlugs(string(b))
		slugCache[absPath] = s
		return s, nil
	}

	err = filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".worktrees", "node_modules", ".expo", "dist", "build", "out":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "CHANGELOG.md" {
			return nil
		}

		rawBytes, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var fence string
		for idx, rawLine := range strings.Split(string(rawBytes), "\n") {
			line := strings.TrimRight(rawLine, "\r")
			trimmed := strings.TrimLeft(line, " \t")
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				marker := trimmed[:3]
				if fence == "" {
					fence = marker
				} else if strings.HasPrefix(trimmed, fence) {
					fence = ""
				}
				continue
			}
			if fence != "" {
				continue
			}
			scrubbed := inlineCodeSpanRe.ReplaceAllString(line, " ")
			for _, m := range markdownLinkRe.FindAllStringSubmatch(scrubbed, -1) {
				target := strings.TrimSpace(m[1])
				if target == "" ||
					strings.HasPrefix(target, "http://") ||
					strings.HasPrefix(target, "https://") ||
					strings.HasPrefix(target, "mailto:") ||
					strings.HasPrefix(target, "droi://") {
					continue
				}
				pathPart, anchor, hasAnchor := strings.Cut(target, "#")
				targetAbs := path
				if pathPart != "" {
					targetAbs = filepath.Clean(filepath.Join(filepath.Dir(path), filepath.FromSlash(pathPart)))
				}
				info, statErr := os.Stat(targetAbs)
				if statErr != nil {
					t.Errorf("%s:%d: broken markdown link %q", relSlash, idx+1, target)
					continue
				}
				if hasAnchor && anchor != "" && !info.IsDir() && strings.HasSuffix(strings.ToLower(targetAbs), ".md") {
					slugs, slugErr := slugsFor(targetAbs)
					if slugErr != nil {
						t.Errorf("%s:%d: read anchor target %q: %v", relSlash, idx+1, target, slugErr)
						continue
					}
					if !slugs[anchor] {
						t.Errorf("%s:%d: missing heading anchor #%s in %q", relSlash, idx+1, anchor, target)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	allowedFrontmatterKeys := map[string]bool{
		"name":                     true,
		"description":              true,
		"disable-model-invocation": true,
		"argument-hint":            true,
		"user-invocable":           true,
	}

	skillsDir := filepath.Join(repoRoot, ".agents", "skills")
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		t.Fatalf("read .agents/skills: %v", err)
	}
	var dirSkills []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if !entry.IsDir() {
			t.Errorf(".agents/skills/%s: expected skill directory", entry.Name())
			continue
		}
		skillName := entry.Name()
		dirSkills = append(dirSkills, skillName)
		skillPath := filepath.Join(skillsDir, skillName, "SKILL.md")
		src, err := os.ReadFile(skillPath)
		if err != nil {
			t.Errorf(".agents/skills/%s/SKILL.md: %v", skillName, err)
			continue
		}
		fields, ok := parseSkillFrontmatter(string(src))
		if !ok {
			t.Errorf(".agents/skills/%s/SKILL.md: missing YAML frontmatter", skillName)
			continue
		}
		for key := range fields {
			if !allowedFrontmatterKeys[key] {
				t.Errorf(".agents/skills/%s/SKILL.md: non-standard frontmatter key %q", skillName, key)
			}
		}
		if got := fields["name"]; got != skillName {
			t.Errorf(".agents/skills/%s/SKILL.md: frontmatter name %q != folder %q", skillName, got, skillName)
		}
		if strings.TrimSpace(fields["description"]) == "" {
			t.Errorf(".agents/skills/%s/SKILL.md: empty frontmatter description", skillName)
		}
	}
	slices.Sort(dirSkills)

	lockBytes, err := os.ReadFile(filepath.Join(repoRoot, "skills-lock.json"))
	if err != nil {
		t.Fatalf("read skills-lock.json: %v", err)
	}
	var lock struct {
		Skills map[string]json.RawMessage `json:"skills"`
	}
	if err := json.Unmarshal(lockBytes, &lock); err != nil {
		t.Fatalf("parse skills-lock.json: %v", err)
	}
	lockSkills := slices.Sorted(maps.Keys(lock.Skills))
	if !slices.Equal(dirSkills, lockSkills) {
		t.Errorf("skills-lock.json keys %v != .agents/skills directories %v", lockSkills, dirSkills)
	}
}

func parseSkillFrontmatter(src string) (map[string]string, bool) {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	if !strings.HasPrefix(src, "---\n") {
		return nil, false
	}
	rest := src[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return nil, false
	}
	fields := make(map[string]string)
	for _, line := range strings.Split(rest[:end], "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		fields[strings.TrimSpace(key)] = val
	}
	return fields, true
}
