//go:build !darwin && !windows

package sessionview

import (
	"os/exec"
	"path/filepath"
)

func runDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func openLocalPath(path string) error { return runDetached("xdg-open", path) }

func revealLocalPath(path string) error { return runDetached("xdg-open", filepath.Dir(path)) }
