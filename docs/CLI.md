# Command-line interface

The `atlas` command runs registered models and optimization problems. The
design and its trade-offs are in [DECISIONS.md](DECISIONS.md) D-019.

## Why models are compiled in

A model is a Go value with type parameters and callbacks. Go can't
instantiate a generic type at run time, `plugin` is tied to one platform and
one exact toolchain build, and a process boundary on every `Next` call would
cost far more than the search itself. So the runner is a library, package
`cli`, and every model it runs is registered at compile time. `cmd/atlas` is
a thin `main` that registers the reference models and a knapsack problem.

Your own models get the same CLI from a few lines:

```go
package main

import (
	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/cli"
)

func main() {
	r := cli.NewRegistry()
	if err := cli.AddCheck(r, "mutex", "two-process mutex", Mutex{N: 2},
		[]check.Invariant[MutexState]{{Name: "MutualExclusion", Holds: mutualExclusion}}); err != nil {
		panic(err)
	}
	cli.Main(r)
}
```

Then `go run . check mutex`, or build it and run it like `atlas`.

## Commands

```
atlas check [flags] <model>
atlas solve [flags] <problem>
atlas list [--format text|json]
atlas version [--format text|json]
atlas help [command]
```

Flags can go before or after the name; `--` ends flag parsing. Results go to
stdout and everything else to stderr, so `--format json` output can be piped
directly.

### check

Explores the model breadth-first and checks its invariants
([SEMANTICS.md](SEMANTICS.md)).

| Flag | Meaning |
|------|---------|
| `--param NAME=VALUE` | Set a model parameter. Repeatable. |
| `--invariant NAME` | Check only this invariant. Repeatable. Selected invariants still run in registration order. Default: all. |
| `--max-depth N` | Admit states at depth ≤ N (N ≥ 0). |
| `--max-states N` | Admit at most N states (N ≥ 1). |
| `--max-heap SIZE` | Stop as `Incomplete` when the sampled live heap exceeds SIZE. Bytes, or a `KiB`/`MiB`/`GiB` suffix. |
| `--timeout DURATION` | Stop as `Incomplete` after DURATION (`30s`, `5m`). |
| `--check-interval K` | Check timeout, heap, and cancellation every K dequeues. Default 1024. |
| `--detect-mutation` | Re-encode each state when it is expanded to catch states mutated after emission. Slower. |
| `--strategy bfs` | The only strategy `check` has. |
| `--format text\|json` | Default `text`. |

Text output is exactly `check.Result.String`: the status, the claim, the
counterexample if there is one, and the state, transition, terminal-state,
and depth counts. Only `Exhausted` reads as verified.

### solve

Searches the problem's assignments depth-first ([OPTIMIZATION.md](OPTIMIZATION.md)).

| Flag | Meaning |
|------|---------|
| `--param NAME=VALUE` | Set a problem parameter. Repeatable. |
| `--strategy S` | `auto` (default), `exhaustive`, or `bnb`. `auto` uses branch-and-bound when the built problem defines `Prune` or `Bound`. `exhaustive` ignores them. `bnb` without either is a usage error. |
| `--max-evals N` | Evaluate at most N complete assignments (N ≥ 1). |
| `--timeout DURATION` | Stop after DURATION. |
| `--check-interval K` | Check timeout and cancellation every K search steps. Default 1024. |
| `--verify-pruning` | Enumerate every cut subtree and report a `ModelError` if a `Prune` or `Bound` call was wrong. Costs about as much as exhaustive search. |
| `--format text\|json` | Default `text`. |

Text output starts with the status (`Optimal: proven: …`,
`BestFound: NOT PROVEN (EvaluationLimit): …`), then the objective and one
`name = value` line per variable when there is an assignment, then the
strategy and search counts.

### list, version, help

`list` shows each model's invariants and parameters, and each problem's
variable count, sense, strategies, and parameters. A problem's variable
count, sense, and strategies come from its default parameters; other values
can change them.

`version` prints the Atlas module version, VCS revision (and whether the
build had uncommitted changes), Go version, and platform, all from the
binary's build info. A program built from a checkout reports a pseudo-version
or `(devel)`.

