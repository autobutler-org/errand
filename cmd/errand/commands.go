package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
	run            func(args []string, stdin io.Reader, stdout, stderr io.Writer) int
}

func commands() []command {
	return []command{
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
line starts with ok or failed. The exit code is 1 if anything failed.`,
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
	i := slices.IndexFunc(table, func(c command) bool { return c.name == args[0] })
	if i < 0 {
		fmt.Fprintf(stderr, "errand: unknown command %q\nRun 'errand --help' for the commands.\n", args[0])
		return 2
	}
	c := table[i]
	flags := flag.NewFlagSet("errand "+c.name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	err := flags.Parse(args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintf(stdout, "Usage:\n  errand %s%s\n\n%s\n", c.name, c.args, c.about)
		return 0
	}
	if err == nil && c.args == "" && flags.NArg() > 0 {
		err = fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if err != nil {
		fmt.Fprintf(stderr, "errand %s: %v\nRun 'errand %s --help' for usage.\n", c.name, err, c.name)
		return 2
	}
	return c.run(flags.Args(), stdin, stdout, stderr)
}

func usage(table []command) string {
	var b strings.Builder
	b.WriteString(`errand checks the job manifests in a repository's .errand/ directory.

To start, go to the root of a repository and run:
  errand check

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
