//go:build windows

package fsx

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	renameBudget = 2 * time.Second
	openBudget   = 250 * time.Millisecond
)

// Rename replaces newpath with oldpath. When both are in one directory (every caller's
// temp-and-rename is) it renames through os.Root, which asks Windows for POSIX semantics: the
// replace succeeds even while others have newpath open, provided they opened it with
// FILE_SHARE_DELETE (Open does). A handle without that share, or a refusal from a file system
// that lacks POSIX rename, is retried for about two seconds before the last error is returned.
func Rename(oldpath, newpath string) error {
	return retry(renameBudget, func() error {
		od, nd := filepath.Dir(oldpath), filepath.Dir(newpath)
		if od == nd {
			err := rootRename(od, filepath.Base(oldpath), filepath.Base(newpath))
			if err == nil || retryable(err) {
				return err
			}
		}
		return os.Rename(oldpath, newpath)
	})
}

func rootRename(dir, oldname, newname string) error {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.Rename(oldname, newname)
}

// Open is os.Open, but the file is shared for deletion, so that Rename can replace it while
// it is open. It retries a sharing violation or access denied for about 250 ms; a missing
// file or any other error is returned at once.
func Open(name string) (*os.File, error) {
	var f *os.File
	err := retry(openBudget, func() error {
		r, err := os.OpenRoot(filepath.Dir(name))
		if err == nil {
			f, err = r.Open(filepath.Base(name))
			r.Close()
		}
		if err == nil || errors.Is(err, fs.ErrNotExist) || retryable(err) {
			return err
		}
		// Something os.Root refuses, such as a symlink leading out of the directory: open
		// it the ordinary way.
		f, err = os.Open(name)
		return err
	})
	if err != nil {
		// Report it the way os.Open does.
		var pe *fs.PathError
		if errors.As(err, &pe) {
			return nil, &fs.PathError{Op: "open", Path: name, Err: pe.Err}
		}
		return nil, err
	}
	return f, nil
}

// ReadFile is os.ReadFile through Open. Like os.ReadFile it sizes the buffer from the file, so a
// digest of several megabytes is not copied again and again as it grows.
func ReadFile(name string) ([]byte, error) {
	f, err := Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var b bytes.Buffer
	if st, err := f.Stat(); err == nil {
		b.Grow(int(st.Size()) + bytes.MinRead)
	}
	_, err = b.ReadFrom(f)
	return b.Bytes(), err
}

// retry runs f again, with a growing pause, while it fails with a sharing violation or
// access denied and the budget lasts. It returns the last error.
func retry(budget time.Duration, f func() error) error {
	deadline := time.Now().Add(budget)
	delay := time.Millisecond
	for {
		err := f()
		if err == nil || !retryable(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(delay)
		if delay < 25*time.Millisecond {
			delay *= 2
		}
	}
}

func retryable(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) ||
		errors.Is(err, syscall.Errno(32)) || // ERROR_SHARING_VIOLATION
		errors.Is(err, syscall.Errno(33)) // ERROR_LOCK_VIOLATION
}