`help` and `-h` print to stdout and exit 0. Running `atlas` with no
arguments prints usage to stderr and exits 2.

## Parameters

`AddCheckFunc` and `AddSolveFunc` register a build function over declared
parameters:

```go
cli.AddCheckFunc(r, "register", "cached register", []cli.Param{
	{Name: "clients", Default: "3", Usage: "clients, 2 to 3"},
	{Name: "ops", Default: "2", Usage: "operations per client, 1 to 5"},
}, invariants, func(p cli.Params) (core.Model[models.RegState, models.RegAction], error) {
	c, err1 := p.IntIn("clients", 2, 3)
	o, err2 := p.IntIn("ops", 1, 5)
	return models.Register{Clients: c, Ops: o}, errors.Join(err1, err2)
})
```

`Params` has `String`, `Int`, `IntIn`, `Bool`, and `Choice`; their errors wrap
`cli.ErrParam`. The build function runs once at registration with the
defaults, which must succeed, and once per run. Invariants are fixed at
registration.

On the command line, an undeclared name, a parameter set twice, a value
without `=`, or any error the build function returns is a usage error (exit
2). A panic in the build function is a model error (exit 4). Registration
rejects empty, duplicate, or malformed names, nil models and build functions,
and problems whose variable names are empty or repeated, since reports
identify values by name. These errors wrap `cli.ErrRegistration`.

The built-in models and their parameters:

| Name | Parameters (defaults) |
|------|-----------------------|
| `jugs` | none |
| `register` | `clients=3` (2–3), `ops=2` (1–5), `noinvalidate=false` |
| `register-noinval` | none; `register` with `noinvalidate=true` |
| `abp` | `msgs=3` (1–255), `cap=2` (1–4), `ignoreackbit=false` |
| `abp-ignoreackbit` | none; `abp` with `ignoreackbit=true` |
| `taskqueue` | `tasks=3` (1–8), `workers=2` (1–3), `crashes=1` (0–9), `bug=none` (`ackondelivery`, `nonidempotent`) |
| `taskqueue-ackondelivery` | none; `taskqueue` with `bug=ackondelivery` |
| `grid` | `d=3` (1–64), `k=4` (1–256); kᵈ states and no invariants, useful for trying limits and interrupts |
| `knapsack` (solve) | `capacity=30` (0–1000); defines `Prune` and `Bound` |
| `knapsack-overfull` (solve) | none; every item is required, so it is `Infeasible` |

## Exit codes

| Code | Meaning |
|------|---------|
| 0 | Conclusive success: `Exhausted`, `Optimal` |
| 1 | Conclusive negative: `Violation`, `Infeasible` |
| 2 | Usage error: bad flag or argument, unknown name, invalid parameter, unavailable strategy, or a configuration the library rejects (`ErrInvalidConfig`) |
| 3 | Inconclusive: `Bounded`, `Incomplete`, `BestFound`, `NoneFound` |
| 4 | Model error: `ModelError`, or a panic in a build function |
| 5 | Internal error: stdout could not be written, or a status the runner doesn't know |
| 130 | A second interrupt ended the process without a report |

Code 2, code 130, and code 4 from a build panic print no report on stdout.
Code 5 can follow a report that was already written in full or in part.

## Interrupts

The first SIGINT or SIGTERM cancels the run's context. The engine notices at
its next scheduled check, so the run ends `Incomplete` (check) or `BestFound`
or `NoneFound` (solve) with reason `Canceled`. The partial report is printed
as usual and the exit code is 3. A model callback that never returns can't
see the cancellation, so a second signal exits at once with code 130. If it
arrives while the report is being written, the output can be cut short.

Only `cli.Main` handles signals. `cli.Run(ctx, registry, args, stdout,
stderr)` takes its context and writers as arguments, which is how the tests
drive it.

## JSON reports

Every JSON report has `"schema": 1`. A field may be added without changing
the number; removing a field or changing its meaning bumps it. Statuses and
reasons are the library's own `String` values. A field that doesn't apply is
`null`, not omitted.

