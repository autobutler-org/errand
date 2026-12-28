package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/autobutler-org/errand/internal/job"
)

// repository is the git repository in the current directory. errand only reads it.
type repository struct {
	// name tells the caches of repositories apart.
	name string
	// head is the current commit, and branch the current branch, if there is one.
	head, branch string
	// main is the default branch.
	main string
	// tags are those of the current commit.
	tags []string
}

func openRepository(ctx context.Context) (repository, error) {
	var r repository
	if _, err := exec.LookPath("git"); err != nil {
		return r, errors.New("there is no git here; install it")
	}
	up, err := git(ctx, ".", nil, "rev-parse", "--show-cdup")
	if err != nil {
		return r, fmt.Errorf("this directory is not in a git repository; run 'git init' and commit (%w)", err)
	}
	if up != "" {
		return r, fmt.Errorf("errand runs at the root of the repository; run 'cd %s' first", up)
	}
	root, err := os.Getwd()
	if err != nil {
		return r, err
	}
	r.name = strings.ReplaceAll(strings.Trim(root, "/"), "/", "%")
	if r.head, err = git(ctx, ".", nil, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
		return r, errors.New("the repository has no commit yet; run 'git commit' first")
	}
	r.branch, _ = git(ctx, ".", nil, "symbolic-ref", "--quiet", "--short", "HEAD")
	tags, err := git(ctx, ".", nil, "tag", "--points-at", "HEAD")
	if err != nil {
		return r, err
	}
	r.tags = strings.Fields(tags)

	if main, err := git(ctx, ".", nil, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		r.main = strings.TrimPrefix(main, "origin/")
		return r, nil
	}
	for _, name := range []string{"main", "master"} {
		if r.has(ctx, name) != "" {
			r.main = name
			return r, nil
		}
	}
	r.main = r.branch
	return r, nil
}

// has returns the commit of a branch: the one that origin had at the last fetch,
// or that of a local branch.
func (r repository) has(ctx context.Context, branch string) string {
	for _, ref := range []string{"refs/remotes/origin/" + branch, "refs/heads/" + branch} {
		if commit, err := git(ctx, ".", nil, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			return commit
		}
	}
	return ""
}

// snapshot is a copy of the repository with the uncommitted changes in a commit.
type snapshot struct {
	// dir is a bare repository whose HEAD is commit.
	dir, commit string
}

// newSnapshot makes a snapshot in dir. Its origin/<target> is where the target
// branch was at the last fetch, or the snapshot itself after a push. With links it
// may share files with the original, which is only safe if no job can reach them.
func newSnapshot(ctx context.Context, r repository, dir, target string, pushed, links bool) (snapshot, error) {
	s := snapshot{dir: dir}
	root, err := os.Getwd()
	if err != nil {
		return s, err
	}
	// The remote has another name in the settings of some people.
	clone := []string{"-c", "clone.defaultRemoteName=origin", "clone", "--quiet", "--bare", root, dir}
	if !links {
		clone = append(clone, "--no-hardlinks")
	}
	if _, err := git(ctx, ".", nil, clone...); err != nil {
		return s, fmt.Errorf("copy the repository: %w", err)
	}
	if err := copyLFS(ctx, dir, links); err != nil {
		return s, fmt.Errorf("copy the files of Git LFS: %w", err)
	}
	fetch := []string{"fetch", "--quiet", "--no-write-fetch-head", root, "+HEAD:refs/errand/head"}
	commit := r.has(ctx, target)
	remote := "refs/remotes/origin/" + target
	if _, err := git(ctx, ".", nil, "rev-parse", "--verify", "--quiet", remote); err == nil {
		fetch = append(fetch, "+"+remote+":"+remote)
	}
	if _, err := git(ctx, dir, nil, fetch...); err != nil {
		return s, fmt.Errorf("copy the repository: %w", err)
	}
	alternates := filepath.Join(dir, "objects/info/alternates")
	if _, err := os.Stat(alternates); err == nil {
		if _, err := git(ctx, dir, nil, "repack", "-a", "-d", "-q"); err != nil {
			return s, fmt.Errorf("copy the repository: %w", err)
		}
		if err := os.Remove(alternates); err != nil {
			return s, err
		}
	}

	if s.commit, err = commitChanges(ctx, r, dir); err != nil {
		return s, fmt.Errorf("copy the uncommitted changes: %w", err)
	}
	if pushed || commit == "" {
		commit = s.commit
	}
	for _, args := range [][]string{
		{"update-ref", "--no-deref", "HEAD", s.commit},
		{"update-ref", remote, commit},
		{"config", "core.bare", "false"},
	} {
		if _, err := git(ctx, dir, nil, args...); err != nil {
			return s, err
		}
	}
	if address, err := git(ctx, ".", nil, "config", "remote.origin.url"); err == nil {
		_, err = git(ctx, dir, nil, "config", "remote.origin.url", withoutPassword(address))
		return s, err
	}
	_, err = git(ctx, dir, nil, "remote", "remove", "origin")
	return s, err
}

// copyLFS copies what Git LFS has downloaded, so that a checkout needs no network.
func copyLFS(ctx context.Context, dir string, links bool) error {
	common, err := git(ctx, ".", nil, "rev-parse", "--git-common-dir")
	if err != nil {
		return err
	}
	from := filepath.Join(common, "lfs", "objects")
	if _, err := os.Stat(from); err != nil {
		return nil // most repositories do not use it
	}
	return copyTree(from, filepath.Join(dir, "lfs", "objects"), func(string) bool { return links })
}

