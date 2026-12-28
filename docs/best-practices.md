# Best practices for large pipelines

This guide is for repositories where many pull requests, often written by agents, each have to pass a long list of
checks. It shows how to split and tune those checks so they finish sooner and cost less on Errand. Most of it helps on
GitHub's runners too.

Every number comes from the [load tests](benchmarks.md) of [Quark](https://github.com/autobutler-org/quark), a Go server
with a Flutter app. One full run is 17 to 19 jobs, and took over two hours of job time at the start. Two runs of the
same code have differed by 20%, so measure a change twice before you believe a small gain.

To move a pipeline, follow the [checklist](#checklist). The sections explain each step.

| What changed | Before | After | Measured in |
|---|---|---|---|
| Eleven fixes to tests and their setup | 106 min of jobs, and 16.1 min from start to finish, on GitHub's runners | 62 and 8.0 min | [round 15] |
| Caches on the machines' disks | 100 machine minutes a run | 81 with empty disks, 68 in the next run | [round 12] |
| 25 Flutter test files in one compile | 30 min in the app's three jobs | 18 and 23 min | [round 13] |
| Two jobs on each machine | 134 to 160 machine minutes a run | 105 to 114 | [round 7] |
| Three jobs on each machine | 50 and 60 machine minutes a run | 45 and 39 | [round 14] |
| Caches put on new machines before their first job | 50 machine minutes a run, and 13.2 min from start to finish | 35 and 10.1 min | [round 18] |
| Images and caches put there while the machine is still closed | 171 s until the first job on new machines | 108 to 119 s | [round 21], [round 25] |
| Flutter's last test compile kept on the machine | 186 s for the tests of a frontend job, in the median | 144 s | [round 22] |
| Code generators in the image | 1,048 s over ten jobs when the cache missed | 6 to 9 s | [round 8] |
| A copied test database, and cheaper coverage | 2,331 to 2,399 s of suite tests | 1,010 to 1,469 s | [round 10] |
| Images split by tool and matched to the job | 184 to 211 s to download | 19 to 23 s for backend jobs | [round 1] |
| Tools where the setup actions look | 694 s of Flutter setup over six jobs | 95 s | [round 2] |
| Faster CPUs, for 17% more an hour | 175 to 180 machine minutes a run | 137 to 148 | [round 4] |
| Two Flutter compilers in each job | | 7 to 38% less test time | [round 3] |

## 1. Find what limits each job

List the steps of one run, longest first:

```bash
REPO=my-org/my-repo RUN=123456789
gh api --paginate "repos/$REPO/actions/runs/$RUN/jobs?per_page=100" --jq '.jobs[] | .name as $job | .steps[]
  | select(.completed_at) | [((.completed_at | fromdate) - (.started_at | fromdate)), $job, .name] | @tsv' |
  sort -rn | head -40
```

Then find the limit of each long step:

| What you see | The limit | What to do |
|---|---|---|
| Minutes pass before the test step starts | setup | [Images](#6-build-small-images-that-match-the-jobs) and [caches](#7-make-caches-hit) |
| The test step runs for minutes before its first result | compiling | [One cache for each kind of build](#7-make-caches-hit) |
| One CPU is busy and the others are idle | a program that uses one core | [Run several side by side](#3-split-work-by-what-limits-it) |
| All CPUs are busy | CPU | Fewer jobs on the machine, or a faster CPU |
| The job ends with exit code 137, or loses its runner | memory | A higher limit, or fewer programs at once |
| The CPUs are idle and a database is busy | the disk | [Keep the data in memory](#2-fix-the-tests-first) |
| The CPUs are idle and nothing else is busy | waiting, for a timeout or another program | [Run the tests side by side](#3-split-work-by-what-limits-it) |
| One test takes most of the step | that test | [Fix it](#2-fix-the-tests-first) |
| The same job is much slower in one run than in the next | other jobs on the machine, or other customers on the same hardware | See what ran next to it. Read `st` in `top`, and run it again |

- **To see how many CPUs a command keeps busy**, put `time` in front of it and divide `user` plus `sys` by `real`.
  Services in containers are not counted. "Node CPU used" in the [README's queries](../README.md#telemetry) shows a
  whole machine.
- **Read the machine's own counters.** A provider's graphs can arrive minutes late, which made Quark's machines look
  idle while they were full. This prints the CPU seconds that each pod on a node has used so far:

  ```bash
  kubectl get --raw "/api/v1/nodes/$NODE/proxy/stats/summary" |
    jq -r '.pods[] | [.podRef.name, ([.containers[].cpu.usageCoreNanoSeconds // 0] | add / 1e9 | round)] | @tsv'
  ```

- **Test a change on one job first, then on a full run.** One job alone on a machine shows small gains quickly. They can
  disappear when the machine is full ([rounds 29 and 30]).
- **Shared CPUs have busy hours.** In the second run of [round 13] other customers took 9 to 16% of the CPU time of six
  machines, and 11 of the 12 jobs on those were slower than in the first run. Machines with CPUs of their own cost 50%
  more an hour at DigitalOcean, which is more than that run lost.

## 2. Fix the tests first

A faster test saves time on every machine, on laptops too. Some fixes in Quark:

| Problem | Fix | Effect |
|---|---|---|
| Every test ran 104 migrations in a new database | Migrate one database, and copy it for each test with `CREATE DATABASE ... TEMPLATE` | 876 to 520 s for the suite on GitHub's runners ([quark#5764]) |
| `-covermode=atomic` counts with counters that all CPUs share | `-covermode=set` | 876 to 714 s for the same suite ([quark#5766]) |
| `flutter test` compiled the whole app again for each of 987 test files | A script writes files that import about 25 test files each, and runs those | 1,732 to 817 s for the app's tests on GitHub's runners ([quark#5779]) |
| PostgreSQL waited for the disk | `--tmpfs /var/lib/postgresql` | 13% less in the PostgreSQL tests, 6 to 24% in the race tests ([round 3]) |
| The race detector slowed down 14 tests that work through very large inputs on one goroutine | `go test -race -short`. Those tests skip in short mode, and run in the other run | 144 to 79 s for the job with the slowest of them, alone on a machine ([quark#5833]) |
| Copying the test database was slow with many tests at once | `STRATEGY = FILE_COPY`, when PostgreSQL keeps its data in memory. On a disk it is slower | 401 to 145 ms a copy with 16 at once, and 3 to 9% off most backend jobs ([quark#5764]) |
| Six photo tests tried every size, format and effect under the race detector | Run one case of each under `-race`, and all of them in the other run | 147 to 17 s on a laptop ([quark#5808]) |

To find such tests, sort them by time (`go test -json`, `flutter test --reporter json`), then profile the slowest.

**A slow test can point at slow code.** Two tests that scroll through 2,000 photos took minutes, because the app built
every tile on the screen again in almost every frame. Now it does not, and scrolling is cheaper for its users too
([quark#5788]). A test that looks up 100,000 hashes showed a query that read the whole table where it could have used an
index ([quark#5805]).

## 3. Split work by what limits it

- **Run several programs that use one core in the same job.** Flutter compiles tests on one core. Two compilers took 7
  to 38% less time in every frontend group ([round 3]). With four, the app's jobs were killed, most likely for passing
  their 12 GiB of memory ([compilers]). Add one at a time until memory is the limit.
- **Split only the job that ends last.** Quark's backend suite took 19 to 20 minutes and decided the length of a run. In
  three jobs, the longest took 10 to 12 ([round 6]). After that other jobs ended last, and splitting it further would
  have changed nothing.
- **Split by measured time.** Keep the seconds of each package in a file and update it when they change.
- **Stop when the parts are about equal.** Dividing Quark's backend tests more evenly on paper gained nothing in four
  runs ([round 26]), and equal frontend jobs brought no clear gain either ([rounds 29 and 30]). The jobs next to it
  matter more: one race job took between 138 and 258 s with the same tests.
- **Split inside a package that is too large.** `internal/photos` alone took about 11 minutes of the two longest jobs
  ([round 5]). Its tests now take turns by name, and the other packages move as a whole.
- **Check that every test is in exactly one part.** Otherwise a new package is in none, and nothing says so.
- **A job is never shorter than its slowest test.** Fix that test before you add more jobs.
- **The same is true of its slowest package.** In [round 20] one package took 88 to 94% of the test step in each race
  job, because its tests ran one after another. Side by side (`t.Parallel()` in Go), the tests of two of these packages
  took 40 to 50% less time ([round 23]). The jobs only get shorter once the next package is faster too.
- **Do not start more programs than the machine has CPUs for.** Running a slow package's tests in up to four processes
  took a job from 142 to 85 s alone on a machine. With three jobs on each machine the run gained nothing, and tests with
  fixed time limits failed ([rounds 29 and 30]).
- **Tests that mostly wait gain on a busy machine too.** Quark's multi-instance tests took 172 s one after another. Two
  at a time, each with a database of its own, they took 94 and 106 s ([round 24]). More at once gains nothing when the
  longest test takes most of that time, and it opens more connections than PostgreSQL allows.
- **Tests can run side by side when they share nothing**, such as environment variables, a folder, a name in a database
  or a variable of the package. Repeat them under the race detector, with 8 and with 16 at once. One of Quark's races
  only showed with 16.

## 4. Choose how many jobs

Every job pays for its setup again. In [round 10] that was about 80 seconds a job, 22 to 24 minutes for all 17.

```text
time until all parts are done = setup + tests / jobs
machine time                  = setup * jobs + tests
```

Quark's race tests take about 47 minutes in all. With 80 seconds of setup:

| Jobs | Time until all are done | Job time |
|---|---|---|
| 1 | 48.6 min | 49 min |
| 3 | 17.1 min | 51 min |
| 5 | 10.8 min | 54 min |
| 10 | 6.1 min | 61 min |
| 20 | 3.7 min | 74 min |

Shorten the setup before you add jobs. [Caches on the disks](#7-make-caches-hit) brought it down to 36 seconds a job
([round 12]). Stop when another job ends last.

Choose a number that fills the machines. With three jobs on each, Quark's 19 jobs need a seventh machine for the last
one ([round 17]).

## 5. Put small jobs on the same machine

Quark's jobs had a machine each until [round 7]. Two jobs on a machine took about a quarter less machine time, and three
took another quarter less in [round 14]. A run took about as long each time, on seven machines where there had been 15.

`requests` decide how many jobs fit on a machine. `limits` decide what a job may use while its neighbors are idle.

```yaml
runners:
  - label: x64-frontend                          # about 500 s of CPU time a job
    resources:
      requests: { cpu: 4000m, memory: 5000Mi }
      limits: { cpu: 8, memory: 9Gi }            # a job may use every CPU its neighbors leave idle
  - label: x64-backend                           # about 340 s
    resources:
      requests: { cpu: 2600m, memory: 2800Mi }   # fits next to one frontend job on 8 CPUs and 16 GB
      limits: { cpu: 8, memory: 7Gi }
```

- **Start with two jobs on a machine, and add one while its CPUs are idle.**
- **Request CPUs in proportion to the CPU time a job needs.** With equal requests, two heavy jobs met on one machine
  while another had only jobs that wait. With requests that follow the CPU time, each machine got one frontend and one
  backend job, and runs were 9 to 15% shorter ([round 28]). Leave out what the system's own pods need.
- **Do not starve the small jobs.** With 0.4 CPUs a job that mostly waits took 45 s longer. Quark's get 0.8
  ([round 28]).
- **Request the memory a job was measured to need.** Jobs can take turns on a CPU, but not in memory. Quark's frontend
  jobs request 5,000 MiB, so at most two of them share a machine, with one backend job next to them. The most that a
  machine used was 10.4 of 15.6 GiB ([round 14]).
- **Count the containers a job starts.** In 0.3.0 and newer a job's database uses the job's own share of the CPUs and
  counts towards its memory limit, so measure both together. Before, containers were outside all limits, and one job's
  database could slow down its neighbors ([round 19]).
- **A few sizes are enough.** Quark uses one for backend jobs, one for frontend jobs, one for small jobs, and one that
  takes a whole machine.
- **Watch the longest job.** All jobs added up took 134 to 160 minutes with a machine each, and 169 to 175 with two on a
  machine ([round 7]). With three the sum stayed the same ([round 14]). Once the longest job gets slower, another job on
  each machine still saves money, but the run takes longer.

## 6. Build small images that match the jobs

- **Make one image for each kind of job, with one zstd layer for each tool.** One 3,393 MB image in a single gzip layer
  took over three minutes to download. The backend image has 531 MB and takes about 20 seconds ([round 1]).
- **Leave out what the jobs do not use.** Without the Android tools the frontend image went from 2,934 to 1,186 MB
  ([round 11]).
- **Put Go, Node and Flutter where the setup actions look**, in `/opt/hostedtoolcache`. Otherwise the actions download
  what the image already has: 694 s of Flutter setup over six jobs, against 95 s ([round 2]).
- **Install `zstd`.** Without it, `actions/cache` cannot read what a GitHub-hosted runner saved. The cache misses, and
  no error says why ([round 2]).
- **Put code generators in the image too**, and use them when their version is the one the repository asks for. `sqlc`
  took 1,048 s over ten jobs when the cache missed, 37 s when it hit, and 6 to 9 s from the image ([round 8]).
- **Compare your image with GitHub's.** Flutter builds a library for Quark that is written in Go. The image had no Go,
  so every app job failed ([round 9]). Try all jobs on a branch before you move them.

## 7. Make caches hit

**Keep caches on the machines' disks.** The chart's [`cache` option](../README.md#node-local-cache), in 0.3.0 and newer,
gives each machine a directory that all its jobs share. Nothing is packed or sent. Setup took 10 to 13 minutes for all
17 jobs, against 25 to 28 with GitHub's cache ([round 12]).

```yaml
env:
  GOCACHE: /cache/go-build
  GOMODCACHE: /cache/go-mod
  PUB_CACHE: /cache/pub
  GOFLAGS: -count=1   # see below
```

- **Run every test anyway.** Go keeps test results in `GOCACHE` too. It does not run a package's tests again if they
  passed on that machine and nothing it knows about has changed, and it does not know about the database. `-count=1`
  turns that off.
- **Check that a tool expects other jobs in its folder.** Go does. Dart's `pub` fails when two jobs fetch the same
  package from git at the same moment ([round 16]). A lock around that step avoids it:
  `flock /cache/pub.lock flutter pub get`.
- **A machine only has what its own jobs left there.** Two suite jobs took 125 and 169 s on machines that had run one
  before, and 302 and 338 s on a machine that had not ([round 14]).
- **A change of dependencies empties a cache that is kept for each set of them.** The app's first test started after 62
  s where a machine had the output of Flutter's build hooks for the current packages, and after 205 to 287 s where it
  had only older ones ([round 15]).
- **A new machine starts with nothing.** A run on seven new machines took 17.0 minutes, and the next two on the same
  machines 9.4 and 10.6 ([round 14]).
- **Fill new machines before their first job.** An archive of what earlier runs left behind takes 14 to 30 s to download
  and unpack, for 7.9 GB, and a run on new machines ended three minutes sooner ([round 18]). Do it in one of the
  runner's `initContainers`, under a lock, and use a complete copy or none. [`cache.yaml`](../examples/cache.yaml) shows
  where the cache is. The chart cannot make the archives yet ([#50]).
- **Do it while the machine is still closed.** A new machine takes no jobs for about a minute. With
  [`prepare: true`](../README.md#prepare-new-nodes) on a runner, in version 0.3.0 and newer, the chart uses that time to
  pull the runner's images and run its `initContainers`. The first job then started 54 to 63 s sooner ([round 20],
  [round 25]).
- **Make new archives every day.** Machines filled with older ones, which had no Flutter compile, took 66 and 69 minutes
  for tests that take 50 to 54 on machines in use ([round 25]). With new archives they took 50 and 62 ([round 27]).
- **Keep the last compile of `flutter test`.** It is in `build/test_cache`, 31 to 104 MB for each kind of job. A small
  test took 11 s with it and 53 s without ([round 22]). It names every source by its full path, so it only helps in a
  checkout at the same place.
- **Every job on a label can change what the next one reads.** Give jobs that build releases a label and machines of
  their own, as the [README](../README.md#node-local-cache) describes.

What stays in GitHub's cache:

- **Check that entries survive.** GitHub keeps
  [10 GB for each repository](https://docs.github.com/en/actions/reference/workflows-and-actions/dependency-caching#usage-limits-and-eviction-policy)
  and deletes entries beyond that. Quark needs more, and lost its Go cache within 23 minutes ([round 2]). In [round 11]
  three jobs of one run saved the same entry, because it had been deleted again each time.

  ```bash
  gh api "repos/$REPO/actions/cache/usage" --jq '.active_caches_size_in_bytes / 1e9'
  ```

- **Use one key for each kind of build.** Go keeps a separate build for the race detector. All of Quark's backend jobs
  shared one key, and the first to finish saved its own build. The race jobs then compiled for 205 to 400 seconds before
  their slowest package could start, against 14 to 24 with the right cache ([round 10]).
- **Save on `main` only.** What a pull request saves can only be read by that pull request, and it pushes out entries
  that everyone needs. Saving also takes time, up to 131 s a job ([round 2]).

With either:

- **Keep results, not only downloads.** Before the first test, Flutter compiles libraries that Quark's app needs. With
  those 32 MB cached, the first test starts after 46 s, where it took 148 to 151 s ([quark#5776]). `npm ci` took 31 s
  with every package on disk, because one package compiles itself ([larder]).
- **Do not expect a package mirror to make jobs faster.** [Larder](https://github.com/autobutler-org/larder) made none
  of Quark's jobs noticeably faster ([larder]). It is there to control which versions come in.

## 8. Size the pool for the busiest hour

Quark's agents start about 220 test runs a day, and up to 32 in an hour. This is what the same runs would need on
Errand, calculated from their real start times and the jobs of [round 23] and [round 24] ([a day of agents]):

| Machines at most | Cost a day | Median run | 9 of 10 runs end within |
|---|---|---|---|
| 4 | $11 | 12 min | 37 min |
| 5 | $14 | 9 min | 21 min |
| 6 | $16 | 7 min | 14 min |
| 8 | $21 | 6 min | 10 min |
| 10 | $24 | 5 min | 9 min |
| 12 | $27 | 5 min | 8 min |
| 30 | $35 | 5 min | 7 min |

- **Make the jobs faster before you add machines.** With the jobs of [round 10], the same days needed 20 machines and
  $51 a day, and the median run took 19 minutes.
- **Leave room at the top.** A pool that is a little too small falls behind when many runs start together. One that is
  larger than needed costs little, because machines without work stop after ten minutes.
- **Start with runs an hour * machine minutes a run / 60.** That is the least number of machines that keeps up. [#64] is
  about calculating the table above for any repository.
- **Agents keep the pool warm.** In the calculation, five machines that always run changed no time and cost $7 more a
  day. They help a repository with a few runs a day: on machines that were running already, 15 of 21 jobs began within
  15 seconds, and when some had to start, half of the jobs waited over two minutes ([round 8]).
- **Avoid a first job that everything waits for.** With no machine running, Quark's first job waited 213 s for one. The
  17 jobs behind it then waited 125 to 188 s for theirs ([round 11]).
- **Run jobs that only decide or sum up where a runner is always ready.** On Errand such a job waits about 60 s when it
  starts because another one ended, a bug in ARC ([#63]). On GitHub's runners it waits 6 to 18 s. With that, Quark's
  runs ended 10 seconds after their last real job, against 98 and 108 before ([round 12]).
- **Compare CPUs by the cost of a run.** AMD machines cost 17% more an hour than the regular ones and needed about a
  fifth less machine time ([round 4]).

## 9. Run only the checks a change needs

Agents push often and wait for the result. A check that a change does not need takes a machine from another change and
time from the agent. The numbers are from Quark's test runs over two days ([a day of agents]).

- **Skip what a change cannot break.** Of 305 runs that passed, 41% needed both the backend's and the frontend's tests,
  43% only the frontend's, 9% only the backend's, and 7% neither. A run took 89 minutes of job time on average, and a
  full one takes 131.
- **Choosing single tests by their imports saves less than it seems.** For Quark it would leave out about a quarter of
  the backend's test time and a fifth of the frontend's ([what a change can affect]).
- **List every file a test reads, and run everything on `main`.** Some of Quark's Go tests read a font, a route file and
  example books of the app. If the filter leaves one out, a change that breaks them merges.
- **Cancel runs that a newer push replaced.** That was one in six pull request runs, after 11 minutes in the median.

  ```yaml
  concurrency:
    group: ${{ github.workflow }}-${{ github.event.pull_request.number || github.run_id }}
    cancel-in-progress: ${{ github.event_name == 'pull_request' }}
  ```

- **Require one job that sums up the others.** Its name stays the same when you split a job again. Let it fail when the
  job that picks the tests failed, because GitHub counts a skipped check as passed.

  ```yaml
  test-backend:
    needs: [changes, test-backend-suite]
    if: ${{ !cancelled() }}
    runs-on: ubuntu-latest
    steps:
      - run: |
          [[ "${{ needs.changes.result }}" == success ]]
          [[ "${{ needs.test-backend-suite.result }}" =~ ^(success|skipped)$ ]]
  ```

- **Let an agent repeat one part on its own machine**, with the command that CI runs. In Quark that is
  `make test/unit/backend/race TOTAL_SHARDS=5 SHARD_INDEX=1`.

## 10. Make tests ready for another machine

Moving to machines with more or slower CPUs finds tests that only passed by luck. These failed in Quark:

| What failed | Why | What to do |
|---|---|---|
| PostgreSQL ran out of lock space | 8 CPUs run twice as many test packages at once as 4 | Raise `max_locks_per_transaction` ([round 4]) |
| Tests with short time limits | Slower cores, or a busy neighbor | Count the work the test does, such as its database statements, and keep a time limit only to stop a hang ([round 0], [quark#5804]) |
| A test that wants one message for three events within 250 ms | The machine needed longer for the three | Test the window on a clock that stands still while the test works, such as Go's `testing/synctest` ([quark#5810]) |
| Tests that expect "just now", when 25 test files share a process | The file took the time when it was loaded, and its tests ran more than a minute later | Take the time inside each test. To find them all, run the suite once with a minute's wait before every test ([quark#5797]) |
| A test that counted leftovers in a shared database | Another package used the database at the same moment | Give the test a database of its own ([round 10]) |
| A test that a name does not appear in random bytes | Now and then they spell it by chance | Use a name they cannot spell, such as one with letters that hex does not have ([round 8]) |
| A limit on heap memory | A busy machine collects garbage later | Count the bytes that the code allocates ([round 8]) |
| Every test of a job, before it began | The site with the test files timed out five times | Cache them, and retry ([round 7]) |
| Nothing, but no job started | Machines that fill their caches from a DigitalOcean bucket waited for a private address, which the chart's network policy blocks | [Allow the address](../README.md#network-policy), and give every download a time limit ([round 16]) |
| Nothing, but one checkout in 80 took three to seven minutes | The same 44 MB usually arrive in 4 s. It happens on GitHub's runners too | Set `GIT_HTTP_LOW_SPEED_LIMIT: 1000000` and `GIT_HTTP_LOW_SPEED_TIME: 20`. Git then gives up below 1 MB/s, and the checkout tries again. The second connection brought in 2 s what the first had not in 20. A limit of 1000 did not help ([quark#5781]) |

**Run the tests once with an empty home folder, and look at what they leave in it.** On a CI machine nobody notices when
a test uses the home folder. On a laptop, where agents run the same tests, it is somebody's data. Quark's chat tests
deleted the chat attachments of the Quark installed there, and an album test filled whatever database the environment
named ([quark#5812]).

**Look for tests that skip themselves.** Some of Quark's tests skip when `restic`, `zbarimg` or `exiftool` is missing,
and a job without them still passes ([quark#5768]). Compare the number of skipped tests before and after the move.

## 11. Leave some jobs on GitHub's runners

- **Jobs that need hardware Errand does not offer.** Quark's Android emulator test needs `/dev/kvm` ([round 0]).
- **macOS and Windows.**
- **Pull requests from forks.** A job can take over its machine, see [Security](../README.md#security).
- **Public repositories, if cost is the reason to move.** Standard runners are free for them.

## 12. Count the cost of a run that passed

Add up what a day costs, with canceled and failed runs, idle machines, and the machine for Errand's own pods. Divide it
by the runs that passed. For Quark's two days ([a day of agents]):

| | Errand, up to 12 machines | GitHub's 4-CPU runners, private repository |
|---|---|---|
| A day | $29 | $122 |
| Each run that passed | $0.17 | $0.70 |

Both columns use today's faster tests. With the tests of those two days, GitHub's side was $246 a day.

- **One run alone costs almost twice as much as its jobs.** Its machines have to start, and they stay for ten minutes
  after the last job. In [round 11] machines existed for 179 minutes, and 106 of those had a job.
- **For a public repository GitHub's side is $0.** Then Errand has to win on time, or run what GitHub cannot.

## What Quark does not do

Quark's load test branch follows this guide, and most of its fixes are in `main`. That differs in three places:

- **Its tests run on GitHub's runners**, which are free for a public repository.
- **All backend jobs share one Go cache, and pull requests save it too.** One for each kind of build would not fit in
  the 10 GB that GitHub keeps. [#50] plans caches next to the machines.
- **The backend suite is one job.** The fixes in [section 2](#2-fix-the-tests-first) come first, because a shorter suite
  may not need three.

## Checklist

Work through it from the top. Change one thing at a time, run it twice, and write down the machine time, the time from
start to finish, the cost and every failure, as in [benchmarks.md](benchmarks.md).

Compare the old and the new version on the same machines, one after the other. Two machines of the same size are not
equally fast when their CPUs are shared with other customers. The same code took 25 minutes of machine time in one hour
and 32 in the next ([round 26]).

- [ ] List the steps of three normal runs with the command in [section 1](#1-find-what-limits-each-job). Note the time
      from start to finish, the job that ends last, and the longest setup step.
- [ ] Choose the jobs to move. Leave the ones in [section 11](#11-leave-some-jobs-on-githubs-runners).
- [ ] Try all of them on a branch, with `runs-on: errand-<label>`. Compare the number of tests that ran and that skipped
      with GitHub's runners.
- [ ] Fix the failures that come from the machine, with the table in
      [section 10](#10-make-tests-ready-for-another-machine).
- [ ] Run the tests once with an empty home folder, and fix those that leave something in it.
- [ ] Sort the tests by time and fix the slowest five. Let the longest package run its tests side by side.
- [ ] Build an image for each kind of job. The setup steps should take seconds and download nothing that is in it.
- [ ] Keep caches on the machines' disks, and make sure that every test still runs. For what stays in GitHub's cache,
      read the usage, use one key for each kind of build, and save on `main` only.
- [ ] Note the most memory and the CPUs that each job uses. Set `requests` so that two jobs share a machine, then three.
- [ ] Split the job that ends last, until another one does.
- [ ] Move jobs that only decide or sum up to a runner that is always ready.
- [ ] Add path filters, cancel replaced runs, and require one job that sums up the others.
- [ ] Set the size of the pool for the busiest hour, and check the provider's limit on machines first.
- [ ] Compare the cost of a run that passed, before and after.

[#50]: https://github.com/autobutler-org/errand/issues/50
[#63]: https://github.com/autobutler-org/errand/issues/63
[#64]: https://github.com/autobutler-org/errand/issues/64
[a day of agents]: benchmarks.md#a-day-of-agents
[compilers]: benchmarks.md#several-flutter-compilers-in-one-job
[larder]: benchmarks.md#packages-through-larder
[quark#5764]: https://github.com/autobutler-org/quark/pull/5764
[quark#5766]: https://github.com/autobutler-org/quark/pull/5766
[quark#5768]: https://github.com/autobutler-org/quark/issues/5768
[quark#5776]: https://github.com/autobutler-org/quark/pull/5776
[quark#5779]: https://github.com/autobutler-org/quark/pull/5779
[quark#5781]: https://github.com/autobutler-org/quark/issues/5781
[quark#5788]: https://github.com/autobutler-org/quark/pull/5788
[quark#5797]: https://github.com/autobutler-org/quark/issues/5797
[quark#5804]: https://github.com/autobutler-org/quark/pull/5804
[quark#5805]: https://github.com/autobutler-org/quark/issues/5805
[quark#5808]: https://github.com/autobutler-org/quark/pull/5808
[quark#5810]: https://github.com/autobutler-org/quark/issues/5810
[quark#5812]: https://github.com/autobutler-org/quark/issues/5812
[quark#5833]: https://github.com/autobutler-org/quark/pull/5833
[round 0]: benchmarks.md#round-0-errand-before-any-tuning
[round 1]: benchmarks.md#round-1-split-images
[round 2]: benchmarks.md#round-2-tools-where-the-setup-actions-look
[round 3]: benchmarks.md#round-3-two-flutter-compilers-and-postgresql-in-memory
[round 4]: benchmarks.md#round-4-amd-machines
[round 5]: benchmarks.md#round-5-the-current-tests
[round 6]: benchmarks.md#round-6-the-backend-suite-in-three-jobs
[round 7]: benchmarks.md#round-7-two-jobs-on-one-machine
[round 8]: benchmarks.md#round-8-sqlc-and-swag-from-the-image
[round 9]: benchmarks.md#round-9-less-setup-before-the-tests
[round 10]: benchmarks.md#round-10-copied-test-databases-and-coverage-without-atomic-counters
[round 11]: benchmarks.md#round-11-smaller-images-and-no-go-setup-in-the-frontend-jobs
[round 12]: benchmarks.md#round-12-caches-on-the-machines-disks-and-small-jobs-on-githubs-runners
[round 13]: benchmarks.md#round-13-25-flutter-test-files-in-one-compile
[round 14]: benchmarks.md#round-14-three-jobs-on-one-machine
[round 15]: benchmarks.md#round-15-todays-quark-with-every-open-fix
[round 16]: benchmarks.md#round-16-the-first-tries-at-filling-new-machines
[round 17]: benchmarks.md#round-17-tests-divided-more-evenly
[round 18]: benchmarks.md#round-18-new-machines-start-with-full-caches
[round 19]: benchmarks.md#round-19-databases-inside-their-jobs-limits
[round 20]: benchmarks.md#round-20-jobs-spread-over-the-machines
[round 21]: benchmarks.md#round-21-machines-prepared-while-they-are-closed
[round 22]: benchmarks.md#round-22-flutters-last-compile-stays-on-the-machine
[round 23]: benchmarks.md#round-23-four-packages-run-their-tests-side-by-side
[round 24]: benchmarks.md#round-24-tests-that-wait-run-two-at-a-time
[round 25]: benchmarks.md#round-25-the-chart-prepares-new-machines
[round 26]: benchmarks.md#round-26-jobs-that-should-be-equally-long
[round 27]: benchmarks.md#round-27-fresh-caches-on-new-machines
[round 28]: benchmarks.md#round-28-one-frontend-and-one-backend-job-on-each-machine
[rounds 29 and 30]: benchmarks.md#rounds-29-and-30-equal-frontend-jobs-and-slow-packages-in-several-processes
[what a change can affect]: benchmarks.md#what-a-change-can-affect
