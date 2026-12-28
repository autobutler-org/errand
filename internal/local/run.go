// Package local runs the jobs of a manifest on a laptop, for "errand run". It copies
// the working directory, decides which jobs run and in what order, and starts them
// in Docker or, with --here, without it. What happens inside a job is the work of
// package job, which is the same on the cluster.
package local

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/autobutler-org/errand"
	"github.com/autobutler-org/errand/internal/job"
)

const (
	defaultCPU     = 2
	defaultTimeout = time.Hour
	keptRuns       = 10
)

// Options are the flags and arguments of "errand run".
type Options struct {
	Names  []string // jobs to run; without any, all that the event starts
	Event  string
	Branch string
	Env    []string // NAME=VALUE
	List   bool
	Shell  bool
	Here   bool
	Stdin  io.Reader // for the shell
	Stdout io.Writer
}

// UsageError is a mistake on the command line.
type UsageError struct{ error }

// Result is what became of one copy of a job. result.json in the run's directory has
// one for each.
type Result struct {
	Manifest string `json:"manifest"`
	Job      string `json:"job"`
	Copy     int    `json:"copy"`
	// Result is passed, failed, canceled or "not run".
	Result string `json:"result"`
	// Step is the name of the step that failed. A job can also fail outside of its steps.
	Step   string `json:"step,omitempty"`
	Code   int    `json:"code,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Kept are the files that keep collected.
	Kept    []string `json:"kept,omitempty"`
	Seconds float64  `json:"seconds"`
}

// Run runs the jobs. passed is false if any did not pass.
func Run(ctx context.Context, files []File, o Options) (passed bool, err error) {
	events := []string{"change", "push", "tag", "schedule", "hand"}
	if !slices.Contains(events, o.Event) {
		return false, UsageError{fmt.Errorf("there is no event %q; write %s", o.Event, strings.Join(events, ", "))}
	}
	repo, err := openRepository(ctx)
	if err != nil {
		return false, err
	}
	e := event{name: o.Event, target: o.Branch}
	if o.Event == "tag" {
		e.tags = repo.tags
	}
	if e.target == "" {
		e.target = repo.main
		if o.Event == "push" {
			e.target = repo.branch
		}
	}
	if e.target == "" {
		return false, UsageError{errors.New("no branch is checked out; add --branch <name>")}
	}
	units, err := plan(files, e, o.Names)
	if err != nil {
		return false, UsageError{err}
	}
	if o.Event == "change" && o.Branch != "" && repo.has(ctx, o.Branch) == "" {
		return false, UsageError{fmt.Errorf("there is no branch %q here; run 'git fetch', or correct the name", o.Branch)}
	}
	if err := setEnv(units, o.Env); err != nil {
		return false, UsageError{err}
	}
	if len(units) == 0 {
		fmt.Fprintf(o.Stdout, "No manifest in .errand/ starts for a %s. Choose another event with --event, or name a job.\n", describe(e))
		return true, nil
	}
	if o.List {
		list(o.Stdout, units)
		return true, nil
	}
	named := slices.DeleteFunc(slices.Clone(units), func(u *unit) bool { return !u.named })
	if o.Shell && len(named) != 1 {
		return false, UsageError{fmt.Errorf("--shell needs the name of one job, such as 'errand run %s --shell'", named[0].label)}
	}
	r := &run{Options: o, event: e, out: newPrinter(o.Stdout, units), codes: map[string]*sharedCode{}}
	if !o.Here {
		if r.docker, err = openDocker(ctx); err != nil {
			return false, err
		}
	}
	if err := r.open(ctx, repo); err != nil {
		return false, err
	}
	defer os.RemoveAll(r.work)
	r.notes(units)
	results := r.all(ctx, units)
	return r.finish(units, results)
}

// setEnv replaces values of env. The manifest has to have the names.
func setEnv(units []*unit, pairs []string) error {
	for _, pair := range pairs {
		name, value, ok := strings.Cut(pair, "=")
		if !ok {
			return fmt.Errorf("--env %s has no value; write --env %s=<value>", pair, name)
		}
		found := false
		for _, u := range units {
			for _, other := range u.file.Manifest.Jobs {
				if _, ok := other.Env[name]; ok {
					found = true
				}
			}
			if _, ok := u.job.Env[name]; ok {
				u.job.Env = maps.Clone(u.job.Env)
				u.job.Env[name] = value
			}
		}
		if !found {
			return fmt.Errorf("no env in the manifest has %q, so --env cannot set it", name)
		}
	}
	return nil
}

func list(w io.Writer, units []*unit) {
	path, name := "", ""
	for _, u := range units {
		if u.file.Path == path && u.name == name {
			continue // one line for all copies
		}
		name = u.name
		if u.file.Path != path {
			path = u.file.Path
			fmt.Fprintln(w, path)
		}
		line := "  " + u.label
		copies := 0
		for _, other := range units {
			if other.file.Path == path && other.name == u.name {
				copies++
			}
		}
		if copies > 1 {
			line = fmt.Sprintf("  %s (%d copies)", strings.TrimSuffix(u.label, "/"+strconv.Itoa(u.index)), copies)
		}
		if len(u.job.Needs) > 0 {
			line += ", after " + strings.Join(u.job.Needs, ", ")
		}
		fmt.Fprintln(w, line)
	}
}

// run is one "errand run".
type run struct {
	Options
	event    event
	out      *printer
	docker   *docker // nil with --here
	snapshot snapshot
	// caches has the caches of this repository, and dir the logs and kept files of
	// this run. work is for files that are gone after the run.
	caches, dir, work string

	mu    sync.Mutex
	codes map[string]*sharedCode
}

// sharedCode is a checkout that jobs with the same inputs are filled from.
type sharedCode struct {
	once sync.Once
	dir  string
	err  error
}

// Dir is where errand keeps caches and runs.
func Dir() (string, error) {
	if dir := os.Getenv("ERRAND_CACHE"); dir != "" {
		return filepath.Abs(dir)
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("%w; set ERRAND_CACHE to a directory for errand's files", err)
	}
	return filepath.Join(dir, "errand"), nil
}

func (r *run) open(ctx context.Context, repo repository) error {
	top, err := Dir()
	if err != nil {
		return err
	}
	r.caches = filepath.Join(top, "caches", repo.name)
	runs := filepath.Join(top, "runs", repo.name)
	if err := os.MkdirAll(runs, 0o755); err != nil {
		return fmt.Errorf("%w; set ERRAND_CACHE to a directory that errand can write to", err)
	}
	forget(runs)
	if r.dir, err = os.MkdirTemp(runs, time.Now().Format("2006-01-02-150405-")); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(r.dir, "logs"), 0o755); err != nil {
		return err
	}
	r.work = filepath.Join(r.dir, "work")
	r.snapshot, err = newSnapshot(ctx, repo, filepath.Join(r.work, "snapshot"), r.event.target, r.event.name == "push", !r.Here)
	if err != nil {
		os.RemoveAll(r.work)
	}
	return err
}

// forget removes all but the newest runs that ended.
func forget(runs string) {
	ended, _ := filepath.Glob(filepath.Join(escapeGlob(runs), "*", "result.json"))
	for _, result := range ended[:max(len(ended)-keptRuns+1, 0)] { // sorted by time
		os.RemoveAll(filepath.Dir(result))
	}
}

func escapeGlob(path string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(path)
}

// notes says how this run differs from one on the cluster.
func (r *run) notes(units []*unit) {
	if r.Here {
		seen := map[string]bool{}
		for _, u := range units {
			key := u.file.Path + "\x00" + u.name
			if parts := ignored(u.job); len(parts) > 0 && !seen[key] {
				seen[key] = true
				r.out.note("%s: --here ignores %s", strings.TrimSuffix(u.label, "/"+strconv.Itoa(u.index)), strings.Join(parts, ", "))
			}
		}
		r.out.note("Unlike on the cluster, the steps use this computer's own tools, home directory and logins")
		return
	}
	differs := []string{"no identity token"}
	if _, err := os.Stat("/dev/kvm"); err != nil {
		differs = append(differs, "no /dev/kvm")
	}
	for _, u := range units {
		if u.job.Arch == "" && r.docker.arch != "amd64" {
			differs = append(differs, r.docker.arch+" instead of amd64")
			break
		}
	}
	r.out.note("Unlike on the cluster: %s", strings.Join(differs, ", "))
	for _, u := range units {
		if u.index > 0 {
			continue
		}
		if u.job.Arch != "" && u.job.Arch != r.docker.arch {
			r.out.note("%s: Docker emulates %s here, which is slow", u.label, u.job.Arch)
		}
		if cores(u.job) > r.docker.cpus {
			r.out.note("%s asks for %g cores and Docker has %g, so it runs alone", u.label, cores(u.job), r.docker.cpus)
		}
		if limit, less := r.docker.memoryFor(u.job); less {
			r.out.note("%s asks for %s of memory and Docker has %.1fGi, so it gets that", u.label, u.job.Memory, float64(limit)/(1<<30))
		}
	}
}

// ignored lists the parts of a job that --here does not use.
func ignored(job errand.Job) []string {
	var parts []string
	if job.Image != "" {
		parts = append(parts, "image "+job.Image)
	}
	if len(job.Tools) > 0 {
		parts = append(parts, "the versions of tools ("+strings.Join(job.Tools, ", ")+")")
	}
	if job.Arch != "" && job.Arch != runtime.GOARCH {
		parts = append(parts, "arch "+job.Arch)
	}
	if job.Memory != "" {
		parts = append(parts, "memory "+job.Memory)
	}
	if len(job.Services) > 0 {
		parts = append(parts, "services ("+strings.Join(slices.Sorted(maps.Keys(job.Services)), ", ")+")")
	}
	if len(job.Access) > 0 {
		parts = append(parts, "access ("+strings.Join(job.Access, ", ")+")")
	}
	return parts
}

func cores(job errand.Job) float64 { return cmp.Or(job.CPU, defaultCPU) }

// bytesOf reads a size that errand check accepted, or "".
func bytesOf(memory string) int64 {
	number, unit := 0.0, ""
	_, _ = fmt.Sscanf(memory, "%f%s", &number, &unit)
	if unit == "Gi" {
		number *= 1 << 10
	}
	return int64(number * (1 << 20))
}

// all runs the units, each as soon as what it needs has passed and there is room.
func (r *run) all(ctx context.Context, units []*unit) map[*unit]Result {
	type ended struct {
		unit   *unit
		result Result
	}
	cpus, memory := float64(runtime.NumCPU()), int64(0)
	if r.docker != nil {
		cpus, memory = r.docker.cpus, r.docker.memory
	}
	size := func(u *unit) (float64, int64) {
		if r.docker == nil {
			return min(cores(u.job), cpus), 0
		}
		limit, _ := r.docker.memoryFor(u.job)
		return min(cores(u.job), cpus), limit
	}
	results := map[*unit]Result{}
	ends := make(chan ended)
	waiting := slices.Clone(units)
	freeCPUs, freeMemory, running := cpus, memory, 0
	for len(results) < len(units) {
		waiting = slices.DeleteFunc(waiting, func(u *unit) bool {
			for _, need := range u.needs {
				result, done := results[need]
				if !done {
					return false
				}
				if result.Result != "passed" {
					results[u] = u.result(Result{Result: "not run", Reason: need.label + " did not pass"})
					return true
				}
			}
			if ctx.Err() != nil {
				results[u] = u.result(Result{Result: "canceled"})
				return true
			}
			cpu, bytes := size(u)
			if running > 0 && (cpu > freeCPUs || bytes > freeMemory) {
				return false
			}
			freeCPUs, freeMemory, running = freeCPUs-cpu, freeMemory-bytes, running+1
			go func() { ends <- ended{u, r.unit(ctx, u)} }()
			return true
		})
		if running == 0 {
			continue // some of the units just turned out not to run
		}
		end := <-ends
		cpu, bytes := size(end.unit)
		freeCPUs, freeMemory, running = freeCPUs+cpu, freeMemory+bytes, running-1
		results[end.unit] = end.result
	}
	return results
}

func (u *unit) result(r Result) Result {
	r.Manifest, r.Job, r.Copy = u.file.Path, u.name, u.index
	return r
}

// unit runs one copy of a job from start to end.
func (r *run) unit(ctx context.Context, u *unit) Result {
	start := time.Now()
	log := r.out.open(u, filepath.Join(r.dir, "logs", fileName(u.label)+".log"))
	defer log.close()
	result, err := r.steps(ctx, u, log)
	switch {
	case err != nil && ctx.Err() != nil:
		result = Result{Result: "canceled"}
	case err != nil:
		result = Result{Result: "failed", Reason: err.Error()}
	}
	result.Seconds = time.Since(start).Seconds()
	if result.Result == "passed" {
		log.say("passed in %s", took(result.Seconds))
	} else {
		log.say("%s", result.outcome())
	}
	return u.result(result)
}

func (r *run) steps(ctx context.Context, u *unit, log *jobLog) (result Result, err error) {
	place, err := r.place(ctx, u, log)
	if err != nil {
		return result, err
	}
	defer place.close()
	if err := r.fill(ctx, u, place, log); err != nil {
		return result, err
	}

	spec := r.spec(u, place)
	input, err := json.Marshal(spec)
	if err != nil {
		return result, err
	}
	cmd := place.command(ctx, "run")
	cmd.Stdin = strings.NewReader(string(input))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	events, err := cmd.StdoutPipe()
	if err != nil {
		return result, err
	}
	if err := cmd.Start(); err != nil {
		return result, err
	}
	done, ok := job.ReadEvents(events, func(event job.Event) {
		if event.Step != nil {
			log.step(spec.Steps[*event.Step].Name)
		}
		if event.Line != nil {
			log.line(*event.Line)
		}
	})
	if err := cmd.Wait(); !ok {
		return result, fmt.Errorf("the job stopped without a result: %s", cmp.Or(strings.TrimSpace(stderr.String()), fmt.Sprint(err)))
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}

	result = Result{Result: "passed"}
	if !done.Passed {
		result = Result{Result: "failed", Step: spec.Steps[done.Step].Name, Code: done.Code, Reason: done.Reason}
	}
	if result.Kept, err = r.keep(ctx, u, place, log); err != nil {
		if done.Passed || ctx.Err() != nil {
			return result, fmt.Errorf("cannot collect the files under keep: %w", err)
		}
		log.say("warning: cannot collect the files under keep: %v", err) // the step is what matters
	}
	// What a step was writing when it was stopped may be broken.
	if !done.Stopped {
		r.saveCaches(ctx, u, place, log)
	}
	if r.Shell && u.named && !done.Passed {
		log.say("%s", result.outcome())
		return result, r.shell(ctx, u, place, spec)
	}
	return result, nil
}

// place makes the place where the unit runs.
func (r *run) place(ctx context.Context, u *unit, log *jobLog) (*place, error) {
	if r.docker == nil {
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		dir := filepath.Join(r.work, "here", fileName(u.label))
		return &place{dir: dir, prefix: []string{self, "job"}, close: func() { removeAll(dir) }}, nil
	}
	tools, err := toolVersions(u.job.Tools, func(name string) (string, error) { return r.snapshot.file(ctx, name) })
	if err != nil {
		return nil, err
	}
	return r.docker.start(ctx, u, tools, func(text string) { log.say("%s", text) })
}

// removeAll also removes read-only directories, such as those of Go's module cache.
func removeAll(dir string) {
	if os.RemoveAll(dir) == nil {
		return
	}
	_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, _ error) error {
		if entry != nil && entry.IsDir() {
			_ = os.Chmod(path, 0o700) //nolint:gosec // a directory needs x
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

// fill puts the code, the caches and the kept files of needed jobs in place.
func (r *run) fill(ctx context.Context, u *unit, p *place, log *jobLog) error {
	if r.docker == nil {
		if err := r.snapshot.checkout(ctx, p.dir, u.job.Inputs); err != nil {
			return err
		}
	} else {
		dir, err := r.code(ctx, u.job.Inputs)
		if err != nil {
			return err
		}
		read, write := io.Pipe()
		go func() { write.CloseWithError(job.Pack(write, dir, nil)) }()
		err = p.unpack(ctx, p.dir, read)
		read.Close()
		if err != nil {
			return fmt.Errorf("copy the code: %w", err)
		}
	}
	r.restoreCaches(ctx, u, p, log)

	owner := map[string]string{}
	for _, need := range u.needs {
		kept := filepath.Join(r.dir, "keep", fileName(need.label))
		for _, path := range filesIn(kept) {
			if first, twice := owner[path]; twice {
				return fmt.Errorf("%s and %s both kept %s; give one of them another path", first, need.label, path)
			}
			owner[path] = need.label
		}
		if _, err := os.Stat(kept); err != nil {
			continue
		}
		read, write := io.Pipe()
		go func() { write.CloseWithError(job.Pack(write, kept, nil)) }()
		err := p.unpack(ctx, p.dir, read)
		read.Close()
		if err != nil {
			return fmt.Errorf("copy the files that %s kept: %w", need.label, err)
		}
	}
	return nil
}

// code returns a checkout with these inputs, which jobs share.
func (r *run) code(ctx context.Context, inputs []string) (string, error) {
	key := "all"
	if inputs != nil {
		key = shortHash(strings.Join(inputs, "\n"))
	}
	r.mu.Lock()
	code := r.codes[key]
	if code == nil {
		code = &sharedCode{dir: filepath.Join(r.work, "code", key)}
		r.codes[key] = code
	}
	r.mu.Unlock()
	code.once.Do(func() {
		if code.err = r.snapshot.checkout(ctx, code.dir, inputs); code.err != nil {
			return
		}
		// These describe the Mac's file system, and the code goes to one of Linux.
		for _, name := range []string{"core.ignorecase", "core.precomposeunicode"} {
			_, _ = git(ctx, code.dir, nil, "config", "--unset", name)
		}
	})
	return code.dir, code.err
}

func (p *place) unpack(ctx context.Context, dir string, from io.Reader) error {
	cmd := p.command(ctx, "unpack", dir, p.dir)
	cmd.Stdin = from
	_, err := output(cmd)
	return err
}

// cacheFile is where a cache of a unit is.
//
// ponytail: a laptop has one cache for each copy of a job, whatever the branch, and
// drops none of them. Limit the size if they fill someone's disk.
func (r *run) cacheFile(u *unit, dir string) string {
	arch := runtime.GOOS + "-" + runtime.GOARCH
	if r.docker != nil {
		arch = cmp.Or(u.job.Arch, r.docker.arch)
	}
	return filepath.Join(r.caches, u.file.name(), u.name, strconv.Itoa(u.index), arch, fileName(dir)+".tar")
}

// cacheDirs are the caches to copy. With --here, those outside of the repository are
// this computer's own directories and stay where they are.
func (r *run) cacheDirs(u *unit) []string {
	return slices.DeleteFunc(slices.Clone(u.job.Cache), func(dir string) bool {
		return r.Here && (!filepath.IsLocal(dir) || strings.HasPrefix(dir, "~"))
	})
}

func (r *run) restoreCaches(ctx context.Context, u *unit, p *place, log *jobLog) {
	for _, dir := range r.cacheDirs(u) {
		file, err := os.Open(r.cacheFile(u, dir))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = p.unpack(ctx, dir, file)
			file.Close()
		}
		if err != nil && ctx.Err() == nil {
			log.say("warning: the cache of %s cannot be used: %v", dir, err)
		}
	}
}

func (r *run) saveCaches(ctx context.Context, u *unit, p *place, log *jobLog) {
	for _, dir := range r.cacheDirs(u) {
		if err := saveTo(r.cacheFile(u, dir), p.command(ctx, "pack", dir, p.dir)); err != nil && ctx.Err() == nil {
			log.say("warning: the cache of %s was not saved: %v", dir, err)
		}
	}
}

// saveTo writes what a command prints to a file, and replaces the file only if all
// went well. It writes no file if the command prints nothing.
func saveTo(path string, cmd *exec.Cmd) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".new-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	var stderr strings.Builder
	cmd.Stdout, cmd.Stderr = file, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if info, err := file.Stat(); err != nil || info.Size() == 0 {
		return err
	}
	return os.Rename(file.Name(), path)
}

// keep copies the files under keep to the run's directory.
func (r *run) keep(ctx context.Context, u *unit, p *place, log *jobLog) ([]string, error) {
	if len(u.job.Keep) == 0 {
		return nil, nil
	}
	cmd := p.command(ctx, append([]string{"keep", p.dir}, u.job.Keep...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stream, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	dir := filepath.Join(r.dir, "keep", fileName(u.label))
	unpacked := job.Unpack(stream, dir)
	_, _ = io.Copy(io.Discard, stream)
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	for pattern := range strings.Lines(stderr.String()) {
		log.say("warning: keep has %s, and no file matches it", strings.TrimSpace(pattern))
	}
	return filesIn(dir), unpacked
}

// filesIn lists what is below a directory, without the directories.
func filesIn(dir string) []string {
	var all []string
	_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			if rel, err := filepath.Rel(dir, path); err == nil {
				all = append(all, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	return all
}

func (r *run) spec(u *unit, p *place) job.Spec {
	env := map[string]string{}
	if slices.Contains(u.job.Access, "docker") && r.docker != nil {
		env["DOCKER_HOST"] = dockerHost
	}
	maps.Copy(env, u.job.Env)
	maps.Copy(env, map[string]string{
		"CI":            "true",
		"ERRAND_EVENT":  r.event.name,
		"ERRAND_TARGET": r.event.target,
		"ERRAND_INDEX":  strconv.Itoa(u.index),
		"ERRAND_TOTAL":  strconv.Itoa(u.total()),
	})
	if u.tag != "" {
		env["ERRAND_TAG"] = u.tag
	}
	spec := job.Spec{Dir: p.dir, Env: env, Timeout: defaultTimeout}
	if limit, err := time.ParseDuration(u.job.Timeout); err == nil {
		spec.Timeout = limit
	}
	if r.docker != nil {
		spec.Memory = u.job.Memory
	}
	for _, entry := range u.job.Steps {
		switch step := entry.(type) {
		case string:
			name, _, more := strings.Cut(strings.TrimSpace(step), "\n")
			if more {
				name += " ..."
			}
			spec.Steps = append(spec.Steps, job.Step{Name: name, Command: step})
		case errand.NamedStep:
			for name, command := range step {
				spec.Steps = append(spec.Steps, job.Step{Name: name, Command: command})
			}
		}
	}
	return spec
}

// shell opens a shell in the place, with what a step has.
func (r *run) shell(ctx context.Context, u *unit, p *place, spec job.Spec) error {
	spec.Steps = nil
	text, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "This shell is in the job %s, where it failed. The job ends with the shell.\n", u.label)
	// Ctrl-C belongs to the shell.
	cmd := p.command(context.WithoutCancel(ctx), "shell", string(text))
	if r.docker != nil && isTerminal(r.Stdin) {
		cmd.Args = slices.Insert(cmd.Args, 2, "--tty") // docker exec --tty
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r.Stdin, r.Stdout, r.Stdout
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil // the last command in the shell failed, which is nobody's problem
	}
	return err
}

func isTerminal(r io.Reader) bool {
	file, ok := r.(*os.File)
	if !ok {
		return false
	}
	check := exec.Command("test", "-t", "0")
	check.Stdin = file
	return check.Run() == nil
}

func fileName(label string) string {
	return strings.NewReplacer("/", "%", "%", "%25").Replace(label)
}
