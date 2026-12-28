# The job manifest

A manifest says which jobs to run for a commit, and when. It is a YAML file in the repository's
`.errand/` directory. A manifest is only data: it has no expressions and no conditions, and
[a program can write one](#jobs-from-a-program).

`errand run` runs its jobs [on a laptop](#run-the-jobs), with Docker and without a server. **Nothing runs a
manifest on a cluster yet.** What this page says about the cluster is the plan
([#41](https://github.com/autobutler-org/errand/issues/41)). To run GitHub Actions jobs there today, see the
[README](../README.md).

```yaml
# .errand/lint.yaml
when: [change]

jobs:
  lint:
    tools: [go]
    steps:
      - make lint
```

- [Check a manifest](#check-a-manifest)
- [Run the jobs](#run-the-jobs)
- [Keys](#keys)
- [Events](#events)
- [What a job finds](#what-a-job-finds)
- [Quark's test.yml](#quarks-testyml) and [Quark's check.yml](#quarks-checkyml), translated
- [Jobs from a program](#jobs-from-a-program)
- [Other ways to start a workflow](#other-ways-to-start-a-workflow)
- [What was left out](#what-was-left-out)

## Check a manifest

Each [release](https://github.com/autobutler-org/errand/releases) after 0.3.0 has the `errand` program for Linux
and macOS, on amd64 and arm64. With Go 1.21 or newer, this builds it from `main`:

```sh
go install github.com/autobutler-org/errand/cmd/errand@main
```

Run it at the root of the repository:

```sh
errand check                      # every manifest in .errand/
errand check .errand/lint.yaml    # one file
go run ./ci/race | errand check - # what a program prints, in YAML or JSON
```

Each problem has its file and line, and what to write instead. The exit code is then 1:

```text
.errand/lint.yaml:7: jobs.lint: unknown key "step"; did you mean "steps"?
```

It reads only the manifest, so it does not notice that a file for [a tool's version](#versions-of-tools) is
missing. `errand doctor` checks that the program finds what it needs.

**In an editor** with a YAML language server, such as VS Code with the YAML extension, this first line completes
the keys, explains them and marks mistakes:

```text
# yaml-language-server: $schema=https://github.com/autobutler-org/errand/releases/latest/download/manifest.schema.json
```

Until a release after 0.3.0 is out, save the output of `errand schema` in a file and name that file instead.

## Run the jobs

`errand run` needs git and Docker, and no login. Commit at least once, and run it at the root of the repository:

```sh
errand run --list           # which jobs would run?
errand run                  # run them, side by side as far as this computer allows
errand run test             # run one job, after the jobs it needs
errand run test/2           # run one copy of a parallel job
errand run test --shell     # open a shell in the job where it fails, with its services running
errand run test --here      # run the steps without Docker, with the tools that are installed
```

A job name that two manifests have needs the manifest's name in front, as in `backend/test`. `errand run backend`
runs all jobs of `.errand/backend.yaml`. If there is also a job called `backend`, write `backend.yaml`.

- **The jobs get a copy** of the working directory, with [its uncommitted changes](#what-a-job-finds). They
  cannot change the original.
- **When a step fails**, the exit code is 1. The output ends with the last lines of that step and the command
  that runs the job again.
- **The logs, the `keep` files and `result.json`** of the last 10 runs are in `~/Library/Caches/errand` on a
  Mac and in `~/.cache/errand` on Linux. The caches are there too. `ERRAND_CACHE` names another directory.
- **The first run takes longer.** It builds Errand's base image and the [tools](#versions-of-tools), and Docker
  keeps them.
- **`--event` and `--branch`** choose [what to act as](#what-starts-a-run).
- If errand was killed and could not clean up, `docker ps --filter label=errand` shows the containers it left.

[test/jobs](../test/jobs) has small examples of every key.

## Keys

Every `.yaml` file directly in `.errand/` is one manifest, and each manifest gives the commit one result,
named after the file. The result fails if any job failed. A repository has one manifest for each result
it wants to see.

An unknown key is an error.

### At the top

| Key | Default | What it does |
|---|---|---|
| `when` | none | The [events](#events) that start the manifest. Without it, the manifest starts only [by hand](#by-hand-with-inputs) or [from another run](#a-workflow-that-calls-another). |
| `defaults` | none | Keys that every job starts with: any key of a job except `steps`. A job's own key replaces the default one completely, so `services: {}` gives it no services. Only `env` is merged, name by name. |
| `jobs` | required | The jobs, by name. Names use lowercase letters, digits and `-`, and do not start or end with `-`. Jobs run side by side unless `needs` orders them, and one that fails does not stop the others. |

### In a job

| Key | Default | On the cluster | On a laptop |
|---|---|---|---|
| `image` | Errand's base image | The container image that the job runs in. It needs no changes for Errand. The base image is Ubuntu with bash, git, make, curl, jq, openssl, Python 3 and a C compiler. | The same image, in Docker. |
| `tools` | none | Tools to add to the image, as `name@version`, from [Errand's tool images](https://github.com/autobutler-org/errand/issues/28). They come first on `PATH`. [Without a version](#versions-of-tools), it comes from the repository. | The [tools that `errand run` knows](#versions-of-tools). With `--here`, the tools that are installed. |
| `arch` | `amd64` | The CPU type of the machine: `amd64` or `arm64`. | Without the key, the laptop's own CPU type. With it, Docker emulates the other type, which is slow. |
| `cpu` | set by the chart | The cores a job is sure to get, such as `3.5`. It may use more while the machine is idle. | Decides how many jobs run side by side, together with `memory`. The default is 2. A job that asks for more than the laptop has runs alone, after a warning. |
| `memory` | set by the chart | The job's limit in `Mi` or `Gi`, such as `7Gi`. A job that goes over it is stopped and fails. | The same limit, or what Docker has if that is less, after a warning. Without the key there is no limit. |
| `needs` | `[]` | Jobs of this run that have to pass first. Their `keep` files are in place when the job starts, and two that kept the same path are an error. If one of them fails, the job does not run. | The same. `errand run` with one job's name runs the jobs it needs too. |
| `parallel` | `1` | Starts this many copies of the job. Each finds its number in `$ERRAND_INDEX`, counted from 0, and the number of copies in `$ERRAND_TOTAL`. | The same, as many at a time as fit. `errand run race/2` runs the copy whose index is 2. |
| `services` | `{}` | Containers that run beside the job, by name. See [services](#services). | The same, in Docker. |
| `access` | `[]` | `docker` gives the job a Docker daemon of its own, and `kvm` gives it `/dev/kvm`. The server decides who gets them. A job that is refused fails before its first step, and says so. | See [access](#access). |
| `cache` | `[]` | Directories to bring back next time. See [caches](#caches). | The same, from a directory on the laptop. |
| `keep` | `[]` | Files to collect when the job ends, passed or failed. A pattern that matches nothing gives a warning. | Copied to a directory that `errand run` prints. |
| `inputs` | every file | The only files the job gets. If none of them changed since it last passed, it is skipped. See [inputs](#inputs). | The job gets the same files. It is never skipped yet ([#56](https://github.com/autobutler-org/errand/issues/56)). |
| `env` | `{}` | Environment variables for the steps. The values are plain text: `$NAME` in a value is not replaced, and a number needs quotes. | The same. |
| `timeout` | `1h` | How long the steps may take together, such as `25m` or `1h30m`. After that the job is stopped and fails. | The same. |
| `steps` | required | The commands, in order. See [steps](#steps). | The same. |

### Steps

A step is a command, or `name: command`:

```yaml
steps:
  - make lint
  - unit tests: make test
  - several lines: |
      cd web
      npm test
```

- Bash runs each step, with `-e` and `-o pipefail`, in the root of the repository. The first step that
  fails ends the job, and its `keep` files are still collected.
- Steps share their files. A variable or directory that one step sets is gone in the next one, so put
  values in `env` or in a file.
- When a step's shell ends, whatever it left running in the background is stopped.
- Nothing replaces text in a command before Bash reads it. A pull request's title can never become code.
- YAML reads `: ` as the end of a name, and `[`, `{`, `*`, `&` and `!` at the start of a value as its own.
  Write such a command after `|`.

### Versions of tools

A tool without a version takes it from the commit, even if the job's `inputs` leave that file out:

| Tool | File |
|---|---|
| `go` | `go.mod` |
| `flutter` | `pubspec.yaml` |
| `node` | `.nvmrc` |

Any other tool needs a version, and so does one whose file is missing.

The tool images are [not published yet](https://github.com/autobutler-org/errand/issues/28). Until then,
`errand run` makes them on the laptop, from each project's own downloads. It knows `flutter`, `go`,
`golangci-lint`, `goreleaser`, `govulncheck`, `java`, `node`, `postgres-client`, `sqlc` and `swag`. For any other
tool, use an `image` that has it.

A small `image` may lack a library that a tool needs. Node 26, for example, needs `libatomic.so.1`, which plain
Debian does not have, and Errand's base image does.

### Services

| Key | Default | What it does |
|---|---|---|
| `image` | required | The container image. |
| `env` | `{}` | Environment variables for the service. |
| `ready` | none | A command that runs in the service's container and succeeds once the service can be used. The first step waits for it. Without it, the steps start at once. |

A service's name follows the rules of a job's name. The job reaches a service at `127.0.0.1`, on the port its program listens on. There are no ports to map,
so two services of one job cannot use the same port. A service that is not ready within 2 minutes fails
the job, and the log shows the service's own output.

While PostgreSQL's image sets up its database, the server already answers on its socket, and then it starts
again. So let `ready` ask over the network, with `pg_isready -h 127.0.0.1`.

### Access

- **On the cluster**, the server's settings say which repositories and changes may ask for `docker` or
  `kvm` ([#47](https://github.com/autobutler-org/errand/issues/47)).
- **On a laptop**, a job with `docker` also gets a daemon of its own, in a privileged container. Do not run
  such a manifest from someone you do not trust.
- **`kvm` needs a Linux machine that has `/dev/kvm`.** On a Mac the job fails before its first step, and
  the message says why.
- The daemon sees the repository at the same path as the job, so `docker run -v "$PWD:/src"` works. Ports that
  a container publishes are at `127.0.0.1`. The `docker` command is on `PATH`, without Compose and Buildx.

### Caches

- An entry is a directory. `~` is the home directory, and other paths start at the root of the repository.
- There are no cache keys. A job starts with what the same job saved last: for this change if there is
  something, otherwise for the target branch. Each copy of a `parallel` job has a cache of its own.
- A change can read the target branch's caches and never writes them.
- A missing or broken cache makes a job slower and never makes it fail.
- A job that failed saves its caches too, unless it was stopped, such as when its time ran out.
- **On a laptop** the caches are in a local directory, and never come from the cluster. A job starts with what it
  saved last on any branch. With `--here`, only the directories inside the repository are copied, because the
  others are the person's own.

### Inputs

- An entry is a path from the root of the repository. `*` matches within one directory, and `**` matches any
  number of directories. Quote an entry that starts with `*`.
- The job does not get a file that is missing from the list, and fails when it needs the file. A test that
  skips itself when a file or a tool is missing still passes, so make such tests fail when `$CI` is set.
- `git` does not report the files that were left out as deleted.
- Skipping also needs the same job, image, tools and `env` as in the run that passed. A skipped job counts as
  passed, and links to that run.
- Only runs for a `change` skip jobs. A push, a tag, a schedule and a run by hand always run everything.
- A job without `inputs` gets every file and always runs. Leave it out where the result depends on more than
  the files, such as a check against a list of known vulnerabilities.

## Events

### What starts a run

| Event | Written as | Starts a run for |
|---|---|---|
| `change` | `change` | A pull request and each new commit of it, and the same change again in a merge queue. The job gets the change merged into its target branch. A newer commit cancels the run of the older one. |
| `push` | `push: main` | A new commit on a branch that matches the pattern. It is never canceled. If a branch moved several times between two looks, only its newest commit runs. |
| `tag` | `tag: "v*.*.*"` | A new tag that matches the pattern. |
| `schedule` | `schedule: "0 8 * * *"` | The newest commit of the default branch, at the times of a cron line in UTC. |

A pattern can be a list, such as `push: [main, "release-*"]`.

On each git server they mean:

| | GitHub | Forgejo, Codeberg, Gitea | GitLab | SourceHut | Any other |
|---|---|---|---|---|---|
| `change` | pull request, and the merge queue | pull request | merge request | patches mailed to a list | never happens |
| `push` | branch | branch | branch | branch | branch |
| `tag` | tag | tag | tag | tag | tag |
| `schedule` | Errand's clock | Errand's clock | Errand's clock | Errand's clock | Errand's clock |
| Where the result is | commit status | commit status | in Errand | beside the patches, otherwise in Errand | in Errand |

A change from outside the repository waits until someone approves it. A mailed patch is always one.

**On a laptop**, `errand run` acts as a change of the current branch to the default branch. `--event` chooses
another event, and `--event tag` needs a tag on the current commit. `--branch` is the branch that the change goes
into or that was pushed. A laptop runs nothing by itself, so a `schedule` only says what `--event schedule` runs.
A job whose manifest does not start for the event is refused, also by name.

## What a job finds

| Variable | Value |
|---|---|
| `CI` | `true` |
| `ERRAND_EVENT` | `change`, `push`, `tag`, `schedule` or `hand` |
| `ERRAND_TARGET` | The branch that a change goes into, the branch that was pushed, or otherwise the default branch |
| `ERRAND_TAG` | The tag, for a `tag` only |
| `ERRAND_INDEX` | The number of this copy, counted from 0 |
| `ERRAND_TOTAL` | The number of copies, which is 1 without `parallel` |

- **The code** is checked out in the directory where the steps start. Nothing has to fetch it.
- **Git** has the whole history, the tags, and the target branch as `origin/$ERRAND_TARGET`. Everything else
  about the commit comes from commands such as `git rev-parse HEAD`.
- **`errand`** is on `PATH`, for [jobs that add jobs](#jobs-from-a-program).
- **The user** is the image's. In the base image it is not root.
- **No secrets** are there, and no token for the git server. A job gets a secret from
  [Fob](https://github.com/autobutler-org/fob) or another vault, with an identity that Errand signs
  ([#54](https://github.com/autobutler-org/errand/issues/54)).

**On a laptop** these differ:

- The code is a copy of the working directory, with uncommitted changes and with new files that git does not
  ignore. The copy commits them first, so `git diff` starts empty there too. The original stays untouched.
- The code is not merged into the target branch. `origin/$ERRAND_TARGET` is as new as the last `git fetch`.
- The CPU type is the laptop's own, unless the job has `arch`.
- There is no identity from Errand. Commands such as `fob run` use the person's own login.
- `--here` runs the steps without Docker. It ignores `image`, `services`, `memory`, `access`, another CPU type
  and the versions of tools, and lists what it ignored. The steps see the person's own environment and files.

## Quark's test.yml

[`test.yml`](https://github.com/autobutler-org/quark/blob/f47b1b25a/.github/workflows/test.yml) has 525 lines,
11 jobs and 27 expressions. It becomes three manifests with 200 lines, 9 jobs and no expression. The backend
manifest passes with `errand run` on Linux, and its `unit` job on a Mac too. The other two have not run yet.

```yaml
# .errand/backend.yaml
when: [change, push: main]    # change = a pull request, and again in the merge queue

defaults:                     # every job below starts with these and can replace any of them
  # go takes its version from go.mod, and node from .nvmrc. Some Go tests run the server's JavaScript in node.
  tools: [go, node, sqlc@1.32.0, swag@1.16.6, postgres-client@19]
  cpu: 3.5
  memory: 7Gi
  inputs:                     # the only files a job gets; if none changed since a pass, it is skipped
    - Makefile
    - pubspec.yaml            # the Makefile reads versions from it
    - "**/*.go"
    - "**/go.mod"
    - "**/go.sum"
    - sqlc.yaml
    - sql/**
    - internal/**
    - pkg/**
    - data/lensfun/**
    # The Go tests also read these files of the app and of the example data.
    - datalinks/example/data/files/books/**
    - lib/router.dart
    - packages/quark_slides/test/fixtures/**
    - packages/quark_widgets/fonts/GoRegular.ttf
    - packages/quark_widgets/lib/src/models/photo_markup_text_coverage.dart
    - packages/quark_widgets/test/fixtures/photo_markup_text_mark.json
    - web/sodium.js
    - scripts/apply-coverage-ignore.bash
    - scripts/coverage-excluded-packages.txt
    - scripts/backend-race-*
    - scripts/fetch-raw-samples.bash
    - test/chaos/**
    - test/performance/video/**
    - .github/workflows/test.yml    # a test of the power-cut job reads it
  cache:
    - ~/go/pkg/mod
    - ~/.cache/go-build
    - internal/photos/testdata/formats/raw    # 286 MB of camera samples
  services:
    postgres:
      image: postgres:19
      env:
        POSTGRES_USER: quark
        POSTGRES_PASSWORD: quark
        POSTGRES_DB: quark
        POSTGRES_INITDB_ARGS: -c max_locks_per_transaction=512
      ready: pg_isready -h 127.0.0.1 -U quark -d quark
  env:
    QUARK_DATABASE_URL: postgres://quark:quark@127.0.0.1:5432/quark?sslmode=disable

jobs:
  unit:
    steps:
      - unit tests: make test/unit/backend PRINT_COVERAGE=true
      - integration tests: make test/integration/backend
    keep: [coverage.html]

  # The same packages under the race detector, in five copies of this job.
  race:
    parallel: 5
    steps:
      - every package has a shard: make check/backend/race-shards TOTAL_SHARDS=$ERRAND_TOTAL
      - unit tests: make test/unit/backend/race TOTAL_SHARDS=$ERRAND_TOTAL SHARD_INDEX=$ERRAND_INDEX

  # Two servers on one database, including an upgrade from the newest release.
  multi-instance:
    timeout: 25m
    env:
      QUARK_PREVIOUS_BINARY: /tmp/previous/quark
    steps:
      - download the newest release: |
          cpu=$(uname -m | sed s/aarch64/arm64/)
          mkdir -p /tmp/previous && cd /tmp/previous
          curl -fsS "https://api.github.com/repos/autobutler-org/quark/releases?per_page=30" |
            jq -r --arg cpu "$cpu" '[.[] | select((.draft or .prerelease) | not)
                | {at: .published_at, urls: [.assets[] | select(.state == "uploaded")
                    | select(.name | test("^quark_(Linux_\($cpu)\\.tar\\.gz|.*_checksums\\.txt)$"))
                    | .browser_download_url]}
                | select(.urls | length == 2)] | max_by(.at).urls[]' |
            xargs -n 1 curl -fsSLO
          sha256sum --ignore-missing -c quark_*_checksums.txt
          tar xzf "quark_Linux_$cpu.tar.gz" quark
      - run the cases: make test/multiinstance

  api-chaos:
    timeout: 10m
    steps:
      - make test/chaos/local
    keep: [test-results/chaos/]

  # Cuts the power under uploads, in a container of its own.
  power-cut:
    timeout: 30m
    services: {}              # no database here
    access: [docker]
    steps:
      - ./test/chaos/powercut/ci-base_test.bash
      - ./test/chaos/powercut/ci-base.bash
      - make test/chaos/powercut
    keep: [test-results/powercut/]
```

```yaml
# .errand/frontend.yaml
when: [change, push: main]

defaults:
  tools: [flutter]            # its version is in pubspec.yaml
  cpu: 3.5
  memory: 9Gi
  timeout: 20m
  inputs:
    - Makefile
    - go.mod                  # the Makefile reads versions from it
    - pubspec.yaml
    - pubspec.lock
    - analysis_options.yaml
    - lib/**
    - packages/**
    - assets/**
    - test/**
    - integration_test/**
    - test_driver/**
    - web/**
    - macos/**
    - windows/**
    - data/lensfun/timestamp.txt
    - internal/calendar/testdata/recurrence_cases.json
    - scripts/generate_flutter_sbom.dart
    # The tests read these as well.
    - android/app/src/main/**
    - ios/**
    - docs/privacy-policy.md
    - docs/slides-keyboard-shortcuts.md
    - pkg/util/authutil/wordlist.go
    - scripts/frontend-test-shard.bash
    - scripts/generate_api_explorer_registry.dart
  cache: [~/.pub-cache]
  env:
    FLUTTER_TEST_CONCURRENCY: ""
    FRONTEND_TEST_PARTS: auto

jobs:
  app:
    parallel: 3
    steps:
      - make generate/frontend/sbom
      - make test/unit/frontend/app TOTAL_SHARDS=$ERRAND_TOTAL SHARD_INDEX=$ERRAND_INDEX

  quark-widgets:
    parallel: 2
    steps:
      - make generate/frontend/sbom
      - make test/unit/frontend/packages/quark_widgets TOTAL_SHARDS=$ERRAND_TOTAL SHARD_INDEX=$ERRAND_INDEX

  other-packages:
    steps:
      - make generate/frontend/sbom
      - make test/unit/frontend/packages/unsplit
```

```yaml
# .errand/android.yaml
when: [change, push: main]

jobs:
  # Builds the app and checks that it starts in an Android emulator.
  launch:
    image: ghcr.io/autobutler-org/quark/ci-full    # Go, Flutter and the Android SDK
    tools: [probe@0.35.0]
    access: [kvm]
    cpu: 6
    memory: 11Gi
    timeout: 30m
    inputs:
      - Makefile
      - go.mod
      - pubspec.yaml
      - pubspec.lock
      - analysis_options.yaml
      - lib/**
      - packages/**
      - assets/**
      - android/**
      - tests/**
      - probe.yaml
      - data/lensfun/timestamp.txt
      - scripts/generate_flutter_sbom.dart
      - scripts/run-probe-android.bash
    cache: [~/.pub-cache, ~/.gradle/caches, ~/.gradle/wrapper]
    steps:
      - build: make build/frontend/android/probe
      - test in the emulator: |
          export PATH="$ANDROID_HOME/cmdline-tools/latest/bin:$ANDROID_HOME/emulator:$ANDROID_HOME/platform-tools:$PATH"
          phone="system-images;android-34;google_apis;x86_64"
          sdkmanager --install emulator "$phone"
          echo no | avdmanager create avd --force --name phone --device pixel_6 --package "$phone"
          emulator -avd phone -no-snapshot-save -no-window -gpu swiftshader_indirect -noaudio \
            -no-boot-anim -camera-back none -camera-front none &
          adb wait-for-device shell 'until [ "$(getprop sys.boot_completed)" = 1 ]; do sleep 1; done'
          for scale in window_animation transition_animation animator_duration; do
            adb shell settings put global "${scale}_scale" 0
          done
          make test/probe/smoke PROBE_REPORT_DIR=test-results/probe \
            PROBE_APK=build/app/outputs/flutter-apk/app-debug.apk
    keep: [test-results/probe/]
```

These parts of `test.yml` have no equivalent:

| In `test.yml` | Instead |
|---|---|
| The jobs `changes`, `test-backend-race`, `test-backend` and `test-frontend`, which decide what runs or sum up other jobs | `inputs`, and one result for each manifest. The required checks in Quark's ruleset need the new names. |
| A failed `race` or `multi-instance` job does not block a merge | It does now. A job that may fail needs a manifest of its own, as Android has. |
| The coverage total on the run's page | It is in the log, and `coverage.html` is kept. |
| Pushes to `main` run one at a time, and a newer one replaces one that waits | Each runs, side by side. |
| `android-emulator-runner`, a marketplace action, and a system image download that is tried three times | Commands in a step. Nobody has tried them yet, and they do not repeat a failed download. |
| A GitHub token for downloading the newest release | The release is public, so there is none. GitHub allows [60 requests an hour](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api) from one address without a token. |
| `make check/frontend/test-shards`, which finds a shard that is missing from the matrix | `parallel` starts every copy, and each knows the total. The check also finds a package that no job tests, and that part is gone. |

## Quark's check.yml

[`check.yml`](https://github.com/autobutler-org/quark/blob/f47b1b25a/.github/workflows/check.yml) has 181 lines,
6 jobs and 5 lines with expressions. It becomes one manifest with 64 lines, 5 jobs and no expression. No job has
run yet.

```yaml
# .errand/check.yaml
when: [change]

defaults:
  cpu: 3.5
  memory: 10Gi

jobs:
  backend:
    tools: [go, sqlc@1.32.0, golangci-lint@2.16.0]
    cache: [~/go/pkg/mod, ~/.cache/go-build]
    steps:
      - generate: make generate/backend
      - formatting: make check/format/go
      - lint go: make check/lint/go
      - no diagnostic log upload: make check/log-upload    # builds two binaries
      - lint sqlc: make check/lint/sqlc
      - tidy: make tidy/go
      - nothing left to commit: git diff --exit-code

  frontend:
    tools: [flutter, go, node]    # go prints the API's description, and npx makes the icon font
    cache: [~/.pub-cache, ~/go/pkg/mod, ~/.cache/go-build]
    steps:
      - tidy: make tidy/flutter
      - generate: make generate/frontend
      - formatting: make check/format/flutter
      - lint: make check/lint/flutter
      - no Google services on Android: make check/frontend/android/foss
      - nothing left to commit: git diff --exit-code

  misc:
    tools: [node, java@21]        # the Android scripts sign with keytool and jarsigner
    cpu: 2
    memory: 4Gi
    cache: [~/.npm]
    steps:
      - spelling: make check/spelling
      - images for CI: |
          make check/ci-image
          ./scripts/check-ci-image-ubuntu-test.bash
          ./scripts/ci-image-base-test.bash
          ./scripts/ci-image-tag-test.bash
      - removal of Microsoft's apt feed: ./.github/actions/remove-microsoft-apt-feed/remove-test.bash
      - Android distribution: make test/frontend/android/distribution
      - macOS distribution: make test/frontend/macos/distribution
      - Windows distribution: make test/frontend/windows/distribution
      - mobile benchmark: make test/perf/mobile/gate

  # Finds a migration whose number is not above the target branch's, which upgraded devices would skip.
  migrations:
    cpu: 1
    memory: 1Gi
    steps:
      - make check/migrations MIGRATION_BASE_REF=origin/$ERRAND_TARGET

  # Without inputs, because new vulnerabilities appear while the code stays the same.
  vulnerabilities:
    tools: [go, govulncheck@1.11.0]
    cpu: 1.75
    memory: 5Gi
    cache: [~/go/pkg/mod, ~/.cache/go-build]
    steps:
      - make check/vuln/backend
```

No job has `inputs`, because `check.yml` runs all of them for every change. The sizes are those that Quark's
`AGENTS.md` gives for the same work, or a guess for the two small jobs.

These parts of `check.yml` have no equivalent:

| In `check.yml` | Instead |
|---|---|
| The job `check-backend`, which sums up two others | One result for the manifest. |
| Four required checks: `check-backend`, `check-frontend`, `check-misc` and `check-migrations` | One, `check`. The run lists the jobs, and the ruleset needs the new name. |
| `github.base_ref \|\| 'main'` | `$ERRAND_TARGET`, which is set for every event. |
| `setup-swag` | Nothing. No command in `check.yml` uses `swag`. |
| `npm ci` tried three times | `make check/spelling` runs it once. The cache of `~/.npm` leaves less to download. |

## Jobs from a program

A running job can add jobs to its own run, so a pipeline that needs loops or decisions can use any language.
The program prints a manifest, as YAML or JSON, and `errand add` reads it.

In Quark's backend manifest, this YAML starts five copies, and a script divides the packages among them:

```yaml
  race:
    parallel: 5
    steps:
      - every package has a shard: make check/backend/race-shards TOTAL_SHARDS=$ERRAND_TOTAL
      - unit tests: make test/unit/backend/race TOTAL_SHARDS=$ERRAND_TOTAL SHARD_INDEX=$ERRAND_INDEX
```

This does the same with a program. It makes as many jobs as it takes for each to last about four minutes, from
the times in `scripts/backend-race-weights.txt`:

```yaml
  race:
    steps:
      - plan: go run ./ci/race | errand add
```

```go
// ci/race/main.go: as many race jobs as it takes for each to last about four minutes
package main

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/autobutler-org/errand"
)

func main() {
	jobs := errand.Jobs{}
	for i, group := range split(packages(), 4*time.Minute) {
		jobs[fmt.Sprintf("race-%d", i+1)] = errand.Job{
			Steps: errand.Steps{"go test -race ./" + strings.Join(group, " ./")},
		}
	}
	jobs.Print()
}

type timed struct {
	path string
	took time.Duration
}

// packages reads the seconds each package took, from the file the bash script uses today.
func packages() []timed {
	file, err := os.Open("scripts/backend-race-weights.txt")
	if err != nil {
		panic(err)
	}
	defer file.Close()
	var all []timed
	for lines := bufio.NewScanner(file); lines.Scan(); {
		var p timed
		var seconds int
		if n, _ := fmt.Sscanf(lines.Text(), "%d %s", &seconds, &p.path); n == 2 {
			p.took = time.Duration(seconds) * time.Second
			all = append(all, p)
		}
	}
	return all
}

// split puts each package, slowest first, into the first group with room for it. Four
// packages run at a time, so a group has room for four times its limit.
func split(all []timed, limit time.Duration) [][]string {
	sort.Slice(all, func(i, j int) bool { return all[i].took > all[j].took })
	var groups [][]string
	var used []time.Duration
next:
	for _, p := range all {
		for i := range groups {
			if used[i]+p.took <= 4*limit {
				groups[i], used[i] = append(groups[i], p.path), used[i]+p.took
				continue next
			}
		}
		groups, used = append(groups, []string{p.path}), append(used, p.took)
	}
	return groups
}
```

With the times in that file today it makes four jobs. It leaves out `internal/photos`, which `test.yml` splits
by test. It prints:

```json
{"jobs": {"race-1": {"steps": ["go test -race ./internal/chat ./pkg/util/authutil ..."]}, "race-2": ...}}
```

- **Added jobs start with the `defaults` of the run's manifest**, unless the input has its own. That is how
  `race-1` gets Go and PostgreSQL. `when` in the input is ignored.
- **Adding the same job again changes nothing.** The same name with other content is an error, so a program
  that is started again carries on with the jobs that exist.
- **An added job can need any job of the run**, and counts toward the manifest's result.
- A job that added jobs is skipped next time only if those jobs passed too.
- `errand wait race-1` waits for a job and fails if it failed, so a program can decide what comes next. The
  waiting job keeps its machine meanwhile.
- It will work the same with `errand run` on a laptop. Neither `errand add` nor `errand wait` exists yet
  ([#45](https://github.com/autobutler-org/errand/issues/45)).

## Other ways to start a workflow

Quark has 23 workflows. These are the ways they start, besides pull requests, the merge queue and pushes:

| In GitHub Actions | Where Quark uses it | Write |
|---|---|---|
| `schedule` | 4 workflows | [`when: schedule`](#a-schedule) |
| `push: tags` | `release.yml` | [`when: tag`](#a-tag) |
| `workflow_dispatch` | 20 workflows, 10 of them with inputs | [nothing, or `env`](#by-hand-with-inputs) |
| `workflow_call` | 9 workflows, called by `release.yml` | [`errand add`](#a-workflow-that-calls-another) |
| `pull_request_target` | `auto-assign-author.yml` | [leave it on GitHub](#leave-it-on-github) |
| `pull_request: types: [edited]` | `pr-text.yml` | [leave it on GitHub](#leave-it-on-github) |
| `gollum`, a change to the wiki | `check-wiki.yml` | [a manifest in the wiki](#a-change-to-the-wiki) |
| `on: paths:` | `check-wiki.yml`, `headscale-recipe.yml` | [`inputs`](#inputs) |

### A schedule

This is Quark's `video-perf-arm.yml`. `performance.yml` and
`photos-scale-nightly.yml` start the same way, except for the iOS job of the second, which needs a Mac.
`codeql.yml` [stays on GitHub](#leave-it-on-github).

```yaml
# .errand/video-perf-arm.yaml
when:
  - schedule: "0 8 * * *"

jobs:
  video:
    arch: arm64
    tools: [go]
    cpu: 3.5
    memory: 10Gi
    timeout: 25m
    cache: [~/go/pkg/mod, ~/.cache/go-build]
    services:
      postgres:
        image: postgres:19
        env:
          POSTGRES_USER: quark
          POSTGRES_PASSWORD: quark
          POSTGRES_DB: quark
          POSTGRES_INITDB_ARGS: -c max_locks_per_transaction=512
        ready: pg_isready -h 127.0.0.1 -U quark -d quark
    env:
      QUARK_DATABASE_URL: postgres://quark:quark@127.0.0.1:5432/quark?sslmode=disable
      VIDEO_PERF_BASELINE_ENFORCE: "1"
    steps:
      - make test/perf/video/gate
      - make test/perf/video
    keep: [test-results/performance/video/]
```

### A tag

This is the start of Quark's `release.yml`. `release` finds the web build in place, because it needs `web` and
`web` keeps it.

```yaml
# .errand/release.yaml
when:
  - tag: "v*.*.*"

jobs:
  web:
    tools: [flutter]
    cpu: 3.5
    memory: 10Gi
    env:
      FLUTTER_BUILD_MODE: release
    steps:
      - check the tag: |
          [[ "$ERRAND_TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
      - make build/frontend/web
    keep: [internal/server/public/]

  release:
    needs: [web]
    tools: [go, goreleaser@2]
    cpu: 3.5
    memory: 10Gi
    steps:
      - the web app is there: test -f internal/server/public/index.html
      - publish: fob run -- goreleaser release --clean
    keep: [dist/]
```

`fob run` gives GoReleaser the token for GitHub and the keys for the bucket. On a laptop it uses the person's
own login, so **running this job on a laptop publishes a release** if that login may do so.

The jobs of a release that need macOS or Windows stay on GitHub. A workflow there can start on the same tag.

### By hand, with inputs

Every manifest can be started by hand: `errand submit video-perf-arm` on the cluster, and
`errand run --event hand video-perf-arm` on a laptop. `when` does not list it.

An input is a variable in `env`, and its value there is the default. `--env` replaces it:

```sh
errand submit video-perf-arm --env VIDEO_PERF_BASELINE_ENFORCE=0
```

It works the same with `errand run`. `--env` accepts only names that an `env` of the manifest has, so a misspelled one is an error. The job checks the
value itself, because there are no types or lists of choices.

### A workflow that calls another

Put the shared jobs in a manifest without `when`, and add it from a job:

```yaml
- errand add .errand/release-docker.yaml --env PUSH=true
```

- The added jobs join this run and its result. `errand submit release-docker` still starts them alone.
- To run them after another job, give the job that adds them `needs`.
- Two calls with other values would add the same names twice, which is an error. `release.yml` calls
  `nixos-build.yml` that way, for `headless` and for `desktop`. There, a program prints one job for each board,
  which replaces the job that works out the matrix as well.
- Repositories share jobs as ordinary packages: a Go module, an npm package or a script.

### A change to the wiki

GitHub keeps a wiki in a git repository of its own, `<repository>.wiki.git`. Errand can watch it like any
other, so the manifest goes into the wiki, with `when: [push: master]` and `make check` as its step. The result
is in Errand only. That is no loss, because `check-wiki.yml` runs after the change too.

The other half of `check-wiki.yml`, which tries new lint rules on the wiki before they merge, is a job for a
`change` with `inputs: [.markdownlint.yaml]` that clones the wiki.

### Leave it on GitHub

| Workflow | Why |
|---|---|
| `auto-assign-author.yml` | It changes the pull request and reads no code. GitHub starts it, and only GitHub has its token. |
| `pr-text.yml` | It reads the title, the description and the commit messages, and runs again when someone edits them. Errand watches commits, and an edit makes none. |
| `codeql.yml` | It is a GitHub action that reports to GitHub's own security page. |
| The jobs in `build.yml`, `photos-scale-nightly.yml` and the release workflows that need macOS or Windows | Errand's cluster has only Linux machines. |

## What was left out

| Left out | Why | Write instead |
|---|---|---|
| Expressions, `${{ }}` | GitHub pastes the value into the script, so a pull request's title [can run commands](https://docs.github.com/en/actions/concepts/security/script-injections). | An environment variable. |
| Conditions, `if:` | They hide what runs, and a skipped check counts as passed. | `when` and `inputs` for a job, `if` in Bash for a command. For a job that depends on how another one ended, [a program](#jobs-from-a-program) that uses `errand wait`. |
| Matrices | A list of combinations soon needs exceptions, and then a language. | `parallel` for shards, a job for each of a few combinations, or a program for many. |
| Reusable workflows and composite actions | A manifest that depends on other files needs rules for inputs, outputs and versions. | A script or a `make` target, or [`errand add`](#a-workflow-that-calls-another). |
| Marketplace actions | Each one is code from someone else with access to the job. Checkout, tools, caches, kept files and skipping are built in. | A command. |
| Approvals and environments | Waiting for a person is a decision of the server and not of the job. It would mean nothing on a laptop. | Approval of [outside changes](#events) in the server, and rules for who gets a secret in the vault. |
| `concurrency` | A newer commit cancels the older run of a change. Nothing else is canceled. | Nothing. A deployment that must not run twice needs a lock where it deploys. |
| `permissions` and `secrets` | A job gets no token for the git server, so there is nothing to limit. | An identity and a vault ([#54](https://github.com/autobutler-org/errand/issues/54)). |
| Outputs of a job | They are a second way to pass a file. | A file in `keep`, and `needs`. |
| `continue-on-error` | A job that fails and counts as passed misleads. | `\|\| true` after the command, or a manifest of its own for a job that may fail. |
| A summary on the run's page | Quark uses it for tables that the log can show too. | The log, or a file in `keep`. |
| macOS and Windows | Errand's machines run Linux. | Leave it on GitHub. |
