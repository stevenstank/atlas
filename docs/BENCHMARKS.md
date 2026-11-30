# Benchmarks

Suite version 1. Every published number for Atlas comes from the procedure
below; result sets are in [benchmarks/](benchmarks/).

## 1. Principles

1. **Correct before fast.** Every benchmark run checks its semantic result. A
   wrong answer fails the run, however fast it was.
2. **Reproducible.** The environment, command, and raw output are recorded for
   every published number.
3. **Statistical.** Repeated runs, medians, and `benchstat` comparisons. A
   single run proves nothing.
4. **Two separate questions.** "How fast is each state processed?" and "how
   many states must be processed?" are measured and reported separately.
5. **No universal targets.** Throughput depends on state size, transition
   cost, branching factor, and the memory available. A figure like "N states
   per second", given without its model, means nothing.

## 2. Metrics

| Metric                      | Definition | Source |
|-----------------------------|------------|--------|
| States discovered           | SEMANTICS.md §10 | engine stats |
| Transitions examined        | SEMANTICS.md §10 | engine stats |
| States/s                    | states discovered ÷ exploration wall time | derived |
| Transitions/s               | transitions ÷ exploration wall time | derived |
| Total exploration time      | wall time of `Run`, start to result, for `Exhausted` runs | `time` |
| Time to first counterexample| wall time until `Violation` is returned, including trace reconstruction | `time` |
| Violation detection         | wall time until the first invariant evaluation returns false, before trace reconstruction; not the time to first counterexample | `atlasbench` |
| Peak heap                   | max sampled `/memory/classes/heap/objects:bytes` | `runtime/metrics` |
| Peak RSS                    | max resident set size of the process | `atlasbench` (`ru_maxrss`, Linux only) |
| Bytes/state                 | peak heap ÷ states discovered | derived |
| Allocations, bytes allocated| per run | `-benchmem` / `runtime.MemStats` |
| GC cycles, GC CPU fraction  | per run | `runtime/metrics` |

**Total exploration time** and **time to first counterexample** are never
combined or averaged together. They measure different behavior: one measures
throughput over the whole space, the other measures how directly the search
reaches a bug.

## 3. Fixed benchmark suite

The suite is versioned. Changing a model or its parameters creates a new suite
version, and results are compared only within the same version.

