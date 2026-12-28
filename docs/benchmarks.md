# Load test results

Each round runs [Quark](https://github.com/autobutler-org/quark)'s test suite on Errand and changes one thing. The
numbers for GitHub are medians of seven earlier runs of the same jobs on `ubuntu-latest` for public repositories, which
has 4 CPUs and 16 GB. Times are UTC. The discussion, and a list of every job that was stopped early, are in
[#27](https://github.com/autobutler-org/errand/issues/27).

## Setup for every round

| | |
|---|---|
| Cluster | DigitalOcean Kubernetes 1.36.6, `nyc3` |
| Machines | `s-8vcpu-16gb` (8 shared CPUs, 16 GB), $0.143 an hour, 0 to 18 of them, one job on each. AMD from round 4 |
| Runner limits | 8 CPUs, 12 GiB |
| Errand | chart 0.2.0, ARC 0.15.1 |
| Image | `quark/ci-full:latest`, 3,393 MB, one gzip layer, unless the round says otherwise |

## Round 0: Errand before any tuning

2026-12-27, 07:24 to 08:42. Commit `72c0152c2` of Quark. Ten runs started together. Six were canceled at 08:06, before
any of their tests started, to free machines. The other four finished:
[1](https://github.com/autobutler-org/quark/actions/runs/52074775275),
[2](https://github.com/autobutler-org/quark/actions/runs/52074775309),
[3](https://github.com/autobutler-org/quark/actions/runs/52074775343),
[4](https://github.com/autobutler-org/quark/actions/runs/52074775425).

The branch raised the jobs' time limits, fixed a step that assumed Microsoft's package feed, and left out the Android
emulator test, which needs `/dev/kvm`. An earlier trial had saved a Go cache that these runs could read.

| Job | Errand | GitHub | Errand / GitHub | Passed |
|---|---|---|---|---|
| api-chaos | 107 s | 78 s | 1.4 | 4 of 4 |
| power-cut | 344 s | 173 s | 2.0 | 4 of 4 |
| test-multiinstance | 277 s | 222 s | 1.2 | 4 of 4 |
| test-postgres | 855 s | 462 s | 1.9 | 4 of 4 |
| test-backend-suite | 1,912 s | 1,106 s | 1.7 | 2 of 4 |
| test-backend-race 1/5 | 874 s | 459 s | 1.9 | 4 of 4 |
| test-backend-race 2/5 | 804 s | 338 s | 2.4 | 4 of 4 |
| test-backend-race 3/5 | 1,188 s | 538 s | 2.2 | 4 of 4 |
| test-backend-race 4/5 | | 361 s | | 0 of 4 |
| test-backend-race 5/5 | 594 s | 345 s | 1.7 | 3 of 4 |
| test-frontend, app 1/3 | 1,206 s | 909 s | 1.3 | 4 of 4 |
| test-frontend, app 2/3 | 1,144 s | 1,007 s | 1.1 | 4 of 4 |
| test-frontend, app 3/3 | 1,086 s | 837 s | 1.3 | 4 of 4 |
| test-frontend, other packages | 537 s | 292 s | 1.8 | 4 of 4 |
| test-frontend, quark_widgets 1/2 | 644 s | 479 s | 1.3 | 4 of 4 |
| test-frontend, quark_widgets 2/2 | 679 s | 457 s | 1.5 | 4 of 4 |

Times are medians of the jobs that passed.

- **Machine time:** 211 to 224 minutes a run, against about 135 on GitHub without the emulator test.
- **Cost:** about $0.52 a run for the minutes jobs ran. The same jobs would cost about $1.62 on GitHub's 4-CPU runners
  for private repositories, at $0.012 a minute. They are free for public ones. Errand's figure leaves out starting, idle
  and system machines.
- **Waiting:** a median of 14 minutes and at most 43, with 18 machines for four to ten runs.
- **Starting from zero:** 6 min 9 s in the first trial, of which 3 min 7 s was the image download.
- **CPU:** 43% of the cluster in use on average over 30 minutes.
- **Failures:** PostgreSQL ran out of lock space because 8 CPUs run twice as many test packages at once as GitHub's 4
  ([quark#5685](https://github.com/autobutler-org/quark/issues/5685)), and tests with short time limits failed on the
  slower cores ([quark#5690](https://github.com/autobutler-org/quark/pull/5690)).

## Round 1: split images

2026-12-27, 09:44 to 10:59. The tests of round 0, with each job on the image for its side of Quark: `ci-backend` or
`ci-frontend`, one zstd layer for each tool. Two runs, one after the other, both on new machines:
[A](https://github.com/autobutler-org/quark/actions/runs/52089936796), with no caches because GitHub had dropped the
ones round 0 used, and [B](https://github.com/autobutler-org/quark/actions/runs/52094803800), with the caches A saved. B
is the one to compare with round 0. An earlier attempt was canceled at 09:44, before any job started, because the
backend image set `GOBIN` to a directory jobs cannot write.

| Image | Size | Download on a new machine |
|---|---|---|
| Old `ci-full` | 3,393 MB | 3 min 4 s to 3 min 31 s |
| New `ci-frontend`, with Android | 2,934 MB | 1 min 13 s to 1 min 25 s |
| New `ci-backend` | 531 MB | 19 to 23 s |

**The download is no longer the longest part of the wait.** Medians for jobs that needed a new machine:

| | A, backend | A, frontend | B, backend | B, frontend |
|---|---|---|---|---|
| Until the machine is ready | 107 s | 108 s | 155 s | 155 s |
| Images and containers | 36 s | 91 s | 41 s | 106 s |
| Runner takes the job | 3 s | 3 s | 3 s | 3 s |

**The jobs are not faster.** Nothing in this round changed what runs inside them.

| Job | Round 0 | A, no caches | B |
|---|---|---|---|
| api-chaos | 107 s | 404 s | 111 s |
| power-cut | 344 s | 427 s | 402 s |
| test-multiinstance | 277 s | 572 s | 296 s |
| test-postgres | 855 s | 948 s | 905 s |
| test-backend-suite | 1,912 s | 2,200 s | 1,610 s, failed |
| test-backend-race 1/5 | 874 s | 1,272 s | 905 s |
| test-backend-race 2/5 | 804 s | 1,108 s | 879 s |
| test-backend-race 3/5 | 1,188 s | 1,437 s | 1,258 s |
| test-backend-race 4/5 |  | 792 s, failed | 788 s, failed |
| test-backend-race 5/5 | 594 s | 741 s | 708 s |
| test-frontend, app 1/3 | 1,206 s | 1,444 s | 1,192 s |
| test-frontend, app 2/3 | 1,144 s | 1,378 s | 1,258 s |
| test-frontend, app 3/3 | 1,086 s | 1,222 s | 1,193 s |
| test-frontend, other packages | 537 s | 808 s | 586 s |
| test-frontend, quark_widgets 1/2 | 644 s | 835 s | 757 s |
| test-frontend, quark_widgets 2/2 | 679 s | 863 s | 728 s |

- **Machine time:** 275 minutes for A and 227 for B, against 211 to 224 in round 0.
- **Start to finish:** 42 minutes for A and 32 for B. Round 0 had four to ten runs sharing the machines, so its 44 to 77
  minutes are not comparable.
- **Cold caches cost 48 machine minutes.** Jobs built `sqlc` themselves (about 110 s each) and spent 80 to 337 s saving
  a Go cache. Every Go job tried to save the same one.
- **Setup is still slow with caches.** Restoring 891 MB of Go cache takes about 65 s, and Flutter and Node take about
  175 s, because the setup actions download what the image already has. Round 2 is about this.
- **Failures:** the HEIC time limit in race 4/5 in both runs, fixed since in
  [quark#5690](https://github.com/autobutler-org/quark/pull/5690), and PostgreSQL's lock space in B
  ([quark#5685](https://github.com/autobutler-org/quark/issues/5685)). Both were in round 0 too.

## Round 2: tools where the setup actions look

2026-12-27, 11:01 to 12:07. The tests of round 1, on the images of
[quark#5692](https://github.com/autobutler-org/quark/pull/5692): Go, Node and Flutter are in `/opt/hostedtoolcache`, and
the images have `zstd`, which `actions/cache` needs to read what a GitHub-hosted runner saved.
[A](https://github.com/autobutler-org/quark/actions/runs/52098643088) started with no Go cache and
[B](https://github.com/autobutler-org/quark/actions/runs/52101986175) right after it.

Seconds for the whole run, added up over its jobs:

| Step | Round 0 | Round 1 B | Round 2 A | Round 2 B |
|---|---|---|---|---|
| Setup Flutter, 6 jobs | 394 | 694 | 95 | 95 |
| Setup Go, 16 jobs | 890 | 1,086 | 94, no cache | 290, cache in 9 jobs |
| Setup Node with `npm ci`, 6 jobs | 378 | 376 | 308 | 317 |
| Fetch RAW samples, 7 jobs | 246 | 248 | 247 | 75 |

| Job | Round 1 B | A | B |
|---|---|---|---|
| api-chaos | 111 s | 249 s | 141 s |
| power-cut | 402 s | 328 s | 316 s |
| test-backend-race 1/5 | 905 s | 1,102 s | 847 s |
| test-backend-race 2/5 | 879 s | 941 s | 823 s |
| test-backend-race 3/5 | 1,258 s | 1,212 s | 1,073 s |
| test-backend-race 4/5 | 788 s, failed | 744 s, failed | 620 s, failed |
| test-backend-race 5/5 | 708 s | 738 s | 657 s |
| test-backend-suite | 1,610 s, failed | 1,461 s, failed | 1,881 s |
| test-multiinstance | 296 s | 477 s | 272 s |
| test-postgres | 905 s | 869 s | 808 s |
| test-frontend, app 1/3 | 1,192 s | 1,107 s | 1,053 s |
| test-frontend, app 2/3 | 1,258 s | 1,111 s | 1,005 s |
| test-frontend, app 3/3 | 1,193 s | 997 s | 1,034 s |
| test-frontend, other packages | 586 s | 566 s | 486 s |
| test-frontend, quark_widgets 1/2 | 757 s | 578 s | 564 s |
| test-frontend, quark_widgets 2/2 | 728 s | 556 s | 702 s |

- **Machine time:** 218 minutes for A and 205 for B, against 227 for round 1 with caches and 275 without.
- **Start to finish:** 29 minutes for A, whose longest job failed early, and 35 for B.
- **GitHub's cache lost the Go cache in 23 minutes.** A saved it at 11:08 and B's first jobs did not find it at 11:31.
  Quark is at GitHub's 10 GB limit, so new entries push each other out. Seven of B's 16 Go jobs started without it. In
  the frontend jobs, generating code then took about 95 s instead of 23 s. A cache in the cluster would not have this
  limit.
- **Saving is mostly wasted.** All the Go jobs use one key. In A each packed its cache at the end, up to 131 s, and one
  could store it. Whichever job is first also decides what the others get.
- **What is left in setup** is `npm ci`, about 47 s in each frontend job, and PostgreSQL's client from apt, about 23 s
  in each of 7 jobs.
- **Failures:** the HEIC time limit in race 4/5 again, and in A a 10 second limit in
  `TestCloneManyOverlappingStrokesStayLinearAndBounded` (both are in
  [quark#5685](https://github.com/autobutler-org/quark/issues/5685) or fixed on `main`).

## Round 3: two Flutter compilers, and PostgreSQL in memory

2026-12-27, 12:08 to 12:57. One change for each side, since no job runs both. Frontend jobs run two compilers
(`FRONTEND_TEST_PARTS=2` and `FRONTEND_SUITE_JOBS=2`). Backend jobs start PostgreSQL with `--tmpfs /var/lib/postgresql`,
so it does not wait for the machine's disk. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52106221852)
and [B](https://github.com/autobutler-org/quark/actions/runs/52109235248).

Times are for the test step alone. It ends early in a job that failed.

| Job | Round 2 B | A | B |
|---|---|---|---|
| api-chaos | 101 s | 115 s | 102 s |
| power-cut | 296 s | 306 s | 286 s |
| test-backend-race 1/5 | 754 s | 643 s | 651 s |
| test-backend-race 2/5 | 743 s | 648 s | 566 s |
| test-backend-race 3/5 | 1,000 s | 918 s | 936 s |
| test-backend-race 4/5 | 556 s, failed | 560 s, failed | 490 s, failed |
| test-backend-race 5/5 | 571 s | 447 s | 474 s |
| test-backend-suite | 1,651 s | 1,216 s, failed | 1,209 s, failed |
| test-multiinstance | 206 s | 196 s | 291 s |
| test-postgres | 714 s | 624 s | 616 s |
| test-frontend, app 1/3 | 861 s | 798 s | 739 s |
| test-frontend, app 2/3 | 823 s | 623 s | 596 s |
| test-frontend, app 3/3 | 894 s | 658 s, failed | 717 s |
| test-frontend, other packages | 331 s | 204 s | 205 s |
| test-frontend, quark_widgets 1/2 | 363 s | 311 s | 293 s |
| test-frontend, quark_widgets 2/2 | 482 s | 333 s | 325 s |

- **Machine time:** 180 minutes for A and 175 for B, against 205. The real figure is a few minutes higher, because the
  failed backend suite skipped its integration tests, about 130 s.
- **Start to finish:** 25 and 23 minutes, against 35. The backend suite is the longest job, so that is also too low.
- **Two compilers:** 7 to 38% less test time in every frontend group.
- **PostgreSQL in memory:** about 13% less in `test-postgres` and 6 to 24% less in the race groups that passed. It costs
  one line and should help on any runner. Jobs that hardly use PostgreSQL did not change.
- **Failures:** PostgreSQL's lock space in the backend suite both times, and the HEIC limit in race 4/5. In A,
  `image_viewer_geometry_test.dart` (the Straighten tab and `lensProfile`) failed, the same test as with three compilers
  before, so it depends on timing.

## Round 4: AMD machines

2026-12-27, 13:03 to 14:00. The `quark` pool moves from `s-8vcpu-16gb` to `s-8vcpu-16gb-amd`: the same 8 shared CPUs and
16 GB, at $0.167 an hour instead of $0.143, and at most 15 machines instead of 18. PostgreSQL also starts with
`max_locks_per_transaction=512`. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52112674359) and
[B](https://github.com/autobutler-org/quark/actions/runs/52116261810).

**Every job passed in both runs**, for the first time.

| Job | Tests, round 3 B | Tests, A | Tests, B | Whole job, B | Whole job, GitHub |
|---|---|---|---|---|---|
| api-chaos | 102 s | 76 s | 65 s | 98 s | 78 s |
| power-cut | 286 s | 272 s | 229 s | 246 s | 173 s |
| test-backend-race 1/5 | 651 s | 537 s | 466 s | 539 s | 459 s |
| test-backend-race 2/5 | 566 s | 498 s | 482 s | 554 s | 338 s |
| test-backend-race 3/5 | 936 s | 633 s | 509 s | 576 s | 538 s |
| test-backend-race 4/5 | 490 s, failed | 422 s | 326 s | 391 s | 361 s |
| test-backend-race 5/5 | 474 s | 365 s | 279 s | 344 s | 345 s |
| test-backend-suite | 1,209 s, failed | 1,054 s | 1,048 s | 1,413 s | 1,106 s |
| test-multiinstance | 291 s | 247 s | 234 s | 266 s | 222 s |
| test-postgres | 616 s | 708 s | 529 s | 604 s | 462 s |
| test-frontend, app 1/3 | 739 s | 511 s | 515 s | 655 s | 909 s |
| test-frontend, app 2/3 | 596 s | 512 s | 501 s | 704 s | 1,007 s |
| test-frontend, app 3/3 | 717 s | 447 s | 421 s | 610 s | 837 s |
| test-frontend, other packages | 205 s | 151 s | 162 s | 357 s | 292 s |
| test-frontend, quark_widgets 1/2 | 293 s | 231 s | 221 s | 397 s | 479 s |
| test-frontend, quark_widgets 2/2 | 325 s | 265 s | 263 s | 453 s | 457 s |

- **Machine time:** 148 minutes for A and 137 for B, against 175 to 180 in round 3, whose failed jobs ended early.
  GitHub takes about 135, without two compilers or PostgreSQL in memory, which would help there too.
- **Cost of the minutes jobs ran:** about $0.40 a run. Round 0 cost $0.52, and GitHub's 4-CPU runners would cost $1.62
  for a private repository. This leaves out starting, idle and system machines.
- **Start to finish:** 29 and 27 minutes. This is the first round whose backend suite ran to the end, and it decides the
  figure: 21 to 24 minutes after a wait of 2 to 3. Splitting it would help more than faster machines.
- **PostgreSQL's locks:** no failure in two runs with 512, against two of two before.
- **The HEIC test passed** both times. Its time limit is unchanged, so this is the faster CPU.
- **One slow checkout:** 194 s in B's backend suite, usually about 5 s. Not explained.

## Round 5: the current tests

2026-12-27, 14:01 to 14:49. Quark's tests had been rewritten and thinned out since round 0, so this repeats round 4 with
Quark's `main` at `d27dae626`. It is the starting point for the rounds after it. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52119586267) and
[B](https://github.com/autobutler-org/quark/actions/runs/52122364135). GitHub's numbers are medians of six runs from the
merge queue on the same day, without the Android emulator test. They use two compilers too.

| Whole job | A | B | GitHub |
|---|---|---|---|
| api-chaos | 102 s | 123 s | 68 s |
| power-cut | 255 s | 307 s | 183 s |
| test-backend-race 1/5 | 501 s | 470 s | 508 s |
| test-backend-race 2/5 | 807 s | 832 s | 449 s |
| test-backend-race 3/5 | 482 s | 613 s | 392 s |
| test-backend-race 4/5 | 363 s | 428 s | 328 s |
| test-backend-race 5/5 | 347 s | 476 s | 316 s |
| test-backend-suite | 1,143 s | 1,222 s | 900 s |
| test-multiinstance | 253 s | 300 s | 227 s |
| test-frontend, app 1/3 | 677 s | 595 s, failed | 614 s |
| test-frontend, app 2/3 | 657 s | 762 s | 737 s |
| test-frontend, app 3/3 | 804 s | 798 s | 715 s |
| test-frontend, other packages | 354 s | 402 s | 274 s |
| test-frontend, quark_widgets 1/2 | 408 s | 464 s | 382 s |
| test-frontend, quark_widgets 2/2 | 350 s | 459 s | 376 s |

| Whole run | A | B | GitHub |
|---|---|---|---|
| Machine time | 125 min | 138 min | 106 min |
| Start to finish | 22.5 min | 24.7 min | 16.1 min (13.2 to 20.7) |

- **Errand is 18 to 30% behind GitHub in machine time**, and 6 to 9 minutes behind from start to finish.
- **Cost of the minutes jobs ran:** $0.35 to $0.38, against $1.27 on GitHub's 4-CPU runners for a private repository.
- **Two jobs decide the length of a run:** the backend suite, 19 to 20 minutes, and race 2/5, 13 to 14.
  `internal/photos` takes about 11 minutes of each. The other race groups finish in 6 to 10 minutes.
- **B was slower than A** although it started second: GitHub had dropped the cached `sqlc`, so jobs built it again.
- **Failure:** in B, a test that looks for `ada` in a random hex file name, which has nothing to do with Errand
  ([quark#5713](https://github.com/autobutler-org/quark/issues/5713)).

## Round 6: the backend suite in three jobs

2026-12-27, 14:51 to 15:35. The longest job, `test-backend-suite`, becomes three, with the script that already splits
Quark's race tests. Its tests take turns by name inside `internal/photos` and move by package elsewhere. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52125605656) and
[B](https://github.com/autobutler-org/quark/actions/runs/52128107118). Every job passed in both.

| Whole job | Round 5 A | A | B | GitHub |
|---|---|---|---|---|
| api-chaos | 102 s | 139 s | 146 s | 68 s |
| power-cut | 255 s | 272 s | 288 s | 183 s |
| test-backend-race 1/5 | 501 s | 521 s | 658 s | 508 s |
| test-backend-race 2/5 | 807 s | 670 s | 1,039 s | 449 s |
| test-backend-race 3/5 | 482 s | 313 s | 436 s | 392 s |
| test-backend-race 4/5 | 363 s | 360 s | 364 s | 328 s |
| test-backend-race 5/5 | 347 s | 277 s | 286 s | 316 s |
| test-backend-suite | 1,143 s |  |  | 900 s |
| test-backend-suite 1/3 |  | 688 s | 602 s |  |
| test-backend-suite 2/3 |  | 537 s | 606 s |  |
| test-backend-suite 3/3 |  | 495 s | 574 s |  |
| test-multiinstance | 253 s | 311 s | 331 s | 227 s |
| test-frontend, app 1/3 | 677 s | 647 s | 783 s | 614 s |
| test-frontend, app 2/3 | 657 s | 701 s | 924 s | 737 s |
| test-frontend, app 3/3 | 804 s | 867 s | 1,079 s | 715 s |
| test-frontend, other packages | 354 s | 357 s | 416 s | 274 s |
| test-frontend, quark_widgets 1/2 | 408 s | 433 s | 511 s | 382 s |
| test-frontend, quark_widgets 2/2 | 350 s | 443 s | 519 s | 376 s |

| Whole run | Round 5 | A | B | GitHub |
|---|---|---|---|---|
| Machine time | 125 and 138 min | 134 min | 160 min | 106 min |
| Start to finish | 22.5 and 24.7 min | 19.6 min | 24.2 min | 16.1 min |

- **The backend suite no longer decides the length of a run.** It ended 10 to 15 minutes in, where it used to take 19 to
  20 minutes by itself. Race 2/5 and app 3/3 are last now.
- **B was slower almost everywhere.** Race 2/5 took 670 s in A and 1,039 s in B on the same machine. DigitalOcean's
  figures show only 2% of its CPU time going to other customers in B, so that does not explain it. Shared CPUs vary by
  more than most changes measured here, and one pair of runs is not enough to judge a small one.
- **The machines were mostly idle.** The CPUs were idle 38 to 82% of the time during a job, on the machines that could
  still be asked. Race 2/5 used about a third of 8 CPUs. The long packages run one test at a time, so more CPUs do not
  help them, and a second job could use what is left. Round 7 tries that.
- **Memory:** frontend jobs brought a machine to 8.9 GiB and backend jobs to 6.3, with about 1 GiB for the system.
- **Waiting:** jobs on a new machine waited 3 to 6 minutes. Two more jobs than round 5 means more machines to start, and
  the pool stops at 15.

## Round 7: two jobs on one machine

2026-12-27, 15:39 to 16:25. The runners ask for less, so a machine takes two backend jobs, or one backend and one
frontend job. Backend runners ask for 3.5 CPUs and 5 GiB and may use 8 and 7. Frontend runners ask for 3.5 CPUs and
7,500 MiB and may use 8 and 9 GiB, so two of them never share a machine. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52131641818) and
[B](https://github.com/autobutler-org/quark/actions/runs/52134217720).

| Whole run | Round 6 A | Round 6 B | A | B | GitHub |
|---|---|---|---|---|---|
| Machines used | 15 | 15 | 10 | 10 | |
| Machine time, a machine with two jobs counted once | 134 min | 160 min | 114 min | 105 min | 106 min |
| Time of all jobs added up | 134 min | 160 min | 175 min | 169 min | 106 min |
| Start to finish | 19.6 min | 24.2 min | 20.6 min | 20.2 min | 16.1 min |
| Cost of that machine time | $0.37 | $0.44 | $0.32 | $0.29 | $1.27, private |

| Whole job | Round 6 A | Round 6 B | A | B |
|---|---|---|---|---|
| api-chaos | 139 s | 146 s | 232 s | 197 s |
| power-cut | 272 s | 288 s | 284 s | 303 s |
| test-backend-race 1/5 | 521 s | 658 s | 710 s | 786 s |
| test-backend-race 2/5 | 670 s | 1,039 s | 971 s | 903 s |
| test-backend-race 3/5 | 313 s | 436 s | 545 s | 836 s |
| test-backend-race 4/5 | 360 s | 364 s | 531 s | 817 s |
| test-backend-race 5/5 | 277 s | 286 s | 386 s | 351 s, failed |
| test-backend-suite 1/3 | 688 s | 602 s | 764 s | 1,094 s |
| test-backend-suite 2/3 | 537 s | 606 s | 698 s | 559 s |
| test-backend-suite 3/3 | 495 s | 574 s | 914 s | 518 s |
| test-multiinstance | 311 s | 331 s | 419 s | 416 s |
| test-frontend, app 1/3 | 647 s | 783 s | 939 s | 521 s |
| test-frontend, app 2/3 | 701 s | 924 s | 837 s | 653 s |
| test-frontend, app 3/3 | 867 s | 1,079 s | 917 s | 1,013 s |
| test-frontend, other packages | 357 s | 416 s | 410 s | 234 s |
| test-frontend, quark_widgets 1/2 | 433 s | 511 s | 410 s | 539 s |
| test-frontend, quark_widgets 2/2 | 443 s | 519 s | 535 s | 396 s |

- **Machine time fell by about a quarter**, and runs took about as long as before. Each job is slower, but two run at
  once. This matches GitHub's machine time for the first time, on machines that cost less than a quarter as much a
  minute.
- **Five fewer machines to start.** 7 of 21 jobs in A and 14 in B began within about 30 seconds, against 3 in round 6 A.
- **B did well in spite of a cold cache.** GitHub had dropped `sqlc` again, and ten jobs built it, 82 to 122 s each. The
  images hold `sqlc` already, which round 8 uses.
- **Failure:** race 5/5 in B, before any test. GitHub had dropped the RAW photo samples too, and the site they come from
  timed out five times. A cache in the cluster would have prevented it.
- **Memory:** a machine with two backend jobs reached 8.7 of 15.6 GiB.

## Round 8: `sqlc` and `swag` from the image

2026-12-27, 16:28 to 17:04. The backend jobs use the `sqlc` and `swag` in their image when the versions match, and no
longer depend on GitHub's cache for them. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52137730316) and
[B](https://github.com/autobutler-org/quark/actions/runs/52139961494).

| Whole run | Round 7 A | Round 7 B | A | B | GitHub |
|---|---|---|---|---|---|
| Machines used | 10 | 10 | 9 | 9 | |
| Machine time, a machine with two jobs counted once | 114 min | 105 min | 96 min | 88 min | 106 min |
| Start to finish | 20.6 min | 20.2 min | 17.2 min | 16.6 min | 16.1 min |
| Cost of that machine time | $0.32 | $0.29 | $0.27 | $0.24 | $1.27, private |

| Whole job | Round 7 A | Round 7 B | A | B | GitHub |
|---|---|---|---|---|---|
| api-chaos | 232 s | 197 s | 115 s | 67 s | 68 s |
| power-cut | 284 s | 303 s | 294 s | 258 s | 183 s |
| test-backend-race 1/5 | 710 s | 786 s | 706 s | 765 s | 508 s |
| test-backend-race 2/5 | 971 s | 903 s | 791 s | 816 s | 449 s |
| test-backend-race 3/5 | 545 s | 836 s | 540 s | 428 s | 392 s |
| test-backend-race 4/5 | 531 s | 817 s | 613 s | 584 s | 328 s |
| test-backend-race 5/5 | 386 s | 351 s, failed | 477 s | 502 s | 316 s |
| test-backend-suite 1/3 | 764 s | 1,094 s | 792 s | 570 s |  |
| test-backend-suite 2/3 | 698 s | 559 s | 438 s | 719 s |  |
| test-backend-suite 3/3 | 914 s | 518 s | 686 s | 599 s, failed |  |
| test-multiinstance | 419 s | 416 s | 303 s | 237 s | 227 s |
| test-frontend, app 1/3 | 939 s | 521 s | 822 s | 718 s | 614 s |
| test-frontend, app 2/3 | 837 s | 653 s | 781 s | 747 s | 737 s |
| test-frontend, app 3/3 | 917 s | 1,013 s | 830 s | 858 s, failed | 715 s |
| test-frontend, other packages | 410 s | 234 s | 324 s | 315 s | 274 s |
| test-frontend, quark_widgets 1/2 | 410 s | 539 s | 541 s | 466 s | 382 s |
| test-frontend, quark_widgets 2/2 | 535 s | 396 s | 386 s | 335 s | 376 s |

- **About as fast as GitHub** from start to finish, with less machine time.
- **Setting up `sqlc` takes 6 to 9 s for all ten jobs**, against 37 s with GitHub's cache and 1,048 s without it.
- **B started on warm machines.** 15 of its 21 jobs began within 15 seconds. In A, which had to start some, half waited
  over two minutes.
- **Failures, both in B, neither from Errand:** a test that looks for two letters in encrypted bytes and sometimes finds
  them ([quark#5713](https://github.com/autobutler-org/quark/issues/5713)), and a memory limit that a busy machine can
  pass ([quark#5721](https://github.com/autobutler-org/quark/issues/5721)).
- **Part of this may be luck.** Two runs of the same code have differed by 20% in machine time.

## Round 9: less setup before the tests

2026-12-27, 23:52 to 00:38. The frontend jobs no longer install Node, and no longer generate files that are in git
([quark#5756](https://github.com/autobutler-org/quark/issues/5756)). The RAW photo samples download four at a time. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52190889412) and
[B](https://github.com/autobutler-org/quark/actions/runs/52193914605).

| Whole run | Round 8 A | Round 8 B | A | B | GitHub |
|---|---|---|---|---|---|
| Machines used | 9 | 9 | 9 | 9 | |
| Machine time, a machine with two jobs counted once | 96 min | 88 min | 92 min | 107 min | 106 min |
| Start to finish | 17.2 min | 16.6 min | 25.2 min | 19.6 min | 16.1 min |
| Cost of that machine time | $0.27 | $0.24 | $0.26 | $0.30 | $1.27, private |
| Setup, all jobs together | 35 min | 32 min | 26 min | 28 min | |
| Tests, all jobs together | 122 min | 118 min | 122 min | 147 min | |

| Whole job | Round 8 A | Round 8 B | A | B | GitHub |
|---|---|---|---|---|---|
| api-chaos | 115 s | 67 s | 170 s | 197 s | 68 s |
| power-cut | 294 s | 258 s | 522 s | 377 s | 183 s |
| test-backend-race 1/5 | 706 s | 765 s | 702 s | 692 s | 508 s |
| test-backend-race 2/5 | 791 s | 816 s | 1,081 s | 895 s | 449 s |
| test-backend-race 3/5 | 540 s | 428 s | 620 s | 452 s | 392 s |
| test-backend-race 4/5 | 613 s | 584 s | 563 s | 680 s | 328 s |
| test-backend-race 5/5 | 477 s | 502 s | 714 s | 481 s | 316 s |
| test-backend-suite 1/3 | 792 s | 570 s | 957 s | 1,016 s |  |
| test-backend-suite 2/3 | 438 s | 719 s | 904 s | 875 s |  |
| test-backend-suite 3/3 | 686 s | 599 s, failed | 826 s | 843 s |  |
| test-multiinstance | 303 s | 237 s | 324 s | 361 s | 227 s |
| test-frontend, app 1/3 | 822 s | 718 s | 136 s, failed | 801 s | 614 s |
| test-frontend, app 2/3 | 781 s | 747 s | 108 s, failed | 682 s | 737 s |
| test-frontend, app 3/3 | 830 s | 858 s, failed | 111 s, failed | 850 s | 715 s |
| test-frontend, other packages | 324 s | 315 s | 211 s, failed | 413 s | 274 s |
| test-frontend, quark_widgets 1/2 | 541 s | 466 s | 352 s | 371 s | 382 s |
| test-frontend, quark_widgets 2/2 | 386 s | 335 s | 569 s | 473 s | 376 s |

- **Setup got shorter.** The six frontend jobs spent 522 s on it in B, against 884 s in round 8's B. The RAW samples
  took 103 s over eight jobs, against 282 s.
- **The tests got slower and used up the gain.** The tests of the three backend suite jobs took 2,331 and 2,399 s
  together, against 1,629 and 1,560 s in round 8. The race tests took about as long as before in B. The cause is open:
  other customers took at most 9% of a machine's CPU time. Round 10 tests one guess, that the suite counts coverage with
  counters that all CPUs share.
- **Failures, all in A:** the app and the other packages need Go, because Flutter builds a library for them that is
  written in it. GitHub's runners have Go installed, and the `ci-frontend` image does not. In B the jobs install it,
  which takes 24 s each. [quark#5760](https://github.com/autobutler-org/quark/pull/5760) adds it to the image.
- **A started from zero machines**, and half of its jobs waited over two and a half minutes. B started on warm ones, but
  needed four more, and seven jobs waited over three minutes for them.

## Round 10: copied test databases, and coverage without atomic counters

2026-12-28, 00:38 to 01:15. Each backend test copies one migrated database, where it used to run 104 migrations
([quark#5764](https://github.com/autobutler-org/quark/pull/5764)). The suite counts coverage with `-covermode=set`,
where it used `atomic` ([quark#5766](https://github.com/autobutler-org/quark/pull/5766)). Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52196405211) and
[B](https://github.com/autobutler-org/quark/actions/runs/52198601520).

| Whole run | Round 9 A | Round 9 B | A | B | GitHub |
|---|---|---|---|---|---|
| Machines used | 9 | 9 | 8 | 8 | |
| Machine time, a machine with two jobs counted once | 92 min | 107 min | 99 min | 96 min | 106 min |
| Start to finish | 25.2 min | 19.6 min | 17.5 min | 18.2 min | 16.1 min |
| Cost of that machine time | $0.26 | $0.30 | $0.28 | $0.27 | $1.27, private |
| Setup, all jobs together | 26 min | 28 min | 22 min | 24 min | |
| Tests, all jobs together | 122 min | 147 min | 141 min | 143 min | |

| Whole job | Round 9 A | Round 9 B | A | B | GitHub |
|---|---|---|---|---|---|
| api-chaos | 170 s | 197 s | 140 s | 98 s | 68 s |
| power-cut | 522 s | 377 s | 287 s | 427 s | 183 s |
| test-backend-race 1/5 | 702 s | 692 s | 611 s | 881 s | 508 s |
| test-backend-race 2/5 | 1,081 s | 895 s | 927 s | 988 s | 449 s |
| test-backend-race 3/5 | 620 s | 452 s | 634 s | 717 s | 392 s |
| test-backend-race 4/5 | 563 s | 680 s | 537 s | 582 s, failed | 328 s |
| test-backend-race 5/5 | 714 s | 481 s | 614 s | 549 s | 316 s |
| test-backend-suite 1/3 | 957 s | 1,016 s | 574 s | 601 s |  |
| test-backend-suite 2/3 | 904 s | 875 s | 557 s | 410 s |  |
| test-backend-suite 3/3 | 826 s | 843 s | 556 s | 297 s |  |
| test-multiinstance | 324 s | 361 s | 440 s | 243 s | 227 s |
| test-frontend, app 1/3 | 136 s, failed | 801 s | 949 s | 972 s | 614 s |
| test-frontend, app 2/3 | 108 s, failed | 682 s | 888 s | 928 s | 737 s |
| test-frontend, app 3/3 | 111 s, failed | 850 s | 628 s | 973 s | 715 s |
| test-frontend, other packages | 211 s, failed | 413 s | 374 s | 303 s | 274 s |
| test-frontend, quark_widgets 1/2 | 352 s | 371 s | 595 s | 672 s | 382 s |
| test-frontend, quark_widgets 2/2 | 569 s | 473 s | 415 s | 371 s | 376 s |

- **The suite's tests take about half as long:** 1,469 and 1,010 s over its three jobs, against 2,331 and 2,399 s. This
  round does not tell the two changes apart. On GitHub's runners the databases alone took the whole suite job from 876
  to 520 s, and the coverage setting alone took it to 714 s.
- **The race tests also take half as long, but their jobs do not.** Their packages' own times add up to 5,114 and 5,981
  s, against 10,971 s in round 9's B. The test steps of the five jobs still took 2,834 and 3,200 s, against 2,613 s.
- **The time went into compiling, because of the Go cache.** The last table shows how long each race job ran before its
  slowest package could start. In round 9's B the cache held a build with the race detector. After that, GitHub deleted
  the cache, because Quark's caches had grown past the 10 GB that a repository may keep. All backend jobs share one
  cache key, and the first job to finish saves it. In A that was `api-chaos`, the shortest one, which builds without the
  race detector, so B could not use its cache either.
- **GitHub's runners lose time the same way:** 78 to 155 s in each race job, in three runs of that day.
- **The frontend tests did not get faster:** 3,398 and 3,789 s, against 3,068 s in round 9's B. They are now the largest
  part of a run, and [quark#5770](https://github.com/autobutler-org/quark/issues/5770) is about them.
- **Failure in B:** a test looked for leftovers of a restored backup in the database that all tests share, while another
  package was restoring one. The restore tests now have databases of their own, in quark#5764.

| Before the slowest package starts | Round 9 B, race build cached | A, no cache | B, cache without race build |
|---|---|---|---|
| test-backend-race 1/5 | 15 s | 278 s | 400 s |
| test-backend-race 2/5 | 14 s | 217 s | 226 s |
| test-backend-race 3/5 | 24 s | 224 s | 306 s |
| test-backend-race 4/5 | 22 s | 238 s | 228 s |
| test-backend-race 5/5 | 23 s | 256 s | 205 s |

## Round 11: smaller images, and no Go setup in the frontend jobs

2026-12-28, 01:29 to 02:13. The jobs run on the images that Quark's `main` builds now
([quark#5760](https://github.com/autobutler-org/quark/pull/5760)). The frontend image has Go, so its jobs no longer
install it, and Android's tools are gone. The restore tests have databases of their own. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52202588906) and
[B](https://github.com/autobutler-org/quark/actions/runs/52205555376). Every job passed in both.

| Image | Before | Now |
|---|---|---|
| `ci-frontend` | 2,934 MB, downloaded in 56 to 85 s | 1,186 MB, in 33 to 62 s |
| `ci-backend` | 531 MB, in 19 to 32 s | 531 MB, in 19 to 26 s |

| Whole run | Round 10 A | Round 10 B | A | B | GitHub |
|---|---|---|---|---|---|
| Machines used | 8 | 8 | 9 | 9 | |
| Machine time, a machine with two jobs counted once | 99 min | 96 min | 101 min | 100 min | 106 min |
| Start to finish | 17.5 min | 18.2 min | 24.6 min | 18.6 min | 16.1 min |
| Cost of that machine time | $0.28 | $0.27 | $0.28 | $0.28 | $1.27, private |
| Setup, all jobs together | 22 min | 24 min | 25 min | 28 min | |
| Tests, all jobs together | 141 min | 143 min | 136 min | 136 min | |

| Whole job | Round 10 A | Round 10 B | A | B | GitHub |
|---|---|---|---|---|---|
| api-chaos | 140 s | 98 s | 109 s | 176 s | 68 s |
| power-cut | 287 s | 427 s | 490 s | 439 s | 183 s |
| test-backend-race 1/5 | 611 s | 881 s | 841 s | 702 s | 508 s |
| test-backend-race 2/5 | 927 s | 988 s | 1,047 s | 889 s | 449 s |
| test-backend-race 3/5 | 634 s | 717 s | 247 s | 527 s | 392 s |
| test-backend-race 4/5 | 537 s | 582 s, failed | 622 s | 529 s | 328 s |
| test-backend-race 5/5 | 614 s | 549 s | 462 s | 451 s | 316 s |
| test-backend-suite 1/3 | 574 s | 601 s | 705 s | 605 s |  |
| test-backend-suite 2/3 | 557 s | 410 s | 629 s | 516 s |  |
| test-backend-suite 3/3 | 556 s | 297 s | 578 s | 681 s |  |
| test-multiinstance | 440 s | 243 s | 343 s | 445 s | 227 s |
| test-frontend, app 1/3 | 949 s | 972 s | 832 s | 976 s | 614 s |
| test-frontend, app 2/3 | 888 s | 928 s | 893 s | 652 s | 737 s |
| test-frontend, app 3/3 | 628 s | 973 s | 954 s | 987 s | 715 s |
| test-frontend, other packages | 374 s | 303 s | 301 s | 306 s | 274 s |
| test-frontend, quark_widgets 1/2 | 595 s | 672 s | 386 s | 518 s | 382 s |
| test-frontend, quark_widgets 2/2 | 415 s | 371 s | 230 s | 446 s | 376 s |

- **The run did not get faster.** Installing Go had taken 175 to 191 s over the six frontend jobs. But GitHub had
  deleted Flutter's package cache, and setting up Flutter, downloading its packages and saving them again took 345 and
  490 s, against 182 and 178 s in round 10.
- **GitHub deleted the Go cache during the run.** In A, `api-chaos`, race 5/5 and race 1/5 each saved the same entry,
  which only works when it does not exist. The caches of Quark's `main` alone take 10.3 GB. No backend job of A found a
  Go cache. In B three race jobs found the one that `api-chaos` had just saved, which has no race build.
- **A started from zero machines.** The first job waited 213 s for one. Two of the jobs behind it fit on that machine,
  and the others waited 125 to 188 s more. In B 11 of 17 began within 18 s.
- **Every run ends a minute or more late.** The job that sums up the results starts 50 s later than it could, because of
  a bug in ARC ([#63](https://github.com/autobutler-org/errand/issues/63)). The runs of rounds 7 to 10 ended 63 to 69 s
  after their last real job. In this round it was 108 and 98 s, because that job also had to download the image.
- **One checkout in each run took about three minutes**, where the others take 5 s. That happened to 6 of 384 checkouts
  in all rounds, and to 7 of 2,175 on GitHub's runners. `git fetch` gets no data for that long
  ([quark#5781](https://github.com/autobutler-org/quark/issues/5781)).
- **A run costs more than its jobs.** The machines existed for 179 minutes during B, and 106 of those had a job. The
  rest is starting, and waiting ten minutes for more work.

## Round 12: caches on the machines' disks, and small jobs on GitHub's runners

2026-12-28, 02:15 to 02:43. Two changes that affect different figures. The jobs no longer use GitHub's cache for Go's
builds and modules, Flutter's packages, the output of Flutter's build hooks and the photo samples. They keep them in
`/cache`, a directory on the machine's own disk that all jobs on it share. That is the chart's
[`cache` option](../README.md#node-local-cache), which is not released yet, so the cluster runs the chart from Errand's
`main` ([iac#183](https://github.com/autobutler-org/iac/pull/183)). And the four jobs that only decide or sum up run on
GitHub's runners. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52208123416) and
[B](https://github.com/autobutler-org/quark/actions/runs/52209968601). Every job passed in both. A started with empty
directories, and B with what A had left in them.

| Whole run | Round 11 A | Round 11 B | A | B | GitHub |
|---|---|---|---|---|---|
| Machines used | 9 | 9 | 9 | 9 | |
| Machine time, a machine with two jobs counted once | 101 min | 100 min | 81 min | 68 min | 106 min |
| Start to finish | 24.6 min | 18.6 min | 14.5 min | 12.2 min | 16.1 min |
| Cost of that machine time | $0.28 | $0.28 | $0.23 | $0.19 | $1.27, private |
| Setup, all jobs together | 25 min | 28 min | 13 min | 10 min | |
| Tests, all jobs together | 136 min | 136 min | 120 min | 93 min | |

| Whole job | Round 11 A | Round 11 B | A | B | GitHub |
|---|---|---|---|---|---|
| api-chaos | 109 s | 176 s | 121 s | 34 s | 68 s |
| power-cut | 490 s | 439 s | 367 s | 243 s | 183 s |
| test-backend-race 1/5 | 841 s | 702 s | 667 s | 493 s | 508 s |
| test-backend-race 2/5 | 1,047 s | 889 s | 779 s | 685 s | 449 s |
| test-backend-race 3/5 | 247 s | 527 s | 448 s | 466 s | 392 s |
| test-backend-race 4/5 | 622 s | 529 s | 417 s | 465 s | 328 s |
| test-backend-race 5/5 | 462 s | 451 s | 414 s | 290 s | 316 s |
| test-backend-suite 1/3 | 705 s | 605 s | 468 s | 228 s |  |
| test-backend-suite 2/3 | 629 s | 516 s | 400 s | 189 s |  |
| test-backend-suite 3/3 | 578 s | 681 s | 446 s | 182 s |  |
| test-multiinstance | 343 s | 445 s | 355 s | 208 s | 227 s |
| test-frontend, app 1/3 | 832 s | 976 s | 745 s | 654 s | 614 s |
| test-frontend, app 2/3 | 893 s | 652 s | 630 s | 565 s | 737 s |
| test-frontend, app 3/3 | 954 s | 987 s | 811 s | 597 s | 715 s |
| test-frontend, other packages | 301 s | 306 s | 211 s | 150 s | 274 s |
| test-frontend, quark_widgets 1/2 | 386 s | 518 s | 415 s | 354 s | 382 s |
| test-frontend, quark_widgets 2/2 | 230 s | 446 s | 278 s | 406 s | 376 s |

- **These are the first runs that finished sooner than on GitHub's runners**, which take 16.1 minutes. Both ran as many
  tests as round 11.
- **Compiled code on the disk saves the most.** In B the slowest package of each backend suite job started after 11 to
  37 s, and in A after 202 to 228 s. The tests of those three jobs took 8 minutes together, against 19 in A and 25 and
  26 in round 11.
- **A machine only has what its own jobs left there.** In B, race 2/5 and 5/5 ran where a race job had run in A, and
  their slowest package started after 15 and 16 s. The machine of race 3/5 and 4/5 had not had one, and it took 203 and
  204 s. No app job of B found the output of Flutter's build hooks. A new machine starts with nothing.
  [#50](https://github.com/autobutler-org/errand/issues/50) plans a copy that all machines can read.
- **Setup takes less than half as long**, because nothing is packed, sent or unpacked. `setup-go` took 9 and 2 s over 11
  jobs, against 232 and 373 s in round 11. Flutter's setup and packages took 178 and 84 s over six jobs, against 345 and
  490 s.
- **The runs ended 10 and 9 s after their last real job**, against 108 and 98 s in round 11. The jobs on GitHub's
  runners waited 6 to 18 s.
- **The caches took 1 to 4 GB on each machine** after both runs. The disks have 315 GB.
- **Go keeps test results in the same directory.** In B it did not run one small package again, because its result was
  there. A job can then pass without running its tests. From round 13 on, `GOFLAGS=-count=1` turns that off.

## Round 13: 25 Flutter test files in one compile

2026-12-28, 02:43 to 03:03. `flutter test` used to compile each of the app's 987 test files on its own, with the whole
app each time. Now a script writes files that import about 25 test files each, and runs those
([quark#5779](https://github.com/autobutler-org/quark/pull/5779)). The race jobs leave out the tests that decode very
large TIFF pictures on one goroutine, and the backend suite keeps them
([quark#5780](https://github.com/autobutler-org/quark/pull/5780)). Go runs every test again, also when the machine has
an old result. The machines and their caches are the ones round 12 left behind. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52211520498) and
[B](https://github.com/autobutler-org/quark/actions/runs/52212567589). Every job passed in both, with as many tests as
in round 12 and one new one.

The GitHub column is new too. It is [one run](https://github.com/autobutler-org/quark/actions/runs/52212824513) of
`main` with the six changes to Quark that the load tests use. Each job has a machine with 4 CPUs to itself there, and
the backend suite is one job.

| Whole run | Round 12 A | Round 12 B | A | B | GitHub, same changes |
|---|---|---|---|---|---|
| Machines used | 9 | 9 | 9 | 9 | |
| Machine time, a machine with two jobs counted once | 81 min | 68 min | 50 min | 60 min | 75 min |
| Start to finish | 14.5 min | 12.2 min | 8.4 min | 11.3 min | 11.5 min |
| Cost of that machine time | $0.23 | $0.19 | $0.14 | $0.17 | $0.90, private |
| Setup, all jobs together | 13 min | 10 min | 9 min | 10 min | |
| Tests, all jobs together | 120 min | 93 min | 72 min | 89 min | |

| Whole job | Round 12 A | Round 12 B | A | B | GitHub, same changes |
|---|---|---|---|---|---|
| api-chaos | 121 s | 34 s | 134 s | 42 s | 86 s |
| power-cut | 367 s | 243 s | 238 s | 344 s | 202 s |
| test-backend-race 1/5 | 667 s | 493 s | 392 s | 590 s | 365 s |
| test-backend-race 2/5 | 779 s | 685 s | 464 s | 485 s | 461 s |
| test-backend-race 3/5 | 448 s | 466 s | 306 s | 370 s | 322 s |
| test-backend-race 4/5 | 417 s | 465 s | 308 s | 386 s | 371 s |
| test-backend-race 5/5 | 414 s | 290 s | 289 s | 353 s | 280 s |
| test-backend-suite 1/3 | 468 s | 228 s | 232 s | 477 s | 611 s, all three |
| test-backend-suite 2/3 | 400 s | 189 s | 212 s | 330 s | |
| test-backend-suite 3/3 | 446 s | 182 s | 357 s | 327 s | |
| test-multiinstance | 355 s | 208 s | 307 s | 213 s | 255 s |
| test-frontend, app 1/3 | 745 s | 654 s | 328 s | 593 s | 318 s |
| test-frontend, app 2/3 | 630 s | 565 s | 450 s | 549 s | 388 s |
| test-frontend, app 3/3 | 811 s | 597 s | 290 s | 261 s | 282 s |
| test-frontend, other packages | 211 s | 150 s | 143 s | 186 s | 173 s |
| test-frontend, quark_widgets 1/2 | 415 s | 354 s | 227 s | 159 s | 197 s |
| test-frontend, quark_widgets 2/2 | 278 s | 406 s | 202 s | 282 s | 156 s |

- **Compiling many files at once halves the frontend jobs.** The three app jobs took 18 minutes together in A and 23 in
  B, against 30 in round 12 B, and `quark_widgets` took 7 against 13. The app's first test now starts after 63 to 100 s,
  except next to a race job that had to compile everything, where it took 221 s.
- **B was slower because other customers used the same hardware.** DigitalOcean's figures show 9 to 16% of the CPU time
  of six machines going to others in B, and at most 3% in A. On those six, 11 of 12 jobs took longer than in A. On the
  other three, four of five were faster. A busy hour can cost more than a change saves. `nyc3` offers this account no
  machines with CPUs of their own, and `nyc1` has them for $0.25 an hour.
- **The last two small jobs of B waited 53 s for a runner on GitHub**, where Quark's other runs had 37 jobs and more
  were waiting. Without that wait B took 10.5 minutes. The run on GitHub waited 51 s the same way, and took 10.7 without
  it.
- **ARC started nine frontend runners for six jobs in B.** The other three got no job and stayed until the end, on two
  more machines ([#68](https://github.com/autobutler-org/errand/issues/68)).
- **Machines with two jobs still have room.** Their CPUs were idle 28 to 67% of the time, and they used at most 8.6 of
  15.6 GiB of memory. Round 14 puts three jobs on a machine.
- **Two app tests take longer than any other.** They scroll through 2,000 photos three times and ran alone for the last
  170 and 270 s of app 2/3, on one CPU ([quark#5785](https://github.com/autobutler-org/quark/issues/5785)). In race 5/5
  a test that reads a 100 MB picture took 196 and 288 s, also on one CPU, and round 14 leaves it out of the race jobs
  ([quark#5787](https://github.com/autobutler-org/quark/pull/5787)).

## Round 14: three jobs on one machine

2026-12-28, 03:14 to 03:53. A machine takes three jobs instead of two, and at most two of them are frontend jobs. Each
backend job requests 2,400m CPU and 2,800 MiB of memory, and each frontend job 2,400m and 5,000 MiB, where it was 3,500m
with 5 GiB and 7,500 MiB ([iac#184](https://github.com/autobutler-org/iac/pull/184)). The limits stay the same. Two
smaller changes: only one of the three backend suite jobs tests the phone's network module, and the race jobs leave out
a test that reads a 100 MB picture on one goroutine ([quark#5787](https://github.com/autobutler-org/quark/pull/5787)).
The pool was empty before A, so A started new machines with empty caches, and B and C used what A had left. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52215379958),
[B](https://github.com/autobutler-org/quark/actions/runs/52217545194) and
[C](https://github.com/autobutler-org/quark/actions/runs/52218802776). Every job passed in all three, with as many tests
as in round 13.

| Whole run | Round 13 A | Round 13 B | A, empty caches | B | C |
|---|---|---|---|---|---|
| Machines used | 9 | 9 | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 50 min | 60 min | 65 min | 45 min | 39 min |
| Start to finish | 8.4 min | 11.3 min | 17.0 min | 9.4 min | 10.6 min |
| Cost of that machine time | $0.14 | $0.17 | $0.18 | $0.13 | $0.11 |
| Setup, all jobs together | 9 min | 10 min | 16 min | 9 min | 9 min |
| Tests, all jobs together | 72 min | 89 min | 116 min | 79 min | 71 min |

| Whole job | Round 13 A | Round 13 B | A | B | C |
|---|---|---|---|---|---|
| api-chaos | 134 s | 42 s | 124 s | 47 s | 39 s |
| power-cut | 238 s | 344 s | 269 s | 333 s | 184 s |
| test-backend-race 1/5 | 392 s | 590 s | 510 s | 307 s | 420 s |
| test-backend-race 2/5 | 464 s | 485 s | 649 s | 320 s | 394 s |
| test-backend-race 3/5 | 306 s | 370 s | 759 s | 436 s | 374 s |
| test-backend-race 4/5 | 308 s | 386 s | 299 s | 259 s | 372 s |
| test-backend-race 5/5 | 289 s | 353 s | 666 s | 323 s | 182 s |
| test-backend-suite 1/3 | 232 s | 477 s | 821 s | 416 s | 434 s |
| test-backend-suite 2/3 | 212 s | 330 s | 403 s | 302 s | 125 s |
| test-backend-suite 3/3 | 357 s | 327 s | 406 s | 338 s | 169 s |
| test-multiinstance | 307 s | 213 s | 362 s | 350 s | 212 s |
| test-frontend, app 1/3 | 328 s | 593 s | 494 s | 416 s | 328 s |
| test-frontend, app 2/3 | 450 s | 549 s | 733 s | 530 s | 580 s |
| test-frontend, app 3/3 | 290 s | 261 s | 448 s | 347 s | 392 s |
| test-frontend, other packages | 143 s | 186 s | 348 s | 168 s | 136 s |
| test-frontend, quark_widgets 1/2 | 227 s | 159 s | 277 s | 242 s | 173 s |
| test-frontend, quark_widgets 2/2 | 202 s | 282 s | 325 s | 182 s | 310 s |

- **Three jobs on a machine cost a quarter less.** B and C took 42 machine minutes on average, against 55 in round 13.
  The jobs did not get slower: added up they took 89 and 80 minutes, against 99 and 81. The run takes about as long, so
  this stays.
- **New machines made A six to eight minutes longer.** They took 2.5 minutes to start, and had empty caches. Every
  backend job compiled Quark first. Its slowest package started after 123 to 403 s, and after 8 to 107 s in C, apart
  from one job. One machine had three jobs that all compiled. Its CPUs were idle 14% of the time, and those jobs took 11
  to 14 minutes.
- **A machine's cache helps the kinds of job it has seen.** In B two backend suite jobs ran on a machine that had only
  seen a race job, and took 302 and 338 s. In C both met a machine with their own build, and took 125 and 169 s.
- **One job decided the end of B and C.** App 2/3 took 530 and 580 s because of the two scroll tests, and every other
  job had ended after 7.8 minutes. Their fix is part of the next round
  ([quark#5788](https://github.com/autobutler-org/quark/pull/5788)).
- **ARC started two backend runners too many in A**, and one more machine for them
  ([#68](https://github.com/autobutler-org/errand/issues/68)).
- **Memory reached 10.4 of 15.6 GiB**, on a machine with two app jobs and a suite job.

## Round 15: today's Quark, with every open fix

2026-12-28, 03:55 to 04:41. The tests are those of Quark's `main` from that day, about 40 changes newer than in round
14, and the branch has every fix from these load tests that was still open. New in this round are the scroll tests that
take seconds instead of minutes ([quark#5788](https://github.com/autobutler-org/quark/pull/5788)) and one raw picture
instead of twelve in the race jobs ([quark#5796](https://github.com/autobutler-org/quark/pull/5796)). The backend tests
now also run `restic`, the PostgreSQL client and other programs, and those come with the image instead of being
installed in every job. Errand and the cluster stay as they were. A and B ran on the machines round 14 left behind, and
C on new ones with empty caches. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52220361259),
[B](https://github.com/autobutler-org/quark/actions/runs/52221642244) and
[C](https://github.com/autobutler-org/quark/actions/runs/52224364763). No run had fewer tests than round 14, and tests
that need `restic` no longer skip themselves. A and C passed. Two jobs failed in B, both in one test that allows 15 s
for a check of 100,000 hashes and took 16 and 19 s.

The last column is [one run](https://github.com/autobutler-org/quark/actions/runs/52222153612) on GitHub's runners with
the same fixes.

| Whole run | Round 14 B | Round 14 C | A | B | C, empty caches | GitHub, same fixes |
|---|---|---|---|---|---|---|
| Machines used | 7 | 7 | 7 | 7 | 6 | |
| Machine time, a machine with several jobs counted once | 45 min | 39 min | 41 min | 41 min | 50 min | 62 min |
| Start to finish | 9.4 min | 10.6 min | 10.6 min | 9.0 min | 13.2 min | 8.0 min |
| Cost of that machine time | $0.13 | $0.11 | $0.11 | $0.11 | $0.14 | $0.82, private |
| Setup, all jobs together | 9 min | 9 min | 6 min | 10 min | 11 min | |
| Tests, all jobs together | 79 min | 71 min | 76 min | 76 min | 102 min | |

| Whole job | Round 14 B | Round 14 C | A | B | C, empty caches | GitHub, same fixes |
|---|---|---|---|---|---|---|
| api-chaos | 47 s | 39 s | 66 s | 30 s | 193 s | 84 s |
| power-cut | 333 s | 184 s | 337 s | 262 s | 337 s | 171 s |
| test-backend-race 1/5 | 307 s | 420 s | 560 s | 216 s | 610 s | 440 s |
| test-backend-race 2/5 | 320 s | 394 s | 197 s | 237 s, failed | 342 s | 233 s |
| test-backend-race 3/5 | 436 s | 374 s | 227 s | 477 s | 411 s | 333 s |
| test-backend-race 4/5 | 259 s | 372 s | 347 s | 358 s | 391 s | 229 s |
| test-backend-race 5/5 | 323 s | 182 s | 240 s | 225 s | 337 s | 215 s |
| test-backend-suite 1/3 | 416 s | 434 s | 271 s | 461 s | 546 s | 380 s, all three |
| test-backend-suite 2/3 | 302 s | 125 s | 214 s | 262 s | 266 s | |
| test-backend-suite 3/3 | 338 s | 169 s | 217 s | 435 s, failed | 476 s | |
| test-multiinstance | 350 s | 212 s | 239 s | 216 s | 356 s | 229 s |
| test-frontend, app 1/3 | 416 s | 328 s | 464 s | 416 s | 504 s | 287 s |
| test-frontend, app 2/3 | 530 s | 580 s | 510 s | 498 s | 515 s | 307 s |
| test-frontend, app 3/3 | 347 s | 392 s | 412 s | 346 s | 516 s | 318 s |
| test-frontend, other packages | 168 s | 136 s | 177 s | 212 s | 301 s | 159 s |
| test-frontend, quark_widgets 1/2 | 242 s | 173 s | 280 s | 316 s | 336 s | 169 s |
| test-frontend, quark_widgets 2/2 | 182 s | 310 s | 164 s | 216 s | 316 s | 177 s |

- **The fixes help GitHub's runners as much.** Before them a full run took 106 minutes of jobs and 16.1 minutes from
  start to finish there. With them it takes 62 and 8.0. On Errand's warm machines a run takes 9 to 11 minutes, for about
  an eighth of what GitHub charges a private repository.
- **A cache on the machine misses when dependencies change.** The app's first test started 62 and 63 s after the
  packages were there when the machine had the output of Flutter's build hooks, and 205 to 287 s when it had none. In A
  every machine missed, because Quark's dependencies had changed since round 14. In B two of three app jobs found it,
  and the third was the last job of the run.
- **New machines cost four minutes.** C took 13.2 minutes. Its first job started after 154 s, and then every job
  compiled: the slowest package of the backend jobs started after 138 to 324 s, where it took 16 to 157 s in B. Round 16
  fills the caches of new machines before their first job.
- **Kubernetes put jobs of one kind on one machine.** In B one machine had two suite jobs and a race job at the same
  time. The packages of suite 3/3 took 1,450 s there added up, and 577 s in A.
- **The machines had work for 5.9 of the 9 minutes in B.** Some jobs take twice as long as others, so machines wait for
  the last one. Round 17 divides the tests more evenly.
- **Tests with a time limit fail on a busy machine.** The check of 100,000 hashes took 2 to 3 s on GitHub's runners and
  6 to 16 s on Errand. It now counts its statements instead
  ([quark#5804](https://github.com/autobutler-org/quark/pull/5804)), and C has that change.

## Round 16: the first tries at filling new machines

2026-12-28, 04:42 to 05:06. Before its first job starts, a new machine downloads what round 15's machines had in their
caches ([iac#185](https://github.com/autobutler-org/iac/pull/185)): 91,393 files with 6.3 GB, in six archives with 1.95
GiB, from a bucket in the machines' region. The tests are those of round 15. It did not work yet, and round 18 repeats
it with these problems fixed.

- **In the [first run](https://github.com/autobutler-org/quark/actions/runs/52226163367) no job started.**
  DigitalOcean's DNS gives buckets of the same region a private address, and the chart's network policy blocks those.
  Every machine would have waited about 15 minutes for its downloads, so the run was canceled after five. The pilot now
  allows that address, and gives up on a bucket after seconds
  ([iac#186](https://github.com/autobutler-org/iac/pull/186)).
- **In the [second run](https://github.com/autobutler-org/quark/actions/runs/52227394767) one of six machines filled its
  cache, and its three jobs failed.** The archives held only files, so `tar` made the folders itself, as root. The jobs
  run as another user and could not write to them.
- **The other five machines started with empty caches.** The six archives are unpacked at the same time, two of them
  made the same folder at the same moment, and `tar` calls that an error. The step then uses nothing, as intended.
  Archives that hold their folders avoid both problems ([iac#187](https://github.com/autobutler-org/iac/pull/187)).
- **One machine could not reach the bucket in its first seconds.** Five connections timed out there. Later ones all
  worked, so each download now tries more often.
- **A frontend job failed on a machine with an empty cache.** Two jobs fetched the same Dart package from git into the
  folder they share, and `pub` does not expect that. The download now holds a lock.
- **Empty caches cost as much as in round 15.** The second run took 13.4 minutes and round 15 C 13.2. Its first job
  started after 223 s. The cluster took a minute longer than usual to ask for machines, because the old ones had just
  been deleted, and the failed downloads took 20 s.

With the repaired archives, the step takes 10 s on a machine of the pilot. Go then compiles and links the tests of three
packages with the race detector in 16 s, and in 105 s with an empty cache.

## Round 17: tests divided more evenly

2026-12-28, 05:07 to 05:27. The tests are those of round 16. The app's tests run in five jobs instead of three, and the
weights that divide all tests over their jobs come from the latest rounds. A and B ran on the six machines of round 16
and a new one. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52229064605) and
[B](https://github.com/autobutler-org/quark/actions/runs/52230281374). All jobs passed.

The last column is [one run](https://github.com/autobutler-org/quark/actions/runs/52226607291) on GitHub's runners with
the same fixes and weights, and with three app jobs.

| Whole run | Round 15 A | Round 15 B | A | B | GitHub, same fixes |
|---|---|---|---|---|---|
| Machines used | 7 | 7 | 7 | 7 | |
| Machine time, a machine with several jobs counted once | 41 min | 41 min | 44 min | 44 min | 61 min |
| Start to finish | 10.6 min | 9.0 min | 9.2 min | 10.0 min | 9.7 min |
| Cost of that machine time | $0.11 | $0.11 | $0.12 | $0.12 | $0.82, private |
| Setup, all jobs together | 6 min | 10 min | 8 min | 15 min | |
| Tests, all jobs together | 76 min | 76 min | 88 min | 80 min | |

| Whole job | A | B | GitHub, same fixes |
|---|---|---|---|
| api-chaos | 68 s | 47 s | 87 s |
| power-cut | 351 s | 229 s | 195 s |
| test-backend-race 1/5 | 433 s | 439 s | 257 s |
| test-backend-race 2/5 | 287 s | 410 s | 220 s |
| test-backend-race 3/5 | 288 s | 273 s | 190 s |
| test-backend-race 4/5 | 305 s | 235 s | 223 s |
| test-backend-race 5/5 | 377 s | 186 s | 283 s |
| test-backend-suite 1/3 | 519 s | 378 s | 548 s, all three |
| test-backend-suite 2/3 | 236 s | 329 s | |
| test-backend-suite 3/3 | 284 s | 365 s | |
| test-multiinstance | 255 s | 388 s | 248 s |
| test-frontend, app 1/5 | 431 s | 238 s | 272 s, a third of the tests |
| test-frontend, app 2/5 | 366 s | 259 s | 268 s, a third of the tests |
| test-frontend, app 3/5 | 355 s | 560 s | 353 s, a third of the tests |
| test-frontend, app 4/5 | 255 s | 403 s | |
| test-frontend, app 5/5 | 282 s | 212 s | |
| test-frontend, other packages | 176 s | 323 s | 166 s |
| test-frontend, quark_widgets 1/2 | 326 s | 216 s | 174 s |
| test-frontend, quark_widgets 2/2 | 183 s | 225 s | 146 s |

- **More even jobs did not make the run end sooner.** They did become more even on GitHub's runners, where the race jobs
  took 190 to 283 s, and 215 to 440 s in round 15. On Errand the same job can take twice as long in one run as in the
  other, because it depends on what the machine has cached and on the jobs next to it.
- **One checkout took 411 s in B.** The job app 3/5 waited that long for `git fetch`, which takes 4 s in the median. The
  run would otherwise have ended after 8.2 minutes. It happened in 4 of the 314 checkouts since round 10.
- **19 jobs need a seventh machine.** Three jobs fit on a machine, so six machines hold 18. In A the last job waited 207
  s for a new machine, and then had it to itself for 282 s.
- **The caches decided more than the weights.** In B four of the five app jobs found the output of Flutter's build
  hooks, and their first test started 50 to 66 s after the packages were there. The fifth did not, and took 217 s. The
  slowest package of the race jobs started after 17 to 26 s on machines that had compiled with the race detector before,
  and after 234 and 243 s on the one that had not.

## Round 18: new machines start with full caches

2026-12-28, 05:31 to 05:48. This is round 16 with its problems fixed
([iac#187](https://github.com/autobutler-org/iac/pull/187)). Before its first job starts, a new machine downloads what
the machines of round 17 had in their caches: 112,533 files with 7.9 GB, in seven archives with 2.4 GiB. The tests are
those of round 17. A ran on seven new machines, and B on the same ones after it. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52232172487) and
[B](https://github.com/autobutler-org/quark/actions/runs/52233527010). All jobs passed.

| Whole run | Round 15 C, new machines, empty caches | Round 17 A | Round 17 B | A, new machines | B |
|---|---|---|---|---|---|
| Machines used | 6 | 7 | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 50 min | 44 min | 44 min | 35 min | 34 min |
| Start to finish | 13.2 min | 9.2 min | 10.0 min | 10.1 min | 6.8 min |
| First test job started after | 154 s | 26 s | 28 s | 179 s | 30 s |
| Cost of that machine time | $0.14 | $0.12 | $0.12 | $0.10 | $0.09 |
| Setup, all jobs together | 11 min | 8 min | 15 min | 10 min | 8 min |
| Tests, all jobs together | 102 min | 88 min | 80 min | 71 min | 69 min |

| Whole job | A, new machines | B |
|---|---|---|
| api-chaos | 39 s | 45 s |
| power-cut | 241 s | 233 s |
| test-backend-race 1/5 | 262 s | 348 s |
| test-backend-race 2/5 | 281 s | 247 s |
| test-backend-race 3/5 | 391 s | 348 s |
| test-backend-race 4/5 | 261 s | 248 s |
| test-backend-race 5/5 | 159 s | 191 s |
| test-backend-suite 1/3 | 375 s | 235 s |
| test-backend-suite 2/3 | 188 s | 158 s |
| test-backend-suite 3/3 | 201 s | 347 s |
| test-multiinstance | 317 s | 216 s |
| test-frontend, app 1/5 | 314 s | 318 s |
| test-frontend, app 2/5 | 255 s | 200 s |
| test-frontend, app 3/5 | 245 s | 181 s |
| test-frontend, app 4/5 | 334 s | 307 s |
| test-frontend, app 5/5 | 306 s | 307 s |
| test-frontend, other packages | 150 s | 210 s |
| test-frontend, quark_widgets 1/2 | 266 s | 248 s |
| test-frontend, quark_widgets 2/2 | 258 s | 257 s |

- **Full caches save three minutes on new machines**, and a third of the machine time. Their jobs ran as fast as on
  machines that had been at work for hours.
- **Filling took 14 to 20 s on five machines.** On the other two the first connections to the bucket timed out, and it
  took 28 and 30 s.
- **B is the fastest run of all rounds.** Every job found its caches. The slowest package started 12 to 38 s into the
  test step in all eight backend jobs. GitHub's runners needed 8.0 and 9.7 minutes for the same tests.
- **The first job still waits three minutes on new machines.** DigitalOcean had them after about 50 s, and opened them
  to jobs 50 to 60 s later. The image took 20 s for backend and 45 s for frontend jobs, the containers that prepare a
  job 20 s, and filling 15 s. Most of these steps could overlap.
- **Databases waited for a CPU.** On the machine with three backend jobs, PostgreSQL's processes stood still for 30% of
  a minute in B. `dockerd` starts them outside the job's pod, where they share a small part of the CPUs
  ([#69](https://github.com/autobutler-org/errand/issues/69)). The race tests of `internal/db` send many small queries
  one after another. They took 172 to 307 s in rounds 17 and 18, and 53 s on GitHub's runner. Round 19 changes that.

## Round 19: databases inside their jobs' limits

2026-12-28, 05:56 to 06:17. `dockerd` now starts a job's containers inside the job's pod
([#70](https://github.com/autobutler-org/errand/pull/70)), so PostgreSQL shares the job's CPUs and counts towards its
memory limit. Two smaller changes: pods tolerate the taint that DigitalOcean keeps on a new machine until its network is
ready ([iac#189](https://github.com/autobutler-org/iac/pull/189)), and a checkout below 1 MB/s is tried again
([quark#5782](https://github.com/autobutler-org/quark/pull/5782)). The tests are those of round 18. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52235438533) and
[B](https://github.com/autobutler-org/quark/actions/runs/52237071623). All jobs passed.

| Whole run | Round 18 A, new machines | Round 18 B | A, new machines | B |
|---|---|---|---|---|
| Machines used | 7 | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 35 min | 34 min | 43 min | 39 min |
| Start to finish | 10.1 min | 6.8 min | 12.0 min | 8.1 min |
| First test job started after | 179 s | 30 s | 155 s | 29 s |
| Cost of that machine time | $0.10 | $0.09 | $0.12 | $0.11 |
| Tests, all jobs together | 71 min | 69 min | 96 min | 81 min |

- **Four of the seven machines started without caches**, so the times of whole runs say nothing about the change. Pods
  now started 25 s sooner, and filling gave up after six tries in 23 s. The other three machines reached the bucket's
  private address for the first time about 95 s after they had joined. B met the same machines.
- **Databases wait less for a CPU.** In B the processes of the slowest one stood still for 17% of four minutes, where it
  was 30% of a minute in round 18. `internal/db` took 215 and 234 s under the race detector, after 307 and 288 s.
- **No job ran out of memory**, although a job's limit now includes its database.
- **No checkout was slow**, so the change to checkouts has not been tested by a real one.

## Round 20: jobs spread over the machines

06:21 to 06:37. Kubernetes now prefers a machine with fewer jobs of the same label, and filling a new machine's caches
is tried for up to 80 s ([iac#188](https://github.com/autobutler-org/iac/pull/188)). Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52238660064) and
[B](https://github.com/autobutler-org/quark/actions/runs/52239831831). All jobs passed.

| Whole run | Round 18 A, new machines | Round 18 B | A, new machines | B |
|---|---|---|---|---|
| Machines used | 7 | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 35 min | 34 min | 30 min | 35 min |
| Start to finish | 10.1 min | 6.8 min | 8.3 min | 7.8 min |
| First test job started after | 179 s | 30 s | 171 s | 26 s |
| Cost of that machine time | $0.10 | $0.09 | $0.08 | $0.10 |
| Tests, all jobs together | 71 min | 69 min | 63 min | 68 min |

- **New machines were 1.8 minutes faster than in round 18.** All seven had full caches, after 22 to 32 s, and most of
  that time they waited for the bucket.
- **One machine with a slow disk decided how long B took.** Its CPUs waited for the disk 10 to 16% of the time, against
  1 to 3% on the others. Its three jobs ended last, after 308, 374 and 429 s.
- **In B no machine had more than two backend jobs**, where one had three in round 18. In A one still had three, because
  the first machines that are ready take what is waiting.
- **One package decides how long each backend job takes.** Of the test steps of A's five race jobs, `internal/files`
  took 222 of 251 s, `internal/chat` 204 of 220, `internal/db` 217 of 231, `pkg/backup` 221 of 236, and
  `pkg/util/authutil` 176 of 193. Most of their tests run one after another.

**Why a new machine reaches the bucket so late.** A small probe ran on each of A's new machines, once with the machine's
own address and once with a pod's:

| First answer after the machine joined | With the machine's address | With a pod's address |
|---|---|---|
| GitHub | 5 to 7 s | 32 to 40 s |
| The bucket's private address | 5 to 7 s | 82 to 88 s |

Pods on all seven machines reached the bucket at the same moment, within three seconds. DigitalOcean probably sets up
the routes back to the pods' addresses then. GitHub needs none, because it only sees the machine's address.

## Round 21: machines prepared while they are closed

06:40 to 06:54. A DaemonSet starts on every new machine as soon as it joins, before the machine takes jobs. It uses the
machine's own address, pulls both images, and fills the caches. The rest is as in round 20. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52241347836) and
[B](https://github.com/autobutler-org/quark/actions/runs/52242439679). All jobs passed.

| Whole run | Round 18 A, new machines | Round 20 A, new machines | A, new machines | B |
|---|---|---|---|---|
| Machines used | 7 | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 35 min | 30 min | 27 min | 26 min |
| Start to finish | 10.1 min | 8.3 min | 7.3 min | 6.0 min |
| First test job started after | 179 s | 171 s | 119 s | 29 s |
| Cost of that machine time | $0.10 | $0.08 | $0.07 | $0.07 |
| Setup, all jobs together | 10 min | 10 min | 7 min | 6 min |
| Tests, all jobs together | 71 min | 63 min | 54 min | 58 min |

- **The first job on a new machine starts after two minutes instead of three.** The backend image was there 20 s after a
  machine had joined, the caches after 36 to 42 s, and the frontend image after 56 to 66 s.
- **What is left is mostly DigitalOcean's part:** 45 to 50 s to make a machine, and 36 to 56 s until pods can start on
  it. Then a backend job needs 15 to 21 s for its own containers. A frontend job needs 28 to 33 s, because its image is
  still on the way.
- **B is the fastest run so far.** No job waited for an image. In round 19 two frontend jobs waited 29 and 36 s for
  theirs, on machines that had only run backend jobs.

## Round 22: Flutter's last compile stays on the machine

06:55 to 07:06. `flutter test` compiles the app before its first test, and starts from its last compile if it finds one.
The frontend jobs now leave that file on their machine, 31 to 104 MB, and the next job of the same kind takes it. The
rest is as in round 21. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52243448511) and
[B](https://github.com/autobutler-org/quark/actions/runs/52244125045), both on machines that were running already.

| Whole run | Round 21 B | A | B |
|---|---|---|---|
| Machines used | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 26 min | 25 min | 26 min |
| Start to finish | 6.0 min | 4.7 min | 5.6 min |
| First test job started after | 29 s | 27 s | 30 s |
| Cost of that machine time | $0.07 | $0.07 | $0.07 |
| Tests, all jobs together | 58 min | 50 min | 55 min |

- **A job that finds a compile is 42 s faster.** In A there was none yet, and in B only three of the eight frontend jobs
  found one. In rounds 22 and 23 together, 15 jobs did, and their tests took 144 s in the median. The other 17 took 186
  s.
- **The same in a trial on one machine:** one small test took 53 s without the file and 11 s with it. The file only
  helps in a checkout at the same path, since it names every source by its full path.
- **One job of A failed,** the first since round 17. A test wanted three chat messages to be sent within 250 ms, and the
  machine needed longer ([quark#5810](https://github.com/autobutler-org/quark/issues/5810)).

## Round 23: four packages run their tests side by side

07:09 to 07:21. In round 20 one package decided how long each race job took. Most tests of `internal/db`,
`internal/chat`, `internal/photos` and `pkg/util/authutil` now run beside each other, up to eight at once. The rest is
as in round 22. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52245429017) and
[B](https://github.com/autobutler-org/quark/actions/runs/52246228831). All jobs passed.

| Whole run | Round 22 A | Round 22 B | A | B |
|---|---|---|---|---|
| Machines used | 7 | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 25 min | 26 min | 26 min | 26 min |
| Start to finish | 4.7 min | 5.6 min | 5.5 min | 5.0 min |
| Cost of that machine time | $0.07 | $0.07 | $0.07 | $0.07 |
| Tests, all jobs together | 50 min | 55 min | 54 min | 52 min |

| Package, under the race detector | Round 22 A | Round 22 B | A | B |
|---|---|---|---|---|
| `internal/db` | 148 s | 189 s | 91 s | 74 s |
| `internal/chat` | 154 s | 155 s | 81 s | 102 s |
| `pkg/util/authutil` | 91 s | 97 s | 74 s | 74 s |
| `internal/photos`, all five shares | 478 s | 617 s | 529 s | 515 s |
| All packages together | 52 min | 68 min | 66 min | 62 min |

- **The packages got faster, and the run did not.** `internal/db` and `internal/chat` need about half the time. Then the
  next package decides, here `pkg/backup` with 212 s and `internal/files` with 154 to 207 s. Both have tests that share
  a folder or a drive, so theirs still run one after another.
- **`internal/photos` gained nothing.** Its tests decode large pictures and keep a CPU busy from start to end, on
  machines that have no CPU to spare.
- **A changed package is compiled again on each machine.** In four of B's eight backend jobs the longest package started
  after 41 to 47 s, and after 10 to 20 s where the machine had seen the new code before.
- **A run uses 8,000 to 9,000 CPU seconds.** Seven machines could do that in two and a half minutes if it were spread
  evenly. In B one machine worked on 7 of its 8 CPUs for four minutes, while others were done after less than three.

## Round 24: tests that wait run two at a time

07:29 to 07:41. `test-multiinstance` starts several copies of Quark on one database and mostly waits, for example until
a stopped copy's work is free again. It took 203 to 210 s in all six runs of rounds 21 to 23. Its tests now run two at a
time, each with a database of its own ([quark#5815](https://github.com/autobutler-org/quark/issues/5815)). The rest is
as in round 23. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52248267555) and
[B](https://github.com/autobutler-org/quark/actions/runs/52249207654). All jobs passed.

| Whole run | Round 23 A | Round 23 B | A | B |
|---|---|---|---|---|
| Machines used | 7 | 7 | 6 | 7 |
| Machine time, a machine with several jobs counted once | 26 min | 26 min | 26 min | 25 min |
| Start to finish | 5.5 min | 5.0 min | 5.8 min | 4.5 min |
| Cost of that machine time | $0.07 | $0.07 | $0.07 | $0.07 |
| Tests, all jobs together | 54 min | 52 min | 54 min | 50 min |
| `test-multiinstance`, whole job | 206 s | 204 s | 131 s | 149 s |

- **Its tests took 94 and 106 s**, and 172 s in both runs of round 23. They need little CPU, so a busy machine does not
  slow them down the way it does the packages of round 23.
- **More at once gains nothing.** On a laptop two at a time took 76 s and eight took 73 s, because the longest test
  waits for 72 s. Eight opened 256 connections to PostgreSQL, which allows 100 unless it is told otherwise.
- **The run is not shorter for it.** Other jobs take longer than this one did. Its place on a machine is free a minute
  sooner, which counts when several runs share the machines.
- **A had six machines.** The seventh had been idle for ten minutes and was stopped, and a trial held one place on
  another. Two jobs of A waited 59 and 138 s for a place.

## Round 25: the chart prepares new machines

07:55 to 08:15. In round 21 a DaemonSet made by hand prepared the new machines. Now the chart does it, with
`prepare: true` on both runners ([#73](https://github.com/autobutler-org/errand/issues/73)). While a new machine is
still closed, the chart pulls the runner's images there and runs the runner's init containers, which fill the caches.
The tests are those of round 24. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52251983900) and
[B](https://github.com/autobutler-org/quark/actions/runs/52253508192), each on seven machines that had not existed
before. The same test failed in both.

| Whole run | Round 18 A, new machines | Round 21 A, prepared by hand | A | B |
|---|---|---|---|---|
| Machines used | 7 | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 35 min | 27 min | 31 min | 32 min |
| Start to finish | 10.1 min | 7.3 min | 7.8 min | 8.0 min |
| First test job started after | 179 s | 119 s | 108 s | 117 s |
| Cost of that machine time | $0.10 | $0.07 | $0.09 | $0.09 |
| Tests, all jobs together | 71 min | 54 min | 66 min | 69 min |

- **The chart is as quick as the DaemonSet made by hand.** The machines joined 53 to 62 s after the run was created, and
  took jobs 32 to 54 s later. Their images and caches were complete 9 to 36 s after that.
- **Old caches cost what the early start gained.** The machines were filled with the caches of round 17, which do not
  have Flutter's last compile (round 22). All eight frontend jobs compiled everything again, and their tests took 30
  instead of 22 minutes. The backend jobs on the same machines got less CPU time for it. New caches need to be packed
  every day ([#50](https://github.com/autobutler-org/errand/issues/50)).
- **The test that failed had a time limit.** It allows a database query 250 ms. On these busy machines correct queries
  took 317 to 473 ms. It now counts the pages that a query reads, which are the same on any machine
  ([quark#5824](https://github.com/autobutler-org/quark/pull/5824)).

## Round 26: jobs that should be equally long

08:15 to 08:46. The tests of two more packages, `internal/files` and `pkg/backup`, are divided over the race jobs one by
one. The weights of the other packages come from the last rounds, and the app's test files are dealt so that its five
jobs should take the same time. All runs used the seven machines of round 25 B. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52254930152),
[B](https://github.com/autobutler-org/quark/actions/runs/52255925706) and
[D](https://github.com/autobutler-org/quark/actions/runs/52258714250) have the new division. Run
[C](https://github.com/autobutler-org/quark/actions/runs/52257540518) has the old one, with the same code as round 24.

| Whole run | Round 24 A, old | Round 24 B, old | A | B | C, old | D |
|---|---|---|---|---|---|---|
| Machines used | 6 | 7 | 7 | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 26 min | 25 min | 33 min | 32 min | 32 min | 26 min |
| Start to finish | 5.8 min | 4.5 min | 6.1 min | 6.3 min | 6.7 min | 5.6 min |
| Cost of that machine time | $0.07 | $0.07 | $0.09 | $0.09 | $0.09 | $0.07 |
| Tests, all jobs together | 54 min | 50 min | 68 min | 65 min | 65 min | 58 min |
| CPU time that went to other customers, by DigitalOcean's figures | 0 to 1% | 0% | 0 to 4% | 1 to 11% | 1 to 6% | 0 to 1% |
| App jobs, shortest to longest | 108 to 256 s | 140 to 228 s | 209 to 322 s | 191 to 278 s | 207 to 299 s | 121 to 298 s |

- **The new division gained nothing that these runs can show.** The app's jobs were no closer together than before, and
  which jobs share a machine changes a job's time by more than the division does. One race job took 138, 258 and 217 s
  with the same tests. The division stays out of Quark.
- **The machines were slower than in round 24.** C has round 24's code and took 32 machine minutes instead of 25 and 26.
  They share their CPUs with other customers, who used some of the time in A, B and C. A comparison needs both versions
  on the same machines, one after the other. Without C, this round would have looked like a step back.
- **Another order found another weak test.** With the new deal, the same job of the app's tests failed in all three
  runs. A video player from one test was still being closed during the next one
  ([quark#5829](https://github.com/autobutler-org/quark/pull/5829)).
- **Two tests with a time limit failed.** The query of round 25 took 267 to 358 ms in B and C. In B a document preview
  that normally takes 2 s passed its limit of 30 s.

## Round 27: fresh caches on new machines

08:51 to 09:09. Everything is as in round 25, except that new machines get the caches that the machines of round 26
left. Packing them took 28 s: only files that the last 55 minutes had used, 6.9 GB, in seven archives of 2.3 GiB
together. Runs [A](https://github.com/autobutler-org/quark/actions/runs/52260411288) and
[B](https://github.com/autobutler-org/quark/actions/runs/52262030411), each on seven machines that had not existed
before.

| Whole run | Round 25 A, old caches | Round 25 B, old caches | A | B |
|---|---|---|---|---|
| Machines used | 7 | 7 | 7 | 7 |
| Machine time, a machine with several jobs counted once | 31 min | 32 min | 25 min | 29 min |
| Start to finish | 7.8 min | 8.0 min | 7.4 min | 7.0 min |
| First test job started after | 108 s | 117 s | 117 s | 111 s |
| Cost of that machine time | $0.09 | $0.09 | $0.07 | $0.08 |
| Tests, all jobs together | 66 min | 69 min | 50 min | 62 min |

- **Fresh caches save almost a minute.** All frontend jobs of A started from Flutter's last compile, and their tests
  took 22 minutes together instead of 30. The copy was complete on all 14 machines, after 14 to 19 s.
- **One machine decides when a run ends.** In A both `quark_widgets` jobs and a race job met on one machine. It had no
  idle CPU for almost four minutes, and its last job ended 317 s after the first one had started. The other six machines
  were done after 171 to 270 s. In B the three jobs that need the least CPU had a machine to themselves, idle 79% of the
  time, while the five machines with the most work took 277 to 305 s.
- **The jobs need very different amounts of CPU.** Each one requests the same share of a machine. This is what the
  kubelets counted in B, databases included:

  | Jobs | CPU time together | Each job |
  |---|---|---|
  | app, 5 jobs | 2,853 s | 324 to 723 s |
  | test-backend-race, 5 jobs | 1,798 s | 292 to 433 s |
  | quark_widgets, 2 jobs | 1,280 s | 591 and 689 s |
  | test-backend-suite, 3 jobs | 951 s | 256 to 423 s |
  | other packages | 264 s | |
  | test-multiinstance, power-cut, api-chaos | 191 s | 116, 52 and 23 s |
  | All 19 | 7,336 s | |

  Seven machines could do this in 131 s. The jobs took 305 s, because the work was not spread evenly and because most
  jobs end with a few long tests that use one CPU each.
- **DigitalOcean's CPU figures are misleading right after a run.** They arrive minutes late, so they only cover the
  first part of each job. For one job of 200 s in A they say that 4% of the machine's CPU time was idle. By the
  machine's own counters, in `/proc/stat`, 69 to 83% was idle from the 135th second on. The figures in rounds 6, 13, 14
  and 26 were taken the same way.
- **A race job failed in B.** A page test of the picture frame waited 50 ms for a script and looked too early
  ([quark#5830](https://github.com/autobutler-org/quark/issues/5830)).

## Round 28: one frontend and one backend job on each machine

09:43 to 10:07. Until now every job asked for the same share of a machine, so any three jobs could meet on one. In round
27 that was a race job and both `quark_widgets` jobs in one place, and three jobs that mostly wait in another. This
round tries requests that follow the CPU time the jobs need. All four runs have the same code, round 24's with two test
fixes, and used the same eight machines in turns. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52268658318) and
[C](https://github.com/autobutler-org/quark/actions/runs/52270525905) have the new requests, runs
[B](https://github.com/autobutler-org/quark/actions/runs/52269585687) and
[D](https://github.com/autobutler-org/quark/actions/runs/52271443685) the old ones.

| CPUs requested by | Old | New |
|---|---|---|
| A frontend job (500 s of CPU time on average) | 2.4 | 4.2 |
| A backend job (340 s) | 2.4 | 2.8 |
| test-multiinstance, power-cut, api-chaos (40 to 100 s) | 2.4 | 0.4 |

| Whole run | A, new | B, old | C, new | D, old |
|---|---|---|---|---|
| Machine time, a machine with several jobs counted once | 28 min | 28 min | 27 min | 30 min |
| Start to finish | 5.0 min | 5.5 min | 5.0 min | 5.9 min |
| First test job's start to last test job's end | 260 s | 290 s | 250 s | 312 s |
| Cost of that machine time | $0.08 | $0.08 | $0.08 | $0.08 |
| Tests, all jobs together | 48 min | 49 min | 46 min | 54 min |
| test-multiinstance | 193 s | 135 s | 181 s | 149 s |

- **The new requests are 9 to 15% faster**, and now the default on the pilot. Every machine got one frontend and one
  backend job, and three of them also one of the small ones. With the old requests, one machine had two race jobs and a
  frontend job in D, and another a single job.
- **Jobs that mostly wait still need some CPU.** With 0.4 CPUs the multi-instance tests took 45 s longer, because their
  neighbors use whatever they ask for and more. They get 0.8 now, frontend jobs 4 and backend jobs 2.6. Together that is
  7.4 CPUs, and 7.43 of a machine's 8 are left for jobs.
- **Unequal jobs are the next limit.** The app's five jobs needed between 330 and 650 s of CPU time. In A one machine
  was done after 114 s and another after 260 s.
- **A race job failed in C**, in the same page tests as in round 27
  ([quark#5830](https://github.com/autobutler-org/quark/issues/5830), fixed since).

## Rounds 29 and 30: equal frontend jobs, and slow packages in several processes

11:03 to 11:53, three versions in turns on the same eight machines, each twice. Runs
[A](https://github.com/autobutler-org/quark/actions/runs/52281452380) and
[D](https://github.com/autobutler-org/quark/actions/runs/52285754012) are the base: round 28 with 0.8 CPUs for the small
jobs. Runs [B](https://github.com/autobutler-org/quark/actions/runs/52283147511) and
[E](https://github.com/autobutler-org/quark/actions/runs/52287042452) add three changes that were each measured alone
first: the race run without tests of very large inputs
([quark#5833](https://github.com/autobutler-org/quark/pull/5833)), PostgreSQL's faster file copy
([quark#5764](https://github.com/autobutler-org/quark/pull/5764)), and frontend jobs divided by measured time
([quark#5835](https://github.com/autobutler-org/quark/pull/5835)), eight of them instead of seven. Runs
[C](https://github.com/autobutler-org/quark/actions/runs/52284728086) and
[F](https://github.com/autobutler-org/quark/actions/runs/52288167486) are round 30. They also run the tests of a slow
backend package in two to four processes.

| Whole run | A, base | D, base | B, 29 | E, 29 | C, 30 | F, 30 |
|---|---|---|---|---|---|---|
| Machine time | 34 min | 33 min | 34 min | 31 min | 31 min | 30 min |
| First job's start to last job's end | 370 s | 371 s | 445 s | 364 s | 308 s | 351 s |
| The same without power-cut | 295 s | 321 s | 401 s | 294 s | 293 s | 291 s |
| Tests, all jobs together | 57 min | 58 min | 59 min | 50 min | 50 min | 48 min |
| Failed jobs | 0 | 0 | 0 | 0 | 1 | 2 |

- **Round 29 shows no clear gain for the whole run.** E is faster than both base runs and B is slower than both. The
  differences between two runs of one version are as large as those between versions.
- **Several processes are not worth it on full machines.** The table below shows that they shorten a job that has a
  machine to itself. Here three jobs share one, the run gains nothing over E, and tests with fixed time limits run out
  of time. Four tests failed in C and F, and none in the other runs. The change was not proposed to Quark.
- **power-cut ended last in every run**, after 303 to 439 s. It compiles its image each time.
  [quark#5814](https://github.com/autobutler-org/quark/issues/5814) will let it download the image.

## A day of agents

What Quark's agents did on GitHub's runners between 2026-12-26 02:08 and 2026-12-28 01:45, and what the same runs would
need on Errand. The load tests are left out.

| | |
|---|---|
| Test runs | 457: 206 for pull requests, 161 in the merge queue, 90 on `main` |
| On 27 December alone | 314 |
| In the busiest 60 minutes | 32 |
| Pull request runs canceled because a newer push replaced them | 35, after 11 minutes in the median |

Quark's path filter skips the tests that a change cannot affect. Of the 305 pull request and merge queue runs that
passed:

| Tests needed | Runs | Job time, mean |
|---|---|---|
| Backend and frontend | 126 (41%) | 131 min |
| Frontend only | 130 (43%) | 69 min |
| Backend only | 27 (9%) | 65 min |
| Neither | 22 (7%) | none |
| All | 305 | 89 min |

**How many machines that takes.** This is calculated, with the real start times, sides and cancellations of the 414 runs
that ran tests, the job times of rounds 23 and 24, and three jobs on a machine, at most two of them frontend jobs. A new
machine takes 100 s, and an idle one stops after ten minutes. For one full run the calculation gives 28 machine minutes,
where those rounds measured 25 and 26, so its machine time is a little high.

| Machines at most | Machine hours a day | Cost a day | Median run | 9 of 10 runs end within |
|---|---|---|---|---|
| 4 | 69 | $11 | 12 min | 37 min |
| 5 | 82 | $14 | 9 min | 21 min |
| 6 | 97 | $16 | 7 min | 14 min |
| 8 | 124 | $21 | 6 min | 10 min |
| 10 | 145 | $24 | 5 min | 9 min |
| 12 | 163 | $27 | 5 min | 8 min |
| 15 | 182 | $30 | 5 min | 7 min |
| 30 | 208 | $35 | 5 min | 7 min |
| GitHub's runners with the tests of round 18, when no job waits for one | | $122 if private, $0 for Quark | 8 min | 8 min |
| GitHub's runners with the tests of those days, measured | | $246 if private, $0 for Quark | 18 min | 28 min |

- **Eight to ten machines are enough** for this load. More of them cost more and gain little, because then the longest
  job decides the time.
- **A pool that is too small falls behind quickly.** With 10 machines 9 of 10 runs end within 9 minutes, and with 4 the
  same runs take up to 37.
- **The rounds paid off more than machines did.** With the job times of round 10 and two jobs on a machine, the same
  days needed 20 machines and $51 a day for a median of 19 minutes. With those of round 18 it was 10 machines, $25 and 7
  minutes.
- **Machines that always run gain nothing.** The agents start a run every seven minutes on average, so idle machines are
  rarely stopped.

## What a change can affect

Calculated on 2026-12-28 for the last 300 changes merged to Quark's `main`. Would it pay to run only the tests that a
change can affect? A Go package counts as affected if its test program holds a package that the change touches. A
Flutter test file counts as affected if it imports a changed file, directly or through other files. The shares are of
test time.

| | Backend | Frontend |
|---|---|---|
| Changes that run these tests today | 150 | 228 |
| Test time they can affect, median | 96% | 98% |
| Test time they can affect, mean | 73% | 82% |
| Changes that can affect less than 10% | 28 | 11 |
| Changes that can affect 10 to 50% | 10 | 3 |
| Changes that can affect 50 to 99% | 66 | 166 |
| Changes that affect everything | 46 | 48 |

- **It would save about a quarter of the backend's test time and a fifth of the frontend's.** Almost every package
  imports the same few others. In the median a Flutter test file imports 2,992 of the app's 4,677 files.
- **"Everything" is mostly the pipeline itself.** Those changes touch the path filters, the `Makefile` or the test
  workflow, and any test could notice them.

## Several Flutter compilers in one job

2026-12-27, 08:07 to 08:41, while round 0 was finishing. Quark branch `5548_errand-parts-2`, which adds
[quark#5666](https://github.com/autobutler-org/quark/pull/5666). One run for each setting:
[2](https://github.com/autobutler-org/quark/actions/runs/52079177798),
[3](https://github.com/autobutler-org/quark/actions/runs/52079186261) and
[4](https://github.com/autobutler-org/quark/actions/runs/52079195055) compilers. Times are for the test step alone.

| Group | 1 (round 0) | 2 | 3 | 4 |
|---|---|---|---|---|
| other packages | 319 s | 217 s | 229 s | 178 s |
| quark_widgets 1/2 | 441 s | 292 s | 339 s | 344 s |
| quark_widgets 2/2 | 449 s | 339 s | 332 s | 382 s |
| app 1/3 | 955 s | 817 s | 908 s | killed |
| app 2/3 | 968 s | 765 s, 1 test failed | 634 s, 1 test failed | killed |
| app 3/3 | 868 s | 638 s | 676 s, 1 test failed | killed |

- With 4 compilers, the runners of all three app groups were lost. The one checked had exited with code 137, and
  machines had reached 13 to 14 GB, so the 12 GiB limit is the likely cause. GitHub took about nine minutes to report
  that job as failed.
- The failed tests are `photos_page_viewer_total_test.dart` (with 2 and with 3) and `image_viewer_geometry_test.dart`
  (with 3). They passed with one compiler, so they may depend on timing. That is not confirmed.
- Two compilers gave most of the gain. Repeat it before relying on the differences between 2, 3 and 4.

## Changes tried on one job

2026-12-28, 09:09 to 09:34, after round 27. Seven machines ran one job of round 24's code each, again and again, with
nothing else on the machine. Every job ran three times with a change and three times without it, in turns. The numbers
are means, and the first run on each machine is left out.

| Change | Job | Time without | with | CPU time without | with |
|---|---|---|---|---|---|
| No profiler in Flutter's test programs | app (1/5) | 149 s | 151 s | 618 s | 607 s |
| Themes kept from one test to the next | app (1/5) | 146 s | 145 s | 593 s | 584 s |
| The same | quark_widgets (1/2) | 187 s | 187 s | 678 s | 681 s |
| 50 test files in one compile, instead of 25 | app (1/5) | 158 s | 190 s | 659 s | 615 s |
| Go collects garbage less often (`GOGC=400`) | test-backend-race (1/5) | 142 s | 142 s | 379 s | 381 s |
| The same | test-backend-suite (1/3) | 95 s | 97 s | 401 s | 387 s |
| Tests are built but not run | test-backend-race (1/5) | 144 s | 53 s | 411 s | 175 s |

- **None of the first six is worth keeping.** Repeated runs of the same job differ by 5 to 15%, and most of these
  changes stay below that. 50 files in one compile need 7% less CPU time, but the job then has only four groups for its
  four compilers, and lasts as long as the slowest one.
- **Building takes 43% of a race job's CPU time**, although every package is in the cache. Go does not keep the finished
  test programs, so it links each of the job's 21 again, at about 90 MB each. No single dependency stands out in them.
- **Neighbors cost more than any of this could save.** The tests of the first race job take 142 s alone on a machine. In
  round 27, with two other jobs next to them, they took 238 and 263 s.

### Second session

10:07 to 11:02, with round 29's code. Again one job alone on a machine, in turns. Means of two runs or more.

| Change | Result |
|---|---|
| Race run without the tests of very large inputs | the job with `internal/files` takes 79 s instead of 144 s, others the same |
| PostgreSQL copies databases with `FILE_COPY` | 3 to 9% less time in most backend jobs |
| Eight PostgreSQL servers instead of one | no gain |
| CPU priority for the slowest packages, on 3 CPUs | no gain |
| Flutter without widget creation tracking | no gain |

Tests of a slow package in two to four processes, the two runs of each job:

| Job | One process | Several |
|---|---|---|
| Race 1/5 | 63 and 73 s | 66 and 65 s |
| Race 2/5 | 77 and 79 s | 69 and 71 s |
| Race 3/5 | 88 and 75 s | 61 and 58 s |
| Race 4/5 | 135 and 149 s | 84 and 86 s |
| Race 5/5 | 53 and 52 s | 43 and 42 s |
| Suite 1/3 | 105 and 97 s | 96 and 90 s |
| Suite 2/3 | 82 and 84 s | 90 and 95 s |
| Suite 3/3 | 97 and 101 s | 66 and 68 s |

A gain on an idle machine can disappear on a full one, so a change needs a full run before it is kept.

## The fixes on GitHub's runners

Seventeen of the fixes from these rounds were merged into Quark on 2026-12-28. Full test runs in its merge queue took 98
to 100 minutes, all jobs together, in the last three before. The first with all seventeen took
[67 minutes](https://github.com/autobutler-org/quark/pull/5764).

## Packages through Larder

2026-12-27, 23:28 to 23:40. [One job](https://github.com/autobutler-org/quark/actions/runs/52188152942) downloads what
Quark's jobs download, in turn from the public registries and through a
[Larder](https://github.com/autobutler-org/larder) 0.1.0 server on the same cluster. Each download starts with an empty
cache. Medians of four downloads from the public registries and three from Larder, after one that filled it.

| | Public registry | Larder | Larder, first time |
|---|---|---|---|
| `npm ci` | 34.4 s | 33.6 s | 40.0 s |
| `go mod download` | 6.2 s | 8.6 s | 27.9 s |
| `flutter pub get` | 21.5 s | 18.7 s | 24.5 s |
| `docker pull postgres:19` | 5.4 s | 5.4 s | 7.8 s |

- **Larder makes none of Quark's jobs noticeably faster.** The public registries answer this cluster quickly. Larder can
  still refuse versions that are too new, which this job did not try.
- **`npm ci` hardly downloads anything.** It takes 31 s with every package already on disk, and 2.5 s without install
  scripts. The rest is one package, `ttf2woff2`, compiling itself.
- **Go modules are slower through Larder**, which [larder#45](https://github.com/autobutler-org/larder/issues/45) is
  about.
- **Jobs wait for GitHub's cache instead.** In B of round 8, 17 jobs spent 661 s in `setup-go`, mostly on one cache of
  598 MB ([#50](https://github.com/autobutler-org/errand/issues/50)).
