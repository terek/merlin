package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// The release binaries of the upgrade tests are copies of one small real executable
// (testdata/fakemerlin, built once per run) with a trailer that says what they report. A real
// executable runs on every OS, Windows included, where a shell script does not.

const fakeMarker = "\nFAKEMERLIN:"

var (
	stubOnce  sync.Once
	stubBytes []byte
	stubErr   error
)

// stub builds testdata/fakemerlin once per run and returns the executable's bytes.
func stub(t *testing.T) []byte {
	t.Helper()
	stubOnce.Do(func() {
		dir, err := os.MkdirTemp("", "fakemerlin")
		if err != nil {
			stubErr = err
			return
		}
		defer os.RemoveAll(dir)
		out := filepath.Join(dir, "fakemerlin"+exeSuffix())
		goTool := filepath.Join(runtime.GOROOT(), "bin", "go"+exeSuffix())
		if b, err := exec.Command(goTool, "build", "-trimpath", "-ldflags", "-s -w", "-o", out, "./testdata/fakemerlin").CombinedOutput(); err != nil {
			stubErr = fmt.Errorf("go build fakemerlin: %v\n%s", err, b)
			return
		}
		stubBytes, stubErr = os.ReadFile(out)
	})
	if stubErr != nil {
		t.Fatal(stubErr)
	}
	return stubBytes
}

// fakeBinary is an executable that reports `merlin <spec>` for `version` (spec "!fail": it
// exits 1; words after the first are padding) and runs until stdin closes for `wait`.
func fakeBinary(t *testing.T, spec string) []byte {
	t.Helper()
	s := stub(t)
	return append(append(s[:len(s):len(s)], fakeMarker...), spec+"\n"...)
}

// writeFake puts fakeBinary(spec) at path as a new file, the way an upgrade does: macOS may
// kill a program whose file was rewritten in place after it had run.
func writeFake(t *testing.T, path, spec string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, fakeBinary(t, spec), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

// fakeSpec reads back the spec of a fake binary.
func fakeSpec(b []byte) (string, bool) {
	i := bytes.LastIndex(b, []byte(fakeMarker))
	if i < 0 {
		return "", false
	}
	f := strings.Fields(string(b[i+len(fakeMarker):]))
	if len(f) == 0 {
		return "", true
	}
	return f[0], true
}
