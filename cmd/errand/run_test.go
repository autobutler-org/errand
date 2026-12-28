package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// errand run --here starts its own program again, which is this test.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "job" {
		main()
	}
	os.Exit(m.Run())
}

// committed is a repository with one commit, and a directory for errand's files.
func committed(t *testing.T, files ...string) string {
	t.Helper()
	t.Setenv("ERRAND_CACHE", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	dir := repository(t, files...)
	for _, args := range []string{
		"init --quiet --initial-branch=main", "add --all",
		"-c user.name=t -c user.email=t@localhost commit --quiet --message=first",
	} {
		cmd := exec.Command("git", strings.Fields(args)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestRunHere(t *testing.T) {
	dir := committed(t, "code", "committed\n", ".errand/a.yaml", `
when: [change]
defaults: {cpu: 0.1}
jobs:
  build:
    env: {WHO: nobody}
    steps: ['echo "$WHO $ERRAND_TARGET" > out; cat code >> out; echo changed > code']
    keep: [out]
  test:
    needs: [build]
    parallel: 2
    cache: [cached]
    steps:
      - mkdir -p cached; echo x >> cached/file; cat out cached/file > "part-$ERRAND_INDEX"
    keep: [part-*]
  sum:
    needs: [test]
    steps: [cat part-0 part-1]
`, ".errand/b.yaml", `
jobs:
  bad:
    image: nothing
    memory: 1Gi
    services: {db: {image: postgres:19}}
    steps:
      - fine: echo of the fine step
      - broken: touch here; echo of the broken step; exit 7
  twice:
    needs: [one, two]
    steps: [echo never]
  one: {steps: [echo > same], keep: [same]}
  two: {steps: [echo > same], keep: [same]}
`)
	if err := os.WriteFile(filepath.Join(dir, "code"), []byte("uncommitted\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for want := range 2 { // the second run has the caches of the first
		code, stdout, stderr := runIn(t, dir, "", "run", "--here", "--env", "WHO=me", "sum")
		lines := strings.Repeat("sum    | x\n", want+1)
		part := "sum    | me main\nsum    | uncommitted\n" + lines
		if code != 0 || stderr != "" || !strings.Contains(stdout, part+part) {
			t.Errorf("run %d: exit code %d\n%s%s", want, code, stdout, stderr)
		}
	}
	if data, _ := os.ReadFile("code"); string(data) != "uncommitted\n" {
		t.Errorf("a job changed the original to %q", data)
	}

	code, stdout, _ := runIn(t, dir, "", "run", "--here", "--event", "hand", "bad")
	_, end, _ := strings.Cut(stdout, "\n\n")
	if code != 1 || !strings.Contains(end, "exit code 7") || !strings.Contains(end, "of the broken step") ||
		strings.Contains(end, "of the fine step") || !strings.Contains(end, "errand run --event hand --here bad\n") {
		t.Errorf("exit code %d, and the output ends with:\n%s", code, end)
	}
	if want := "bad: --here ignores image nothing, memory 1Gi, services (db)\n"; !strings.Contains(stdout, want) {
		t.Errorf("the output does not have %q:\n%s", want, stdout)
	}

	code, stdout, _ = runIn(t, dir, "ls\n", "run", "bad", "--here", "--event", "hand", "--shell")
	if code != 1 || !strings.Contains(stdout, "\ncode\nhere\n") {
		t.Errorf("exit code %d, and the shell is not where the job failed:\n%s", code, stdout)
	}

	code, stdout, _ = runIn(t, dir, "", "run", "--here", "--event", "hand", "twice")
	if code != 1 || !strings.Contains(stdout, "one and two both kept same") {
		t.Errorf("exit code %d:\n%s", code, stdout)
	}
}

// A hook that git starts has GIT_DIR, which must not lead a job to the original.
func TestRunHereFromAHook(t *testing.T) {
	dir := committed(t, "x", "1", ".errand/a.yaml", `
when: [change]
jobs:
  a:
    steps:
      - chmod -R a+rwX .; echo 2 > x
      - git -c user.name=t -c user.email=t@localhost commit -qam changed
`)
	head := func() string {
		cmd := exec.Command("git", "--git-dir", filepath.Join(dir, ".git"), "rev-parse", "HEAD")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	before := head()
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	if code, stdout, stderr := runIn(t, dir, "", "run", "--here"); code != 0 {
		t.Fatalf("exit code %d\n%s%s", code, stdout, stderr)
	}
	if head() != before {
		t.Error("the job committed to the original")
	}
	objects, _ := filepath.Glob(filepath.Join(dir, ".git/objects/??/*"))
	for _, path := range objects {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o444 {
			t.Errorf("%s: %v, %v", path, info.Mode(), err)
		}
	}
}

func TestRunWithoutJobs(t *testing.T) {
	dir := committed(t, ".errand/a.yaml", "when: [change]\njobs:\n  a: {steps: [x]}\n  b: {needs: [a], parallel: 3, steps: [x]}\n")
	for _, test := range []struct {
		args           string
		code           int
		stdout, stderr string
	}{
		{"--list", 0, ".errand/a.yaml\n  a\n  b (3 copies), after a\n", ""},
		{"--list b/1", 0, "  a\n  b/1, after a\n", ""},
		{"--event tag", 0, "No manifest in .errand/ starts", ""},
		{"--event tga", 2, "", "no event \"tga\""},
		{"--list b/2", 0, "  a\n  b/2, after a\n", ""},
		{"--branch nope", 2, "", "no branch \"nope\""},
		{"c", 2, "", "no job \"c\""},
		{"--env X=1", 2, "", "no env in the manifest has \"X\""},
		{"--shell", 2, "", "the name of one job"},
	} {
		code, stdout, stderr := runIn(t, dir, "", append([]string{"run"}, strings.Fields(test.args)...)...)
		if code != test.code || !strings.Contains(stdout, test.stdout) || !strings.Contains(stderr, test.stderr) {
			t.Errorf("%s: exit code %d, stdout %q, stderr %q", test.args, code, stdout, stderr)
		}
	}
}

func TestRunWithoutDocker(t *testing.T) {
	dir := committed(t, ".errand/a.yaml", "when: [change]\njobs: {a: {steps: [x]}}\n")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	t.Setenv("PATH", bin)
	if code, _, stderr := runIn(t, dir, "", "run"); code != 1 || !strings.Contains(stderr, "Install Docker") || !strings.Contains(stderr, "--here") {
		t.Errorf("without docker: exit code %d, %s", code, stderr)
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho no daemon >&2; exit 1\n"), 0o755); err != nil { //nolint:gosec // it has to run
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+path)
	if code, _, stderr := runIn(t, dir, "", "run"); code != 1 || !strings.Contains(stderr, "lease start") || !strings.Contains(stderr, "--here") {
		t.Errorf("without a daemon: exit code %d, %s", code, stderr)
	}
}
