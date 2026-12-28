package manifest

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/autobutler-org/errand"
)

// job is a manifest with one job that has a step and the given lines, which start
// on line 4.
func job(lines string) string {
	return "jobs:\n  test:\n    steps: [make]\n    " + strings.ReplaceAll(lines, "\n", "\n    ") + "\n"
}

func TestCheckFindsOneProblem(t *testing.T) {
	for _, test := range []struct{ name, manifest, want string }{
		{"misspelled required key", "jobs:\n  test:\n    step: [make]\n", `3: jobs.test: unknown key "step"; did you mean "steps"?`},
		{"misspelled key", job("tiemout: 5m"), `4: jobs.test: unknown key "tiemout"; did you mean "timeout"?`},
		{"misspelled key at the top", "job:\n  test:\n    steps: [make]\n", `1: unknown key "job"; did you mean "jobs"?`},
		{"key from GitHub", job("runs-on: x"), `4: jobs.test: unknown key "runs-on"`},
		{"steps in defaults", "defaults:\n  steps: [make]\njobs: {}\n", `2: defaults: steps cannot be a default; write them in each job`},
		{"cycle", "jobs:\n  a:\n    steps: [x]\n    needs: [b]\n  b:\n    steps: [x]\n    needs: [a]\n", `7: jobs.b.needs: the jobs wait for each other: a needs b, b needs a; remove one of these needs`},
		{"job that needs itself", job("needs: [test]"), `4: jobs.test.needs: the jobs wait for each other: test needs test;`},
		{"cycle through defaults", "defaults:\n  needs: [a]\njobs:\n  a:\n    steps: [x]\n  b:\n    steps: [x]\n", `2: defaults.needs: the jobs wait for each other: a needs a`},
		{"missing job", job("needs: [tset]"), `4: jobs.test.needs: there is no job "tset"; did you mean "test"?`},
		{"missing job in defaults", "defaults: {needs: [c]}\njobs:\n  a: {steps: [x]}\n  b: {steps: [x]}\n", `1: defaults.needs: there is no job "c"`},
		{"double job", "jobs:\n  a: {steps: [x]}\n  a: {steps: [x]}\n", `3: jobs: "a" is already on line 2; rename or remove one of them`},
		{"double key", job("cpu: 1\ncpu: 2"), `5: jobs.test: "cpu" is already on line 4`},
		{"memory", job("memory: 7GB"), `4: jobs.test.memory: cannot use "7GB"; write a size in Mi or Gi, such as 7Gi`},
		{"memory of zero", job("memory: 0Gi"), `4: jobs.test.memory: cannot use "0Gi"`},
		{"memory without a unit", job("memory: 7"), `4: jobs.test.memory: cannot use 7; write a size in Mi or Gi`},
		{"cpu", job("cpu: 500m"), `4: jobs.test.cpu: cannot use "500m"; write a number of cores above 0, such as 3.5`},
		{"cpu of zero", job("cpu: 0"), `4: jobs.test.cpu: cannot use 0;`},
		{"cpu without end", job("cpu: .inf"), `4: jobs.test.cpu: cannot use .inf;`},
		{"cpu in quotes", job(`cpu: "2"`), `4: jobs.test.cpu: cannot use "2"; write a number`},
		{"parallel", job("parallel: 1.5"), `4: jobs.test.parallel: cannot use 1.5; write a whole number above 0`},
		{"timeout", job("timeout: 5 minutes"), `4: jobs.test.timeout: cannot use "5 minutes"; write a time such as 25m or 1h30m`},
		{"arch", job("arch: x64"), `4: jobs.test.arch: cannot use "x64"; write amd64 or arm64`},
		{"tool without version", job("tools: [go, java]"), `4: jobs.test.tools: cannot use "java"; write name@version`},
		{"text for a list", job("tools: go"), `4: jobs.test.tools: cannot use "go"; write a list, such as [go]`},
		{"map for a list", job("tools: {go: 1}"), `4: jobs.test.tools: cannot use a map; write a list`},
		{"list for a map", job("env: [A]"), `4: jobs.test.env: cannot use a list; write "name: value" lines under it`},
		{"key without a value", job("env:"), `4: jobs.test.env: has no value; write "name: value" lines under it`},
		{"number in env", job("env:\n  PORT: 5432"), `5: jobs.test.env.PORT: cannot use 5432; put it in quotes: "5432"`},
		{"name in env", job("env: {A-B: x}"), `4: jobs.test.env: cannot use the name "A-B"`},
		{"job name", "jobs:\n  My_Job: {steps: [x]}\n", `2: jobs: cannot use the name "My_Job"; write lowercase letters, digits and -`},
		{"service without image", job("services:\n  db:\n    ready: x"), `5: jobs.test.services.db: the key "image" is missing`},
		{"job without steps", "jobs:\n  test:\n    cpu: 1\n", `2: jobs.test: the key "steps" is missing`},
		{"empty steps", "jobs:\n  test:\n    steps: []\n", `3: jobs.test.steps: is empty; write at least one entry`},
		{"step with two names", "jobs:\n  test:\n    steps:\n      - a: x\n        b: y\n", `4: jobs.test.steps: has 2 keys; write exactly one`},
		{"no jobs", "when: [change]\n", `1: the key "jobs" is missing`},
		{"unknown event", "when: [pull_request]\njobs: {}\n", `1: when: cannot use "pull_request"; write change, push: <branch>, tag: <pattern> or schedule: <cron line>`},
		{"misspelled event", "when: [psuh: main]\njobs: {}\n", `1: when: unknown key "psuh"; did you mean "push"?`},
		{"cron line", "when: [schedule: hourly]\njobs: {}\n", `1: when.schedule: cannot use "hourly"; write a cron line`},
		{"event that is not in a list", "when: change\njobs: {}\n", `1: when: cannot use "change"; write a list, such as [change]`},
		{"empty file", "# nothing\n", `1: the manifest is empty`},
		{"list as a manifest", "- a\n", `1: cannot use a list;`},
		{"two documents", "jobs: {}\n---\njobs: {}\n", `2: a second manifest starts here`},
		{"pattern without quotes", job("inputs:\n  - **/*.go"), `5: did not find expected alphabetic or numeric character; put quotes around text that starts with *`},
		{"tab", "jobs:\n\ttest:\n", `2: found character that cannot start any token; indent with spaces`},
		{"broken flow list", "jobs:\n  a:\n    steps: [x\n", `: `},
		{"anchor in itself", "jobs: &a\n  b: *a\n", `anchor 'a' value contains itself`},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := Check([]byte(test.manifest))
			if len(got) != 1 || !strings.Contains(got[0].String(), test.want) || got[0].Line < 1 {
				t.Errorf("got %q, want one problem with %q", got, test.want)
			}
		})
	}
}

