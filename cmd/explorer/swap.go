package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// The Windows way to replace a binary that may be running. Windows will not overwrite or
// delete a running .exe, but it does rename one inside its directory. So the running file is
// renamed to a previous name, the new one takes its place, and the old one goes back if that
// fails. The renames are plain os.Rename, not internal/fsx.Rename: fsx renames through os.Root
// with POSIX replace semantics, which exists so that a state file can be replaced while others
// read it, and retries "access denied" for two seconds. Here every destination is a name that
// is free (the previous name is chosen not to exist, and dest was just vacated), so nothing is
// replaced, and a refusal is final rather than a reason to wait.

// prevPattern matches the names the previous binary can have on Windows: .merlin.prev, and
// .merlin.prev.<n> when an older one is still running and cannot be removed; and
// merlin.exe.old-<pid>, which install.ps1 leaves when it replaces a running merlin. Nothing
// else is ever touched.
var prevPattern = regexp.MustCompile(`^(\.merlin\.prev(\.[0-9]+)?|merlin\.exe\.old-[0-9]+)$`)

// Retry knobs for the renames: a virus scanner or an indexer can hold a freshly written file
// for a moment. Tests set the delay to zero.
var (
	renameAttempts = 4
	renameDelay    = 100 * time.Millisecond
)

// renameFile is the rename the swap uses; a seam for tests, which make it fail.
var renameFile = os.Rename

// renameRetry renames old to new, trying again when it fails, unless old does not exist.
func renameRetry(old, new string) error {
	var err error
	for i := 0; i < renameAttempts; i++ {
		if i > 0 {
			time.Sleep(time.Duration(i) * renameDelay)
		}
		if err = renameFile(old, new); err == nil || errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return err
}

// sweepPrev removes the previous binaries of earlier upgrades and installs from dir: those no process
// runs any more. One that is still running cannot be deleted; it stays for the next time.
func sweepPrev(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if !e.IsDir() && prevPattern.MatchString(e.Name()) {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// freePrevName is a previous-binary name in dir that does not exist: .merlin.prev, or when
// that is still taken (a running old binary), .merlin.prev.1, .merlin.prev.2 and so on.
func freePrevName(dir string) (string, error) {
	for i := 0; i < 1000; i++ {
		name := prevName
		if i > 0 {
			name = fmt.Sprintf("%s.%d", prevName, i)
		}
		p := filepath.Join(dir, name)
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p, nil
		}
	}
	return "", fmt.Errorf("cannot find a free %s name in %s: remove the old %s.* files", prevName, dir, prevName)
}

// swapRunning installs staged as dest while dest may be running:
//
//  1. earlier previous binaries are removed where they can be (a running one stays);
//
// then replaceRunning does the rest:
//
//  2. dest is renamed to a free previous name (.merlin.prev, else .merlin.prev.<n>); if that
//     fails nothing has changed;
//  3. staged is renamed to dest; if that fails, the previous file is renamed back to dest, and
//     the error says the old merlin is still installed;
//  4. if even that fails, nothing is at dest: the error names both files and what to do.
func swapRunning(staged, dest string) error {
	sweepPrev(filepath.Dir(dest))
	return replaceRunning(staged, dest)
}

// replaceRunning is steps 2 to 4 of swapRunning, for a caller that keeps the previous
// binaries: merlin serve rolling back puts one of them at dest, and must not sweep it away.
func replaceRunning(staged, dest string) error {
	dir := filepath.Dir(dest)
	prev, err := freePrevName(dir)
	if err != nil {
		return err
	}
	if err := renameRetry(dest, prev); err != nil {
		msg := fmt.Sprintf("cannot move the current merlin aside (%s to %s): %v", dest, prev, err)
		if errors.Is(err, os.ErrPermission) {
			msg += "; " + cannotWrite(dir, dest)
		}
		return errors.New(msg + "; nothing was changed")
	}
	if err := renameRetry(staged, dest); err != nil {
		if rerr := renameRetry(prev, dest); rerr != nil {
			return fmt.Errorf("installing the new merlin failed (%v) and so did putting the old one back (%v): "+
				"there is no merlin at %s now; the old one is %s (rename it to %s to restore it), "+
				"or run the installer: %s",
				err, rerr, dest, prev, dest, installerCommand(""))
		}
		return fmt.Errorf("cannot put the new merlin in place (%s to %s): %w; the old one is still installed", staged, dest, err)
	}
	return nil
}

// windowsPrev is the previous binary to roll back to: the one beside dest that reports version
// from (what the failing process was upgraded from). It is not always .merlin.prev: while an
// older binary is still running (the supervisor's own file, after a first upgrade) that name
// is taken and the previous one is .merlin.prev.<n>. When none reports from, it is .merlin.prev.
func windowsPrev(dir, from string) string {
	if from != "" {
		for i := 0; i < 1000; i++ {
			name := prevName
			if i > 0 {
				name = fmt.Sprintf("%s.%d", prevName, i)
			}
			p := filepath.Join(dir, name)
			if _, err := os.Lstat(p); err != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			got, err := binaryVersion(ctx, p)
			cancel()
			if err == nil && got == from {
				return p
			}
		}
	}
	return filepath.Join(dir, prevName)
}
