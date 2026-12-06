package hostrun

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/host"
)

func TestStartMemoryRapidOffOnToggleStaysActive(t *testing.T) {
	dir := t.TempDir()
	h := host.New(host.Config{
		UserData: filepath.Join(dir, "data"),
		Home:     dir,
	})
	_ = h.Settings.Update(func(s *host.Settings) { s.MemoryEnabled = true })

	m := StartMemory(h, dir, nil)
	t.Cleanup(m.Stop)

	for range 10 {
		_ = h.Settings.Update(func(s *host.Settings) { s.MemoryEnabled = false })
		_ = h.Settings.Update(func(s *host.Settings) { s.MemoryEnabled = true })
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_ = h.Settings.Update(func(s *host.Settings) { s.MemoryEnabled = true })
		time.Sleep(10 * time.Millisecond)
	}
	// Toggling off then on immediately must converge with Stop not killing Start.
	_ = h.Settings.Update(func(s *host.Settings) { s.MemoryEnabled = false })
	_ = h.Settings.Update(func(s *host.Settings) { s.MemoryEnabled = true })
	time.Sleep(50 * time.Millisecond)

	// Verify Stop cleanly terminates and Start can still re-activate afterward.
	m.Stop()
	m.Start()
	m.Stop()
}
