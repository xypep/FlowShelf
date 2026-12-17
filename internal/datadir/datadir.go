// Package datadir guards a data directory against two processes that must
// not use it at the same time: two servers, or a server and a restore.
package datadir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LockName is the lock file inside the data directory.
const LockName = "flowshelf.lock"

// ErrInUse is returned when another process holds the lock.
var ErrInUse = errors.New("the data directory is in use by another FlowShelf process (stop the server first)")

// Lock is a held lock on a data directory. The operating system releases
// it when the process ends, so a crash leaves nothing to clean up.
type Lock struct{ file *os.File }

// Acquire takes the lock on dir without waiting; it creates dir if needed.
func Acquire(dir string) (*Lock, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, LockName), os.O_RDWR|os.O_CREATE, 0o640)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{file: f}, nil
}

// Release gives the lock up.
func (l *Lock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := unlockFile(l.file)
	if closeErr := l.file.Close(); err == nil {
		err = closeErr
	}
	l.file = nil
	return err
}
