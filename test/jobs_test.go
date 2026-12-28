// Package test runs the example jobs in test/jobs with the built errand program.
package test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/autobutler-org/errand/internal/manifest"
	"go.yaml.in/yaml/v3"
)

// result is an entry of expected.json and of errand's result.json.
type result struct {
	Manifest string   `json:"manifest"`
	Job      string   `json:"job"`
	Copy     int      `json:"copy"`
	Result   string   `json:"result"`
	Step     string   `json:"step"`
	Kept     []string `json:"kept"`
}

func (r result) key() string { return fmt.Sprintf("%s %s/%d", r.Manifest, r.Job, r.Copy) }

func readResults(t *testing.T, path string) map[string]result {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var list []result
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	all := map[string]result{}
	for _, r := range list {
		all[r.key()] = r
	}
	return all
}

// A key without an example would not be compared on the cluster.
func TestExamplesUseEveryKey(t *testing.T) {
	used := map[string]bool{}
	var collect func(node any, schema *manifest.Node, path string)
	collect = func(node any, schema *manifest.Node, path string) {
		for _, option := range schema.AnyOf {
			collect(node, option, path)
		}
		switch node := node.(type) {
		case map[string]any:
			for key, value := range node {
				if property := schema.Properties[key]; property != nil {
					used[path+key] = true
					collect(value, property, path+key+".")
				} else if schema.Values != nil {
					collect(value, schema.Values, path)
				}
			}
		case []any:
			for _, item := range node {
				if schema.Items != nil {
					collect(item, schema.Items, path)
				}
			}
		case string:
			if len(schema.Enum) > 0 {
				used[path+node] = true
			}
		}
	}
	files, _ := filepath.Glob("jobs/.errand/*.yaml")
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, problem := range manifest.Check(data) {
			t.Errorf("%s:%s", file, problem)
		}
		var node any
		if err := yaml.Unmarshal(data, &node); err != nil {
			t.Fatal(err)
		}
		collect(node, manifest.Schema(), "")
	}
	var missing func(schema *manifest.Node, path string)
	missing = func(schema *manifest.Node, path string) {
		if schema == nil {
			return
		}
		for _, value := range schema.Enum {
			if value != "arm64" && !used[path+value] {
				t.Errorf("no example has %s%s", path, value)
			}
		}
		for _, option := range schema.AnyOf {
			missing(option, path)
		}
		missing(schema.Items, path)
		missing(schema.Values, path)
		for key, property := range schema.Properties {
			if !used[path+key] {
				t.Errorf("no example has the key %s%s", path, key)
			}
			missing(property, path+key+".")
		}
	}
	jobs := manifest.Schema()
	delete(jobs.Properties, "defaults") // the same keys again
	used["defaults"] = true
	missing(jobs, "")
}

func sh(t *testing.T, dir, script string) string {
	t.Helper()
	cmd := exec.Command("bash", "-e", "-c", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return string(out)
}

// errand runs the program in the repository. Each call gets the directory that its
// results are in.
func errand(t *testing.T, repo, cache, stdin string, args ...string) (code int, stdout, dir string) {
	t.Helper()
	program, err := filepath.Abs("../bin/errand")
	if err != nil {
		t.Fatal(err)
	}
	pattern := filepath.Join(cache, "runs/*/*")
	before, _ := filepath.Glob(pattern)
	cmd := exec.Command(program, append([]string{"run"}, args...)...)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "ERRAND_CACHE="+cache)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	t.Logf("errand run %s\n%s", strings.Join(args, " "), out)
	after, _ := filepath.Glob(pattern)
	for _, path := range after {
		if !slices.Contains(before, path) {
			dir = path
		}
	}
	return cmd.ProcessState.ExitCode(), string(out), dir
}

