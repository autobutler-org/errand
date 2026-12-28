package manifest

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The tables in docs/manifest.md list exactly the keys that exist.
// cmd/errand checks the page's examples.
func TestPageDescribesEveryKey(t *testing.T) {
	raw, err := os.ReadFile("../../docs/manifest.md")
	if err != nil {
		t.Fatal(err)
	}
	top := Schema()
	job := top.Properties["jobs"].Values
	event := top.Properties["when"].Items.AnyOf
	for heading, want := range map[string][]string{
		"At the top":        slices.Sorted(maps.Keys(top.Properties)),
		"In a job":          slices.Sorted(maps.Keys(job.Properties)),
		"Services":          slices.Sorted(maps.Keys(job.Properties["services"].Values.Properties)),
		"What starts a run": slices.Sorted(slices.Values(append(slices.Collect(maps.Keys(event[1].Properties)), event[0].Enum...))),
	} {
		_, section, found := strings.Cut(string(raw), "\n### "+heading+"\n")
		if !found {
			t.Errorf("docs/manifest.md has no heading %q", heading)
			continue
		}
		section, _, _ = strings.Cut(section, "\n##")
		var got []string
		for _, row := range regexp.MustCompile("(?m)^\\| `(\\w+)` \\|").FindAllStringSubmatch(section, -1) {
			got = append(got, row[1])
		}
		slices.Sort(got)
		got = slices.Compact(got) // a second table compares the git servers
		if !slices.Equal(got, want) {
			t.Errorf("%s: the page has %q, the types have %q", heading, got, want)
		}
	}
}
