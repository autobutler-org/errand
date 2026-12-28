package manifest

import (
	"testing"
	"time"
)

// A manifest can come from anyone who opens a pull request, so no input may
// crash the check or keep it busy. Run it with: go test -fuzz FuzzCheck ./internal/manifest.
func FuzzCheck(f *testing.F) {
	for _, seed := range []string{
		"---\n",
		"jobs:\n  a: &a {steps: [x], needs: [b]}\n  b: *a\n",
		"when: [change, push: main]\ndefaults: {needs: [a]}\njobs:\n  a: {steps: [{b: c}]}\n",
		`{"jobs": {"a": {"steps": ["\ud83d\ude00"], "cpu": 1.5}}}`,
		"? [a]\n: b\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		start := time.Now()
		problems := Check(data)
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("took %s", took)
		}
		for _, problem := range problems {
			if problem.Line < 1 || problem.Text == "" {
				t.Errorf("%+v", problem)
			}
		}
	})
}
