package workstream

import "errors"

// ErrLocked is a folder of Workstreams another Coordinator runs.
var ErrLocked = errors.New("another Droi runs these workstreams")

// lockFile is the Workstreams folder's lock; its name starts with a dot, so
// loadAll takes it for no Workstream.
const lockFile = ".lock"
