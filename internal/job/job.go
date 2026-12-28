// Package job runs one job where its files are: it unpacks the code and the
// caches, runs the steps, and packs what the job keeps. The errand binary carries
// it as the hidden command "errand job". errand run copies that binary into the
// job's container, and starts it directly with --here.
//
// The package knows neither Docker nor manifests. Whoever starts it sends a [Spec]
// and reads [Event] values, and files travel as tar streams.
package job

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Spec is what "errand job run" reads from its standard input.
type Spec struct {
	// Dir is where the steps start.
	Dir   string            `json:"dir"`
	Env   map[string]string `json:"env,omitempty"`
	Steps []Step            `json:"steps,omitempty"`
	// Timeout is for all steps together. Zero is no limit.
	Timeout time.Duration `json:"timeout,omitempty"`
	// Memory is the limit of the container, for the message when a step goes over it.
	Memory string `json:"memory,omitempty"`
}

// Step is one command.
type Step struct {
	Name    string `json:"name"`
	Command string `json:"command"`
}

// Event is one line that "errand job run" prints. Exactly one field is set.
type Event struct {
	// Step says that the step with this index starts.
	Step *int `json:"step,omitempty"`
	// Line is a line of the step's output, without its end.
	Line *string `json:"line,omitempty"`
	// Done is the last event.
	Done *Done `json:"done,omitempty"`
}

// Done says how the steps ended.
type Done struct {
	Passed bool `json:"passed"`
	// Step is the index of the step that failed.
	Step int `json:"step"`
	// Code is that step's exit code.
	Code int `json:"code,omitempty"`
	// Reason says why, when there is more to say than the exit code.
	Reason string `json:"reason,omitempty"`
	// Stopped is true if a step did not end by itself.
	Stopped bool `json:"stopped,omitempty"`
}

// Run runs the steps in order and sends events until one fails or all passed.
func Run(ctx context.Context, spec Spec, send func(Event)) Done {
	if _, err := exec.LookPath("bash"); err != nil {
		return Done{Reason: "there is no bash to run the steps with; use an image that has it"}
	}
	if spec.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout)
		defer cancel()
	}
	refreshIndex(ctx, spec)
	for i, step := range spec.Steps {
		send(Event{Step: &i})
		killed := oomKills()
		code, err := runStep(ctx, spec, step, func(line string) { send(Event{Line: &line}) })
		done := Done{Step: i, Code: code}
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			done.Stopped = true
			done.Reason = fmt.Sprintf("the job's time of %s ran out", spec.Timeout)
		case ctx.Err() != nil:
			done.Stopped = true
			done.Reason = "canceled"
		case spec.Memory != "" && oomKills() > killed:
			done.Stopped = true
			done.Reason = "the job went over its memory limit of " + spec.Memory
		case err != nil:
			done.Reason = err.Error()
		case code == 0:
			continue
		}
		return done
	}
	return Done{Passed: true}
}

// refreshIndex lets git see that the unpacked files are those of the commit. Until
// then git diff-index calls all of them changed. Not every image has git.
func refreshIndex(ctx context.Context, spec Spec) {
	if _, err := os.Stat(filepath.Join(spec.Dir, ".git")); err != nil {
		return
	}
	cmd := exec.CommandContext(ctx, "git", "update-index", "-q", "--refresh")
	cmd.Dir = spec.Dir
	_ = cmd.Run()
}

func runStep(ctx context.Context, spec Spec, step Step, line func(string)) (code int, err error) {
	read, write, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	defer read.Close()
	cmd := exec.Command("bash", "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", step.Command)
	cmd.Dir, cmd.Env = spec.Dir, environ(spec.Env)
	cmd.Stdout, cmd.Stderr = write, write
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	adoptOrphans()
	err = cmd.Start()
	_ = write.Close()
	if err != nil {
		return 0, fmt.Errorf("start bash: %w", err)
	}

	output := make(chan struct{})
	go func() {
		defer close(output)
		lines := bufio.NewReaderSize(read, 64<<10) // a longer line is sent in parts
		for {
			text, _, err := lines.ReadLine()
			if err != nil {
				return
			}
			line(string(text))
		}
	}()
	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-ctx.Done():
		killRest(cmd.Process.Pid)
		<-ended
	}
	// Whatever the shell left behind also holds the pipe.
	killRest(cmd.Process.Pid)
	_ = read.SetReadDeadline(time.Now().Add(5 * time.Second))
	<-output
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal()), nil
	}
	return cmd.ProcessState.ExitCode(), nil
}

// environ is this process's environment with the variables of the job.
func environ(vars map[string]string) []string {
	env := os.Environ()
	search := os.Getenv("PATH")
	for name, value := range vars {
		env = append(env, name+"="+value) // the last one counts
		if name == "PATH" {
			search = value
		}
	}
	// A step finds errand itself, after everything else on PATH.
	if self, err := os.Executable(); err == nil {
		env = append(env, "PATH="+search+string(os.PathListSeparator)+filepath.Dir(self))
	}
	return env
}

// oomKills counts the processes that the kernel stopped in this container for
// using too much memory. It is 0 where that cannot be read.
func oomKills() (count int) {
	events, _ := os.ReadFile("/sys/fs/cgroup/memory.events")
	for line := range strings.Lines(string(events)) {
		if _, err := fmt.Sscanf(line, "oom_kill %d", &count); err == nil {
			return count
		}
	}
	return 0
}

// Expand gives the absolute path of a directory in a manifest: ~ is the home
// directory, and other paths start at dir.
func Expand(path, dir string) (string, error) {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/') {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find the home directory: %w", err)
		}
		return filepath.Join(home, rest), nil
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	return filepath.Join(dir, path), nil
}

// ReadEvents calls handle for each event in r, and returns the last one. ok is
// false if the output ended without it.
func ReadEvents(r io.Reader, handle func(Event)) (done Done, ok bool) {
	decoder := json.NewDecoder(r)
	for {
		var event Event
		if err := decoder.Decode(&event); err != nil {
			return done, false
		}
		if event.Done != nil {
			return *event.Done, true
		}
		handle(event)
	}
}
