// Command fakemerlin stands in for a release binary in the upgrade tests: a real, small
// executable on every OS (Windows runs only .exe files, and a running one cannot be
// replaced, which is what those tests are about).
//
// What it reports is not compiled in. The test appends a trailer to a copy of it:
//
//	\nFAKEMERLIN:<spec>\n
//
// where spec is a version, or "!fail" for a binary that exits 1; anything after the first
// word is padding, so that two files report the same version and differ in size, except for
// a word exit=<n> and a word hold. Arguments:
//
//	version   prints "merlin <spec>" (the check merlin upgrade runs on a staged file)
//	wait      prints "ready", then runs until its standard input is closed
//	serve     stands in for a daemon: appends a line to the file named by $FAKE_LOG that tells
//	          its spec, arguments and the MERLIN_UPGRADED_FROM and MERLIN_SUPERVISED it was
//	          given, then exits with the code of exit=<n> (0 without one); with the word hold
//	          it waits for its standard input to close first
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const marker = "\nFAKEMERLIN:"

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		words := trailerWords()
		spec := ""
		code := 0
		hold := false
		for i, w := range words {
			if i == 0 {
				spec = w
			} else if w == "hold" {
				hold = true
			} else if n, ok := strings.CutPrefix(w, "exit="); ok {
				code, _ = strconv.Atoi(n)
			}
		}
		if p := os.Getenv("FAKE_LOG"); p != "" {
			if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				fmt.Fprintf(f, "spec=%s args=%s from=%s supervised=%s\n", spec, strings.Join(os.Args[1:], " "),
					os.Getenv("MERLIN_UPGRADED_FROM"), os.Getenv("MERLIN_SUPERVISED"))
				f.Close()
			}
		}
		if hold {
			io.Copy(io.Discard, bufio.NewReader(os.Stdin))
		}
		os.Exit(code)
	case "version":
		spec := trailer()
		if spec == "" || spec == "!fail" {
			os.Exit(1)
		}
		fmt.Println("merlin " + spec)
	case "wait":
		fmt.Println("ready")
		io.Copy(io.Discard, bufio.NewReader(os.Stdin))
	default:
		os.Exit(2)
	}
}

// trailer reads the spec from the end of this executable's own file.
func trailer() string {
	if w := trailerWords(); len(w) > 0 {
		return w[0]
	}
	return ""
}

// trailerWords is the words of the trailer: the spec, then its padding.
func trailerWords() []string {
	p, err := os.Executable()
	if err != nil {
		return nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil
	}
	n := int64(512)
	if fi.Size() < n {
		n = fi.Size()
	}
	b := make([]byte, n)
	if _, err := f.ReadAt(b, fi.Size()-n); err != nil && err != io.EOF {
		return nil
	}
	i := bytes.LastIndex(b, []byte(marker))
	if i < 0 {
		return nil
	}
	return strings.Fields(string(b[i+len(marker):]))
}
