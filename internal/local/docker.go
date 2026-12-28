package local

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/autobutler-org/errand"
)

const (
	program  = "/errand/bin/errand" // this binary, in a job's container
	workDir  = "/errand/work"       // a volume, which the job's Docker daemon has too
	codeDir  = workDir + "/src"
	label    = "errand"
	readyFor = 2 * time.Minute
)

// docker is the Docker daemon of the laptop. It uses the docker command, so it
// follows the person's own context and logins.
type docker struct {
	cpus   float64
	memory int64
	arch   string // amd64 or arm64

	mu       sync.Mutex
	building map[string]*sync.Mutex
}

func (d *docker) command(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "docker", args...)
}

// openDocker finds the daemon. Its error says how to go on without one.
func openDocker(ctx context.Context) (*docker, error) {
	start := "start the Docker daemon"
	if runtime.GOOS == "darwin" {
		start = "start Docker Desktop"
	}
	const otherwise = "or add --here to run the steps without Docker, with the tools that are installed"
	if _, err := exec.LookPath("docker"); err != nil {
		return nil, fmt.Errorf("there is no docker command here\nInstall Docker and %s, %s", start, otherwise)
	}
	d := &docker{building: map[string]*sync.Mutex{}}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	text, err := output(d.command(ctx, "info", "--format", "{{json .}}"))
	var info struct {
		ServerVersion, Architecture, OSType string
		NCPU                                int
		MemTotal                            int64
	}
	if err == nil {
		err = json.Unmarshal([]byte(text), &info)
	}
	if err != nil || info.ServerVersion == "" {
		why := "Docker does not answer"
		if err != nil {
			why += ": " + err.Error()
		}
		return nil, fmt.Errorf("%s\nPlease %s, %s", why, start, otherwise)
	}
	if info.OSType != "linux" {
		return nil, fmt.Errorf("docker runs %s containers, and errand needs Linux ones; switch it, %s", info.OSType, otherwise)
	}
	d.cpus, d.memory = float64(info.NCPU), info.MemTotal
	switch info.Architecture {
	case "x86_64", "amd64":
		d.arch = "amd64"
	case "aarch64", "arm64":
		d.arch = "arm64"
	default:
		return nil, fmt.Errorf("docker runs on %s, and errand knows only amd64 and arm64; %s", info.Architecture, otherwise)
	}
	return d, nil
}

// CheckDocker says what is wrong with Docker here, and what to do about it.
func CheckDocker(ctx context.Context) error {
	d, err := openDocker(ctx)
	if err != nil {
		return err
	}
	_, err = linuxBinary(ctx, d.arch)
	return err
}

func (d *docker) hasImage(ctx context.Context, image, arch string) bool {
	got, err := output(d.command(ctx, "image", "inspect", "--format", "{{.Architecture}}", image))
	return err == nil && got == arch
}

// pull gets an image, unless it is here, and returns its ID. Two jobs that want the
// same one share it. Docker may keep one CPU type for each name, so the name can
// mean another image as soon as a job of the other type starts.
func (d *docker) pull(ctx context.Context, image, arch string, say func(string)) (id string, err error) {
	defer d.lock(image)()
	if !d.hasImage(ctx, image, arch) {
		say("downloading " + image + " for " + arch)
		if _, err := output(d.command(ctx, "pull", "--quiet", "--platform", "linux/"+arch, image)); err != nil {
			return "", fmt.Errorf("cannot download the image %s: %w", image, err)
		}
	}
	return output(d.command(ctx, "image", "inspect", "--format", "{{.Id}}", image))
}

// lock waits until nobody else gets this image, and returns the function that ends it.
func (d *docker) lock(image string) func() {
	d.mu.Lock()
	one := d.building[image]
	if one == nil {
		one = &sync.Mutex{}
		d.building[image] = one
	}
	d.mu.Unlock()
	one.Lock()
	return one.Unlock
}

// place is where one job runs: a container, or with --here a directory.
type place struct {
	// dir is where the code goes, and prefix starts errand there.
	dir    string
	prefix []string
	// logs returns what a service printed.
	logs func(service string) string
	// close removes the containers.
	close func()
}

