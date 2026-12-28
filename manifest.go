// Package errand holds the job manifest as Go types: what a file in .errand/ may
// say. The JSON Schema for editors and the rules of errand check both come from
// these types (internal/manifest), so a key is added here and nowhere else.
//
// The package does not read, check or run a manifest. docs/manifest.md says what
// each key means.
//
// Struct tags describe a key: doc is its description in editors, pattern and enum
// limit its text, and want ends the sentence "write ..." in an error. For a list
// they apply to each entry.
package errand

// Manifest is one file in .errand/.
type Manifest struct {
	When     When     `json:"when,omitzero" doc:"The events that start the manifest. Without it, it starts only by hand or from another run."`
	Defaults Defaults `json:"defaults,omitzero" doc:"Keys that every job starts with. A job's own key replaces the default one, and only env is merged."`
	Jobs     Jobs     `json:"jobs" required:"true" doc:"The jobs, by name. They run side by side unless needs orders them."`
}

// When lists events. An entry is the text "change" or an [Event].
type When []any

// Event starts a run. Exactly one of its fields is set.
type Event struct {
	Push     Patterns `json:"push,omitzero" doc:"A new commit on a branch that matches the pattern." want:"a branch pattern, such as main"`
	Tag      Patterns `json:"tag,omitzero" doc:"A new tag that matches the pattern." want:"a tag pattern in quotes, such as \"v*.*.*\""`
	Schedule string   `json:"schedule,omitzero" doc:"The times of a cron line, in UTC." pattern:"^[0-9A-Za-z*,/-]+( +[0-9A-Za-z*,/-]+){4}$" want:"a cron line of five fields in quotes, such as \"0 8 * * *\""`
}

// Patterns is one pattern or a list of them.
type Patterns []string

// Jobs are jobs by name.
type Jobs map[string]Job

// Defaults are the keys that every job starts with. Steps cannot be one of them.
type Defaults Job

// Job is one job. A nil map or slice is left out, so that the default applies,
// and an empty one replaces the default.
type Job struct {
	Image    string   `json:"image,omitzero" doc:"The container image that the job runs in. The default is Errand's base image." want:"an image, such as ubuntu:26.04"`
	Tools    []string `json:"tools,omitzero" doc:"Tools to add to the image, as name@version. go, flutter and node take their version from the repository if it is left out." pattern:"^(go|flutter|node|[a-z0-9][a-z0-9._+-]*@[^@ ]+)$" want:"name@version, such as sqlc@1.32.0 (only go, flutter and node work without a version)"`
	Arch     string   `json:"arch,omitzero" doc:"The CPU type of the machine. The default is amd64." enum:"amd64,arm64" want:"amd64 or arm64"`
	CPU      float64  `json:"cpu,omitzero" doc:"The cores the job is sure to get, such as 3.5." want:"a number of cores above 0, such as 3.5"`
	Memory   string   `json:"memory,omitzero" doc:"The job's memory limit in Mi or Gi, such as 7Gi." pattern:"^([1-9][0-9]*([.][0-9]+)?|0[.][0-9]*[1-9][0-9]*)(Mi|Gi)$" want:"a size in Mi or Gi, such as 7Gi"`
	Needs    []string `json:"needs,omitzero" doc:"Jobs of this run that have to pass first. Their kept files are in place when the job starts." want:"the name of a job"`
	Parallel int      `json:"parallel,omitzero" doc:"Starts this many copies. Each finds its number in $ERRAND_INDEX and the number of copies in $ERRAND_TOTAL." want:"a whole number above 0, such as 3"`
	Services Services `json:"services,omitzero" doc:"Containers that run beside the job, by name. The job reaches them at 127.0.0.1."`
	Access   []string `json:"access,omitzero" doc:"docker gives the job a Docker daemon of its own, and kvm gives it /dev/kvm." enum:"docker,kvm" want:"docker or kvm"`
	Cache    []string `json:"cache,omitzero" doc:"Directories to bring back next time." want:"a directory, such as ~/.cache/go-build"`
	Keep     []string `json:"keep,omitzero" doc:"Files to collect when the job ends, passed or failed." want:"a path, such as coverage.html"`
	Inputs   []string `json:"inputs,omitzero" doc:"The only files the job gets. If none of them changed since it last passed, it is skipped." want:"a path or a pattern, such as \"**/*.go\""`
	Env      Env      `json:"env,omitzero" doc:"Environment variables for the steps, as plain text."`
	Timeout  string   `json:"timeout,omitzero" doc:"How long the steps may take together, such as 25m. The default is 1h." pattern:"^([1-9][0-9]*h([0-9]+m)?([0-9]+s)?|[1-9][0-9]*m([0-9]+s)?|[1-9][0-9]*s)$" want:"a time such as 25m or 1h30m"`
	Steps    Steps    `json:"steps,omitzero" required:"true" doc:"The commands, in order. Each is a command, or name: command."`
}

// Services are the containers beside a job, by name.
type Services map[string]Service

// Service is a container that runs beside a job.
type Service struct {
	Image string `json:"image" required:"true" doc:"The container image." want:"an image, such as postgres:19"`
	Env   Env    `json:"env,omitzero" doc:"Environment variables for the service, as plain text."`
	Ready string `json:"ready,omitzero" doc:"A command that succeeds in the service's container once the service can be used. The first step waits for it." want:"a command, such as pg_isready"`
}

// Env holds environment variables.
type Env map[string]string

// Steps are the commands of a job. An entry is a command as a string, or a
// [NamedStep].
type Steps []any

// NamedStep is a single command under its name.
type NamedStep map[string]string
