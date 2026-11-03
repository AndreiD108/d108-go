package contracttest

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type recorder struct {
	testing.TB
	skipped, failed, fatal bool
	msg                    string
}

func (r *recorder) Helper() {}

func (r *recorder) Skipf(format string, args ...any) {
	r.skipped, r.msg = true, fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func (r *recorder) Errorf(format string, args ...any) {
	r.failed, r.msg = true, fmt.Sprintf(format, args...)
}

func (r *recorder) Fatalf(format string, args ...any) {
	r.fatal, r.msg = true, fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func (r *recorder) Fatal(args ...any) {
	r.fatal, r.msg = true, fmt.Sprint(args...)
	runtime.Goexit()
}

// check runs Check with a logcheck that is the given shell script, or none when script is "".
func check(t *testing.T, script string, lines [][]byte) *recorder {
	dir := t.TempDir()
	if script != "" {
		if err := os.WriteFile(filepath.Join(dir, "logcheck"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	r := &recorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		Check(r, lines)
	}()
	<-done
	return r
}

var good = [][]byte{[]byte("{}\n")}

type outcome struct {
	name, script           string
	lines                  [][]byte
	skipped, failed, fatal bool
}

func checkOutcomes(t *testing.T, cases []outcome) {
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := check(t, tc.script, tc.lines)
			if r.skipped != tc.skipped || r.failed != tc.failed || r.fatal != tc.fatal {
				t.Errorf("skipped %v failed %v fatal %v (%s); want %v %v %v", r.skipped, r.failed, r.fatal, r.msg, tc.skipped, tc.failed, tc.fatal)
			}
		})
	}
}

// TestOutcomesWithoutARun covers the cases where logcheck never starts.
func TestOutcomesWithoutARun(t *testing.T) {
	checkOutcomes(t, []outcome{
		{name: "missing", script: "", lines: good, skipped: true},
		{name: "no newline", script: "exit 0", lines: [][]byte{[]byte("{}")}, fatal: true},
	})
}
