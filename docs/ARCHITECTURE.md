# Architecture

The code and the accepted records in [DECISIONS.md](DECISIONS.md) are
authoritative; this document explains how the pieces fit.

## 1. Packages

```
cmd/atlas ──► cli ──► check ──► core
                 └──► optimize
models (reference models; used by tests, benchmarks, and cmd/atlas)
internal/bench, internal/reference, internal/randgraph, internal/tracetest (tests and benchmarks only)
```

- **core** holds the model contract (`Model`, the `Append*` key helpers) and
  the engine's data structures: the visited set (`Store`) and the FIFO
  (`Queue`). It knows nothing about invariants or objectives.
- **check** is the model checker: BFS, invariants, limits, the interruption
  schedule, statistics, trace replay, and `Result`.
- **optimize** searches assignment problems depth-first, exhaustively or by
  branch-and-bound. It imports no other Atlas package (D-009, D-015).
- **cli** is the command-line runner: a registry of compiled-in models and
  problems, flag parsing, text and JSON reports, exit codes (D-019).
  `cmd/atlas` registers the built-ins and calls `cli.Main`.

`check` and `optimize` never import `cli`. `core.Store`, `core.Queue`,
`core.StateID`, `core.NoParent`, and `core.MaxStoreLen` are exported only so
`check` can use them; they are not covered by the compatibility policy
(D-018).

## 2. Data flow (model checking)

The rules are SEMANTICS.md §8 and D-012. The implementation is
`check/run.go`.

```
check interruptions (C0) ─fires─► Incomplete, Init not called
Init(emit) ── for each emission s0 (depth 0):
     key = AppendKey(s0)
     admitted? ─yes─► InitDuplicates++
     N admitted? ─yes─► refusal (init phase) ─► emit returns false ─► Bounded
     admit; check invariants ─fail─► emit returns false ─► Violation (trace)
     frontier.Push
no initial emission ─► ModelError (no initial states)

loop while frontier not empty:
   before dequeues 1, 1+K, …: check interruptions ─fires─► Incomplete
   (id, s) = frontier.Pop()
   Next(s, emit) ── for each (action, t) in order:
        key = AppendKey(t)
        admitted?            ─yes─► Duplicates++
        depth(id)+1 > D?     ─yes─► CutoffTransitions++   (not admitted)
        N admitted?          ─yes─► refusal (expansion) ─► Bounded
        admit(parent=id, edge=ordinal); check invariants ─fail─► Violation (trace)
        frontier.Push
frontier empty ─► Bounded (DepthLimit) if any cutoff, else Exhausted
```

## 3. Components

### 3.1 Model contract

```go
type Model[S, A any] interface {
    Init(emit func(S) bool)
    Next(s S, emit func(A, S) bool)
    AppendKey(buf []byte, s S) []byte
}
```

Invariants are passed to the checker, not the model:
`check.Invariant[S]{Name string; Holds func(S) bool}`.

Pushing states through `emit` means the model never allocates a slice per
state, and the `bool` return lets the engine ask the model to stop at a
violation or a state-limit refusal (D-001). The engine can't interrupt model
code; it can only ask. `emit` is valid only synchronously, during the call
it was passed to, and never from `AppendKey` or an invariant. The engine
detects every same-goroutine misuse and ends the run with `ModelError`
(`ErrCallbackContract`). It catches a retained callback on a best-effort
basis.

Emitted states belong to the engine. A model whose states contain slices or
maps copies them before changing them. `Config.DetectMutation` re-encodes
each state when it is dequeued and compares the key with the stored one.

### 3.2 State identity and the visited set

A state's identity is its exact key (D-002). Keys come from `AppendKey` into a
reused buffer. The visited set, `core.Store` (D-003, amended 2026-11-30), has
two parts:

- **Key arena.** A new state's key is copied once into an append-only arena
  of byte chunks. The first chunk is 256 B, and each new chunk doubles up to
  1 MiB. A key larger than the next chunk gets a chunk of exactly its size.
  Keys never move during a run, and the caller's buffer isn't retained.
- **Open-addressing table.** A `[]uint64` with linear probing, a power of two
  long, doubled before an `Add` would take it over 3/4 full. A slot is 0
  (empty) or `tag<<32 | (id+1)`, where the tag is the high 32 bits of the
  key's `hash/maphash` hash. A probe starts at `tag & mask`, so growing the
  table only needs the stored tags. The table holds no pointers, so the GC
  never scans it.

`Lookup` hashes the key and probes. A tag match is only a candidate: the
state is present only if the stored bytes equal the key in full. Collisions
can't merge distinct states.

