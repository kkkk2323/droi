//go:build !windows

package workstream

import (
	"io/fs"
	"syscall"
)

func checkSingleLink(info fs.FileInfo) error {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 {
		return refuse("Hard-linked files are not allowed in the shared folder.")
	}
	return nil
}