// copyTree copies files, or links those for which link is true.
func copyTree(from, to string, link func(path string) bool) error {
	return filepath.WalkDir(from, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, name)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		return linkOrCopy(name, filepath.Join(to, rel), link(rel))
	})
}

// commitChanges makes a commit of the working directory in the repository dir. It
// uses an index of its own, so the original keeps what is staged.
func commitChanges(ctx context.Context, r repository, dir string) (string, error) {
	index := filepath.Join(dir, "errand-index")
	defer os.Remove(index)
	objects, err := filepath.Abs(filepath.Join(dir, "objects"))
	if err != nil {
		return "", err
	}
	if index, err = filepath.Abs(index); err != nil {
		return "", err
	}
	env := []string{
		"GIT_INDEX_FILE=" + index, "GIT_OBJECT_DIRECTORY=" + objects,
		"GIT_AUTHOR_NAME=errand", "GIT_AUTHOR_EMAIL=errand@localhost",
		"GIT_COMMITTER_NAME=errand", "GIT_COMMITTER_EMAIL=errand@localhost",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=lfs.storage", "GIT_CONFIG_VALUE_0=" + filepath.Join(filepath.Dir(objects), "lfs"),
	}
	original, err := git(ctx, ".", nil, "rev-parse", "--git-path", "index")
	if err != nil {
		return "", err
	}
	if err := linkOrCopy(original, index, false); errors.Is(err, fs.ErrNotExist) {
		if _, err := git(ctx, ".", env, "read-tree", "HEAD"); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if _, err := git(ctx, ".", env, "add", "--all"); err != nil {
		return "", err
	}
	tree, err := git(ctx, ".", env, "write-tree")
	if err != nil { // the copy of a shallow clone has no objects that are only staged
		if _, err := git(ctx, ".", env, "read-tree", "HEAD"); err != nil {
			return "", err
		}
		if _, err := git(ctx, ".", env, "add", "--all"); err != nil {
			return "", err
		}
		if tree, err = git(ctx, ".", env, "write-tree"); err != nil {
			return "", err
		}
	}
	if before, err := git(ctx, ".", nil, "rev-parse", "HEAD^{tree}"); err != nil || before == tree {
		return r.head, err
	}
	return git(ctx, ".", env, "commit-tree", "-p", r.head, "-m", "uncommitted changes", tree)
}

// file is the content of a file in the snapshot.
func (s snapshot) file(ctx context.Context, name string) (string, error) {
	return git(ctx, s.dir, nil, "show", s.commit+":"+name)
}

// checkout makes a working directory of the snapshot in dir. With inputs it has
// only the files that match them, and git does not miss the others.
func (s snapshot) checkout(ctx context.Context, dir string, inputs []string) error {
	objects := func(path string) bool { return strings.HasPrefix(path, "objects/") || strings.HasPrefix(path, "lfs/") }
	if err := copyTree(s.dir, filepath.Join(dir, ".git"), objects); err != nil {
		return fmt.Errorf("copy the code: %w", err)
	}
	if _, err := git(ctx, dir, nil, "read-tree", "HEAD"); err != nil {
		return err
	}
	if inputs == nil {
		_, err := git(ctx, dir, nil, "checkout-index", "--all", "--index", "--force")
		return err
	}
	all, err := git(ctx, dir, nil, "ls-files", "-z")
	if err != nil {
		return err
	}
	match := job.Matcher(inputs...)
	var in, out strings.Builder
	for name := range strings.SplitSeq(strings.TrimSuffix(all, "\x00"), "\x00") {
		if match(name) {
			in.WriteString(name + "\x00")
		} else {
			out.WriteString(name + "\x00")
		}
	}
	if in.Len() > 0 {
		if err := gitStdin(ctx, dir, in.String(), "checkout-index", "-z", "--stdin", "--index", "--force"); err != nil {
			return err
		}
	}
	return gitStdin(ctx, dir, out.String(), "update-index", "-z", "--skip-worktree", "--stdin")
}

// linkOrCopy makes a hard link if it may and can, and otherwise a copy.
func linkOrCopy(from, to string, link bool) error {
	if link && os.Link(from, to) == nil {
		return nil
	}
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	file, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, source)
	return errors.Join(err, file.Close())
}

// withoutPassword cuts the user and the password out of the address of a remote. It
// does so also where they have characters that make the address invalid.
func withoutPassword(address string) string {
	scheme, rest, found := strings.Cut(address, "://")
	if !found || !strings.HasPrefix(scheme, "http") {
		return address
	}
	host, path, _ := strings.Cut(rest, "/")
	return scheme + "://" + host[strings.LastIndexByte(host, '@')+1:] + "/" + path
}

// gitVariables point git at another repository. A git hook that starts errand has them.
var gitVariables = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_PREFIX", "GIT_NAMESPACE",
}

func git(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	// The person's own hooks have no business with the copy.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(withoutGit(os.Environ()), env...)
	return output(cmd)
}

func gitStdin(ctx context.Context, dir, stdin string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, withoutGit(os.Environ()), strings.NewReader(stdin)
	_, err := output(cmd)
	return err
}

func withoutGit(env []string) []string {
	return slices.DeleteFunc(env, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(gitVariables, name)
	})
}

// output runs a command and returns what it prints, without the last line break.
// The error of a command that fails has what it wrote to stderr.
func output(cmd *exec.Cmd) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if text := strings.TrimSpace(stderr.String()); text != "" {
			return "", fmt.Errorf("%s: %s", filepath.Base(cmd.Path), text)
		}
		return "", fmt.Errorf("%s: %w", filepath.Base(cmd.Path), err)
	}
	return strings.TrimSuffix(stdout.String(), "\n"), nil
}
