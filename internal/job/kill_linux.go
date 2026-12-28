package job

import (
	"bytes"
	"os"
	"strconv"
	"syscall"
	"time"
)

// adoptOrphans makes this process the parent of every process whose own parent
// ended, so that killRest finds a daemon as well.
func adoptOrphans() {
	const setChildSubreaper = 36 // PR_SET_CHILD_SUBREAPER
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, setChildSubreaper, 1, 0)
}

// killRest stops every process below this one. A step's shell is one of them.
func killRest(shell int) {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		left := descendants()
		if len(left) == 0 {
			return
		}
		for _, pid := range left {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			if pid != shell { // cmd.Wait collects that one
				_, _ = syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
			}
		}
	}
}

// descendants are the processes below this one, without the ones that ended and
// wait for their parent.
func descendants() []int {
	files, _ := os.ReadDir("/proc")
	children := map[int][]int{}
	ended := map[int]bool{}
	for _, file := range files {
		pid, err := strconv.Atoi(file.Name())
		if err != nil {
			continue
		}
		stat, _ := os.ReadFile("/proc/" + file.Name() + "/stat")
		// The name before the last ")" may hold anything. The state and the parent follow.
		fields := bytes.Fields(stat[bytes.LastIndexByte(stat, ')')+1:])
		if len(fields) < 2 {
			continue
		}
		parent, _ := strconv.Atoi(string(fields[1]))
		children[parent] = append(children[parent], pid)
		if fields[0][0] == 'Z' {
			ended[pid] = true
			if parent == os.Getpid() {
				ended[pid] = false // still to be collected
			}
		}
	}
	var all []int
	for next := children[os.Getpid()]; len(next) > 0; {
		pid := next[0]
		next = append(next[1:], children[pid]...)
		if !ended[pid] {
			all = append(all, pid)
		}
	}
	return all
}
