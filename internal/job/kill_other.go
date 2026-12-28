//go:build !linux

package job

import "syscall"

func adoptOrphans() {}

// killRest stops the process group of a step's shell. Outside Linux a program that
// started a session of its own stays.
func killRest(shell int) {
	_ = syscall.Kill(-shell, syscall.SIGKILL)
}
