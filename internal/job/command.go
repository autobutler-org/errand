package job

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
)

// Command is "errand job", which only errand itself starts.
func Command(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "errand job: only errand run starts this command; run 'errand run --help'")
		return 2
	}
	if err := command(args[0], args[1:], stdin, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "errand job %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

func command(name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if want, known := map[string]int{"hold": 0, "run": 0, "open": 1, "unpack": 2, "pack": 2, "shell": 1}[name]; known && len(args) != want {
		return fmt.Errorf("needs %d arguments and got %d", want, len(args))
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	switch name {
	case "hold": // the container's own process; steps come in with docker exec
		<-ctx.Done()
		return nil

	case "open": // runs as root, so that the job's user can write there
		if err := os.MkdirAll(args[0], 0o755); err != nil {
			return err
		}
		return os.Chmod(args[0], 0o777|os.ModeSticky)

	case "run":
		var spec Spec
		if err := json.NewDecoder(stdin).Decode(&spec); err != nil {
			return fmt.Errorf("read the job: %w", err)
		}
		events := json.NewEncoder(stdout)
		done := Run(ctx, spec, func(event Event) { _ = events.Encode(event) })
		return events.Encode(Event{Done: &done})

	case "shell":
		var spec Spec
		if err := json.Unmarshal([]byte(args[0]), &spec); err != nil {
			return fmt.Errorf("read the job: %w", err)
		}
		bash, err := exec.LookPath("bash")
		if err != nil {
			return err
		}
		if err := os.Chdir(spec.Dir); err != nil {
			return err
		}
		return syscall.Exec(bash, []string{"bash"}, environ(spec.Env))

	case "unpack": // a directory of a manifest, and where relative ones start
		dir, err := Expand(args[0], args[1])
		if err != nil {
			return err
		}
		return Unpack(stdin, dir)

	case "pack":
		dir, err := Expand(args[0], args[1])
		if err != nil {
			return err
		}
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			return nil // nothing to save, and nothing on stdout says so
		}
		return Pack(stdout, dir, nil)

	case "keep": // a directory and patterns; stderr gets the patterns without a file
		if len(args) == 0 {
			return errors.New("needs a directory")
		}
		unmatched, err := Keep(stdout, filepath.Clean(args[0]), args[1:])
		for _, pattern := range unmatched {
			fmt.Fprintln(stderr, pattern)
		}
		return err
	}
	return fmt.Errorf("unknown command %q", name)
}
