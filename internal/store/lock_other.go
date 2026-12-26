//go:build !linux && !darwin

package store

import (
	"errors"
	"os"
)

// The panel targets Linux (and is developed on macOS). Refusing to lock on
// other platforms is deliberate: a silent no-op would let two writers corrupt
// the data directory.
var errLockUnsupported = errors.New("store: data directory lock is only implemented on linux and darwin")

func lockFile(*os.File) error { return errLockUnsupported }

func unlockFile(*os.File) error { return nil }
