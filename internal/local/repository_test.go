package local

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil { //nolint:gosec // others may read it
		t.Fatal(err)
	}
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(t.Context(), dir, nil, append([]string{"-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// repo makes a repository with one commit of these files, and goes there.
func repo(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < len(files); i += 2 {
		write(t, filepath.Join(dir, files[i]), files[i+1])
	}
	mustGit(t, dir, "init", "--quiet", "--initial-branch=main")
	mustGit(t, dir, "add", "--all")
	mustGit(t, dir, "commit", "--quiet", "--message=first")
	t.Chdir(dir)
	return dir
}

func TestSnapshot(t *testing.T) {
	dir := repo(t, "a", "1", "b", "1", "c/d.go", "1", ".gitignore", "ignored\n")
	mustGit(t, dir, "tag", "v1")
	mustGit(t, dir, "remote", "add", "origin", "https://user:token@example.com/x.git")
	mustGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	mustGit(t, dir, "checkout", "--quiet", "-b", "topic")
	write(t, "a", "2")
	mustGit(t, dir, "add", "a")
	write(t, "a", "3")
	write(t, "new", "1")
	write(t, "ignored", "1")
	if err := os.Remove("b"); err != nil {
		t.Fatal(err)
	}
	status := mustGit(t, dir, "status", "--porcelain")
	objects := mustGit(t, dir, "count-objects")
	t.Setenv("GIT_DIR", "/nowhere") // as in a hook

	r, err := openRepository(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if r.branch != "topic" || r.main != "main" || !slices.Equal(r.tags, []string{"v1"}) {
		t.Errorf("got %+v", r)
	}
	s, err := newSnapshot(t.Context(), r, filepath.Join(t.TempDir(), "copy"), "main", false, true)
	if err != nil {
		t.Fatal(err)
	}
	code := filepath.Join(t.TempDir(), "code")
	if err := s.checkout(t.Context(), code, nil); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"a": "3", "b": "", "new": "1", "ignored": "", "c/d.go": "1"} {
		if data, _ := os.ReadFile(filepath.Join(code, path)); string(data) != want {
			t.Errorf("%s has %q, want %q", path, data, want)
		}
	}
	if out := mustGit(t, code, "status", "--porcelain"); out != "" {
		t.Errorf("the copy is not clean:\n%s", out)
	}
	if got := mustGit(t, code, "rev-parse", "origin/main", "v1", "HEAD^"); got != strings.Join([]string{r.head, r.head, r.head}, "\n") {
		t.Errorf("origin/main, v1 and HEAD^ are\n%s", got)
	}
	if got := mustGit(t, code, "remote", "get-url", "origin"); got != "https://example.com/x.git" {
		t.Errorf("origin is %s", got)
	}
	if got := mustGit(t, dir, "status", "--porcelain"); got != status {
		t.Errorf("the original changed from\n%s\nto\n%s", status, got)
	}
	if got := mustGit(t, dir, "count-objects"); got != objects {
		t.Errorf("the original got objects: %s, %s", objects, got)
	}

	some := filepath.Join(t.TempDir(), "some")
	if err := s.checkout(t.Context(), some, []string{"**/*.go"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(some, "a")); err == nil {
		t.Error("a is there, and is not in inputs")
	}
	if _, err := os.Stat(filepath.Join(some, "c/d.go")); err != nil {
		t.Error(err)
	}
	if out := mustGit(t, some, "status", "--porcelain"); out != "" {
		t.Errorf("git misses files:\n%s", out)
	}
}

func TestSnapshotOfAWorktreeAndAShallowClone(t *testing.T) {
	dir := repo(t, "a", "1")
	mustGit(t, dir, "commit", "--quiet", "--allow-empty", "--message=second")
	tree := filepath.Join(t.TempDir(), "tree")
	mustGit(t, dir, "worktree", "add", "--quiet", "--detach", tree)
	shallow := filepath.Join(t.TempDir(), "shallow")
	mustGit(t, dir, "clone", "--quiet", "--depth=1", "file://"+dir, shallow)
	shared := filepath.Join(t.TempDir(), "shared")
	mustGit(t, dir, "clone", "--quiet", "--shared", dir, shared)
	for _, dir := range []string{tree, shallow, shared} {
		t.Chdir(dir)
		write(t, "b", "staged")
		mustGit(t, dir, "add", "b")
		write(t, "b", "2")
		r, err := openRepository(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		s, err := newSnapshot(t.Context(), r, filepath.Join(t.TempDir(), "copy"), "main", false, false)
		if err != nil {
			t.Fatal(dir, err)
		}
		code := filepath.Join(t.TempDir(), "code")
		if err := s.checkout(t.Context(), code, nil); err != nil {
			t.Fatal(dir, err)
		}
		if data, err := os.ReadFile(filepath.Join(code, "b")); string(data) != "2" {
			t.Error(dir, err)
		}
		if _, err := os.Stat(filepath.Join(code, ".git/objects/info/alternates")); err == nil {
			t.Error(dir, "needs another repository")
		}
		mustGit(t, code, "fsck", "--connectivity-only")
	}
}

func TestWithoutPassword(t *testing.T) {
	for address, want := range map[string]string{
		"https://u:se%zz@example.com/a@b": "https://example.com/a@b",
		"https://u:p@example.com/x":       "https://example.com/x",
		"https://example.com/x":           "https://example.com/x",
		"git@example.com:x":               "git@example.com:x",
	} {
		if got := withoutPassword(address); got != want {
			t.Errorf("%s: got %s", address, got)
		}
	}
}

func TestOpenRepositoryExplains(t *testing.T) {
	dir := repo(t, "sub/a", "1")
	t.Chdir(filepath.Join(dir, "sub"))
	if _, err := openRepository(t.Context()); err == nil || !strings.Contains(err.Error(), "cd ../") {
		t.Errorf("got %v", err)
	}
	t.Chdir(t.TempDir())
	if _, err := openRepository(t.Context()); err == nil || !strings.Contains(err.Error(), "git init") {
		t.Errorf("got %v", err)
	}
	mustGit(t, ".", "init", "--quiet")
	if _, err := openRepository(t.Context()); err == nil || !strings.Contains(err.Error(), "git commit") {
		t.Errorf("got %v", err)
	}
}
