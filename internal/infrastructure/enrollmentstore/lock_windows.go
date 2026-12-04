//go:build windows

package enrollmentstore

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func acquireLock(ctx context.Context, path string) (func(), error) {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("invalid lock file")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	var overlapped windows.Overlapped
	for {
		if err := ctx.Err(); err != nil {
			_ = file.Close()
			return nil, err
		}
		err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &overlapped)
		if err == nil {
			return func() { _ = windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &overlapped); _ = file.Close() }, nil
		}
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			_ = file.Close()
			return nil, err
		}
		if err := waitForLock(ctx); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
}

func privateFile(os.FileInfo) bool { return true }

// atomicfile.Replace uses MoveFileEx with MOVEFILE_WRITE_THROUGH on Windows.
func syncDirectory(string) error { return nil }
