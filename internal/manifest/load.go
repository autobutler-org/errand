package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"

	"github.com/autobutler-org/errand"
	"go.yaml.in/yaml/v3"
)

// Load reads a manifest in YAML or JSON and gives each job the defaults it does
// not replace. An entry of When is the text "change" or an [errand.Event], and an
// entry of Steps is a string or an [errand.NamedStep]. The error of a manifest that
// Check would refuse has its first problem.
func Load(data []byte) (errand.Manifest, error) {
	var m errand.Manifest
	if problems := Check(data); len(problems) > 0 {
		return m, errors.New(problems[0].String())
	}
	root, _ := parse(data)
	// The types have the names of the keys as JSON.
	plain, err := json.Marshal(value(root))
	if err != nil {
		return m, fmt.Errorf("read the manifest: %w", err)
	}
	if err := json.Unmarshal(plain, &m); err != nil {
		return m, fmt.Errorf("read the manifest: %w", err)
	}
	for i, entry := range m.When {
		if event, ok := entry.(map[string]any); ok {
			m.When[i] = eventOf(event)
		}
	}
	for name, job := range m.Jobs {
		for i, entry := range job.Steps {
			if step, ok := entry.(map[string]any); ok {
				for name, command := range step {
					job.Steps[i] = errand.NamedStep{name: command.(string)}
				}
			}
		}
		m.Jobs[name] = withDefaults(job, errand.Job(m.Defaults))
	}
	return m, nil
}

// value turns a checked node into what encoding/json can write. Text stays as it
// was written, also where YAML would see a date.
func value(n *yaml.Node) any {
	n = resolve(n)
	switch n.Kind {
	case yaml.MappingNode:
		all := map[string]any{}
		for key, child := range entries(n) {
			all[key.Value] = value(child)
		}
		return all
	case yaml.SequenceNode:
		all := make([]any, 0, len(n.Content))
		for _, item := range n.Content {
			all = append(all, value(item))
		}
		return all
	}
	if hasType(n, "string") {
		return n.Value
	}
	var number any
	_ = n.Decode(&number) // Check accepted it
	return number
}

func eventOf(entry map[string]any) errand.Event {
	patterns := func(key string) errand.Patterns {
		switch value := entry[key].(type) {
		case string:
			return errand.Patterns{value}
		case []any:
			var all errand.Patterns
			for _, pattern := range value {
				all = append(all, pattern.(string))
			}
			return all
		}
		return nil
	}
	schedule, _ := entry["schedule"].(string)
	return errand.Event{Push: patterns("push"), Tag: patterns("tag"), Schedule: schedule}
}

// withDefaults fills the keys that the job does not have. Only env is merged.
func withDefaults(job, defaults errand.Job) errand.Job {
	env := maps.Clone(defaults.Env)
	if env == nil {
		env = job.Env
	} else {
		maps.Copy(env, job.Env)
	}
	to, from := reflect.ValueOf(&job).Elem(), reflect.ValueOf(defaults)
	for i := range to.NumField() {
		if to.Field(i).IsZero() {
			to.Field(i).Set(from.Field(i))
		}
	}
	job.Env = env
	return job
}
