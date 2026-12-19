//go:build windows

package sessionview

import "os/exec"

func runDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func openLocalPath(path string) error {
	return runDetached("rundll32", "url.dll,FileProtocolHandler", path)
}

func revealLocalPath(path string) error {
	return runDetached("explorer.exe", "/select,"+path)
}
