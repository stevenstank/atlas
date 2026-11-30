# Roadmap

Atlas was built in phases, each with exit criteria and each started only once
the owner authorized it. Phases 0–5 and the CLI are done. Phase 6 is a list
of optional work, of which only release packaging has started.

| Phase | Name | Status |
|-------|------|--------|
| 0 | Specification | done 2026-10-04 |
| 1 | Correctness-first engine | done 2026-10-05 |
| 2 | Protocol models and readable results | done 2026-10-05 |
| 3 | Performance baseline | done 2026-10-20 |
| 4 | Performance engineering | three changes landed 2026-11-30; no new baseline campaign |
| 5 | Optimizer | done 2026-10-21 |
| — | CLI | done 2026-12-01 (D-019) |
| 6 | Research and release hardening | release packaging in progress; the rest not started |

Rules that held throughout: no phase weakens a guarantee an earlier one
established; new behavior updates SEMANTICS.md or DECISIONS.md in the same
change; and changes go to the owner uncommitted, in chunks of about 700 lines.

## Phase 0: Specification

The semantics ([SEMANTICS.md](SEMANTICS.md)), architecture, decision records
D-001 to D-012, testing and benchmark methodology, and two hand-worked
models: `Grid2` (SEMANTICS.md §6) and water jugs, with every bounded case
([CONFORMANCE.md](CONFORMANCE.md)). The exit criterion was that two readers
would predict the same statistics for `Grid2`.

## Phase 1: Correctness-first engine

`core` and `check`: the model contract, exact key-based deduplication, a FIFO
frontier, parent/edge recording, depth and state limits, cancellation,
statistics, and trace replay. Also an independent reference explorer and the
reference models `Grid2`, `GridN`, and water jugs.

Evidence: the conformance tables run as `TestConformance`; the admitted sets
and depths match the reference explorer on every reference model and on
1,000 random graphs; every counterexample replays and is minimal; repeated
runs are identical; and `TestNoStopReasonIsExhausted` shows that no limit or
interruption can produce `Exhausted`.

## Phase 2: Protocol models and readable results

Three protocol models in `models`, each with a broken variant:

- `Register`: a register shared by 2–3 clients with private caches, checked
  for stale reads. The broken variant skips cache invalidation.
- `ABP`: the alternating-bit protocol over lossy, duplicating channels. The
  broken sender ignores the ack bit.
- `TaskQueue`: workers that crash and retry, checked for lost and duplicated
  tasks. Two broken variants.

Each model's tests pin status, states, transitions, terminal states, and
depth at 5–7 sizes, all checked against the reference explorer. The smallest
size of each was counted by hand. The broken variants' counterexamples are
pinned step by step and were reviewed for readability. `Result.String` makes
`Bounded` and `Incomplete` impossible to read as success (D-013). Terminal
states are counted, not treated as deadlocks (D-010).

## Phase 3: Performance baseline

`internal/bench` holds suite version 1 (B1–B8 plus held-out V1,
[BENCHMARKS.md](BENCHMARKS.md) §3), and every run checks its semantic result.
The one-shot driver `atlasbench` measures peak RSS and time to first
counterexample, and `baseline.sh` runs randomized, provenance-checked
campaigns.

- The 2026-10-06 baseline failed the agreement criterion: 3 of 21 wall-time
  comparisons differed at p < 0.05. Its bottleneck analysis still stands:
  [2026-10-06-ryzen7-7435hs-wsl2-analysis.md](benchmarks/2026-10-06-ryzen7-7435hs-wsl2-analysis.md).
- D-007 was amended to a Holm-corrected rule fixed before the data. The
  2026-10-20 campaign passed it, with no `sec/op` comparison significant
  after correction:
  [2026-10-20-ryzen7-7435hs-wsl2.md](benchmarks/2026-10-20-ryzen7-7435hs-wsl2.md).
  That means no difference was detected, not that the sets are equivalent:
  set B ran 6.6% slower, a drift confounded with set order.

## Phase 4: Performance engineering

Three changes, each chosen from profiles, each kept only if every
correctness test still passed, and each measured as an interleaved A/B in
one session (10 rounds, alternating order, `benchstat` at α = 0.05; Ryzen 7
7435HS, WSL2, Go 1.26.1). Interleaving was needed because two sequential
`testing.B` runs of the same build disagreed on 10 of 21 workloads.

1. **Optimizer callback refill** (2ea7f9a). Each callback's assignment is
   now copied from a slice maintained as the search assigns values, instead
   of being rebuilt from domain positions. Added `optimize/bench_test.go`.
   `BenchmarkSolve`: −16% to −52% sec/op.
2. **Visited set** (8cd99dc, D-003 amended). The `map[string]StateID` became
   a key arena plus an open-addressing table, still with exact key
   comparison (ARCHITECTURE.md §3.2). Wall time improved by 7–49% on 20 of
   the 21 suite workloads (B4: no significant difference) and by 15.6% on V1.
   Peak RSS fell 5–38%.
3. **Per-expansion guard** (cae90a4, D-001 amendment). The guard that
   detects misuse of a `Next` callback is now held by the engine and
   identified by a generation number, so each expansion allocates one object
   instead of two. Allocations fell by exactly the number of expanded states.
   Wall time improved by 3–10% on the 20 suite workloads and by 11.4% on V1.
   Removing the closure as well would make a retained callback
   indistinguishable from a fresh one, which D-001 forbids.

The raw data lives outside the repository, in
`~/atlas-bench-data/2026-11-30-*` on the measuring machine. Not done: an
updated baseline campaign under D-007 (the original exit criterion), and the
candidates not taken: key encoding, frontier representation, and hashing
each key once instead of twice.

## Phase 5: Optimizer

`optimize`: assignment problems with exhaustive search (D-015) and
branch-and-bound with user-supplied `Prune` and `Bound` (D-016), plus
`Config.VerifyPruning` to check their cuts. It is tested against hand-solved
instances and brute force on 500 random instances. Branch-and-bound returns
exhaustive search's assignment on every instance. Stopped runs are always
`BestFound` or `NoneFound`.

Deferred: the proven bound for interrupted runs (OPTIMIZATION.md §5),
optimization over reachable states (shape (b)), and best-first search.

## CLI

Package `cli` and `cmd/atlas` (D-019): `check`, `solve`, `list`, `version`,
and `help`; compile-time registration with runtime parameters; text and JSON
reports; distinct exit codes for proofs, negatives, inconclusive results,
model errors, usage errors, and internal errors; and a two-stage interrupt.
`check.Result` gained `BoundLimit` and `CompleteBelow` for the JSON reports.
[CLI.md](CLI.md) is the reference.

## Phase 6: Research and release hardening (optional)

Each item needs its own decision record, its soundness assumptions written
down, and a validation plan before any code.

| Item | Soundness assumption | Validation |
|------|----------------------|------------|
| Release packaging (in progress) | — | Runnable examples (D-017) and the v0.x policy (D-018) are done; v0.1.0 is tagged |
| Symmetry reduction | The model is symmetric under the group used, and the representative is computed correctly | Reduced count equals the number of orbits; verdicts match the unreduced run |
| Partial-order reduction | Independence and visibility are correct for the invariants checked; cycle proviso | Verdicts match the full run; check whether traces stay shortest (usually they don't) |
| Parallel BFS | A contract under D-008 | Counts equal the sequential run; `-race`; trace lengths |
| Larger benchmark models | — | Expected counts from an independent source |

Also open, without a phase: DFS (D-004, only if frontier memory becomes the
measured limit), a heap limit for `optimize`, and liveness checking, which
is a research question rather than planned work.
