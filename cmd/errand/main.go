// Command errand checks job manifests and runs their jobs. It parses arguments,
// dispatches to a command from the command table (commands.go), which all usage
// text comes from, and turns the result into an exit code: 0 on success, 2 for a
// usage error, 1 for anything else. The rules of a manifest live in
// internal/manifest. internal/local runs the jobs on a laptop, and internal/job is
// the part of this program that runs inside a job.
package main

import "os"

// Stamped at build time by the Makefile with -ldflags "-X main.version=...". It
// is a var only because -X cannot set a const.
var version = "dev"

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
