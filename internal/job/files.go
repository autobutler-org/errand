package job

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Matcher makes a function that says whether a path is one of the patterns, or is
// in a directory that is. * matches within one directory and ** any number of them.
func Matcher(patterns ...string) func(path string) bool {
	parts := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		pattern = path.Clean(pattern)
		if pattern == "." {
			pattern = "**"
		}
		parts = append(parts, expression(pattern))
	}
	if len(parts) == 0 {
		return func(string) bool { return false }
	}
	return regexp.MustCompile(`(?s)^(` + strings.Join(parts, "|") + `)(/.*)?$`).MatchString
}

// Matches says whether a name, such as that of a branch, is what the pattern says.
func Matches(pattern, name string) bool {
	return regexp.MustCompile(`(?s)^` + expression(pattern) + `$`).MatchString(name)
}

// expression writes a pattern as a regular expression.
func expression(pattern string) string {
	var b strings.Builder
	for pattern != "" {
		switch {
		case strings.HasPrefix(pattern, "**/"):
			b.WriteString("(.*/)?")
			pattern = pattern[3:]
		case strings.HasPrefix(pattern, "**"):
			b.WriteString(".*")
			pattern = pattern[2:]
		case pattern[0] == '*':
			b.WriteString("[^/]*")
			pattern = pattern[1:]
		default:
			text := pattern
			if star := strings.IndexByte(pattern, '*'); star >= 0 {
				text = pattern[:star]
			}
			b.WriteString(regexp.QuoteMeta(text))
			pattern = pattern[len(text):]
		}
	}
	return b.String()
}

// Pack writes the files below dir as a tar stream, with paths relative to dir.
// Without want it takes all of them.
func Pack(w io.Writer, dir string, want func(path string) bool) error {
	archive := tar.NewWriter(w)
	err := filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && name != dir {
				return nil // it is gone since the directory was read
			}
			if rel, relErr := filepath.Rel(dir, name); relErr == nil && want != nil && !want(filepath.ToSlash(rel)) {
				return fs.SkipDir // nobody asked for what cannot be read
			}
			return err
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil || rel == "." || (want != nil && !want(filepath.ToSlash(rel))) {
			return err
		}
		return add(archive, name, filepath.ToSlash(rel), entry)
	})
	if err != nil {
		return fmt.Errorf("pack %s: %w", dir, err)
	}
	return archive.Close()
}

func add(archive *tar.Writer, name, rel string, entry fs.DirEntry) error {
	info, err := entry.Info()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	mode := info.Mode()
	if !mode.IsRegular() && !mode.IsDir() && mode&fs.ModeSymlink == 0 {
		return nil // a socket or a pipe means nothing later
	}
	link := ""
	if mode&fs.ModeSymlink != 0 {
		if link, err = os.Readlink(name); err != nil {
			return err
		}
	}
	header, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	header.Name = rel
	header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
	if !mode.IsRegular() {
		return archive.WriteHeader(header)
	}
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	_, err = io.CopyN(archive, file, header.Size)
	return err
}

// Keep packs the files that match the patterns, and returns the patterns that match
// nothing. It leaves out .git.
func Keep(w io.Writer, dir string, patterns []string) (unmatched []string, err error) {
	matchers := make([]func(string) bool, len(patterns))
	for i, pattern := range patterns {
		matchers[i] = Matcher(pattern)
	}
	found := make([]bool, len(patterns))
	err = Pack(w, dir, func(path string) bool {
		if path == ".git" || strings.HasPrefix(path, ".git/") {
			return false
		}
		kept := false
		for i, match := range matchers {
			if match(path) {
				found[i], kept = true, true
			}
		}
		return kept
	})
	for i, pattern := range patterns {
		if !found[i] {
			unmatched = append(unmatched, pattern)
		}
	}
	return unmatched, err
}

// Unpack writes a stream of Pack into dir, and replaces files that are there. No
// entry gets out of dir, also not through a symbolic link.
func Unpack(r io.Reader, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var dirs []*tar.Header
	for archive := tar.NewReader(r); ; {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("unpack into %s: %w", dir, err)
		}
		if err := extract(root, archive, header); err != nil {
			return fmt.Errorf("unpack into %s: %w", dir, err)
		}
		if header.Typeflag == tar.TypeDir {
			dirs = append(dirs, header)
		}
	}
	// A directory may be read-only, so it gets its mode after its files.
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := root.Chmod(dirs[i].Name, dirs[i].FileInfo().Mode().Perm()); err != nil {
			return err
		}
		_ = root.Chtimes(dirs[i].Name, dirs[i].ModTime, dirs[i].ModTime)
	}
	return nil
}

func extract(root *os.Root, archive io.Reader, header *tar.Header) error {
	name := path.Clean(header.Name)
	// Keep names only files, not the directories they are in.
	if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return err
	}
	if header.Typeflag == tar.TypeDir {
		if info, err := root.Lstat(name); err == nil && info.IsDir() {
			return root.Chmod(name, info.Mode().Perm()|0o700)
		}
		_ = root.Remove(name)
		return root.Mkdir(name, 0o755)
	}
	if err := root.RemoveAll(name); err != nil {
		return err
	}
	switch header.Typeflag {
	case tar.TypeSymlink:
		return root.Symlink(header.Linkname, name)
	case tar.TypeReg:
		file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(file, archive)
		if err := errors.Join(err, file.Chmod(header.FileInfo().Mode().Perm()), file.Close()); err != nil {
			return err
		}
		return root.Chtimes(name, header.ModTime, header.ModTime)
	}
	return nil
}