func TestCheckAccepts(t *testing.T) {
	for name, manifest := range map[string]string{
		"defaults and overrides": "defaults:\n  needs: [setup]\n  services: {db: {image: x}}\njobs:\n  setup: {needs: [], services: {}, steps: [x]}\n  b: {steps: [x]}\n",
		"diamond":                "jobs:\n  a: {steps: [x]}\n  b: {steps: [x], needs: [a]}\n  c: {steps: [x], needs: [a]}\n  d: {steps: [x], needs: [b, c]}\n",
		"anchor":                 "jobs:\n  a: &a {steps: [x]}\n  b: *a\n",
		"date in env":            job("env: {DAY: 2026-12-28, EMPTY: \"\"}"),
		"sizes":                  job("cpu: 2\nmemory: 0.5Gi\ntimeout: 1h30m"),
		"events":                 "when: [change, push: [main, \"release-*\"], tag: \"v*\", schedule: \"0 8 * * 1-5\"]\njobs: {}\n",
		"json with tabs":         "{\n\t\"jobs\": {\n\t\t\"a\": {\"steps\": [\"echo a\\/b\"]}\n\t}\n}\n",
		"json from Python":       `{"jobs": {"a": {"steps": ["echo \ud83d\ude00 \\ud83d"]}}}`,
	} {
		if got := Check([]byte(manifest)); len(got) != 0 {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestCheckReportsEveryProblemInOrder(t *testing.T) {
	got := Check([]byte("jobs:\n  a:\n    needs: [x]\n    cpu: many\n    steps: [make]\n    kep: [y]\n"))
	lines := make([]int, 0, len(got))
	for _, problem := range got {
		lines = append(lines, problem.Line)
	}
	if !slices.Equal(lines, []int{3, 4, 6}) {
		t.Errorf("got %q", got)
	}
}

func TestJSONLines(t *testing.T) {
	got := Check([]byte("{\n  \"jobs\": {\n    \"a\": {\n      \"step\": []\n    }\n  }\n}\n"))
	if len(got) != 1 || got[0].Line != 4 {
		t.Errorf("got %q", got)
	}
}

// What a Go program prints has to pass the check as well.
func TestGoTypesMakeAValidManifest(t *testing.T) {
	data, err := json.Marshal(errand.Manifest{
		When:     errand.When{"change", errand.Event{Push: errand.Patterns{"main"}}},
		Defaults: errand.Defaults{CPU: 2, Services: errand.Services{"db": {Image: "postgres:19"}}},
		Jobs: errand.Jobs{"race-1": {
			Services: errand.Services{},
			Steps:    errand.Steps{"make", errand.NamedStep{"unit tests": "make test"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// An event has one key, defaults have no steps, and an empty map stays.
	if got := Check(data); len(got) != 0 || !strings.Contains(string(data), `"services":{}`) {
		t.Errorf("%s: %q", data, got)
	}
}

func TestPublishedSchemaMatchesTheTypes(t *testing.T) {
	published, err := os.ReadFile("../../docs/manifest.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(published) != string(JSON()) {
		t.Error("docs/manifest.schema.json does not match the types in manifest.go: run 'make generate' and commit the result")
	}
}

func ExampleCheck() {
	for _, problem := range Check([]byte("jobs:\n  test:\n    step: [make]\n")) {
		fmt.Println(problem)
	}
	// Output: 3: jobs.test: unknown key "step"; did you mean "steps"?
}
