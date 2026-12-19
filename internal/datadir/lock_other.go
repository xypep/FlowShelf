//go:build !unix

package datadir

import "os"

// Elsewhere (the container and the supported hosts are Unix) the lock is
// only the file: it does not keep a second process out.
func lockFile(*os.File) error { return nil }

func unlockFile(*os.File) error { return nil }
