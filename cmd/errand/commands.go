package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/autobutler-org/errand"
	"github.com/autobutler-org/errand/internal/job"
	"github.com/autobutler-org/errand/internal/local"
	"github.com/autobutler-org/errand/internal/manifest"
)

const (
	directory  = ".errand"
	manifestMD = "https://github.com/autobutler-org/errand/blob/main/docs/manifest.md"
)

// command is one entry of the command table. Dispatch and help both come from it.
type command struct {
	name, args string
	// summary is the line in the list of commands, and about the text in its help.
	summary, about string
	// flags adds the flags of the command. Most have none.
	flags func(*flag.FlagSet)
	run   func(args []string, stdin io.Reader, stdout, stderr io.Writer) int
}

func commands() []command {
	var options local.Options
	return []command{
		{
			name: "run", args: " [flags] [job ...]", flags: runFlags(&options),
			summary: "Run the jobs of the manifests in .errand/ on this computer, with Docker.",
			about: `Run the jobs that start for a change of the current branch, or the jobs you
name with those they need. They get a copy of the working directory, with its
uncommitted changes. The exit code is 1 if a job did not pass.

  errand run                start every job for a change
  errand run test           run one job
  errand run race/2         run the copy of a parallel job whose number is 2
  errand run backend/test   run the job of .errand/backend.yaml, if others have one too
  errand run backend        run all jobs of .errand/backend.yaml`,
			run: func(names []string, stdin io.Reader, stdout, stderr io.Writer) int {
				options.Names, options.Stdin, options.Stdout = names, stdin, stdout
				return run(options, stderr)
			},
		},
		{
			name: "check", args: " [file ...]", run: check,
			summary: "Check the manifests in .errand/, or the files you name.",
			about: `Check every .yaml file in .errand/, or the files you name, in YAML or JSON.
The file - is standard input. Each problem is printed with its file and line,
and with what to write instead. The exit code is 1 if there are any.`,
		},
		{
			name: "doctor", run: doctor,
			summary: "Check that errand finds what it needs here, and how to fix it if not.",
			about: `Look for .errand/ in the current directory and check each manifest in it. Each
line starts with ok or failed. The exit code is 1 if anything failed. A problem
with Docker is only a note, because errand run --here does without it.`,
		},
		{
			name: "schema", summary: "Print the JSON Schema of a manifest, for editors.", run: schema,
			about: `Print the JSON Schema of a manifest. It is the one that this version of errand
checks against. ` + manifestMD + `
says how to give it to an editor.`,
		},
		{
			name: "version", summary: "Print the version of errand.", run: printVersion,
			about: "Print the version of this binary. One that was not built for a release says dev.",
		},
	}
}

func runFlags(o *local.Options) func(*flag.FlagSet) {
	return func(flags *flag.FlagSet) {
		flags.StringVar(&o.Event, "event", "change", "act as this `event`: change, push, tag, schedule or hand")
		flags.StringVar(&o.Branch, "branch", "", "the `branch` that a change goes into, or that was pushed")
		flags.Func("env", "replace a value in the env of the jobs, as `NAME=VALUE`", func(pair string) error {
			o.Env = append(o.Env, pair)
			return nil
		})
		flags.BoolVar(&o.List, "list", false, "only show which jobs would run")
		flags.BoolVar(&o.Shell, "shell", false, "open a shell in the job where it failed, with its services running")
		flags.BoolVar(&o.Here, "here", false, "run the steps without Docker, with the tools that are installed")
	}
}

