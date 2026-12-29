//go:build !windows

package ownership

import "os"

func rename(from, to string) error { return os.Rename(from, to) }
