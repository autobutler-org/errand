package manifest

import (
	"reflect"
	"testing"

	"github.com/autobutler-org/errand"
)

func TestLoad(t *testing.T) {
	got, err := Load([]byte(`
when: [change, push: main, {tag: [a, b]}]
defaults:
  cpu: 3.5
  memory: 7Gi
  tools: [go]
  env: {A: "1", DAY: 2026-12-28}
  services: {db: {image: "postgres:19"}}
jobs:
  1:
    parallel: 2
    env: {B: "2", A: "3"}
    services: {}
    steps: [make, {test: make test}]
  b:
    cpu: 1
    steps: [x]
`))
	if err != nil {
		t.Fatal(err)
	}
	want := errand.Manifest{
		When: errand.When{"change", errand.Event{Push: errand.Patterns{"main"}}, errand.Event{Tag: errand.Patterns{"a", "b"}}},
		Defaults: errand.Defaults{
			CPU: 3.5, Memory: "7Gi", Tools: []string{"go"},
			Env:      errand.Env{"A": "1", "DAY": "2026-12-28"},
			Services: errand.Services{"db": {Image: "postgres:19"}},
		},
		Jobs: errand.Jobs{
			"1": {
				CPU: 3.5, Memory: "7Gi", Tools: []string{"go"}, Parallel: 2,
				Env:      errand.Env{"A": "3", "B": "2", "DAY": "2026-12-28"},
				Services: errand.Services{},
				Steps:    errand.Steps{"make", errand.NamedStep{"test": "make test"}},
			},
			"b": {
				CPU: 1, Memory: "7Gi", Tools: []string{"go"},
				Env:      errand.Env{"A": "1", "DAY": "2026-12-28"},
				Services: errand.Services{"db": {Image: "postgres:19"}},
				Steps:    errand.Steps{"x"},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %#v\nwant %#v", got, want)
	}
	if _, err := Load([]byte("jobs: {a: {step: [x]}}")); err == nil {
		t.Error("a manifest with a mistake loads")
	}
}
