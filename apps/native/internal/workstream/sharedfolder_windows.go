package workstream

import "io/fs"

func checkSingleLink(fs.FileInfo) error { return nil }