// command starts "errand job" in the place.
func (p *place) command(ctx context.Context, args ...string) *exec.Cmd {
	line := append(slices.Clone(p.prefix), args...)
	cmd := exec.CommandContext(ctx, line[0], line[1:]...)
	cmd.Env = withoutGit(os.Environ()) // with --here a git hook would lead the steps to the original
	// It stops the processes of the step first.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

// start makes the containers of a job: its own, its services, and its Docker daemon.
// They share a network, so everything is at 127.0.0.1. Nothing is mounted from the
// laptop, so this also works with a daemon on another machine.
func (d *docker) start(ctx context.Context, u *unit, tools []string, say func(string)) (*place, error) {
	arch := d.arch
	if u.job.Arch != "" {
		arch = u.job.Arch
	}
	if slices.Contains(u.job.Access, "docker") {
		tools = append(slices.Clone(tools), "docker")
	}
	binary, err := linuxBinary(ctx, arch)
	if err != nil {
		return nil, err
	}
	image, err := d.image(ctx, u.job.Image, tools, arch, say)
	if err != nil {
		return nil, err
	}

	main := "errand-" + strings.ToLower(rand.Text()[:12])
	args := []string{
		"create", "--name", main, "--init", "--label", label, "--platform", "linux/" + arch,
		"--entrypoint", program, "--volume", workDir, "--cpu-shares", strconv.Itoa(max(int(cores(u.job)*1024), 2)),
	}
	if limit, _ := d.memoryFor(u.job); limit > 0 {
		args = append(args, "--memory", strconv.FormatInt(limit, 10), "--memory-swap", strconv.FormatInt(limit, 10))
	}
	if slices.Contains(u.job.Access, "kvm") {
		info, err := os.Stat("/dev/kvm")
		if err != nil {
			return nil, errors.New("the job needs /dev/kvm, which only a Linux machine with virtualization has; run it there")
		}
		args = append(args, "--device", "/dev/kvm")
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			args = append(args, "--group-add", strconv.Itoa(int(stat.Gid)))
		}
	}
	// By name, so that a container is also removed if the run is canceled while
	// Docker makes it.
	containers := []string{main}
	p := &place{
		dir:    codeDir,
		prefix: []string{"docker", "exec", "--interactive", main, program, "job"},
		close: func() {
			// Also after the run was canceled.
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			slices.Reverse(containers) // the others use the network of the first
			remove := d.command(ctx, append([]string{"rm", "--force", "--volumes"}, containers...)...)
			// A second Ctrl-C does not reach it.
			remove.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			_, _ = output(remove)
		},
		logs: func(service string) string {
			text, _ := d.command(context.Background(), "logs", "--tail", strconv.Itoa(tailLines), main+"-"+service).CombinedOutput()
			return strings.TrimSpace(string(text))
		},
	}
	fail := func(err error) (*place, error) {
		p.close()
		return nil, err
	}
	upload := d.command(ctx, "cp", "-", main+":/")
	upload.Stdin = bytes.NewReader(binary)
	for _, cmd := range []*exec.Cmd{
		d.command(ctx, append(args, image, "job", "hold")...),
		upload,
		d.command(ctx, "start", main),
		d.command(ctx, "exec", "--user", "0", main, program, "job", "open", workDir),
	} {
		if _, err := output(cmd); err != nil {
			logs, _ := d.command(ctx, "logs", main).CombinedOutput()
			if arch != d.arch && ctx.Err() == nil {
				return fail(fmt.Errorf("docker cannot run %s programs on this %s machine; turn on emulation in Docker Desktop, or on Linux run 'docker run --privileged --rm tonistiigi/binfmt --install %s' (%s)", arch, d.arch, arch, strings.TrimSpace(string(logs))))
			}
			return fail(fmt.Errorf("cannot start the job's container: %w\n%s", err, logs))
		}
	}

	// Names of services have no capital letters, so no service is called that.
	const daemon = "DOCKER"
	beside := func(name, platform string, args ...string) error {
		containers = append(containers, main+"-"+name)
		_, err := output(d.command(ctx, append([]string{
			"run", "--detach", "--name", main + "-" + name, "--label", label,
			"--network", "container:" + main, "--platform", "linux/" + platform,
		}, args...)...))
		if err != nil {
			return fmt.Errorf("cannot start the service %s: %w", name, err)
		}
		return nil
	}
	for name, service := range u.job.Services {
		image, err := d.pull(ctx, service.Image, arch, say)
		if err != nil {
			return fail(err)
		}
		var args []string
		for name, value := range service.Env {
			args = append(args, "--env", name+"="+value)
		}
		if err := beside(name, arch, append(args, image)...); err != nil {
			return fail(err)
		}
	}
	if slices.Contains(u.job.Access, "docker") {
		image, err := d.pull(ctx, dockerImage, d.arch, say)
		if err != nil {
			return fail(err)
		}
		// Only this job can reach the daemon: it listens at 127.0.0.1 of their network.
		if err := beside(daemon, d.arch, "--privileged", "--volumes-from", main, image,
			"dockerd", "--host", dockerHost, "--tls=false"); err != nil {
			return fail(err)
		}
		if err := d.ready(ctx, daemon, main, "docker --host "+dockerHost+" info", p); err != nil {
			return fail(err)
		}
	}
	for name, service := range u.job.Services {
		if service.Ready == "" {
			continue
		}
		if err := d.ready(ctx, name, main, service.Ready, p); err != nil {
			return fail(err)
		}
	}
	return p, nil
}

const dockerHost = "tcp://127.0.0.1:2375"

