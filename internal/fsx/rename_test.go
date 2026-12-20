package fsx

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// A file replaced again and again while goroutines open and read it: every read sees a whole
// old or whole new version, and no replacement fails. On Windows this is what the retry is for.
func TestRenameWhileRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	content := func(i int) []byte {
		b := make([]byte, 64<<10)
		for j := range b {
			b[j] = byte('a' + i%26)
		}
		return b
	}
	if err := os.WriteFile(path, content(0), 0o644); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan string, 16)
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				b, err := os.ReadFile(path)
				if err != nil {
					errs <- "read: " + err.Error()
					return
				}
				if len(b) != 64<<10 {
					errs <- "torn read: short file"
					return
				}
				for _, c := range b {
					if c != b[0] {
						errs <- "torn read: mixed versions"
						return
					}
				}
			}
		}()
	}
	for i := 1; i <= 200; i++ {
		tmp := filepath.Join(dir, "state.tmp")
		if err := os.WriteFile(tmp, content(i), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := Rename(tmp, path); err != nil {
			t.Fatalf("replace %d: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