Per-state data lives in parallel slices indexed by the dense `StateID`
(admission order, from 0): the key's location and length, `parent`
(`NoParent` for initial states), `edge` (the emission ordinal within the
parent's `Next`, or the `Init` index), and `depth`. All are written once, at
admission. The hash seed is random per `Store` but affects only table
positions, never IDs or results (D-006).

A key may be at most 4 GiB − 1 bytes, because its length is a `uint32`.
`Store.Add` panics on a longer key rather than truncate it. The panic is in
engine code, so `check.Run` lets it propagate instead of reporting
`ModelError`. `Store.Key` returns a copy; the engine calls it only for
`DetectMutation` and trace replay.

This layout replaced the baseline `map[string]StateID` in Phase 4. Before the
change, `Lookup` and `Add` took 64–78% of engine CPU, and the cost per state
rose with the state count. D-003 has the measurements. Two other layouts were
considered and not built: fixed-width packed keys (only for models whose keys
fit a known width), and a fingerprint-only set like TLC's, which would make
results probabilistic.

### 3.3 Frontier

A FIFO of `(StateID, S)` (`core.Queue`, a slice with a moving head). It holds
the live states so the engine never needs to decode a key. Storing only IDs
and decoding keys would save memory when states are much larger than their
keys, but it needs a model-supplied `Decode`. It hasn't been needed.

### 3.4 Search order

BFS only (D-004). It is what makes counterexamples shortest
(SEMANTICS.md §6). DFS would use less frontier memory and give up that
guarantee; it waits for a measured need. The search loop is in `check`, not
`core`, because the optimizer searches differently.

### 3.5 Invariants and model errors

Invariants run once per admitted state, in declaration order, before the
state is enqueued. A panic in `Init`, `Next`, `AppendKey`, or an invariant is
recovered at the call boundary and becomes `ModelError` with a
`*check.PanicError`. A panic in engine code is re-raised, so engine bugs are
never reported as model bugs.

### 3.6 Counterexample reconstruction

The store keeps only `(parent, edge)` per state, about 8 bytes, and no states
or actions (D-005). To build a trace, the engine walks `parent` back to an
initial state, re-runs `Init` and takes the recorded emission, then calls
`Next` on each state and takes the recorded ordinal. After each step it
compares the replayed state's key with the stored one. A mismatch means the
model is nondeterministic and the result is `ModelError`
(`ErrNondeterministic`). The cost is a few extra `Next` calls, paid only once
per run.

### 3.7 Results

`check.Result` has `Status`, `Reason`, `Violation` (invariant name plus
trace), `Err`, and `Stats`. `Claim()` states exactly what the run shows,
`BoundLimit()` and `CompleteBelow()` return the numbers behind a `Bounded`
claim, and `String()` is the printed form: only `Exhausted` reads as
verified (D-013). There is deliberately no `OK bool`; callers switch on
`Status`.

### 3.8 Statistics

The counters in SEMANTICS.md §10 are plain integer fields, incremented
inline. `WallTime` is the only timing field.

### 3.9 Cancellation and limits

`check.Run(ctx, model, cfg)` checks the context and the heap limit once
before `Init`, then before dequeues 1, 1+K, 1+2K, … (D-012). K is
`Config.CheckInterval`, 1024 by default. There are no checks inside `Init`
or `Next`, and none once the frontier is empty.

| Limit | Mechanism | Exactness |
|-------|-----------|-----------|
| Depth (`MaxDepth`) | depth-D states are checked and expanded; unseen D+1 successors are refused | exact |
| States (`MaxStates`) | N includes initial states; the run stops when an unseen in-depth state would be the (N+1)-th | exact |
| Time | context deadline | checked every K dequeues |
| Heap (`MaxHeapBytes`) | `runtime/metrics` live-heap sample | checked every K dequeues; can overshoot |

`optimize` has its own versions of these: `MaxEvaluations`, the context
checked every `CheckInterval` search steps, its own `Stats` and
`PanicError`.

### 3.10 Benchmarks

`internal/bench` has the fixed suite as `testing.B` benchmarks and a one-shot
driver, `internal/bench/cmd/atlasbench`, for peak RSS and time to first
counterexample. Every run checks its expected result
([BENCHMARKS.md](BENCHMARKS.md)).

## 4. The CLI layer

`cli` wraps generic models without exposing their types to the runner.
`AddCheck[S, A]` and `AddSolve[V]` (and the `…Func` variants that take
parameters) capture the type parameters in a closure that takes options and
returns a plain report struct. The registry stores only those closures plus
names, descriptions, and parameter declarations.

`cli.Run` parses one command line, calls the closure, writes the text or
JSON report, and maps the status to an exit code. It takes its context and
writers as arguments. `cli.Main` adds signal handling and `os.Exit`.
Commands, report fields, and exit codes are in [CLI.md](CLI.md).

## 5. Parallelism

Not implemented (D-008). A parallel BFS needs a concurrent visited set, and
the parent recorded for a state, and with it the trace, could depend on
scheduling. Keeping shortest traces and determinism would take
level-synchronous expansion with deterministic tie-breaking. Anything weaker
needs its own documented contract.
