# Atlas

Atlas is an explicit-state model checker and finite-domain optimizer written
in Go. You describe a system as a Go model: its initial states, a function
that emits each state's successors, and a canonical byte key per state. Atlas
explores every reachable state breadth-first, checks your invariants on each
one, and when one fails, hands you the shortest sequence of steps that gets
there. The same repository has a small optimizer for assignment problems,
exhaustive or branch-and-bound, and a CLI that runs both.

The only tag is v0.1.0 (`go get github.com/stevenstank/atlas@v0.1.0`). The
Phase 4 performance work, the CLI, and `check.Result.BoundLimit` and
`CompleteBelow` came after it. Atlas needs Go 1.26 and has no dependencies
outside the standard library.

## What a result means

Every check run ends in exactly one status, and only one of them is a proof:

| Status       | Meaning |
|--------------|---------|
| `Exhausted`  | Every reachable state was admitted and satisfies every invariant. |
| `Violation`  | An invariant failed. The result carries a shortest counterexample. |
| `Bounded`    | A depth or state limit excluded at least one reachable state. No admitted state violates an invariant; nothing is known about the rest. |
| `Incomplete` | Canceled, timed out, or hit the heap limit. Nothing is concluded. |
| `ModelError` | The model panicked, broke the `emit` contract, or was nondeterministic on replay. |

The optimizer has the same split: `Optimal` and `Infeasible` are proofs over
the declared domains, while `BestFound` and `NoneFound` mean the search
stopped early.

An `Exhausted` run proves something about the model you wrote at the sizes
you chose. It says nothing about your production code, larger sizes, or
liveness. [docs/SEMANTICS.md](docs/SEMANTICS.md) spells this out.

## Writing a model

```go
type Model[S, A any] interface {
    Init(emit func(S) bool)
    Next(s S, emit func(A, S) bool)
    AppendKey(buf []byte, s S) []byte
}
```

`Init` and `Next` push states through `emit`. When `emit` returns `false`,
stop emitting and return; the run is ending. Two states are the same state
exactly when their keys are equal, so `AppendKey` has to be canonical: sort a
set before encoding it, but don't sort a queue. `core.AppendUint`,
`AppendInt`, `AppendBool`, and `AppendString` produce self-delimiting
encodings you can concatenate safely. Emitted states belong to the engine;
copy a slice or map before changing it.

```go
res, err := check.Run(ctx, model, check.Config[S]{
    Invariants: []check.Invariant[S]{{Name: "NoLostUpdate", Holds: noLostUpdate}},
    MaxDepth:   check.Max(20), // optional
})
// err is non-nil only for an invalid Config; everything else is in res.
fmt.Print(res) // status, claim, trace if any, counts
```

The runnable examples are the best starting point, and `go test` checks their
output: `ExampleRun` and `ExampleRun_exhausted` in
[check/example_test.go](check/example_test.go), and `ExampleSolve` and
`ExampleSolve_branchAndBound` in
[optimize/example_test.go](optimize/example_test.go). Larger models (a cached
register, the alternating-bit protocol, a task queue with crashing workers)
are in [models/](models/).

## The CLI

```
go install ./cmd/atlas        # from a checkout; v0.1.0 predates the CLI

atlas list
atlas check jugs                                   # Violation, exit 1
atlas check register --param clients=2 --param ops=3
atlas check grid --param d=6 --param k=10 --timeout 5s --format json
atlas solve knapsack --param capacity=20 --strategy bnb
```

Go can't load generic models at runtime, so the CLI runs models that were
compiled in. `atlas` ships with the reference models and a knapsack problem.
To run your own, write a small `main` that registers them with package `cli`
and calls `cli.Main`; you get the same commands, flags, JSON output, and exit
codes. See [docs/CLI.md](docs/CLI.md).

## Status

The engine was specified first, then implemented and tested against
hand-worked conformance tables, an independent reference explorer, and 1,000
random graphs. A Phase 3 baseline measured it. Phase 4 made three measured
changes; the largest, a new visited set, cut wall time by 7–49% on 20 of the
21 suite workloads. No new baseline campaign has been run since. The
optimizer and the CLI are complete. [docs/ROADMAP.md](docs/ROADMAP.md) has the details and what
is still open.

Not supported: liveness or temporal properties, DFS or parallel search,
state-space reductions, optimization over reachable states, and a heap limit
for the optimizer.

## Compatibility

v0.x follows [D-018](docs/DECISIONS.md#d-018-versioned-api-and-compatibility-policy-for-v0x--accepted-2026-10-22):
a patch release doesn't break covered API, and any breaking change, including
a change to a documented verdict, trace, assignment, or counted statistic,
bumps the minor version. Not covered: `core.Store`, `core.Queue`,
`core.StateID`, `core.NoParent`, `core.MaxStoreLen`, the `models` package, and
the wording of printed output and error messages. Use keyed struct literals,
since covered structs may gain fields.

## Documentation

| Document | Contents |
|----------|----------|
| [SEMANTICS.md](docs/SEMANTICS.md) | What a run explores, what each status proves, statistics |
| [ARCHITECTURE.md](docs/ARCHITECTURE.md) | Packages, data flow, data structures |
| [OPTIMIZATION.md](docs/OPTIMIZATION.md) | The optimizer and its result semantics |
| [CLI.md](docs/CLI.md) | Commands, flags, parameters, JSON reports, exit codes |
| [DECISIONS.md](docs/DECISIONS.md) | Decision records D-001 to D-019 |
| [TESTING.md](docs/TESTING.md) | Test oracles and what the suite covers |
| [CONFORMANCE.md](docs/CONFORMANCE.md) | Hand-worked expected results |
| [BENCHMARKS.md](docs/BENCHMARKS.md) | Benchmark suite and measurement procedure; results in [docs/benchmarks/](docs/benchmarks/) |
| [ROADMAP.md](docs/ROADMAP.md) | Phases, what each delivered, what is open |
| [RESEARCH.md](docs/RESEARCH.md) | Notes on TLC, Stateright, Porcupine, and simulation testers |

[CONTRIBUTING.md](CONTRIBUTING.md) covers workflow and review. Atlas is MIT
licensed; see [LICENSE](LICENSE).
