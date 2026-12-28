# errand

Self-hosted GitHub Actions runners on Kubernetes: a Helm chart built on
GitHub's [Actions Runner Controller](https://github.com/actions/actions-runner-controller)
(chart 0.15.1). You list runner labels, images and sizes; the chart installs the ARC
controller and one runner scale set per label.

A [manifest of our own](docs/manifest.md) is for jobs that run on a laptop as well, and later on a cluster for
any git server. The `errand` program can already [check one](docs/manifest.md#check-a-manifest) and
[run its jobs with Docker](docs/manifest.md#run-the-jobs).

## Install

You need a Kubernetes cluster, a GitHub App with **Self-hosted runners: read and write** on the
organization, and somewhere that accepts OTLP over HTTP.

```bash
kubectl create namespace errand

# The key stays out of Helm values and out of git.
kubectl -n errand create secret generic github-app \
  --from-literal=github_app_id=<app id> \
  --from-literal=github_app_installation_id=<installation id> \
  --from-file=github_app_private_key=<downloaded .pem file>

# The complete header value, such as "Bearer abc". Skip it if the endpoint needs none.
kubectl -n errand create secret generic otlp --from-literal=header-value='<value>'

helm upgrade --install errand oci://ghcr.io/autobutler-org/charts/errand \
  -n errand -f values.yaml
```

Then run a job with `runs-on: errand-x64`.

To start from a bare Linux machine, with no cloud account, follow [the k3s guide](docs/k3s.md). It
also covers sizing and when to use Talos instead.

[docs/best-practices.md](docs/best-practices.md) shows how to split and tune a large pipeline. Its numbers come from
[docs/benchmarks.md](docs/benchmarks.md), which records load tests round by round.

Runners start a privileged Docker container, so **a job can take over its node**. Never let a pull
request from a fork reach them: see [Security](#security) before the first job.

## Values

Two labels cover most needs: `x64`, the size of a GitHub-hosted runner, and `x64-large` for the few
jobs that use more cores. Each label runs a listener pod all the time, so add one only for a job that
needs it.

```yaml
github:
  configUrl: https://github.com/my-org
  secret: github-app               # existing Secret, created above
  runnerGroup: errand

defaults:                          # every runner starts from these
  resources:
    limits: { cpu: 3500m, memory: 10Gi }   # on the pod, see below; requests default to limits
  minRunners: 0
  # image and dindImage default to pinned versions of GitHub's runner and Docker
  dockerHubMirror: ""              # optional, see Caches
  prepare: false                   # get new nodes ready before their first job, see Caches
  containerMode: dind              # or "" for jobs that need no Docker
  pod:                             # raw runner pod spec
    tolerations:
      - { key: errand.autobutler.org/runner, operator: Equal, value: "true", effect: NoSchedule }
  container: {}                    # raw runner container
  listener: {}                     # raw listener pod spec

runners:
  - label: x64                     # renders errand-x64
    arch: amd64                    # kubernetes.io/arch nodeSelector
    maxRunners: 2                  # required: how many jobs the nodes hold
  - label: x64-large
    arch: amd64
    maxRunners: 1
    resources:
      limits: { cpu: 15000m, memory: 26Gi }

networkPolicy:
  enabled: true
  blockedCIDRs: []                 # more ranges to block, such as a public Kubernetes API address
  egress: []                       # more egress rules, such as one for a private registry

telemetry:
  clusterName: my-cluster
  environment: production
  otlp:
    endpoint: https://otlp.example.com   # required, or set telemetry.enabled: false
    secret: otlp

gha-runner-scale-set-controller: {}      # passed through to the controller chart
```

Everything the chart renders is named `errand-...`. Each runner's scale set, and so its
`runs-on` label, is `errand-<label>`. Write labels without the prefix; the chart adds
it and rejects a label that already has it. The controller is `errand-controller` whatever
the release is called (`fullnameOverride` in the controller values).

`resources` hold for the whole pod: the job's steps, its Docker daemon, and every container the job
starts, such as a database in `services`. This needs nodes with cgroup v2.

Each runner is `defaults` deep-merged with its entry: maps merge key by key, lists and
scalars replace. The scale-set templates are copied from upstream `gha-runner-scale-set`
into `charts/errand/templates/_gha-rs-*.tpl`, and the controller's service account name
and namespace come from this release, so nothing calls `lookup`.
[`charts/errand/ci/values.yaml`](charts/errand/ci/values.yaml) sets every kind of
field, and [`examples/k3s.yaml`](examples/k3s.yaml) is a small one to copy.

## Caches

**Keep `actions/setup-go`, `setup-node`, `setup-python` and similar actions in your workflows.** They
work on errand as they do on GitHub-hosted runners. Runner pods start empty every time, so baking the
tools into the runner image and dropping these actions also drops the caches they restore, and each
job then downloads and compiles everything again.

```yaml
- uses: actions/setup-go@v7      # caches modules and build outputs by default
  with:
    go-version-file: go.mod
```

These caches live in GitHub's cache service, which already keeps what a pull request saves away from
`main`. errand does not replace or intercept that service. The three options below are off by default.

### Docker Hub mirror

`defaults.dockerHubMirror`, or `dockerHubMirror` on one runner, is the URL of a pull-through mirror
that the Docker daemon tries before Docker Hub. Any registry that can mirror Docker Hub works;
[Larder](https://github.com/autobutler-org/larder) is one, and is not required.

- It covers images that jobs pull from Docker Hub. The runner pod's own images are pulled by the node.
- If the mirror has a private address, allow it in `networkPolicy.egress`.
- The URL cannot hold a user name or password.

### Node-local cache

`cache` on a runner mounts a directory of its node at `/cache` in the runner container. The directory is
`/var/lib/errand/cache/<trust>/<owner>/<repository>`, so repositories and trust levels never share one.
[`examples/cache.yaml`](examples/cache.yaml) has a label for pull requests and one for `main`.

Use it for tools that keep a safe concurrent cache, since jobs on one node share it. Dart's `pub` does not
when a package comes from git, so run `flutter pub get` under `flock` there. For Go:

```yaml
env:
  GOMODCACHE: /cache/go-mod
  GOCACHE: /cache/go-build
steps:
  - uses: actions/setup-go@v7
    with:
      go-version-file: go.mod
      cache: false               # the files are already on the node
```

**`trust` describes who can use the label; it does not limit them.** Use `untrusted` for any label a pull
request can reach, including one from a branch of the same repository. Use `trusted` only when all of
these hold:

1. The label has its own `runnerGroup`, whose **Workflow access** is **Selected workflows**, each pinned
   to the branch: `my-org/app/.github/workflows/main.yaml@refs/heads/main`. An `if:` in the workflow is
   not enough, because a pull request can edit it. GitHub documents this setting for
   [Enterprise Cloud](https://docs.github.com/en/enterprise-cloud@latest/actions/how-tos/manage-runners/self-hosted-runners/manage-access)
   only; without it, use `untrusted`.
2. Those workflows never run code from a pull request. `pull_request_target`, `workflow_run` and
   `issue_comment` run the version on `main`, so a workflow that uses one and checks out the pull request passes the pin.
3. The label has its own nodes, because a job with Docker can take over its node and write to any
   directory there. Label the nodes, and give both runners a `pod.nodeSelector` with the same key and
   different values. Never move a node from untrusted to trusted without wiping it.

The chart refuses to render a trusted cache in the Default group, or one that shares its group or nodes
with a runner whose cache is not trusted. It cannot see GitHub's settings or other releases on the
cluster, so check those yourself.

Each label's cache is meant for one repository, but only the runner group's repository list keeps
others from using the label. Nothing deletes old files: watch the node's disk, and clear the directory
when no job is running.

### Prepare new nodes

A new node starts to pull a runner's images when its first job arrives, and its cache is empty. With
`prepare: true`, the chart runs a DaemonSet named `errand-prepare-<label>` on that runner's nodes. It
tolerates every taint and uses the node's own network, so it starts while the node is still closed to
jobs. On DigitalOcean, the first job on new nodes started after 108 and 117 seconds, and after 171
without it.

- It pulls the runner's image and Docker's.
- It runs the `initContainers` in the runner's `pod`, for example one that fills `/cache` from a bucket.
  Each job runs them too. Let them take a lock and do nothing when the files are there.
- It needs a `pod.nodeSelector`, or its images would go to every node of the cluster.
- It then sleeps and asks for 10m of CPU and 16 MiB for each image.

## Security

**Never run a pull request from a fork on these runners.** They run under runc, in a pod with a
privileged container, which does not contain hostile code. An `if:` in the workflow that skips forks
does not help, because the author of the pull request can edit the workflow. GitHub's settings can:

| Setting | Where | Value |
|---|---|---|
| Runner group, repository access | organization **Settings > Actions > Runner groups** | **Selected repositories**, listing only those that need errand |
| Runner group, public repositories | same page | clear **Allow public repositories** |
| Private repository, fork pull requests | repository **Settings > Actions > General** | clear **Run workflows from fork pull requests** |
| Public repository, fork approval | repository **Settings > Actions > General** | **Require approval for all external contributors** |

Only the runner group keeps a public repository's forks out. Approval is weaker: once a maintainer
approves a run, the fork's code runs on the node. Use GitHub-hosted runners for public repositories.

`make doctor` reads these settings, except the list of selected repositories, and prints each one to
change. It says so when the token cannot read one: runner groups need an organization owner's token
with the `admin:org` scope, and repository settings need an administrator's with `repo`.

```bash
export GH_TOKEN="$(gh auth token)"
make doctor REPOS="my-org/app my-org/api" RUNNER_GROUP=errand
```

### Network policy

The chart installs a `NetworkPolicy`, `errand-runners`, that lets runner pods reach cluster DNS and the
public internet, GitHub and container registries included. It blocks private and link-local addresses,
which covers other pods, node metadata (`169.254.169.254`) and most Kubernetes API servers.

- **It is a second layer only.** A privileged pod can take over its node and bypass the policy, so it
  does not make fork pull requests safe.
- The cluster's CNI has to enforce network policies. Some ignore them without an error.
- If the Kubernetes API has a public address, or pods or Services use public ranges, add them to
  `networkPolicy.blockedCIDRs`.
- Jobs that need a private address, such as a registry or GitHub Enterprise Server, need a rule in
  `networkPolicy.egress`. So does cluster DNS that is not labeled `k8s-app: kube-dns` in `kube-system`.
- On DigitalOcean, that includes Spaces buckets in the machines' own region. DigitalOcean's DNS puts them on
  the second-to-last address of the VPC, such as `10.100.255.254` in `10.100.0.0/16`.
- It does not apply to runners with `hostNetwork: true`.

## Telemetry

One OpenTelemetry Collector reads the ARC controller and listeners, each node's kubelet and the
Kubernetes API, and sends metrics over OTLP. It sends no logs or traces, and no job names, branches,
pod names or environment variables. Every metric carries `service.name=errand`, `service.instance.id`
(the scale set, node or component it came from), `service.version`, `k8s.cluster.name` and `deployment.environment.name`.

These PromQL queries come from [`test/queries.txt`](test/queries.txt), and `make e2e` runs each one.
Widen `[5m]` to suit, for example `[28d]` for an objective. Backends name metrics slightly
differently when they translate OTLP.

| Signal | Question | Query |
|---|---|---|
| Latency | share of jobs that started within 60 s of assignment | `sum by (scale_set) (rate(gha_job_startup_duration_seconds_bucket{le=~"60(.0)?"}[5m])) / sum by (scale_set) (rate(gha_job_startup_duration_seconds_count[5m]))` |
| Latency | share of jobs that started within 5 min of assignment | `sum by (scale_set) (rate(gha_job_startup_duration_seconds_bucket{le=~"300(.0)?"}[5m])) / sum by (scale_set) (rate(gha_job_startup_duration_seconds_count[5m]))` |
| Latency | p90 run time in seconds | `histogram_quantile(0.9, sum by (scale_set, le) (rate(gha_job_execution_duration_seconds_bucket[5m])))` |
| Traffic | jobs finished per second | `sum by (scale_set, repository) (rate(gha_completed_jobs_total[5m]))` |
| Traffic | minutes used per hour | `sum by (scale_set, repository) (rate(gha_job_execution_duration_seconds_sum[5m])) * 60` |
| Errors | runners that failed to start (infrastructure) | `sum by (scale_set) (gha_controller_failed_ephemeral_runners)` |
| Errors | jobs that ended in failure (tests or infrastructure) | `sum by (scale_set) (rate(gha_completed_jobs_total{job_result="failed"}[5m]))` |
| Saturation | jobs waiting for a runner | `sum by (scale_set) (gha_assigned_jobs - gha_running_jobs)` |
| Saturation | runner pods waiting for a node | `sum by (scale_set) (errand_runner_pods{phase="pending"})` |
| Saturation | busy runners against the maximum | `sum by (scale_set) (gha_busy_runners) / sum by (scale_set) (gha_max_runners)` |
| Saturation | node CPU used, 0 to 1 | `sum by (node) (rate(node_cpu_usage_seconds_total[5m])) / sum by (node) (k8s_node_allocatable_cpu)` |
| Saturation | node memory used, 0 to 1 | `sum by (node) (node_memory_working_set_bytes) / sum by (node) (k8s_node_allocatable_memory_bytes)` |
| Availability | listeners up | `sum by (scale_set) (up{component="runner-scale-set-listener"})` |
| Availability | controller up | `sum(up{component="controller-manager"})` |

- **Queue time is not complete.** ARC starts its startup clock when a job is assigned to the scale
  set. Time spent in GitHub's queue before that, with the label full or the listener down, is missing.
- **The objective** is 95% of jobs started within 60 s and 99% within 5 min on warm nodes, over 28 days.
- **Watch for absence.** A dead cluster sends nothing, so the [alerts](#alerts) fire when `up` disappears.
- `cicd.worker.count`, by `cicd.worker.state`, follows the OpenTelemetry CI/CD conventions. ARC's
  other metrics keep their own names.

## Job report

ARC's metrics miss time in GitHub's queue, and their counters reset when a listener restarts.
[`scripts/report.py`](scripts/report.py) reads GitHub's own job records instead and prints one UTC day:
queue percentiles and the objective, infrastructure failures, and minutes by organization, repository
and label.

```bash
export GH_TOKEN="$(gh auth token)"
scripts/report.py my-org/my-repo --day 2026-10-31   # the default day is yesterday
```

- A job counts on the day it finished, and once for each time it ran. Skipped jobs are left out.
- Queue time runs from the job's creation to its start. A job canceled before it got a runner has no
  queue time, so it is counted under "never got a runner" instead.
- A failure is infrastructure when no step failed, or when "Set up job", "Set up runner" or
  "Initialize containers" did.
- With `PROMETHEUS_URL` set to a PromQL API, and `PROMETHEUS_AUTHORIZATION` if it needs a header, the
  report shows its minutes minus those of `gha_job_execution_duration_seconds_sum` for each `errand-` label.

The [`report`](.github/workflows/report.yaml) workflow runs it daily and writes to the run's summary,
which anyone can read, so list only public repositories there. Until the `PROMETHEUS_URL` variable is
set on this repository, it says that the minutes were not compared. The workflow's own token allows
1,000 API requests an hour, and the script waits when it runs out; a `REPORT_GH_TOKEN` secret raises that.

## Canary

A dead cluster cannot report itself, so two workflows watch it from GitHub:

- [`canary`](.github/workflows/canary.yaml) runs hourly, with one job per label that prints a line and
  runs a container.
- [`canary-check`](.github/workflows/canary-check.yaml) runs half an hour later on `ubuntu-latest`. It
  fails and names the label when a canary did not succeed within 10 minutes of being created, and
  when no canary ran for 2 hours. A stopped listener normally shows up within two hours; GitHub can
  start scheduled runs late.

**Run them from a private repository.** This one is public, and a runner group that is
[closed to forks](#security) does not serve public repositories. Copy both files into a private
repository that the group allows, then set a variable there:

```bash
gh variable set CANARY_LABELS --repo my-org/errand-canary --body '["errand-x64", "errand-x64-large"]'
```

Both workflows skip their jobs until it is set, and the first check after that can fail because no
canary has run yet. The labels need Docker (`containerMode: dind`). GitHub emails a failed scheduled
run to whoever last changed its cron line, so make sure that person reads it.

[`scripts/canary.py`](scripts/canary.py) works out availability from the same results. The objective
is 99% of canaries finished within 10 minutes, over 28 days:

```bash
export GH_TOKEN="$(gh auth token)"
scripts/canary.py availability my-org/errand-canary
```

It counts first attempts of scheduled runs only. It also prints how many of the hourly canaries ran,
because GitHub sometimes drops one and that hour is then in neither count.

## Alerts

[`alerts/errand.yaml`](alerts/errand.yaml) holds Prometheus alerting rules. Load it into whatever
evaluates rules on your metrics, outside the errand cluster, and set `repository` in the last rule to
the name of the repository that runs the canary. `make alerts` fires each rule on made-up data.

| Alert | Fires when | What to do |
|---|---|---|
| `ErrandJobsWaiting` | more than 10% of the jobs that started in the last hour waited over 5 minutes | Run `kubectl -n errand get pods`. If runner pods are `Pending`, describe one: it needs a node, or its limits do not fit. If none are, the label is full: raise `maxRunners` if the nodes have room. |
| `ErrandListenerDown` | a listener seen in the last day has been down or gone for 10 minutes | Run `kubectl -n errand get pods`. If the listener is missing or restarting, read `kubectl -n errand logs deploy/errand-controller`: a bad GitHub App key or runner group shows up there. If `kubectl` cannot connect, the cluster is down: restore it, and move urgent jobs to GitHub-hosted runners. |
| `ErrandCanaryMissedTwice` | a label had no successful canary for 2.5 hours, which is two in a row | Open the last canary run. If its job is queued, follow `ErrandListenerDown`. If it failed, read its log. If there is no run, enable the workflow. |

- `canary-check` reports two misses in a row under the same name, `ErrandCanaryMissedTwice`, without
  using any metrics. It is the one that still works when the metrics backend is down too.
- `ErrandJobsWaiting` uses ARC's clock, which misses [time in GitHub's queue](#telemetry).
- After you remove a label, the last two alerts fire for up to a day or so. Silence them.

## Usage

Run `make help` for the targets. `make tools` downloads the pinned helm, kubeconform and
helm-unittest into `bin/`; `make check` lints the chart and validates the rendered manifests
(ARC's CRDs included) with the CI values and every file in `examples/`, runs the unit tests in
`charts/errand/tests/` and `test/test_*.py`, and runs `make drift`,
which diffs one runner against upstream `gha-runner-scale-set` at the chart's appVersion.
It also lints and tests the `errand` program, which needs Go 1.21 or newer: Go downloads the version pinned in
`go.mod`. After a change to the types in `manifest.go`, run `make generate` to update the schema for editors.
CI runs the same thing, and `make e2e`, which needs Docker and kind and includes `make alerts`.
`make doctor` reports missing tools and GitHub settings that are [open to forks](#security), and how to
fix them.

## Releasing

Merging a change to `version` in `charts/errand/Chart.yaml` publishes it. The release workflow runs
the checks, pushes the chart to `oci://ghcr.io/autobutler-org/charts`, and creates the `vX.Y.Z` tag
and GitHub release, with the `errand` program for Linux and macOS and the manifest's JSON Schema.

Renovate raises the patch version with every image or ARC update, so merging its pull request ships
the update. **Do not let these wait:** GitHub stops sending jobs to a runner more than 63 days behind.
`make stale` runs daily and fails once the released runner is 30 days behind.

For an ARC update, also set `appVersion` to the new version and run `make drift`.
