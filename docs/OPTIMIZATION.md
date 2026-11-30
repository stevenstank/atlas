# Optimization

Package `optimize` searches assignment problems (§2, shape (a)) exhaustively
or by branch-and-bound. The API is recorded in [DECISIONS.md](DECISIONS.md)
D-015 and D-016. Shape (b) and the interrupted-run bound (§5) are not built.

## 1. Purpose and scope

Find a configuration, within a declared finite space, that satisfies every
constraint and minimizes (or maximizes) an objective. Examples include the
cheapest replica placement that keeps a quorum per zone, the minimum-memory
cache configuration that meets a hit-rate model, or the lowest-latency choice
of batching parameters.

**Not** in scope: continuous variables, large combinatorial problems where a
MIP/CP/SAT solver is the right tool, and metaheuristics.

## 2. Problem model

There are two problem shapes. Both are finite, and only (a) is implemented.

**(a) Assignment problems.** Variables `x₁ … xₙ`, each with a finite, ordered
domain `Dᵢ`. A configuration is a full assignment. The search tree assigns
variables in a fixed order, and values in domain order. Every partial
assignment is reached by exactly one path, so **no deduplication is needed**.

**(b) Reachable-state optimization.** Use a model-checking model
(`Init`/`Next`) and minimize the objective over the feasible states in
`Reach(M)`, for example "the reachable failure state with the fewest replicas
lost". The space is a graph, so the core visited set is required.

The shape (a) API:

```go
type Var[V any] struct {
    Name   string
    Domain []V // tried in this order; must be non-empty
}

type Problem[V any] struct {
    Vars      []Var[V]
    Sense     Sense                // Minimize or Maximize; the zero value is invalid
    Feasible  func(a []V) bool     // nil: every assignment is feasible
    Objective func(a []V) int64    // called only on feasible assignments
    Prune     func(partial []V) bool  // optional: true only if no completion is feasible
    Bound     func(partial []V) int64 // optional: optimistic bound on every feasible completion
}

res, err := optimize.Solve(ctx, p, optimize.Config{MaxEvaluations: 0 /* no limit */})
```

`err` is non-nil only for an invalid problem or configuration
(`ErrInvalidConfig`), before any callback runs. A callback panic is a
`ModelError` result with a `*PanicError`. Every callback gets a fresh copy of
the assignment, so a callback that writes to it can't change the search.

**Objective type.** `int64`. Floats would bring NaN, rounding, and
summation-order questions into "the optimum". Maximization compares directly
rather than negating, which could overflow.

**Ties.** Among assignments with the same optimal value, the first in
enumeration order wins: lexicographic in domain positions, `Vars[0]`
changing slowest. The result is deterministic.

## 3. Result semantics

| Status       | Meaning | Claim |
|--------------|---------|-------|
| `Optimal`    | The search space was fully covered, either explored or pruned by a valid `Prune`/`Bound` | The returned value is the global optimum over the declared finite space. |
| `Infeasible` | Fully covered, and no feasible configuration exists | No configuration in the declared space satisfies the constraints. |
| `BestFound`  | Stopped by a limit or cancellation after finding ≥ 1 feasible configuration | Best value found so far. **Not** proven optimal. |
| `NoneFound`  | Stopped by a limit or cancellation before any feasible configuration was found | Nothing. Feasibility is unknown. |
| `ModelError` | A callback panicked, or `VerifyPruning` caught a broken `Prune` or `Bound` | Nothing. |

As with model checking (SEMANTICS.md §8), only `Optimal` and `Infeasible` are
proofs, and both depend on `Prune` and `Bound` being valid when used. Each
assignment is evaluated once, so a nondeterministic `Feasible` or `Objective`
isn't detected; the result reflects the values returned on that call.
`Result.Reason` says what stopped a `BestFound` or `NoneFound` run:
`EvaluationLimit`, `Canceled`, or `DeadlineExceeded`.