func TestJobs(t *testing.T) {
	if os.Getenv("ERRAND_JOBS") == "" {
		t.Skip("needs Docker; run 'make jobs'")
	}
	repo, cache := t.TempDir(), t.TempDir()
	sh(t, repo, `
		cp -R `+sh(t, ".", "printf %q \"$PWD\"")+`/jobs/. .
		git init --quiet --initial-branch=main
		git config core.hooksPath /dev/null
		git config user.name test
		git config user.email test@localhost
		git add --all
		git commit --quiet --message=jobs
		git tag v1.2.3`)

	want := readResults(t, "jobs/expected.json")
	if _, err := os.Stat("/dev/kvm"); err != nil {
		kvm := want[".errand/kvm.yaml kvm/0"]
		kvm.Result = "failed"
		want[kvm.key()] = kvm
	}
	// Not every Docker can emulate the other CPU type.
	if exec.Command("docker", "run", "--rm", "--platform", "linux/amd64", "busybox:1.37", "true").Run() != nil {
		t.Log("this Docker cannot run amd64, so other-cpu has to fail")
		other := want[".errand/keys.yaml other-cpu/0"]
		other.Result = "failed"
		want[other.key()] = other
	}
	got := map[string]result{}
	var keys, failures, output string
	for _, args := range [][]string{
		{},
		{"--event", "push", "--branch", "release-1"},
		{"--event", "tag"},
		{"--event", "schedule"},
		{"--event", "hand", "failures", "kvm"},
	} {
		code, out, dir := errand(t, repo, cache, "", args...)
		results := readResults(t, filepath.Join(dir, "result.json"))
		maps.Copy(got, results)
		passed := true
		for _, r := range results {
			passed = passed && r.Result == "passed"
		}
		if (code == 0) != passed {
			t.Errorf("%q: exit code %d", args, code)
		}
		if len(args) == 0 {
			keys = dir
		}
		failures, output = dir, out
	}
	for key, r := range want {
		if fmt.Sprint(got[key]) != fmt.Sprint(r) {
			t.Errorf("%s: got %+v, want %+v", key, got[key], r)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d jobs ran, and expected.json has %d", len(got), len(want))
	}

	for path, content := range map[string]string{
		"report/report":     "0 of 2\n1 of 2\n",
		"cached/here":       "x\n",
		"cached/home":       "x\n",
		"daemon/output":     "one of the inputs\n",
		"build/out/program": "built\n",
	} {
		data, err := os.ReadFile(filepath.Join(keys, "keep", path))
		if err != nil || string(data) != content {
			t.Errorf("%s has %q, %v", path, data, err)
		}
	}
	for _, text := range []string{
		"of the second step\n",
		"warning: keep has missing",
		"over its memory limit of 256Mi",
		"time of 2s ran out",
		"broken ended before it was ready",
	} {
		if !strings.Contains(output, text) {
			t.Errorf("the output of the failures does not have %q", text)
		}
	}
	if _, err := os.Stat(filepath.Join(failures, "work")); err == nil {
		t.Error("the run left its working files")
	}

	t.Run("a second run uses the caches", func(t *testing.T) {
		_, _, dir := errand(t, repo, cache, "", "cached")
		for _, name := range []string{"here", "home"} {
			if data, _ := os.ReadFile(filepath.Join(dir, "keep/cached", name)); string(data) != strings.Repeat("x\n", 2) {
				t.Errorf("%s has %q", name, data)
			}
		}
	})
	t.Run("a shell where it failed", func(t *testing.T) {
		code, out, _ := errand(t, repo, cache, "cat kept/file; echo $CI\n", "--event", "hand", "step", "--shell")
		if code != 1 || !strings.Contains(out, "\nx\ntrue\n") {
			t.Errorf("exit code %d", code)
		}
	})
	if left := sh(t, repo, "docker ps --all --quiet --filter label=errand"); left != "" {
		t.Errorf("containers are left: %s", left)
	}
	if changed := sh(t, repo, "git status --porcelain"); changed != "" {
		t.Errorf("the repository changed:\n%s", changed)
	}
}
