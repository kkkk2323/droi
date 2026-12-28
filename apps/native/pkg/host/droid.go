package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// MinDroid is the oldest droid this release starts its Daemon from: the
// build the Go SDK's protocol was checked against. Raise it when Droi
// starts using what only a newer Daemon offers.
const MinDroid = "0.233.0"

// hiddenToolsDroid is the first droid whose initialize_session takes llm ids
// and MCP selectors (mcp:<server>/<tool>) in disabledToolIds.
const hiddenToolsDroid = "1.2.0"

// overlaySkillsDroid is the oldest droid known to take skills in its
// --settings file: read in 1.32.3's sources, and run on 1.32.4. What an
// older one does with the key was not checked, so it gets none.
const overlaySkillsDroid = "1.32.3"

// overlaySkills is skills for a droid of version: none for one older than
// overlaySkillsDroid. A version that cannot be read is taken for a newer one.
func overlaySkills(version string, skills map[string]string) map[string]string {
	if olderThan(version, overlaySkillsDroid) {
		return nil
	}
	return skills
}

// OlderThanMinDroid reports that version, as `droid --version` prints it,
// is older than MinDroid. A version it cannot read is not.
func OlderThanMinDroid(version string) bool { return olderThan(version, MinDroid) }

// visualCaptureDroid is the first droid that injects its own visual capture
// rules and offers the capture skill to an ordinary Session. Confirmed
// absent in 1.36.1 and present in 1.39.0; older versions get Droi's own
// one-sentence trigger instead.
const visualCaptureDroid = "1.39.0"

// VisualCaptureRules reports that droid of version injects its own visual
// capture rules and offers the capture skill; a version it cannot read is
// taken for a newer one.
func VisualCaptureRules(version string) bool { return !olderThan(version, visualCaptureDroid) }

// ProactiveVisualCapture reports whether droid's visual capture is on: the
// user's proactiveVisualCapture in the shared settings.json, or droid's
// default (true) when the file or the key is absent or unreadable.
func (h *Host) ProactiveVisualCapture() bool {
	path := filepath.Join(h.SharedFactoryHome(), "settings.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	raw, ok, err := jsonKey(b, "proactiveVisualCapture")
	if err != nil || !ok {
		return true
	}
	var on bool
	if err := json.Unmarshal(raw, &on); err != nil {
		return true
	}
	return on
}

// olderThan reports that version is older than least; a version it cannot
// read is not.
func olderThan(version, least string) bool {
	have, ok := droidSemver(version)
	if !ok {
		return false
	}
	want, _ := droidSemver(least)
	for i := range have {
		if have[i] != want[i] {
			return have[i] < want[i]
		}
	}
	return false
}

func droidSemver(s string) ([3]int, bool) {
	var v [3]int
	core, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(s), "v"), "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func droidBinary() string {
	if runtime.GOOS == "windows" {
		return "droid.exe"
	}
	return "droid"
}

// LocateDroid finds the `droid` executable: the settings override, then
// PATH, then the folders its installer uses. "" when there is none.
func LocateDroid(override, pathEnv, home string) string {
	exists := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
	if override != "" && exists(override) {
		return override
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		if p := filepath.Join(dir, droidBinary()); exists(p) {
			return p
		}
	}
	for _, dir := range droidInstallDirs(runtime.GOOS, home) {
		if p := filepath.Join(dir, droidBinary()); exists(p) {
			return p
		}
	}
	return ""
}

// droidInstallDirs are where the CLI's installer puts `droid`: ~/.local/bin,
// and ~/bin on Windows.
func droidInstallDirs(goos, home string) []string {
	local := filepath.Join(home, ".local", "bin")
	if goos == "windows" {
		return []string{filepath.Join(home, "bin"), local}
	}
	return []string{local}
}

// DroidBuild is which `droid` file a Daemon was started from. The CLI
// replaces its executable when it updates itself; a running Daemon keeps
// the old build and its model catalog until it is restarted.
type DroidBuild struct {
	Path  string
	Ino   uint64
	Mtime time.Time
}

// BuildOf stats path; nil when it cannot.
func BuildOf(path string) *DroidBuild {
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	return &DroidBuild{Path: path, Ino: inode(st), Mtime: st.ModTime()}
}

// Replaced reports that the file at the build's path is no longer the one
// the Daemon started from. A file missing mid-update is not newer yet.
func (b *DroidBuild) Replaced() bool {
	if b == nil {
		return false
	}
	now := BuildOf(b.Path)
	return now != nil && (now.Ino != b.Ino || !now.Mtime.Equal(b.Mtime))
}

// DaemonArgs is the Daemon's command line.
func DaemonArgs(port int, liveness []string, runtimeOverlay string) []string {
	args := append([]string{"daemon", "--host", "127.0.0.1", "--port", strconv.Itoa(port)}, liveness...)
	if runtimeOverlay != "" {
		args = append(args, "--settings", runtimeOverlay)
	}
	return args
}

// sessionIDPattern guards file lookups by Session id.
func validSessionID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if !(r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// FindSessionTranscript looks a Session's transcript up in every Workspace
// folder under dir (~/.factory/sessions); "" when absent.
func FindSessionTranscript(dir, sessionID string) string {
	if !validSessionID(sessionID) {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name(), sessionID+".jsonl")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
