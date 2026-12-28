package local

import (
	"strings"
	"testing"

	"github.com/autobutler-org/errand/internal/manifest"
)

func file(t *testing.T, path, text string) File {
	t.Helper()
	m, err := manifest.Load([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return File{path, m}
}

func TestPlan(t *testing.T) {
	files := []File{
		file(t, ".errand/a.yaml", `
when: [change, push: [main, "release-*"]]
jobs:
  build: {steps: [x]}
  test: {parallel: 3, needs: [build], steps: [x]}
  deploy: {needs: [test], steps: [x]}
`),
		file(t, ".errand/b.yaml", "when: [tag: 'v*', schedule: 0 8 * * *]\njobs: {build: {steps: [x]}, night: {steps: [x]}}"),
		file(t, ".errand/c.yaml", "when: [push: other]\njobs: {only: {steps: [x]}, a: {steps: [x]}}"),
		file(t, ".errand/lint.yaml", "when: [change]\njobs: {lint: {steps: [x]}}"),
	}
	change := event{name: "change", target: "main"}
	for _, test := range []struct {
		event event
		names string
		want  string // the labels, or a part of the error
	}{
		{change, "", "a/build test/0 test/1 test/2 deploy lint"},
		{event{name: "push", target: "main"}, "", "a/build test/0 test/1 test/2 deploy"},
		{event{name: "push", target: "release-1"}, "a/build", "a/build"},
		{event{name: "push", target: "topic"}, "", ""},
		{event{name: "tag", tags: []string{"x", "v1"}}, "", "b/build night"},
		{event{name: "tag"}, "", ""},
		{event{name: "schedule"}, "night", "night"},
		{change, "lint", "lint"},
		{change, "lint.yaml", "lint"},
		{change, "test/1", "a/build test/1"},
		{change, "a/test/1 a/build", "a/build test/1"},
		{change, "deploy", "a/build test/0 test/1 test/2 deploy"},
		{change, "a", "write c/a or a.yaml"},
		{change, "a.yaml", "a/build test/0 test/1 test/2 deploy"},
		{change, "build", "write a/build or b/build"},
		{change, "test/3", "3 copies, counted from 0"},
		{change, "tset", "the jobs are: a, build, deploy, lint, night, only, test"},
		{change, "night", "add --event schedule"},
		{change, "only", "add --event push --branch other"},
		{event{name: "schedule"}, "test", "add --event change"},
		{event{name: "hand"}, "only", "only"},
		{event{name: "hand"}, "", "name the jobs"},
	} {
		units, err := plan(files, test.event, strings.Fields(test.names))
		var labels []string
		for _, u := range units {
			labels = append(labels, u.label)
			if u.file.name() == "b" && test.event.name == "tag" && u.tag != "v1" {
				t.Errorf("%s has the tag %q", u.label, u.tag)
			}
		}
		if got := strings.Join(labels, " "); err == nil && got != test.want || err != nil && !strings.Contains(err.Error(), test.want) {
			t.Errorf("%+v, %q: got %q, %v", test.event, test.names, got, err)
		}
	}
}