// image is buildImage for one job at a time, so that jobs of the same image wait
// for it instead of building it twice.
func (d *docker) image(ctx context.Context, image string, tools []string, arch string, say func(string)) (string, error) {
	if image != "" && len(tools) == 0 {
		return d.pull(ctx, image, arch, say)
	}
	defer d.lock(dockerfile(image, tools, arch))()
	return d.buildImage(ctx, image, tools, arch, say)
}

// ready waits until a command succeeds in a service.
func (d *docker) ready(ctx context.Context, name, main, command string, p *place) error {
	id := main + "-" + name
	ctx, cancel := context.WithTimeout(ctx, readyFor)
	defer cancel()
	for {
		_, err := output(d.command(ctx, "exec", id, "sh", "-c", command))
		if err == nil {
			return nil
		}
		running, _ := output(d.command(ctx, "inspect", "--format", "{{.State.Running}}", id))
		why := ""
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			return ctx.Err()
		case ctx.Err() != nil:
			why = fmt.Sprintf("was not ready within %s", readyFor)
		case running == "false":
			why = "ended before it was ready"
		}
		if why != "" {
			return fmt.Errorf("the service %s %s; its output ends with:\n%s", name, why, p.logs(name))
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// memoryFor is the limit of a job in bytes, or 0 for none. less is true if Docker
// has not as much as the job wants.
func (d *docker) memoryFor(job errand.Job) (limit int64, less bool) {
	limit = bytesOf(job.Memory)
	if limit > d.memory {
		return d.memory, true
	}
	return limit, false
}

var binaries struct {
	sync.Mutex
	archives map[string][]byte
}

// linuxBinary returns a tar archive with errand for the containers. On Linux that is
// this program. On a Mac it is the file errand-linux-<arch> beside this program,
// or Go makes it.
func linuxBinary(ctx context.Context, arch string) ([]byte, error) {
	binaries.Lock()
	defer binaries.Unlock()
	if archive := binaries.archives[arch]; archive != nil {
		return archive, nil
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	file := "errand-linux-" + arch
	path := filepath.Join(filepath.Dir(self), file)
	if runtime.GOOS == "linux" && runtime.GOARCH == arch && isStatic() {
		path = self
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if path, err = goInstallLinux(ctx, arch); err == nil {
			data, err = os.ReadFile(path)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("errand needs its own program for linux/%s to run in the container: put %s from the release's archive beside %s, or run 'make build' in errand's repository (%w)", arch, file, self, err)
	}
	var b bytes.Buffer
	archive := tar.NewWriter(&b)
	for _, dir := range []string{"errand/", "errand/bin/"} {
		_ = archive.WriteHeader(&tar.Header{Name: dir, Typeflag: tar.TypeDir, Mode: 0o755})
	}
	_ = archive.WriteHeader(&tar.Header{Name: "errand/bin/errand", Mode: 0o755, Size: int64(len(data))})
	_, _ = archive.Write(data)
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if binaries.archives == nil {
		binaries.archives = map[string][]byte{}
	}
	binaries.archives[arch] = b.Bytes()
	return b.Bytes(), nil
}

// isStatic says whether this program runs in an image with another C library or none.
func isStatic() bool {
	info, ok := debug.ReadBuildInfo()
	return ok && slices.Contains(info.Settings, debug.BuildSetting{Key: "CGO_ENABLED", Value: "0"})
}

// goInstallLinux builds this version for Linux, for someone who got errand with
// "go install".
func goInstallLinux(ctx context.Context, arch string) (string, error) {
	info, ok := debug.ReadBuildInfo()
	if !ok || !strings.HasPrefix(info.Main.Version, "v") || strings.Contains(info.Main.Version, "+") {
		return "", errors.New("this build has no published version")
	}
	if _, err := exec.LookPath("go"); err != nil {
		return "", errors.New("there is no Go here to build it with")
	}
	cmd := exec.CommandContext(ctx, "go", "install", "-trimpath", info.Main.Path+"/cmd/errand@"+info.Main.Version)
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOBIN=")
	if runtime.GOOS == "linux" && runtime.GOARCH == arch { // not over the person's own errand
		top, err := Dir()
		if err != nil {
			return "", err
		}
		cmd.Env = append(cmd.Env, "GOBIN="+filepath.Join(top, "bin"))
		_, err = output(cmd)
		return filepath.Join(top, "bin", "errand"), err
	}
	// Go refuses GOBIN for another system, and uses bin/linux_<arch> in GOPATH.
	if _, err := output(cmd); err != nil {
		return "", err
	}
	gopath, err := output(exec.CommandContext(ctx, "go", "env", "GOPATH"))
	first, _, _ := strings.Cut(gopath, string(os.PathListSeparator))
	return filepath.Join(first, "bin", "linux_"+arch, "errand"), err
}

func shortHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:6])
}
