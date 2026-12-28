package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func runIn(t *testing.T, dir, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Chdir(dir)
	var out, errs bytes.Buffer
	code = dispatch(args, strings.NewReader(stdin), &out, &errs)
	return code, out.String(), errs.String()
}

// repository makes a directory with these files, given as path and content.
func repository(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < len(files); i += 2 {
		path := filepath.Join(dir, files[i])
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(files[i+1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const (
	good = "jobs:\n  a:\n    steps: [make]\n"
	bad  = "jobs:\n  a:\n    step: [make]\n"
)

func TestCommands(t *testing.T) {
	valid := repository(t, ".errand/a.yaml", good, ".errand/notes.md", "x")
	invalid := repository(t, ".errand/a.yaml", good, ".errand/b.yaml", bad)
	yml := repository(t, ".errand/a.yaml", good, ".errand/b.yml", good)
	none := repository(t, ".errand/notes.md", "x")
	empty := t.TempDir()
	for _, test := range []struct {
		name, dir, stdin string
		args             []string
		code             int
		stdout, stderr   string
	}{
		{"no arguments", empty, "", nil, 2, "", "errand check"},
		{"help", empty, "", []string{"--help"}, 0, "Commands:", ""},
		{"help of a command", empty, "", []string{"check", "-h"}, 0, "errand check [file ...]", ""},
		{"unknown command", empty, "", []string{"chekc"}, 2, "", "errand --help"},
		{"unknown flag", empty, "", []string{"check", "--x"}, 2, "", "errand check --help"},
		{"unexpected argument", empty, "", []string{"version", "x"}, 2, "", "unexpected argument"},
		{"version", empty, "", []string{"version"}, 0, "errand dev", ""},
		{"schema", empty, "", []string{"schema"}, 0, `"$schema"`, ""},
		{"check the directory", valid, "", []string{"check"}, 0, ".errand/a.yaml is valid\n", ""},
		{"check finds a problem", invalid, "", []string{"check"}, 1, ".errand/a.yaml is valid\n", ".errand/b.yaml:3: jobs.a: unknown key \"step\"; did you mean \"steps\"?\n"},
		{"check a file", invalid, "", []string{"check", ".errand/a.yaml"}, 0, "is valid", ""},
		{"check a missing file", invalid, "", []string{"check", "x.yaml"}, 1, "", "x.yaml"},
		{"check standard input", empty, `{"jobs": {"a": {"steps": ["x"]}}}`, []string{"check", "-"}, 0, "<stdin> is valid", ""},
		{"check bad standard input", empty, bad, []string{"check", "-"}, 1, "", "<stdin>:3: "},
		{"check a .yml file", yml, "", []string{"check"}, 1, "", "rename it to .errand/b.yaml"},
		{"check without manifests", none, "", []string{"check"}, 1, "", "no .yaml files"},
		{"check without a directory", empty, "", []string{"check"}, 1, "", "no .errand directory"},
		{"doctor", valid, "", []string{"doctor"}, 0, "ok ", ""},
		{"doctor finds a problem", invalid, "", []string{"doctor"}, 1, "failed ", "1 of 2 checks failed"},
		{"doctor without a directory", empty, "", []string{"doctor"}, 1, "no .errand directory", "checks failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, stdout, stderr := runIn(t, test.dir, test.stdin, test.args...)
			if code != test.code || !strings.Contains(stdout, test.stdout) || !strings.Contains(stderr, test.stderr) ||
				(test.stderr == "") != (stderr == "") {
				t.Errorf("exit code %d, stdout %q, stderr %q", code, stdout, stderr)
			}
		})
	}
}

// Every example in docs/manifest.md passes errand check. A part of a manifest is
// put where it belongs first.
func TestExamplesOnThePage(t *testing.T) {
	page, err := os.ReadFile("../../docs/manifest.md")
	if err != nil {
		t.Fatal(err)
	}
	examples := regexp.MustCompile("(?ms)^```yaml\n(.*?)^```$").FindAllStringSubmatch(string(page), -1)
	if len(examples) < 10 {
		t.Fatalf("found only %d examples", len(examples))
	}
	for _, example := range examples {
		text := example[1]
		switch {
		case strings.HasPrefix(text, "# "):
		case strings.HasPrefix(text, "  "):
			text = "jobs:\n" + text
		case strings.HasPrefix(text, "steps:"):
			text = "jobs:\n  a:\n    " + strings.ReplaceAll(text, "\n", "\n    ")
		case strings.HasPrefix(text, "- "):
			text = "jobs:\n  a:\n    steps:\n      " + strings.ReplaceAll(text, "\n", "\n      ")
		}
		if code, _, stderr := runIn(t, ".", text, "check", "-"); code != 0 {
			t.Errorf("%s\n%s", stderr, text)
		}
	}
}