States, actions, and variable values appear as
`{"text": ..., "value": ...}`. `text` is the `fmt` rendering (`%+v` for
states, `%v` otherwise) and `value` is the `encoding/json` encoding, or
`null` if the value can't be encoded.

`check` report:

```json
{
  "schema": 1,
  "command": "check",
  "model": "jugs",
  "strategy": "bfs",
  "invariants": ["NotFour"],
  "params": {},
  "status": "Violation",
  "reason": "none",
  "verified": false,
  "claim": "invariant \"NotFour\" is violated; counterexample has 6 steps",
  "bound": null,
  "counterexample": {
    "invariant": "NotFour",
    "length": 6,
    "steps": [
      {"index": 0, "action": null, "state": {"text": "{B:0 S:0}", "value": {"B": 0, "S": 0}}},
      {"index": 1, "action": {"text": "FillBig", "value": "FillBig"}, "state": {"text": "{B:5 S:0}", "value": {"B": 5, "S": 0}}}
    ]
  },
  "error": null,
  "error_kind": null,
  "limits": {"max_depth": null, "max_states": null, "max_heap_bytes": null,
             "timeout_ns": null, "check_interval": 1024, "detect_mutation": false},
  "stats": {"init_emissions": 1, "init_admitted": 1, "init_duplicates": 0,
            "admitted": 13, "expanded": 11, "transitions": 38, "duplicates": 26,
            "cutoff_transitions": 0, "state_limit_refusals": 0, "refusal_phase": "none",
            "terminal_states": 0, "max_depth": 6, "frontier_peak": 3, "wall_time_ns": 32776}
}
```

(The trace is shortened here; the real report lists all seven steps.)

- `verified` is true only for `Exhausted`.
- `bound` is set only for `Bounded`: `limit` is the depth or state limit, and
  `complete_below` (state limit only) is the depth below which every
  reachable state was admitted. They come from `Result.BoundLimit` and
  `Result.CompleteBelow`.
- `counterexample` is set only for `Violation`. Step 0 is the initial state
  and has no action.
- `error` and `error_kind` are set only for `ModelError`. `error_kind` is
  `panic`, `no_initial_states`, `callback_contract`, `nondeterministic`,
  `state_mutated`, or `other`.
- `limits` echoes what was configured, with `check_interval` resolved to the
  value used. `stats` mirrors `check.Stats` ([SEMANTICS.md](SEMANTICS.md)
  §10).

`solve` report:

```json
{
  "schema": 1,
  "command": "solve",
  "problem": "knapsack",
  "strategy": "bnb",
  "params": {"capacity": "10"},
  "sense": "maximize",
  "status": "Optimal",
  "reason": "none",
  "proven": true,
  "assignment": [{"variable": "a", "text": "false", "value": false}, ...],
  "objective": 20,
  "error": null,
  "error_kind": null,
  "limits": {"max_evaluations": null, "timeout_ns": null, "check_interval": 1024, "verify_pruning": false},
  "stats": {"evaluations": ..., "feasible": ..., "nodes": ..., "pruned": ..., "bounded": ..., "verified": ...}
}
```

- `proven` is true only for `Optimal` and `Infeasible`.
- `assignment` and `objective` are set only for `Optimal` and `BestFound`.
- `strategy` is what actually ran: `bnb` if the problem had `Prune` or
  `Bound` and the strategy didn't remove them, `exhaustive` otherwise.
- `error_kind` is `panic`, `invalid_prune`, `invalid_bound`, or `other`.

`list --format json` gives `models` (name, description, invariants, params)
and `problems` (name, description, variables, sense, strategies, params).
`version --format json` gives `program`, `atlas`, `revision`, `modified`,
`go_version`, and `platform`.

## Limitations

- Only compiled-in models and problems can run.
- `check` has one strategy, BFS. `solve` has no heap limit.
- Cancellation is seen only at scheduled checks. A callback that blocks can
  only be stopped by the second interrupt.
- A problem whose definition the library rejects, such as a nil `Objective`,
  is caught when it runs (exit 2), not at registration.
- A second SIGTERM also exits 130, not the conventional 143.
