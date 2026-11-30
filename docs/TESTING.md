# Testing

People trust a model checker's "no violations", so a wrong one does real
harm. The tests check meaning: reachable sets, depths, verdicts, traces,
completion status, and counts. Everything uses the standard library
(`testing` and native fuzzing).

## 1. Oracles

Every semantic test compares against something independent of the engine:

1. **Hand-worked expectations.** `Grid2` (SEMANTICS.md §6) and water jugs,
   plus the bounded-run tables, in [CONFORMANCE.md](CONFORMANCE.md).
2. **Analytic counts.** `GridN` with D dimensions and K values has `K^D`
   states. The 8-puzzle has 181,440 reachable boards (9!/2).
3. **The reference explorer**, `internal/reference`. It shares no traversal
   code with `core` or `check`: it keeps a `map[string]int` from key to BFS
   depth, expands level by level with plain slices, and is short enough to
   check by reading.
4. **Brute-force enumeration** for the optimizer.

## 2. Unit tests

Each component has table-driven tests: queue order across growth and
compaction, key helpers, `Status` and `StopReason` formatting, the
interruption schedule, config validation, and the store.

## 3. State identity

- **Same sets, not just counts.** For every reference model and every random
  graph, the admitted keys and their depths equal the reference explorer's
  (`check/sets_internal_test.go`).
- **Key injectivity** is the model's obligation. A property test generates
  pairs of reachable states and requires equal keys to imply equal successor
  keys and equal invariant results (`check/keys_internal_test.go`,
  `models/keys_test.go`).
- **Hash collisions.** `TestStoreMatchesBaseline` runs the store against a
  plain map under forced collisions: every key in one bucket, equal tags at
  different positions, equal positions with different tags, and the real
  hash. It covers empty keys, prefix keys, and keys spanning chunks.
- **Mutation detection.** `Config.DetectMutation` re-encodes each state when
  it is dequeued and compares it with the key stored at admission. A
  deliberately aliasing model confirms that it fires (`TestDetectMutation`).

## 4. Violations

Deliberately broken models must give `Violation` with the expected invariant
and the exact action sequence. `internal/tracetest.Expect` checks the
sequence by replaying the trace without the engine. A violation in an
initial state has a 0-step trace (CONFORMANCE.md M9). Each protocol model
(register, alternating-bit protocol, task queue) has a broken variant, which
shows its invariants can fail at all.

## 5. Counterexamples

Every `Violation` in the conformance and random-graph tests is replayed by a
test helper, not by the engine: each step must be an emission of the
previous state's `Next`, and the last state must violate the reported
invariant. Its length must equal the minimum depth of any violating state
according to the reference explorer. Water jugs give exactly 6 steps; `Grid2`
gives the trace in SEMANTICS.md §6.

## 6. Determinism, replay, and counting

- Repeated runs of the same model and configuration give identical results,
  `WallTime` aside (`TestDeterminism`, `TestRegisterDeterministic`).
- A model whose `Next` order changes between calls is reported as
  `ModelError` when its trace is replayed, never as a counterexample.
- The statistics identities of SEMANTICS.md §10 are asserted only under their
  preconditions. I1 and I2 hold on every run, `ModelError` included. I3 holds
  only on `Exhausted` runs, and I4 only after normal completion.
- The callback contract (D-001) has its own tests: emitting after `false`,
  nested emits from `AppendKey` or an invariant, callbacks retained across
  expansions or used after `Run` returns, and a panic after a detected misuse
  (`check/callback_lifetime_test.go`, the `TestRegression_*` cases in
  `check/behavior_test.go`). `TestExpansionAllocatesOnlyTheCallback` pins the
  Phase 4 allocation count.

## 7. Bounds, limits, and cancellation

`TestConformance` runs every row of the CONFORMANCE.md tables: water jugs
J1–J20, `Grid2` G1–G6, multiple initial states M1–M9, and empty `Init` E1–E2.
Each row fixes the model, limits, invariant, and outcome, plus every count.
Together they cover:

- depth limits where every successor is already seen (`Exhausted`), and where
  one isn't (`Bounded`);
- state limits equal to and below the reachable count;
- violations just beyond a limit (`Bounded`, never `Violation`) and within it;
- both limits on the same transition, decided by the check order;
- cancellation after a depth cutoff (`Incomplete`) and once the frontier is
  empty (normal completion);
- state limits reached while `Init` is still emitting;
- an empty `Init` (`ModelError`, never `Exhausted`).

Other tests cover timeouts, cancellation before `Init` and mid-run, the heap
limit, invalid configuration rejected before any callback, and the check
schedule with K = 1. `TestNoStopReasonIsExhausted` enumerates every
`StopReason` and fails if any of them can produce `Exhausted`; adding a
reason without a case fails it too.

## 8. Random graphs

`internal/randgraph` builds random finite directed graphs from a seed: node
count, out-degrees, initial nodes, and a "bad" subset. `TestRandomGraphs`
(`check/fuzz_test.go`) runs seeds 0–999 and checks the outcome, every count,
I1 and I2, trace minimality and replay, and determinism against the reference
explorer. `TestRandomGraphSetsAndDepths` checks the admitted sets and depths
on the same seeds. To reproduce a failure:

```
go test ./check -run 'TestRandomGraphs/seed<N>$'
```

## 9. Fuzzing

- `FuzzExploreMatchesReference` (`check`) fuzzes the graph parameters of the
  random-graph differential test.
- `FuzzKeyHelpersInjective` (`core`) checks that keys built from several
  fields never collide for different values.

## 10. Regression tests

Every bug fix gets a test that fails without it, named after the bug
(`TestRegression_NestedEmitFromAppendKey`, …).

## 11. Optimizer

`optimize` is tested against hand-solved instances (including the
OPTIMIZATION.md §8 knapsack) and against brute force on 500 random instances,
complete and limited. Branch-and-bound must return the same assignment as
exhaustive search on every instance. Every `StopReason` must give
`BestFound` or `NoneFound`, never `Optimal`. `VerifyPruning` must catch a
deliberately wrong `Prune` and `Bound`, and no callback may be able to change
the assignment a later callback sees.

## 12. CLI

`cli` is tested through `cli.Run` with injected arguments and writers:
registration errors, every command and flag, text and JSON output with the
JSON keys pinned, every exit code, parameters, cancellation and timeouts, the
two-stage interrupt (with a fake signal channel), output failures, and runner
panics. `cmd/atlas` runs every built-in model and problem, with and without
parameters.

## 13. Benchmarks as tests

Every benchmark checks its expected result ([BENCHMARKS.md](BENCHMARKS.md)
§4) and fails on a wrong count or a trace that doesn't replay.

## Before handing in a change

```
gofmt -l .            # must print nothing
go vet ./...
go test ./...
go test -race ./...   # required when concurrency is involved
```

## What the tests can't show

They show that Atlas implements its semantics on the models tested. They
can't show that a user's model matches a real system, or that a user's
`AppendKey` is injective. The key-injectivity check in §3 is internal test
code, but the same idea is easy to apply to your own model.