| ID  | Model                         | Size parameters         | Expected result (checked)            | Measures |
|-----|-------------------------------|-------------------------|--------------------------------------|----------|
| B1  | `Grid2`                       | fixed                   | `Exhausted`, 9 states, 12 transitions| fixed overhead |
| B2  | `GridN`                       | D=4, K ∈ {10,20,40}     | `Exhausted`, K^D states              | per-state cost, tiny states, scaling |
| B3  | 8-puzzle                      | fixed                   | `Exhausted`, 181,440 states          | moderate branching, small keys |
| B4  | Water jugs                    | big 5 L, small 3 L      | `Violation`, trace length 6          | time to first counterexample (micro) |
| B5  | Two-phase commit (Lamport's TwoPhase) | N RMs ∈ {3,4,5,6} | `Exhausted`, counts from the reference explorer | protocol-shaped workload |
| B6  | Message passing (bounded, lossy): `models.ABP` | 3 messages, channel cap ∈ {2,3,4} | `Exhausted`, counts from the reference explorer | bounded message passing (fixed-size states) |
| B7  | Task queue, `EarlyClose` broken variant | 8 tasks, 2 workers, 1 crash | `Violation`, trace length 21 (reference explorer) | deep counterexample in a large space |
| B8  | `GridN` + padded payload      | D=4, K ∈ {10,20,40}, payload ∈ {64,256} B | `Exhausted`, K^D states | effect of state size alone |
| V1  | Held-out validation: `models.Register` | 3 clients, 2 ops | `Exhausted`, 25,543 states (Phase 2 record) | guard against tuning only for the suite |

Expected counts for B5–B7 come from the reference explorer
([TESTING.md](TESTING.md) §1) and are recorded before any performance work.
V1 is not used to guide optimization. It is measured only to confirm that a
gain is real.

## 4. Correctness checks

Each benchmark function, and the one-shot driver:

- asserts `Status`, `StatesDiscovered`, and (for violations) the trace length
  and invariant name against the table above;
- replays the counterexample for B4 and B7;
- fails the benchmark (`b.Fatal`) on any mismatch.

## 5. Procedure

**Environment (recorded with every result set).** CPU model and core count,
RAM, OS and kernel version, whether running under virtualization or WSL2,
`go version`, `go env GOOS GOARCH GOAMD64`, build flags, `GOMAXPROCS`,
`GOGC`, `GOMEMLIMIT`, the Atlas commit hash and whether the tree had
uncommitted changes, and the suite version.

**Machine hygiene.** Plug in power, close other heavy processes, and run
nothing else during measurement. Note it when this is not possible, as on WSL2
or a shared machine. Results from different machines are never compared
directly.

**Throughput and allocations** (`testing.B`):

```
go test -run '^$' -bench . -benchmem -count 10 ./internal/bench > new.txt
benchstat old.txt new.txt
```

Report the median and the confidence interval from `benchstat`. Changes within
the noise are reported as "no significant difference".

**Peak memory.** `testing.B` reuses one process, so heap peaks get mixed
across iterations. Peak heap and RSS are therefore measured with the one-shot
driver `internal/bench/cmd/atlasbench`, which runs one workload once per
process and records peak RSS itself on Linux. Repeat at least 5 times and
report the median.

**Time to first counterexample.** Also measured with the one-shot driver, at
least 10 runs, median, so that one-time costs are included as a user would see
them.

**Before/after comparisons.** Two sequential `testing.B` runs of the same
build in one WSL2 session disagreed on 10 of 21 workloads, so a comparison
between two builds interleaves them: build both test binaries, then run them
alternately for 10 rounds, flipping which goes first, and compare with
`benchstat` at α = 0.05. Phase 4 measured every change this way. Every run
still checks its semantic result.

**Baseline campaigns (D-007).** A baseline is one campaign of two
independent sets, A then B, of 10 rounds. Each round runs every suite
workload once with `atlasbench`, one workload per process, profiles off.
`atlasbench` is the one-shot driver above; it checks every run's result
before printing anything. A campaign is made with `internal/bench/baseline.sh
OUTDIR` at a clean commit. The `testing.B` suite stays available for
per-iteration throughput.

- **Preflight.** Before writing anything, the script checks `RUNS` and
  `SEED`, requires the checkout that holds the script to be clean, and
  requires `OUTDIR` to lie outside its worktree, with symlinks and `..`
  resolved. Files inside the worktree would make the build look modified.
  `OUTDIR` must not exist, and is claimed with a single `mkdir`, so two
  campaigns cannot share it. A refusal exits 2 and creates nothing.
- **Provenance.** The driver is built from the checkout. Before any workload
  runs, its `go version -m` metadata must give `vcs.revision` equal to HEAD
  and `vcs.modified=false`.
- **Build configuration.** A campaign measures the toolchain's default build:
  - **Command:** `go build -o OUTDIR/atlasbench ./internal/bench/cmd/atlasbench`,
    with no flags.
  - **Environment:** reduced (`env -i`) to `PATH` and `HOME`, plus
    `GOENV=off`, `GOFLAGS=`, `GOWORK=off`, and `GOTOOLCHAIN=local`.
    `GOENV=off` is needed because an empty `GOFLAGS` alone still falls back to
    values set with `go env -w`. Other inherited variables (`GOEXPERIMENT`,
    `GOAMD64`, `CGO_CFLAGS`, ...) never reach the build.
  - **Metadata check:** the driver's metadata must then name the atlasbench
    package, list no dependencies, and give `-buildmode=exe`, `-compiler=gc`,
    empty `CGO_*FLAGS`, and `GOAMD64=v1`. The only other build settings
    allowed are `CGO_ENABLED`, `GOARCH`, `GOOS`, and `DefaultGODEBUG`, which
    are recorded but not enforced (2026-10-06: `CGO_ENABLED=1`,
    `linux/amd64`). Any other setting is refused, including `-race`,
    `-gcflags`, `-ldflags`, `-tags`, `-trimpath`, `-cover`, `-asan`, `-msan`,
    `-pgo`, `GOEXPERIMENT`, and `GOFIPS140`.
  - **Limits of the metadata:** Go calls these settings informational, not
    exhaustive. They do not record `-overlay`, `-toolexec`, or the
    toolchain's own integrity, and `-trimpath` hides `-ldflags`. So the
    controlled build establishes the configuration, and the metadata check
    only confirms it.
  - **Supplied binaries:** a binary supplied with `ATLASBENCH` is refused,
    because its configuration cannot be established from its metadata.
  - **Records:** `campaign.txt` records the build command, the build
    environment, the toolchain version, and the recorded settings.
- **Runtime configuration.** The script unsets `GOGC`, `GODEBUG`,
  `GOMEMLIMIT`, and `GOMAXPROCS` for every process it starts, so workloads
  run with the Go runtime defaults: `GOGC=100`, no memory limit, the
  `GODEBUG` defaults of the binary (non-default ones would appear as
  `DefaultGODEBUG` in its build metadata), and a `GOMAXPROCS` the runtime
  chooses from the CPU count, CPU affinity, and any cgroup quota. Each run
  records its `gomaxprocs`. `campaign.txt` records the unset and any
  inherited values (`runtime-env-inherited`). Other variables the runtime
  reads, such as `GOTRACEBACK`, are not controlled.
- **Launch.** From the checkout, with nothing else running:
  `env -u BASH_ENV -u ENV RUNS=10 bash internal/bench/baseline.sh OUTDIR`,
  optionally with `SEED=<decimal>`. The script refuses a non-empty
  `BASH_ENV` or `ENV`, but bash runs such a file before the script starts,
  so `env -u` removes them first.
- **Order.** Each round runs the workloads in its own shuffled order, so a
  workload's position and predecessor vary between rounds and between sets.
  (The 2026-10-06 baseline ran set A in suite order and set B in reverse,
  which gave each workload one fixed predecessor per set.) The orders come
  from `atlasbench -plan` (`internal/bench/plan.go`). A master seed (`SEED`,
  default 64 random bits; canonical decimal only, as in `bench.ParseSeed`, so
  the recorded seed is the seed used) gives the round seeds through
  SplitMix64, and each round's seed gives a Fisher–Yates shuffle.
  `plan.tsv`, with every round's seed, is written before the first workload
  runs. `SEED=<master seed>` reproduces it.
- **Records.** `OUTDIR` holds:
  - `campaign.txt`: commit, dirty flag, master seed, driver hash, and result;
  - `status`;
  - `plan.tsv`;
  - `manifest.tsv`: per invocation, the set, round, position, seed,
    workload, start and end times (UTC), exit status, wall time, and the
    paths of its stdout and stderr under `logs/`;
  - `loadavg.tsv`;
  - `A.txt` and `B.txt`: the `benchstat` inputs, each run still preceded by
    `atlasbench`'s environment capture.
- **Load average.** `loadavg.tsv` holds `/proc/loadavg` before each round
  and at the end. It observes only the WSL2 Linux guest. It does not measure
  Windows host load, CPU frequency, power state, or thermal state.
- **Failure.** A setup step fails if it exits nonzero, if the provenance
  check fails, or if the plan is not exactly the expected sequence of sets,
  rounds, positions, workloads, and per-round seeds. An invocation fails if
  it exits nonzero (a wrong semantic result exits 1) or does not print
  exactly one result line for its workload. On the first failure, the script
  writes `failures.txt`, keeps the logs of the step or invocation, marks the
  campaign `invalid`, and stops. Nothing is retried or skipped, and an
  invalid campaign is not published as a baseline. An interrupted campaign
  is marked `aborted`.
- **Limitation.** Set B still runs after set A, so slow drift over the
  session remains confounded with the set.
- **Analysis, fixed before the data.** Run `benchstat` from
  `golang.org/x/perf`, pinned, twice:

  ```
  go run golang.org/x/perf/cmd/benchstat@v0.0.0-20260929162123-406019bb8b68 A.txt B.txt
  go run golang.org/x/perf/cmd/benchstat@v0.0.0-20260929162123-406019bb8b68 -alpha 0.002380952380952381 A.txt B.txt
  ```

  The first run is the report: every metric at the default α = 0.05, as
  before. The second run decides the D-007 criterion: **the sets agree only
  if all 21 `sec/op` rows show `~`.** 0.002380952380952381 is 0.05/21, the
  first Holm–Bonferroni threshold. Holm rejects anything only if the
  smallest p-value is below that threshold. So "no `sec/op` row significant
  at α = 0.05/21" is exactly "no comparison significant after Holm
  correction at family-wise α = 0.05". `benchstat` compares its unrounded
  p-value with `-alpha`, which avoids the rounding of its printed `p=`.
  - If a row is significant, the campaign has failed. The full Holm result
    is still reported: rerun with `-alpha` 0.05/20, 0.05/19, and so on. The
    j smallest p-values are rejected when, for each i ≤ j, at least i rows
    are significant at α = 0.05/(22 − i).

## 6. Profiling

```
go test -run '^$' -bench 'B3' -count 1 -cpuprofile cpu.out -memprofile mem.out ./internal/bench
go tool pprof -top cpu.out
go tool pprof -sample_index=alloc_space -top mem.out
GODEBUG=gctrace=1 <driver> B2 ...      # GC frequency and pause behavior
go test ... -trace trace.out && go tool trace trace.out   # scheduling/GC timeline
```

The Phase 3 bottleneck report lists the top functions by CPU and by allocated
bytes for B2, B3, B5, and B6, and the share of CPU time spent in GC. Profile
files are kept with the results set. Since `*.out` files are git-ignored, the
owner decides what gets archived.

## 7. Scaling

For B2 (K = 10…40), B5 (N = 3…6), and B6 (cap = 2…4), plot states/s and
bytes/state against states discovered. The analysis looks for:

- states/s falling as the visited set grows (cache misses, GC scanning);
- bytes/state rising (data-structure overhead);
- the largest size that completes on the reference machine within a stated
  memory limit.

## 8. Reporting format

Each published result set is one file, `docs/benchmarks/<date>-<machine>.md`,
containing the environment block, the suite version, the exact commands, raw
`benchstat` output, the driver output for memory and time to counterexample,
and a short interpretation. Interpretations must not claim more than the data
supports.

**Two kinds of improvement are reported separately:**

| Kind | Example | Reported as |
|------|---------|-------------|
| Faster per state | better hashing, fewer allocations | states/s, ns/transition, B/state on the *same* state count |
| Fewer states | symmetry, POR (Phase 6) | states discovered vs. unreduced run, verdict equality, and then wall time |

A reduction that changes the verdict on any suite model is a bug.

## 9. Comparisons with other tools

Atlas makes no claims of being faster than other tools. A comparison may be
published only if **all** of these hold:

1. **Equivalent models.** The same state space, demonstrated by identical
   distinct-state counts (and verdicts) in both tools for every size compared.
2. **Equivalent guarantees.** The configurations being compared give the same
   guarantee. For example, exact storage versus a fingerprint set is not a
   like-for-like comparison unless this is stated and both sides are shown.
3. **Equivalent settings.** The same thread count (single-threaded first), the
   same memory limits, warmed-up JVMs where relevant, and the same machine.
4. **Published method.** The model sources, tool versions, flags, and raw
   output are published so others can rerun them.
5. **Honest scope.** Results apply only to the models measured, and the
   interpretation says so.

Natural candidates: TLC on TLA+ ports of the B2, B3, and B5 models, and
Stateright on Rust ports. Neither has been done.

## 10. Why there is no headline target

Cost per state is roughly key encoding, hashing, visited-set lookup, and
successor generation per transition, plus the memory each state takes. All
of these vary widely between models, so a figure like "N states per second"
means nothing without its model. Atlas sets relative goals instead, measured
against its own earlier builds on the fixed suite.