// run reads the manifests and runs their jobs. Ctrl-C stops the jobs and removes
// their containers, and so does the end of a program that reads the output.
func run(options local.Options, stderr io.Writer) int {
	files, problems := load()
	if len(problems) > 0 {
		fmt.Fprintln(stderr, strings.Join(problems, "\n"))
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
	defer stop()
	passed, err := local.Run(ctx, files, options)
	var usage local.UsageError
	switch {
	case errors.As(err, &usage):
		fmt.Fprintf(stderr, "errand run: %v\nRun 'errand run --help' for usage.\n", err)
		return 2
	case err != nil:
		fmt.Fprintf(stderr, "errand: %v\n", err)
		return 1
	case !passed:
		return 1
	}
	return 0
}

// load reads every manifest of the repository, or returns what is wrong with them.
func load() (files []local.File, problems []string) {
	paths, err := manifests()
	if err != nil {
		return nil, []string{"errand: " + err.Error()}
	}
	for _, path := range paths {
		if found := checkFile(path, nil); len(found) > 0 {
			problems = append(problems, found...)
			continue
		}
		data, err := os.ReadFile(path)
		var m errand.Manifest
		if err == nil {
			m, err = manifest.Load(data)
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", path, err))
		}
		files = append(files, local.File{Path: path, Manifest: m})
	}
	return files, problems
}

func schema(_ []string, _ io.Reader, stdout, _ io.Writer) int {
	_, _ = stdout.Write(manifest.JSON())
	return 0
}

func printVersion(_ []string, _ io.Reader, stdout, _ io.Writer) int {
	fmt.Fprintf(stdout, "errand %s\n", version)
	return 0
}

func check(paths []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(paths) == 0 {
		var err error
		if paths, err = manifests(); err != nil {
			fmt.Fprintf(stderr, "errand: %v\n", err)
			return 1
		}
	}
	code := 0
	for _, path := range paths {
		if problems := checkFile(path, stdin); len(problems) > 0 {
			fmt.Fprintln(stderr, strings.Join(problems, "\n"))
			code = 1
			continue
		}
		fmt.Fprintf(stdout, "%s is valid\n", shown(path))
	}
	return code
}

func doctor(_ []string, _ io.Reader, stdout, stderr io.Writer) int {
	failed := 0
	report := func(name string, problems []string) {
		if len(problems) == 0 {
			fmt.Fprintf(stdout, "ok      %s\n", name)
			return
		}
		failed++
		fmt.Fprintf(stdout, "failed  %s\n        %s\n", name, strings.ReplaceAll(strings.Join(problems, "\n"), "\n", "\n        "))
	}
	paths, err := manifests()
	if err != nil {
		report(directory, []string{err.Error()})
	}
	for _, path := range paths {
		report(path, checkFile(path, nil))
	}
	if err := local.CheckDocker(context.Background()); err != nil {
		fmt.Fprintf(stdout, "note    docker\n        %s\n", strings.ReplaceAll(err.Error(), "\n", "\n        "))
	} else {
		fmt.Fprintln(stdout, "ok      docker")
	}
	if failed > 0 {
		fmt.Fprintf(stderr, "errand: %d of %d checks failed; the lines above say how to fix them\n", failed, max(len(paths), 1))
		return 1
	}
	return 0
}

// manifests lists the files that are manifests of the repository in the current
// directory. A .yml file is listed too, and checkFile refuses it.
func manifests() ([]string, error) {
	files, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("there is no %s directory here\nGo to the root of your repository, or write a first manifest: %s", directory, manifestMD)
	}
	if err != nil {
		return nil, fmt.Errorf("read the manifests: %w", err)
	}
	var paths []string
	for _, file := range files {
		if ext := filepath.Ext(file.Name()); !file.IsDir() && (ext == ".yaml" || ext == ".yml") {
			paths = append(paths, filepath.Join(directory, file.Name()))
		}
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("there are no .yaml files in %s\nWrite a first manifest: %s", directory, manifestMD)
	}
	return paths, nil
}

// checkFile returns the problems of one file, each with the file's name.
func checkFile(path string, stdin io.Reader) []string {
	if filepath.Dir(path) == directory && filepath.Ext(path) == ".yml" {
		return []string{fmt.Sprintf("%s: errand reads only .yaml files; rename it to %s", path, strings.TrimSuffix(path, ".yml")+".yaml")}
	}
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return []string{fmt.Sprintf("errand: cannot read the manifest: %v", err)}
	}
	var lines []string
	for _, problem := range manifest.Check(data) {
		lines = append(lines, shown(path)+":"+problem.String())
	}
	return lines
}

func shown(path string) string {
	if path == "-" {
		return "<stdin>"
	}
	return path
}

// dispatch finds the command that args name and runs it.
func dispatch(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	table := commands()
	if len(args) == 0 {
		fmt.Fprint(stderr, usage(table))
		return 2
	}
	if args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, usage(table))
		return 0
	}
	if args[0] == "job" { // not in the table, because only errand run starts it
		return job.Command(args[1:], stdin, stdout, stderr)
	}
	i := slices.IndexFunc(table, func(c command) bool { return c.name == args[0] })
	if i < 0 {
		fmt.Fprintf(stderr, "errand: unknown command %q\nRun 'errand --help' for the commands.\n", args[0])
		return 2
	}
	c := table[i]
	flags := flag.NewFlagSet("errand "+c.name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	if c.flags != nil {
		c.flags(flags)
	}
	// Flags may also come after an argument, as in errand run test --shell.
	var rest []string
	err := flags.Parse(args[1:])
	for err == nil && flags.NArg() > 0 {
		rest = append(rest, flags.Arg(0))
		err = flags.Parse(flags.Args()[1:])
	}
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintf(stdout, "Usage:\n  errand %s%s\n\n%s\n%s", c.name, c.args, c.about, flagUsage(flags))
		return 0
	}
	if err == nil && c.args == "" && len(rest) > 0 {
		err = fmt.Errorf("unexpected argument %q", rest[0])
	}
	if err != nil {
		fmt.Fprintf(stderr, "errand %s: %v\nRun 'errand %s --help' for usage.\n", c.name, err, c.name)
		return 2
	}
	return c.run(rest, stdin, stdout, stderr)
}

func flagUsage(flags *flag.FlagSet) string {
	var b strings.Builder
	flags.VisitAll(func(f *flag.Flag) {
		if b.Len() == 0 {
			b.WriteString("\nFlags:\n")
		}
		value, text := flag.UnquoteUsage(f)
		fmt.Fprintf(&b, "  %-18s %s\n", strings.TrimSpace("--"+f.Name+" "+value), text)
	})
	return b.String()
}

func usage(table []command) string {
	var b strings.Builder
	b.WriteString(`errand checks and runs the job manifests in a repository's .errand/ directory.

To start, go to the root of a repository and run:
  errand check
  errand run --list

Usage:
  errand <command>

Commands:
`)
	for _, c := range table {
		fmt.Fprintf(&b, "  %-8s %s\n", c.name, c.summary)
	}
	b.WriteString("\nRun 'errand <command> --help' for more about a command.\n")
	return b.String()
}
