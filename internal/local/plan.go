package local

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/autobutler-org/errand"
	"github.com/autobutler-org/errand/internal/job"
)

// File is a manifest with the path it was read from.
type File struct {
	Path     string
	Manifest errand.Manifest
}

func (f File) name() string { return strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path)) }

// event is what a run acts as.
type event struct {
	name string // change, push, tag, schedule or hand
	// target is the branch that a change goes into or that was pushed.
	target string
	tags   []string
}

// starts says whether the event starts a manifest, and the tag that did.
func (e event) starts(m errand.Manifest) (tag string, ok bool) {
	if e.name == "hand" {
		return "", true
	}
	for _, entry := range m.When {
		when, _ := entry.(errand.Event)
		switch e.name {
		case "change":
			ok = entry == any("change")
		case "push":
			ok = slices.ContainsFunc(when.Push, func(pattern string) bool { return job.Matches(pattern, e.target) })
		case "tag":
			for _, pattern := range when.Tag {
				if i := slices.IndexFunc(e.tags, func(tag string) bool { return job.Matches(pattern, tag) }); i >= 0 {
					return e.tags[i], true
				}
			}
		case "schedule":
			ok = when.Schedule != ""
		}
		if ok {
			return "", true
		}
	}
	return "", false
}

// unit is one copy of a job.
type unit struct {
	file  File
	tag   string
	name  string // of the job
	job   errand.Job
	index int
	// label names the unit on the command line and in the output.
	label string
	// named is true if this unit was asked for, and not only needed by one that was.
	named bool
	needs []*unit
}

func (u *unit) total() int { return max(u.job.Parallel, 1) }

// plan picks the units to run, in an order where a job comes after what it needs.
// Without names these are all jobs of the manifests that the event starts.
func plan(files []File, e event, names []string) ([]*unit, error) {
	owners := map[string]int{} // how many manifests have a job of this name
	for _, file := range files {
		for name := range file.Manifest.Jobs {
			owners[name]++
		}
	}
	var units []*unit
	made := map[string][]*unit{} // all copies, by manifest and job
	var add func(file File, name string) []*unit
	add = func(file File, name string) []*unit {
		key := file.Path + "\x00" + name
		if all, ok := made[key]; ok {
			return all
		}
		spec := file.Manifest.Jobs[name]
		var needs []*unit
		for _, need := range spec.Needs {
			needs = append(needs, add(file, need)...)
		}
		label := name
		if owners[name] > 1 {
			label = file.name() + "/" + name
		}
		tag, _ := e.starts(file.Manifest)
		var all []*unit
		for i := range max(spec.Parallel, 1) {
			u := &unit{file: file, tag: tag, name: name, job: spec, index: i, label: label, needs: needs}
			if u.total() > 1 {
				u.label += "/" + strconv.Itoa(i)
			}
			all = append(all, u)
		}
		made[key] = all
		units = append(units, all...)
		return all
	}

	if len(names) == 0 {
		if e.name == "hand" {
			return nil, errors.New("--event hand starts every manifest; name the jobs or the manifest to run, such as 'errand run --event hand " + files[0].name() + "'")
		}
		for _, file := range files {
			if _, ok := e.starts(file.Manifest); ok {
				for _, name := range slices.Sorted(maps.Keys(file.Manifest.Jobs)) {
					add(file, name)
				}
			}
		}
		for _, u := range units {
			u.named = true
		}
		return units, nil
	}

	wanted := map[*unit]bool{}
	for _, name := range names {
		found, err := find(files, name)
		if err != nil {
			return nil, err
		}
		if _, ok := e.starts(found.file.Manifest); !ok {
			return nil, fmt.Errorf("a %s does not start %s, which has %s; add %s", describe(e), found.file.Path, name, suggestEvent(found.file.Manifest))
		}
		for _, job := range found.jobs {
			copies := add(found.file, job)
			if found.index >= len(copies) {
				return nil, fmt.Errorf("there is no %s: %s has %d copies, counted from 0", name, job, len(copies))
			}
			if found.index >= 0 {
				copies = copies[found.index : found.index+1]
			}
			for _, u := range copies {
				u.named = true
				wanted[u] = true
			}
		}
	}
	// A copy that nobody asked for or needs does not run.
	for _, u := range slices.Backward(units) {
		if wanted[u] {
			for _, need := range u.needs {
				wanted[need] = true
			}
		}
	}
	return slices.DeleteFunc(units, func(u *unit) bool { return !wanted[u] }), nil
}

func describe(e event) string {
	switch e.name {
	case "push":
		return "push to " + e.target
	case "tag":
		if len(e.tags) == 0 {
			return "commit without a tag"
		}
		return "tag " + strings.Join(e.tags, " or ")
	}
	return e.name
}

// suggestEvent names the flags that start a manifest.
func suggestEvent(m errand.Manifest) string {
	for _, entry := range m.When {
		event, ok := entry.(errand.Event)
		switch {
		case !ok:
			return "--event change"
		case event.Schedule != "":
			return "--event schedule"
		case len(event.Push) > 0 && !strings.Contains(event.Push[0], "*"):
			return "--event push --branch " + event.Push[0]
		}
	}
	return "--event hand"
}

type match struct {
	file  File
	jobs  []string
	index int // of the copy, or -1 for all
}

// find looks up <job>, <job>/<copy>, <manifest>, <manifest>.yaml, <manifest>/<job>
// or <manifest>/<job>/<copy>.
func find(files []File, name string) (match, error) {
	var found []match
	try := func(name string, index int) {
		for _, file := range files {
			if _, ok := file.Manifest.Jobs[name]; ok {
				found = append(found, match{file, []string{name}, index})
			}
			if rest, ok := strings.CutPrefix(name, file.name()+"/"); ok {
				if _, ok := file.Manifest.Jobs[rest]; ok {
					found = append(found, match{file, []string{rest}, index})
				}
			}
		}
	}
	try(name, -1)
	if slash := strings.LastIndexByte(name, '/'); slash > 0 && len(found) == 0 {
		if index, err := strconv.Atoi(name[slash+1:]); err == nil && index >= 0 {
			try(name[:slash], index)
		}
	}
	var choices []string
	for _, one := range found {
		choices = append(choices, one.file.name()+"/"+strings.TrimPrefix(name, one.file.name()+"/"))
	}
	for _, file := range files {
		only := len(file.Manifest.Jobs) == 1 && len(found) == 1 && found[0].file.Path == file.Path
		if !only && (name == file.name() || name == path.Base(file.Path)) {
			found = append(found, match{file, slices.Sorted(maps.Keys(file.Manifest.Jobs)), -1})
			choices = append(choices, path.Base(file.Path))
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		var known []string
		for _, file := range files {
			known = append(known, slices.Collect(maps.Keys(file.Manifest.Jobs))...)
		}
		slices.Sort(known)
		return match{}, fmt.Errorf("there is no job %q; the jobs are: %s", name, strings.Join(slices.Compact(known), ", "))
	}
	return match{}, fmt.Errorf("%q can mean several things; write %s", name, strings.Join(choices, " or "))
}
