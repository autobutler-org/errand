// Command errand checks job manifests. It parses arguments, dispatches to a
// command from the command table (commands.go), which all usage text comes from,
// and turns the result into an exit code: 0 on success, 2 for a usage error, 1 for
// anything else. The rules of a manifest live in internal/manifest.
package main

import "os"

// Stamped at build time by the Makefile with -ldflags "-X main.version=...". It
// is a var only because -X cannot set a const.
var version = "dev"

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
