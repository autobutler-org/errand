package job

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func run(t *testing.T, spec Spec) (Done, []string) {
	t.Helper()
	if spec.Dir == "" {
		spec.Dir = t.TempDir()
	}
	var lines []string
	done := Run(t.Context(), spec, func(event Event) {
		if event.Line != nil {
			lines = append(lines, *event.Line)
		}
	})
	return done, lines
}

func TestRun(t *testing.T) {
	for _, test := range []struct {
		name  string
		spec  Spec
		done  Done
		lines []string
	}{
		{
			"steps share files and not variables",
			Spec{Steps: []Step{{"", "echo hi >f; X=1; cd /"}, {"", `cat f; echo "[${X-}]"`}}},
			Done{Passed: true},
			[]string{"hi", "[]"},
		},
		{
			"the environment is not expanded",
			Spec{Env: map[string]string{"A": "$HOME"}, Steps: []Step{{"", `echo "$A"; echo err >&2`}}},
			Done{Passed: true},
			[]string{"$HOME", "err"},
		},
		{
			"a failing step ends the job",
			Spec{Steps: []Step{{"", "true"}, {"", "echo a; (exit 3); echo b"}, {"", "echo c"}}},
			Done{Step: 1, Code: 3},
			[]string{"a"},
		},
		{"pipefail", Spec{Steps: []Step{{"", "exit 4 | true"}}}, Done{Code: 4}, nil},
		{
			"time runs out",
			Spec{Timeout: 200 * time.Millisecond, Steps: []Step{{"", "echo a; sleep 60"}}},
			Done{Code: 137, Stopped: true, Reason: "the job's time of 200ms ran out"},
			[]string{"a"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			done, lines := run(t, test.spec)
			if done != test.done || !slices.Equal(lines, test.lines) {
				t.Errorf("got %+v and %q", done, lines)
			}
		})
	}
}

func TestBackgroundProcessesAreStopped(t *testing.T) {
	start := time.Now()
	done, lines := run(t, Spec{Steps: []Step{{"", "sleep 60 & echo $!"}, {"", "true"}}})
	if !done.Passed || len(lines) != 1 || time.Since(start) > 4*time.Second {
		t.Fatalf("got %+v and %q after %s", done, lines, time.Since(start))
	}
	var pid int
	for _, digit := range lines[0] {
		pid = pid*10 + int(digit-'0')
	}
	for range 100 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("process %d still runs", pid)
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	done := Run(ctx, Spec{Dir: t.TempDir(), Steps: []Step{{"", "echo x; sleep 60"}}}, func(event Event) {
		if event.Line != nil {
			cancel()
		}
	})
	if !done.Stopped || done.Reason != "canceled" {
		t.Errorf("got %+v", done)
	}
}

func TestMatcher(t *testing.T) {
	for _, test := range []struct {
		pattern, yes, no string
	}{
		{"Makefile", "Makefile", "x/Makefile Makefile2"},
		{"**/*.go", "a.go x/a.go x/y/a.go", "a.got"},
		{"sql/**", "sql/a sql/b/c", "sq/a xsql/a"},
		{"scripts/backend-race-*", "scripts/backend-race-1.bash", "scripts/x/backend-race-1"},
		{"out/", "out out/a out/b/c", "output"},
		{"./a", "a", "b"},
		{".", "a a/b", ""},
		{"a[1]", "a[1]", "a1"},
		{"a/**/b", "a/b a/x/b a/x/y/b", "ab"},
	} {
		match := Matcher(test.pattern)
		for _, path := range strings.Fields(test.yes) {
			if !match(path) {
				t.Errorf("%s does not match %s", test.pattern, path)
			}
		}
		for _, path := range strings.Fields(test.no) {
			if match(path) {
				t.Errorf("%s matches %s", test.pattern, path)
			}
		}
	}
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestPackAndUnpack(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	write(t, filepath.Join(from, "bin/run"), "x", 0o755)
	write(t, filepath.Join(from, "locked/file"), "new", 0o444)
	write(t, filepath.Join(to, "locked/file"), "old", 0o444)
	if err := os.Symlink("../bin/run", filepath.Join(from, "locked/link")); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(from, "locked")
	if err := os.Chmod(locked, 0o555); err != nil { //nolint:gosec // Go's module cache looks like this
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(locked, 0o755)
		_ = os.Chmod(filepath.Join(to, "locked"), 0o755)
	})
	var stream bytes.Buffer
	if err := Pack(&stream, from, nil); err != nil {
		t.Fatal(err)
	}
	if err := Unpack(&stream, to); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(to, "locked/file")); string(data) != "new" {
		t.Errorf("the file has %q", data)
	}
	if link, _ := os.Readlink(filepath.Join(to, "locked/link")); link != "../bin/run" {
		t.Errorf("the link goes to %q", link)
	}
	for path, want := range map[string]os.FileMode{"bin/run": 0o755, "locked": 0o555, "locked/file": 0o444} {
		if info, err := os.Stat(filepath.Join(to, path)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, info, err)
		}
	}
}

func TestUnpackStaysInside(t *testing.T) {
	outside := t.TempDir()
	first, second := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(first, "x")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(second, "x/file"), "", 0o600)
	to := t.TempDir()
	for _, from := range []string{first, second} {
		var stream bytes.Buffer
		if err := Pack(&stream, from, nil); err != nil {
			t.Fatal(err)
		}
		_ = Unpack(&stream, to)
	}
	if _, err := os.Stat(filepath.Join(outside, "file")); err == nil {
		t.Error("a file got out through a link")
	}
}

func TestKeep(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "out/a/b"), "", 0o600)
	write(t, filepath.Join(dir, "x.log"), "", 0o600)
	write(t, filepath.Join(dir, "y"), "", 0o600)
	write(t, filepath.Join(dir, ".git/z.log"), "", 0o600)
	if err := os.Mkdir(filepath.Join(dir, "locked"), 0); err != nil { // nothing asks for it
		t.Fatal(err)
	}
	var stream bytes.Buffer
	unmatched, err := Keep(&stream, dir, []string{"out/", "**/*.log", "missing"})
	if err != nil || !slices.Equal(unmatched, []string{"missing"}) {
		t.Fatalf("got %q, %v", unmatched, err)
	}
	to := t.TempDir()
	if err := Unpack(&stream, to); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{"out/a/b": true, "x.log": true, "y": false, ".git": false} {
		if _, err := os.Stat(filepath.Join(to, path)); (err == nil) != want {
			t.Errorf("%s: %v", path, err)
		}
	}
}
