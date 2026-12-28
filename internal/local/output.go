package local

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// tailLines is how much of a failed step's output is repeated at the end.
const tailLines = 50

// printer writes the output of jobs that run side by side, line by line.
type printer struct {
	mu    sync.Mutex
	w     io.Writer
	width int
	tails map[*unit]*jobLog
}

func newPrinter(w io.Writer, units []*unit) *printer {
	p := &printer{w: w, tails: map[*unit]*jobLog{}}
	for _, u := range units {
		p.width = max(p.width, len(u.label))
	}
	return p
}

func (p *printer) note(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.w, format+"\n", args...)
}

// jobLog is the output of one unit. All of it goes to a file as well.
type jobLog struct {
	*printer
	label string
	path  string
	file  *os.File
	// tail has the last lines of the current step.
	tail []string
}

func (p *printer) open(u *unit, path string) *jobLog {
	l := &jobLog{printer: p, label: u.label, path: path}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tails[u] = l
	var err error
	if l.file, err = os.Create(path); err != nil {
		fmt.Fprintf(p.w, "warning: %s has no log file: %v\n", u.label, err)
	}
	return l
}

func (l *jobLog) close() { _ = l.file.Close() }

func (l *jobLog) write(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.w, "%-*s | %s\n", l.width, l.label, line)
	fmt.Fprintln(l.file, line)
}

// say prints a line of errand itself.
func (l *jobLog) say(format string, args ...any) {
	for line := range strings.Lines(fmt.Sprintf(format, args...)) {
		l.write("errand: " + strings.TrimRight(line, "\n"))
	}
}

func (l *jobLog) step(name string) {
	l.tail = nil
	l.write("== " + name)
}

func (l *jobLog) line(text string) {
	if len(l.tail) == tailLines {
		l.tail = l.tail[1:]
	}
	l.tail = append(l.tail, text)
	l.write(text)
}

// outcome says how a unit ended that did not pass.
func (r Result) outcome() string {
	text := r.Result
	if r.Step != "" {
		text += fmt.Sprintf(" at the step %q", r.Step)
	}
	switch {
	case r.Reason != "":
		text += ": " + r.Reason
	case r.Code != 0:
		text += fmt.Sprintf(" with exit code %d", r.Code)
	}
	return text
}

func took(seconds float64) string {
	return time.Duration(seconds * float64(time.Second)).Round(100 * time.Millisecond).String()
}

// finish prints the results. For a job that failed, the last lines of its step and
// the command that runs it again come at the very end.
func (r *run) finish(units []*unit, results map[*unit]Result) (passed bool, err error) {
	all := make([]Result, 0, len(units))
	kept := false
	passed = true
	fmt.Fprintln(r.Stdout)
	for _, u := range units {
		result := results[u]
		all = append(all, result)
		kept = kept || len(result.Kept) > 0
		if result.Result == "passed" {
			fmt.Fprintf(r.Stdout, "%-*s  passed in %s\n", r.out.width, u.label, took(result.Seconds))
			continue
		}
		passed = false
		line, _, _ := strings.Cut(result.outcome(), "\n")
		fmt.Fprintf(r.Stdout, "%-*s  %s\n", r.out.width, u.label, line)
	}
	if kept {
		fmt.Fprintf(r.Stdout, "Kept files: %s\n", filepath.Join(r.dir, "keep"))
	}
	for _, u := range units {
		result := results[u]
		if result.Result != "failed" {
			continue
		}
		log := r.out.tails[u]
		fmt.Fprintf(r.Stdout, "\n%s %s\n", u.label, result.outcome())
		if result.Step != "" && len(log.tail) > 0 {
			fmt.Fprintf(r.Stdout, "Its output ends with:\n\n%s\n\n", strings.Join(log.tail, "\n"))
		}
		again := r.again(u)
		fmt.Fprintf(r.Stdout, "All output:       %s\nRun it again:     %s\n", log.path, again)
		if result.Step != "" {
			fmt.Fprintf(r.Stdout, "Look around in it: %s --shell\n", again)
		}
	}
	text, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return passed, err
	}
	return passed, os.WriteFile(filepath.Join(r.dir, "result.json"), append(text, '\n'), 0o644) //nolint:gosec // no secrets
}

var plain = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

// again is the command that runs one unit again.
func (r *run) again(u *unit) string {
	words := []string{"errand", "run"}
	if r.Event != "change" {
		words = append(words, "--event", r.Event)
	}
	if r.Branch != "" {
		words = append(words, "--branch", r.Branch)
	}
	for _, pair := range r.Env {
		words = append(words, "--env", pair)
	}
	if r.Here {
		words = append(words, "--here")
	}
	words = append(words, u.label)
	for i, word := range words {
		if !plain.MatchString(word) {
			words[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		}
	}
	return strings.Join(words, " ")
}