## 4. Exhaustive optimization

Enumerate every assignment, evaluate `Feasible`, and keep the best feasible
`Objective` value. Without `Prune` and `Bound`, the result is the global
optimum under one assumption only: the domains declared are the domains
intended. It costs O(∏|Dᵢ|) evaluations, so it only suits small spaces, but
it is easy to verify and it is the reference answer for branch-and-bound.

## 5. Branch-and-bound

The same depth-first search, with cuts. It keeps an incumbent (the best
feasible value so far). At each internal node it calls `Prune`, and, once an
incumbent exists, `Bound`. It cuts the subtree when `Prune` says no
completion is feasible, or when the bound isn't strictly better than the
incumbent (`Bound(partial) ≥ incumbent` when minimizing).

**Correctness obligation (user's).** `Bound` must be a valid lower bound: it
must never exceed the objective of any feasible completion. `Prune` must only
reject partials that have no feasible completion. Atlas cannot prove either
property in general. Mitigations:

- `Config.VerifyPruning` enumerates every cut subtree and reports
  `ModelError` wrapping `ErrInvalidPrune` or `ErrInvalidBound` if a cut
  removed a feasible or better completion. It checks every cut actually made,
  at about the cost of exhaustive search, so it is for small instances;
- tests requiring branch-and-bound to return the **same assignment** as
  exhaustive search on every test instance.

Because ties are broken by enumeration order and DFS follows the same order,
pruning with `≥` still returns the first optimum that exhaustive search would
return. That optimum is never pruned, since its subtree bound is ≤ opt, which
is less than any incumbent found before it.

**Interrupted runs** report `BestFound` or `NoneFound`. Tracking the minimum
`Bound` over the unexplored subtrees would give a proven interval
[L, incumbent] for the optimum. That isn't implemented (D-016).

## 6. Relation to `core` and `check`

`optimize` imports no other Atlas package. Shape (a) needs no visited set,
because every partial assignment is reached by exactly one path, so the
search, limits (`MaxEvaluations`, the context checked every `CheckInterval`
steps), statistics, and `PanicError` all live in `optimize` (D-009, D-015).
Shape (b) would reuse `core`'s model contract, visited set, and path replay;
if it is built, it needs its own decision on where the `emit` contract is
enforced outside `check`. Nothing objective-related goes into `core` or
`check`.

## 7. Heuristic and approximate search

Not planned. If beam search or local search is ever added, its results must
always be `BestFound` or `NoneFound`. A heuristic run can't report `Optimal`
even if it happened to find the true optimum.

## 8. Worked example: 0/1 knapsack

Items (weight, value): A(2,3), B(3,4), C(4,5). Capacity 5. Maximize value.

| Subset | Weight | Value | Feasible |
|--------|-------:|------:|:--------:|
| {}     | 0      | 0     | ✓ |
| {A}    | 2      | 3     | ✓ |
| {B}    | 3      | 4     | ✓ |
| {C}    | 4      | 5     | ✓ |
| {A,B}  | 5      | 7     | ✓ |
| {A,C}  | 6      | 8     | ✗ |
| {B,C}  | 7      | 9     | ✗ |
| {A,B,C}| 9      | 12    | ✗ |

Exhaustive search gives `Optimal`, {A,B}, value 7, with 5 of 8 configurations
feasible. A run limited to 3 evaluations, with domain order "exclude before
include" and variables A, B, C, sees {}, {C}, {B} and returns `BestFound`
with value 5 and no optimality claim. `ExampleSolve` and the knapsack
conformance test check exactly these numbers.

## 9. Testing

See [TESTING.md](TESTING.md) §11.

## 10. Open questions

- Shape (b), optimization over reachable states.
- Multi-objective problems (Pareto fronts): out of scope, or a later
  extension?
- Best-first search (a priority queue on `Bound`) instead of DFS. It finds
  good bounds sooner but uses more memory. Measure before deciding.
