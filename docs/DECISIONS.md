# Decision records

Lightweight ADRs. Each record has a status:

- **Proposed:** a recommendation exists, but the owner has not accepted it.
- **Accepted:** agreed, and code may depend on it.
- **Unresolved:** more evidence is needed before deciding.
- **Superseded:** replaced by a later record (linked).

On 2026-10-04 the owner explicitly accepted D-001 (option 3b), D-002, D-003
(baseline layout), D-004, D-005, D-006, D-011, and D-012. That meets the
Phase 0 exit criterion ([ROADMAP.md](ROADMAP.md)). On 2026-10-05 the owner
accepted D-010 and D-013 at the Phase 2 review, and on 2026-10-06
D-014 for benchmark B7 and D-007 for the Phase 3 baseline (D-007 amended on
2026-10-14). On 2026-10-21 the owner accepted D-015, the dependency
direction of D-009, D-016, and D-017. The other records keep the
status shown in their headings. On 2026-10-22 the owner accepted D-018. On
2026-11-30 the owner accepted D-003's Phase 4 visited-set layout.

## Phase 0 decisions (accepted 2026-10-04)

**All rows below are Accepted.** D-007 and D-009 were Proposed, and D-008
and D-010 Unresolved, at the time (D-010 was accepted on 2026-10-05 and D-007
on 2026-10-06). None
of those four blocks Phase 1, so they are not listed.

| ID | Decision | Rationale | Alternatives considered | Key consequences |
|----|-------------------|-----------|-------------------------|------------------|
| D-001 | `Model[S, A]` with `Init`, `Next`, `AppendKey(buf, s)`, using a push-style API. **Accepted: 3b** `emit func(A, S) bool` (not chosen: 3a `emit func(A, S)`, 4 `iter.Seq2[A, S]`). Emitted states are immutable and owned by the engine. | Action labels for traces; no slice allocated per state. 3b and 4 also let the engine stop a model early and detect emissions after a stop. | `Next(s) []S`; `Actions` + `NextState` (Stateright). | 3a can never interrupt a model's `Init`/`Next` call: work is wasted, and an endlessly emitting call hangs the run. 3b and 4 rely on models honoring the stop; 4's misuse detection is gc behavior, not spec. 3b and 4 put a stop obligation on every model. Models must copy before mutating. |
| D-002 | Identity = exact canonical byte key. No fingerprint-only mode in Phases 1–4. | Exact verdicts. Hash collisions cannot cause missed states. Works for any state shape. | `S comparable` with `map[S]ID`; 64-bit fingerprints (TLC-style). | Cost of encoding every successor. The model author must make the key injective and canonical. Helper encoders are needed. |
| D-003 | Baseline: `map[string]StateID` + `parent`/`edge`/`depth` slices + FIFO of `(ID, S)`. Optimized layout deferred. **Amended 2026-11-30:** the visited set is now a chunked key arena + open-addressing table with exact key comparison; the frontier is unchanged. | Simplest correct design, using the map's built-in collision handling. Measure before redesigning. | Arena + open addressing; packed fixed-width keys; frontier stores IDs and decodes. | Higher memory per state and GC pressure, both known up front. Phase 4 may replace it, behind the same semantics. |
| D-004 | Single-threaded BFS only in Phase 1. DFS later, only if measured to be needed. | BFS alone guarantees shortest traces. | DFS; iterative deepening; random simulation. | Wide models may exhaust memory in the frontier. |
| D-005 | Store `(parent, edge ordinal)` per state; rebuild traces by replaying `Next`. | About 8 B/state. Replay also detects nondeterminism. | Store `(parent, action)`; store full states. | Trace building costs extra `Next` calls. Requires deterministic models, which D-006 requires anyway. |
| D-006 | Pure model + same config + single-threaded BFS ⇒ identical verdict, trace, and counted stats. Order comes only from `Init`/`Next`. | Reproducible bugs and regression tests; replay depends on it. | Weaker contract (verdict only); seeded randomized order. | Constrains parallelism (D-008) and any randomized data structure. Timing-cut runs are excluded from the contract. |
| D-011 | Module `github.com/stevenstank/atlas` (**assumes** that GitHub location); `go 1.26`; packages `core`, `check`, `models`, `internal/bench`. | One module keeps things simple. The directive matches the tested toolchain. | Another host or path; a lower directive such as `go 1.23` for wider compatibility. | The path is costly to change after imports exist. The directive sets the minimum Go version for every user. |
| D-012 | Depth limit D = maximum admitted depth. Depth-D states are checked and expanded; unseen successors at D+1 are refused as `CutoffTransitions`. State limit N includes the initial state; only an unseen in-depth state that would exceed N ends the run (`StateLimitRefusals = 1`). Check order: duplicate → depth → state → admit and check. `Bounded` only after normal completion with ≥ 1 cutoff, or at a state-limit refusal; interruption after a cutoff ⇒ `Incomplete`; `Violation` only for admitted, checked states. One limit reason per run is derived under FIFO BFS, not assumed. Multiple initial states use the same check order (a refusal during `Init` ends the run). Counters count only examined emissions; identities I1–I4 have explicit preconditions. Invalid limits are a caller error, not `ModelError`. | `Bounded` is never spurious; limits that don't matter yield `Exhausted`; deterministic with both limits; fixes a rule that cannot be implemented. | Don't expand depth-D states (always `Bounded`); admit D+1 without expanding; end at the N-th state; state check before depth check. | One extra BFS level of `Next` calls under a depth limit. Two new statistics. SEMANTICS/ARCHITECTURE/TESTING edits on acceptance. |

---

## D-001 Model interface and state ownership — Accepted (2026-10-04): option 3b, amended (2026-10-21)

**Context.** The interface determines how easy models are to write, how much
the engine allocates, and whether traces carry readable action labels.

**Options.**
1. `Next(s) []S`: simple, but allocates a slice per state and has no action
   labels.
2. `Actions(s) []A` + `NextState(s, a) S`, as in Stateright: readable labels,
   but two calls and a slice per state.
3. **Push callback.** Action labels, no slice per state. Two variants:
   - **3a** `Next(s S, emit func(A, S))`, `Init(emit func(S))`. The engine
     **cannot interrupt** a synchronous `Init` or `Next` call partway through
     its emissions. When a violation, a state-limit refusal, or a detected
     model error ends the run, the engine discards the remaining emissions,
     uncounted, until the call returns. Consequences:
     - the state limit still bounds what is *admitted*, but not how long the
       call runs;
     - cancellation is not observed until the call returns;
     - an `Init` or `Next` that emits without end never returns, so the run
       hangs whatever N, the time limit, or cancellation says;
     - a model cannot ignore a stop signal, because there is none, so there
       is nothing to detect.
   - **3b** `Next(s S, emit func(A, S) bool)`, `Init(emit func(S) bool)`. The
     contract is common to both:
     - `true` means continue. `false` means normal early termination, not an
       error. The model must make no further `emit` calls and must return
       promptly. Computing without emitting is legal but wasted.
     - `false` never means "skip this successor and continue".
     - The engine returns `false` only when the run is ending: the emission
       produced a violation, a state-limit refusal, or a detected contract
       violation. Duplicates and depth cutoffs return `true`.
     - **Validate, then count.** On each `emit` call the engine first checks
       the contract (the call is inside the active `Init`/`Next` and no
       `false` was returned yet). Only a valid emission can be counted (D-012
       "Counting rule"). An invalid one is never counted, and the run ends
       with `ModelError`.
     - **Synchronous and confined.** `emit` may be called only synchronously,
       from the goroutine running `Init`/`Next`, during that call, and not
       while the engine is handling another emission. Model code that the
       engine runs while it handles an emission (`AppendKey`, an invariant)
       must not call any `emit` callback: such a nested call is a contract
       violation.
       - *Guaranteed detection:* a same-goroutine call after `false` within
         that call → `ModelError`. A same-goroutine nested call, on any
         callback → `ModelError`.
       - *Best effort:* the engine invalidates each callback when the call
         returns, so a later call on a retained callback is reported as
         `ModelError` if the run is still in progress and the call is
         observed.
       - *Undefined:* a call from another goroutine, or after the run has
         finished. Results of such a run carry no guarantee.
     - Earlier steps keep their positions, so replay (D-005) is unaffected.
     - **A detected violation ends the run.** Once the engine detects a
       contract violation, the result is `ModelError` with
       `ErrCallbackContract`. Nothing the model does afterwards in that run
       replaces it: a later emission, an invariant failure, a limit, the
       `DetectMutation` check, or a panic (D-001 amendment, 2026-10-21). A
       violation detected after `false` also replaces the `Violation` or
       `Bounded` result that returned `false`.
4. **Iterator.** `Next(s S) iter.Seq2[A, S]`, `Init() iter.Seq[S]`. The engine
   consumes with `for … range` and stops by leaving the loop, which makes
   `yield` return `false`. Two kinds of guarantee apply:
   - *Language guarantee* (Go spec, range over functions, verified in the
     go1.26.1 spec text): after `false`, yield "must not be called again".
     The spec does **not** say what happens if it is.
   - *Toolchain behavior, not a spec guarantee:* gc go1.26.1 raises a
     recoverable run-time panic on a yield after `false`, and on a yield
     after the loop has exited. This was observed in a scratch program on
     2026-10-04 and not tested for concurrent calls. If the engine relies on
     it to report `ModelError`, that is gc-specific detection, re-checked
     when the `go` directive changes.

   Counting, confinement, and the reasons the engine stops match 3b, but the
   engine never sees an emission it could validate before the language does.
   It needs `go` ≥ 1.23, which is compatible with D-011's proposed `go 1.26`.
   It feels idiomatic, but each call may allocate a closure; this is
   unmeasured.

**Decision (accepted by the owner, 2026-10-04).**
**Option 3b:** `Init(emit func(S) bool)` and `Next(s S, emit func(A, S) bool)`,
with the contract given under 3b above, generic `Model[S, A any]`, and
`AppendKey(buf, s) []byte` (ARCHITECTURE.md §3.1). Emitted states are
immutable and owned by the engine. Reasons:
- **Over 3a:** the engine can ask a cooperating model to stop at a violation
  or a state-limit refusal, so wasted work is bounded. A same-goroutine
  emission after `false` is detected reliably.
- **Over 4:** misuse detection is the engine's own check, not gc runtime
  behavior that the language spec does not guarantee. There is also no open
  question about per-call closure allocation.

What 3b does **not** do: it cannot interrupt model code that never returns,
or that ignores `false` (keeps computing, or emits again from another
goroutine where detection is not guaranteed). Such code still hangs or wastes
the run, as under every option.

**Amendment (accepted 2026-10-21, Phase 4 candidate 3 review).**
- **Why.** The contract did not say whether `emit` may be called from
  `AppendKey` or an invariant while the engine handles an emission. Such a
  nested call was accepted: it overwrote the engine's key buffer, so a run
  of Grid2 reported `Exhausted` with 7 of 9 reachable states, and it stored
  a state with a wrong depth and edge ordinal, which replay (D-005) cannot
  reproduce. Separately, a misuse detected inside `AppendKey` or an
  invariant could be replaced by a later violation, refusal, mutation
  error, or panic.
- **Decision.** Nested calls are contract violations, detected on every
  same-goroutine call. The first detected contract violation is the run's
  result, as stated under 3b.
- **Consequences.** Models that emitted from `AppendKey` or an invariant
  are now rejected. No model in this repository does. Counters follow the
  D-012 counting rule: a nested emission is never counted, and the
  emission it interrupted is counted only if it was already examined.

Bound and initialization semantics (D-012) are the same under all three options. Only
the handling of emissions after termination differs (D-012, Initialization
rule 7).

**Trade-offs.** 3a is the simplest for model authors, but it can never
interrupt a model's call (see the consequences above). 3b and 4 let a
cooperating model stop early, and they detect some contract violations, but
every model must honor the stop signal. 4's detection relies on gc behavior,
not the language spec.
**Effect on current text:** SEMANTICS.md §8 says one call to `Next` "always
completes once it has started". That is true under 3a, but under 3b or 4 a
violation or refusal ends the call early. Update that sentence when D-001 is
decided. Callbacks and iterators are less familiar
to new Go users than returned slices. Generics rule out mixing different
model types behind one interface value, which no current requirement needs.

**Validation.** Write the Phase 0 tiny model (`Grid2`) and one protocol model
in options 3a, 3b, and 4, and compare readability and allocations per
expansion with `testing.AllocsPerRun`.

## D-002 State identity and canonicalization — Accepted (2026-10-04)

**Context.** Identity must be exact (SEMANTICS.md §3). Canonical form is the
model author's responsibility, and getting it wrong in one direction silently
loses behaviors.

**Options.**
1. `S comparable`, with identity by Go `==` and storage in `map[S]ID`. Easy,
   but forbids slices and maps in states, and `==` on pointers compares
   addresses, which is a trap.
2. A model-supplied canonical byte key (`AppendKey`), where identity is byte
   equality.
3. Fingerprint only (64-bit hash, TLC-style). Least memory, but probabilistic.

**Recommendation.** Option 2 as the only mode in Phases 1–4. Provide helper
encoders, such as varint and length-prefixed append helpers, so canonical keys
are easy to write. Option 3 may come later only as an explicit opt-in whose
results are labeled `Probabilistic`, along with a reported collision bound.

**Trade-offs.** Encoding costs CPU on every successor, including duplicates.
Phase 3 measures how much.

**Validation.** Hash-collision tests with a deliberately constant hash in a
test build (TESTING.md §3). Key-injectivity property tests for every
reference model.

## D-003 Visited set and frontier design — Accepted (2026-10-04) for the baseline layout; visited-set layout amended and accepted (2026-11-30)

**Context.** These two structures dominate memory and are likely CPU hot spots
(unmeasured).

**Options.** See ARCHITECTURE.md §3.2–3.3. Visited: a Go map, an arena with
open addressing, or packed fixed-width keys. Frontier: live `S` values, or IDs
plus decode.

**Recommendation.** Baseline: `map[string]StateID`, parallel `parent`/`edge`
slices, and a FIFO of `(ID, S)`. Defer the optimized design until Phase 3
profiles exist.

**Trade-offs.** The baseline puts GC pressure on string pointers and uses more
memory per state than custom tables. That cost is taken on for simplicity and
correctness.

**Validation.** The Phase 3 baseline measurements, and Phase 4 A/B tests on
the fixed suite with identical semantic results.

**Amendment (2026-11-30): visited-set layout — Accepted.** Phase 4 profiles
showed `Store.Lookup` and `Store.Add` taking 64–78% of engine CPU, with lookup
and map-growth cost per state rising with the state count (B2 k=20 → k=40).
The visited set (`core.Store`) is now:

- **Key arena.** Each admitted key is copied into an append-only arena of
  byte chunks. The first chunk is 256 B, and each new chunk doubles, up to
  1 MiB. A key that does not fit the next chunk gets a chunk of exactly its
  length. Keys are never moved or freed during a run, and the caller's buffer
  is not retained. Per state, the store keeps a chunk reference
  (`chunk<<32 | offset`) and a `uint32` key length.
- **Open-addressing table.** A `[]uint64` table with linear probing. Its
  length is a power of two, and it doubles before an `Add` would take it
  above 3/4 full. A slot is 0 (empty) or `tag<<32 | (id+1)`.
- **Stored hash tags.** The tag is the high 32 bits of the key's
  `hash/maphash` hash, and a key's probe starts at `tag & mask`. Growing the
  table re-places slots from their stored tags, without reading keys again.
  The table holds no pointers, so the GC does not scan it.
- **Exact byte comparison.** A tag match is only a candidate. `Lookup`
  reports a state as present only when the stored key bytes equal the lookup
  key in full (`bytes.Equal`). Hash collisions, including equal tags, cannot
  merge distinct states (D-002).

Invariants, unchanged from the baseline:

- identity is the exact canonical key (D-002);
- `StateID`s are dense and assigned in admission order, starting at 0;
- `parent`, `edge`, and `depth` are parallel slices indexed by `StateID`,
  written once at admission and never changed;
- results do not depend on the hash seed. The seed is random per `Store`,
  but it affects only where a key sits in the table, never which IDs are
  assigned, the order of admission, or any result, so D-006 holds.

**Key-size limit.** A key must be shorter than 4 GiB: at most
`math.MaxUint32` (4 GiB − 1) bytes, because its length is stored as a
`uint32`. `Store.Add` panics with `core: key longer than 4 GiB` for a longer
key, rather than truncating it. The panic is raised in engine code, so
`check.Run` does not report it as a `ModelError`; it propagates to the caller
as a panic. `Lookup` of such a key reports not found. The baseline had no
limit. No test exercises the limit, because it needs a 4 GiB key.

**Other consequences.** `Store.Key` now returns a copy and allocates. The
engine calls it only with `DetectMutation` and during trace replay; that cost
is unmeasured. Each new key is still hashed twice, once by `Lookup` and once
by `Add`.

**Frontier.** Unchanged: a FIFO of `(ID, S)`. Storing IDs and decoding keys
is not adopted and would need its own decision.

**Validation.** `core/store_internal_test.go` checks the store against the
baseline map layout on the engine's Lookup-then-Add protocol, under forced
hash collisions, with empty, prefix, and multi-chunk keys. It also checks the
table load bound. The engine conformance and reference-explorer tests pass
unchanged. Measured on a Ryzen 7 7435HS under WSL2 with Go 1.26.1, as an
interleaved A/B test of 2ea7f9a against the new layout (10 rounds, alternating
order, benchstat at α = 0.05): sec/op improved on 20 of the 21 suite workloads
(−7% to −49%; B4 no significant difference), and on held-out V1 by −15.6%.
One-shot `atlasbench` peak RSS fell 5% to 38%. The largest runs did 3% to 19%
more GC cycles. Data: `~/atlas-bench-data/2026-11-30-ryzen7-7435hs-wsl2-p4-candidate2/`.

## D-004 Search algorithm selection — Accepted (2026-10-04)

**Recommendation.** Single-threaded BFS is the only algorithm in Phase 1. DFS
is added only if Phase 3 shows the frontier is the memory bottleneck on real
models. Its results must not claim shortest traces.

**Trade-offs.** BFS frontiers can be very large on wide models.

**Validation.** Shortest-trace tests against the reference explorer
(TESTING.md §5).

## D-005 Counterexample representation — Accepted (2026-10-04)

**Options.**
1. Store `(parent, edge ordinal)` per state, and rebuild the trace by
   replaying `Next`.
2. Store `(parent, action)` per state.
3. Store full states per ID.

**Recommendation.** Option 1, about 8 B/state. Replay also detects
nondeterminism.

**Trade-offs.** Rebuilding a trace calls `Next` again about (depth × branching)
times. That is negligible for one trace, but it requires determinism, which
the engine needs anyway.

**Validation.** Every counterexample in every test is replayed independently
and checked to reach the violating key.

## D-006 Determinism guarantees — Accepted (2026-10-04)

**Recommendation.** The contract in SEMANTICS.md §7: identical verdicts,
traces, and counted statistics for pure models under single-threaded BFS.
Order comes only from `Init`/`Next` emission order. The engine never lets map
iteration order affect exploration.

**Trade-offs.** This constrains future parallelism (D-008) and any use of
randomized data structures.

**Validation.** Run each reference model N times, and under different
`GOMAXPROCS` values, and compare results byte for byte.

## D-007 Benchmark baselines — Accepted (2026-10-06), amended (2026-10-14)

**Context.** Comparisons are needed (a) between Atlas versions and (b) with
other tools.

**Recommendation.** The primary baseline is Atlas's own Phase 3 engine on the
fixed suite ([BENCHMARKS.md](BENCHMARKS.md)). External comparisons are
optional. They need equivalent models whose state counts match exactly, and
the methodology must be published.

**Validation.** `benchstat` over ≥10 runs. State counts are checked on every
run.

**Decision (accepted 2026-10-06, Phase 3 batch 4).**
- Results are measured with `internal/bench/cmd/atlasbench` (one workload per
  process) or the `testing.B` suite, as [BENCHMARKS.md](BENCHMARKS.md) §5
  specifies.
- A baseline is two independent sets of 10 runs of every suite workload on
  the same machine, compared with `benchstat` (`golang.org/x/perf`, pinned
  version in BENCHMARKS.md §5). It is a measurement tool run with `go run`,
  not a module dependency.
- `benchstat`'s statistical comparison decides agreement. No fixed
  percentage tolerance replaces it.
- Every published result set includes its environment, and is published only
  after every run's semantic check has passed.

**Amendment (accepted 2026-10-14, after the Phase 3 reproducibility
investigation).**
- **Why.** The 2026-10-06 baseline was judged under the decision above.
  `benchstat` flagged 3 of the 21 wall-time comparisons at p < 0.05, so its
  sets did not agree, and Phase 3 stayed open. That judgement and that report
  stand; this amendment does not apply to them. With 21 uncorrected
  comparisons, about 66% of campaigns would flag at least one even if
  nothing differed (assuming independent tests). So the decision rule for
  the next campaign is fixed before its data exist.
- **The comparison family** is all 21 wall-time (`sec/op`) comparisons of
  suite version 1. No workload is excluded for noise, runtime, spread, or an
  observed result.
- **Each comparison** is `benchstat`'s per-workload test, set A against
  set B.
- **The rule.** Holm–Bonferroni correction across the 21, at family-wise
  α = 0.05. For the Phase 3 baseline criterion, the sets agree only if no
  comparison remains significant after correction. The exact procedure is
  in [BENCHMARKS.md](BENCHMARKS.md) §5.
- **Other metrics.** Allocations, RSS, GC, and the other metrics are reported
  and analyzed as before (`benchstat`, α = 0.05). This rule governs only the
  21 wall-time comparisons.
- **One campaign.** One complete campaign is authorized. It runs from a
  clean commit, in the randomized order of BENCHMARKS.md §5, and its report
  records the commit and the dirty flag. If the campaign fails the criterion,
  or a semantic check invalidates it, it is not repeated automatically.
  Phase 3 then stays open pending an investigation and an explicit owner
  decision.
- **Limitation.** A result with no significant difference does not establish
  statistical equivalence. It shows only that no difference was detected
  with 10 runs per set, and the correction lowers the power to detect a real
  difference.
- **Relation to the decision above.** The bullet "`benchstat`'s statistical
  comparison decides agreement" is refined, not replaced. `benchstat` still
  makes every comparison, and no fixed percentage tolerance is used.

## D-008 Future parallelism — Unresolved

**Context.** Parallelism can change discovery order, parent choice, and
therefore traces and the shortest-trace guarantee (SEMANTICS.md §6).

**Options.**
1. Level-synchronous parallel BFS with deterministic tie-breaking
   (lowest parent ID, then edge). Keeps the guarantee, at the cost of a
   barrier per level.
2. Asynchronous work-stealing. Fastest in theory, but traces may not be
   shortest and runs are not deterministic.
3. Parallel successor generation only, with single-threaded insertion.

**Recommendation.** None yet. Revisit in Phase 6 with profiles. Whatever is
chosen must state its guarantees in SEMANTICS.md.

**Validation.** State counts must match the sequential run exactly. Trace
lengths must match the sequential run if the guarantee is claimed. Use
`-race`.

## D-009 How optimization shares the core — Accepted (2026-10-21): dependency direction

**Accepted.** `optimize` does not depend on `check`, and neither `core` nor
`check` depends on `optimize`. `optimize` implements its own search loop and
result type and does **not** reuse `check`'s BFS loop or `Status` values
(OPTIMIZATION.md §6).

**Recommendation, not yet exercised.** `optimize` may reuse `core`'s
generator contract, keys, visited set, and path replay when shape (b) needs
them. Limits, cancellation, and statistics are not in `core`: they live in
`check`, and `optimize` deliberately has its own (`MaxEvaluations`, the
`CheckInterval` schedule, `Stats`, `PanicError`). Moving such mechanisms into
a shared `core` is an alternative that has not been tried.

**Trade-offs.** Some loop logic is duplicated, in exchange for no
optimization-specific branches in the model checker.

**Validation.** On 2026-10-21, `go list -deps` showed that `optimize`
imports no Atlas package and that `core` and `check` do not import
`optimize`.

## D-010 Deadlock (terminal state) default — Accepted (2026-10-05)

**Options.** Treat terminal states as violations by default (as TLC does), or
treat them as allowed by default with an opt-in check.

**Recommendation (tentative).** Allowed by default, and always counted in the
statistics. Many simple reference models end in legitimate terminal states.

**Trade-offs.** Users who expect TLC's behavior may miss deadlocks. This is
mitigated by printing the terminal-state count in every result.

**Validation.** Owner decision. A test model with a deliberate deadlock is
needed in either case.

**Phase 2 review (2026-10-05) — for the owner to decide.** Evidence from
the three Phase 2 models, correct variants:

| Model | Terminal states | Meaning |
|-------|-----------------|---------|
| Concurrent register | 9 of 34 (2×1) … 901 of 25,543 (3×2) | every client finished its operations |
| Alternating-bit protocol | exactly 1 at every size | all messages delivered and acknowledged, channels empty |
| Task queue | Crashes+1 at every size | all tasks acked, workers idle (they differ only in crashes left) |

Every terminal state is a legitimate end of a bounded run. None is a
deadlock. Under a TLC-style default, all three correct models would report a
violation, and each would need an explicit opt-out. Recommendation
unchanged: **allowed by default**, terminal count always printed (done:
`Result.String`, D-013). An opt-in check (for example a `Config` field that
treats terminal states as violations, with a predicate for legitimate ends)
can be added when a model needs it. That is new public API and is not built.
Still needed in either case: a model with a deliberate deadlock. D-010 stays
**Unresolved** until the owner decides.

**Decision (accepted 2026-10-05).** A terminal state is **not** a violation by
default. The existing behavior stays: terminal states are counted in
`Stats.TerminalStates` and printed in every `Result.String`. No deadlock
option or API is added; one can be proposed as a new decision if a model
needs it. The owner waived the deliberate-deadlock model: the default is
covered by `TestDeadEndIsNotAViolation` (a `Grid2` dead end gives `Exhausted`
with 1 terminal state) and by the terminal counts pinned in the three Phase 2
model tests.

## D-011 Module path, Go directive, and package layout — Accepted (2026-10-04)

**Context.** No `go.mod` exists. Two values must be fixed before Phase 1
creates it.

**Module path: `github.com/stevenstank/atlas`.**
*Approved assumption:* the repository will be published at
`https://github.com/stevenstank/atlas`. If it is hosted elsewhere, or renamed,
the path must change before any package imports it. Changing it afterward
means rewriting every import.

**Go directive: `go 1.26`.** This is a **compatibility decision**,
not a record of which toolchain happens to be installed locally. The `go`
line in `go.mod`:

- sets the **minimum** Go version needed to build the module. Since Go 1.21
  it is enforced: an older toolchain refuses to build, or, depending on
  `GOTOOLCHAIN`, downloads a newer one. Every user of the Atlas library
  inherits this minimum;
- selects **language semantics** for the module. For example, per-iteration
  loop variables apply only when the directive is ≥ 1.22.

Features Atlas is expected to need: generics (1.18), `min`/`max` builtins
(1.21), per-iteration loop variables (1.22), and, only if D-001 picks
`iter.Seq2`, range-over-func iterators (1.23). A lower directive such as
`go 1.23` would therefore work for the planned code and accept more
toolchains. `go 1.26` keeps the build matched to what development and CI
actually test. The Go project supports the two most recent major releases,
so check <https://go.dev/doc/devel/release> when deciding. The
recommendation is `go 1.26` because nothing is gained by claiming
compatibility that is never tested. If you want wider reach, choose the lower
version and add a CI job that builds with it. No separate `toolchain` line is
proposed.

**Package layout.** One module. Packages: `core`, `check`, `models`,
`internal/bench`, and later `optimize`. No public `cmd/` until a CLI is
justified. The one-shot benchmark driver proposed in
[BENCHMARKS.md](BENCHMARKS.md) §5 lives under `internal/` and is not a public
CLI.

**Validation.** The owner approves the module path and the `go` directive
before Phase 1 creates `go.mod`.

## D-012 Completion status under depth and state bounds — Accepted (2026-10-04)

### Problem

SEMANTICS.md §8 rule 2 says states at depth D are "not expanded", and also
that the run is `Exhausted` if "no state at depth D has any successor". The
engine cannot know whether a state has successors without calling `Next`, so
the rule **cannot be implemented as written**. It also contradicts other
documents:

- the SEMANTICS.md §8 Grid2 example (bound 4 ⇒ `Exhausted`) assumes depth-D
  states *are* expanded;
- ARCHITECTURE.md §3.9 said "don't expand states at depth = D" (since rewritten);
- rule 3 (state bound N) does not say what happens when the model has exactly
  N reachable states.

### Guiding principle

**`Bounded` must be backed by evidence.** A run is `Bounded` only if the
engine generated at least one transition to a reachable, previously unseen
state and refused to admit that state because of a configured limit. Reaching
a limit is not, by itself, evidence that anything was omitted.

### Options considered

| | Depth-D states | Unseen successors beyond D | Limit equal to the true size | Cost |
|---|---|---|---|---|
| (a) | checked, not expanded | never generated | `Bounded` (cannot know otherwise) | none |
| **(b)** | **checked and expanded** | **refused; counted as `CutoffTransitions`** | **`Exhausted`** | one extra level of `Next` calls and lookups |
| (c) | checked and expanded | admitted and checked, not expanded | `Exhausted` | the claim becomes "≤ D, plus some of D+1", which is confusing |

State limit: (i) end the run as soon as the N-th state is admitted, or **(ii)
end it only when an unseen state would exceed N.**

Proposed: **(b) + (ii)**, specified below.

### Rules (accepted; SEMANTICS.md §8 and §10 still need the text folded in)

**Terms.** *Admitted* means inserted into the visited set (counted in
`StatesDiscovered`). Every admitted state is checked against the invariants
immediately. The initial state is at depth 0, and a successor of a state at
depth d is at depth d + 1.

**Depth limit D (D ≥ 0)** is the maximum depth of states the engine may admit
and check.

1. States at depth ≤ D are admitted, checked, and expanded. This includes
   states at depth D.
2. A successor that is already admitted is a duplicate, handled as usual.
3. A previously unseen successor of a depth-D state lies at depth D + 1. It is
   not admitted, not checked, and not enqueued, and the transition counts as
   one `CutoffTransition`.
4. All permitted expansions, including every depth-D state, are performed
   unless a violation, a model error, a state-limit refusal, or an
   `Incomplete` condition ends the run first.
5. If the run ends normally (the frontier is empty), the result is `Bounded`
   if `CutoffTransitions ≥ 1`, and `Exhausted` otherwise.

`CutoffTransitions` counts **transitions**, not distinct omitted states. Two
depth-D states with the same unseen successor contribute 2 (Grid2 G2).
Duplicates of an *admitted* state are never cutoffs. An omitted state is
never admitted, so later transitions to it are cutoffs again, not duplicates.

**State limit N (N ≥ 1)** is the maximum number of admitted states, including
the initial state.

1. The engine never admits more than N states.
2. Transitions to already admitted states are duplicates, handled as usual.
3. If a transition reaches a previously unseen state, within the depth limit,
   while N states are already admitted, that state is not admitted or checked.
   `StateLimitRefusals` becomes 1, and the run ends immediately with
   `Bounded`.
4. Admitting the N-th state does **not** by itself imply `Bounded`.
   Exploration of the admitted frontier continues.
5. If the frontier empties without another unseen state being reached, the
   result is `Exhausted`. This includes the case where the reachable count is
   exactly N.

Initial states are subject to the same rule. If `Init` emits more than N
distinct states, the (N+1)-th one triggers rule 3.

**Check order for each successor (both limits may be set).** This order is
the normative rule. Each examined successor takes exactly one branch:

```
1. already admitted?                        → Duplicate
2. else: depth(successor) > D?              → refuse; CutoffTransitions += 1; continue
3. else: admitted count == N?               → refuse; StateLimitRefusals = 1; stop with Bounded
4. else: admit; check invariants            → violation? stop with Violation
5. enqueue
```

*Why depth comes before the state limit.* A successor beyond D could never be
admitted, whatever the value of N. Checking depth first means the state limit
only refuses states the depth limit would have admitted, so the limit reason
and counters describe what actually constrained the run. Under BFS, by the
time any successor exceeds D, no unseen in-bound state remains (see below).
So checking the state limit first would not lose any admissions. It would
lose three things: the remaining depth-D expansions (and their cutoff
counts), the `DepthLimit` reason, and the exact claim "no violation at depth
≤ D", which would be replaced by the weaker state-limit claim. The order is
fixed, and emission order is deterministic (D-006), so combined-limit runs
are reproducible.

*Both conditions can hold on the same transition.* In CONFORMANCE.md J15
(D = 6, N = 14), the transition `(4,3) -EmptySmall-> (4,0)` reaches an unseen
state at depth 7 while exactly 14 states are admitted. The check order, not
any invariant of the search, decides that it is a depth cutoff.

*At most one limit reason per run: a derived property, not a rule.* It is
guaranteed when all of the following hold. These are sufficient conditions.
The derivation below uses all four, but the conclusion would survive the
opposite check order, because the admitted count cannot change during depth-D
expansion.

1. **Single-threaded FIFO BFS.** All states at depth ≤ D−1 are expanded
   before any depth-D state.
2. **Unit-step depth.** A state's depth is its parent's depth + 1, fixed at
   first admission. With FIFO this equals the shortest-path length. Atlas
   has no transition costs (SEMANTICS.md §6).
3. **The state-limit refusal is terminal.** The run stops at the first
   refusal.
4. **The check order above.**

Under these assumptions, a state-limit refusal needs an unseen state at depth
≤ D. Such states arise only during initialization (depth 0) or while
expanding states at depth ≤ D−1. Both come before the first depth-D
expansion, which is where the only cutoffs can occur. Once depth-D expansion begins, every state at depth ≤ D is
admitted, so nothing further is admitted: each successor is a duplicate or a
cutoff. Hence a refusal, if any, comes before every cutoff and ends the run,
and the two counters are never both non-zero.

DFS, parallel exploration (D-008), or any non-FIFO order breaks assumption 1,
and both counters could then be non-zero. For any such future mode, this rule
applies: **the reported reason is the condition that ended the run**. That is
`StateLimit` if a refusal occurred, because it is terminal, and `DepthLimit`
otherwise. Both counters are always reported.

### Initialization (multiple initial states)

Nothing in the decision records restricts a model to one initial state.
`Init` may emit any number of states, in a deterministic order, including
repeats. Proposed rules:

1. **Depth.** Every initial state has depth 0. Because D ≥ 0, the depth check
   never refuses an initial state.
2. **Same check order as successors.** For each emission the engine examines:
   already admitted → `InitDuplicates += 1`; otherwise, if N states are
   already admitted → refusal (rule 4); otherwise admit it
   (`InitAdmitted += 1`) and check its invariants immediately.
3. **Violation in an initial state.** The run stops at once with `Violation`
   and a 0-step trace. Later `Init` emissions are not examined.
4. **State limit during initialization.** N counts initial states. If `Init`
   emits a distinct, unadmitted state while N states are already admitted,
   that state is not admitted or checked, `StateLimitRefusals = 1` (phase:
   initialization), and the run ends **immediately** with `Bounded`
   (`StateLimit`). No state is expanded.
5. **Incomplete initial set.** Rules 3 and 4 end initialization early, so the
   initial set may be only partly examined. Emissions after that point are
   **not examined and not counted**. A `Bounded` claim then covers only the
   admitted initial states. A `Violation` stands as proven regardless.
6. **Interruptions.** Follow the schedule in "Interruption check schedule"
   below. `Init` is not interrupted. A cancellation requested during `Init`
   is observed at the first check after `Init` returns, unless initialization
   already ended the run (violation, refusal, empty initial set, or model
   error). This is acceptable for Phase 1 and would need revisiting for very
   large initial sets.
7. **How the model's `Init` call stops after a violation or refusal depends
   on D-001.** Under 3a, `Init` keeps running and the engine discards its
   remaining emissions uncounted. Under 3b, the engine returns `false` and
   the model must return. Under 4, the engine leaves its `range` loop. A
   later emission is handled as described in D-001 for each option. Rules
   1–6 and 8 do not depend on the choice.
8. **Empty initial set.** If `Init` returns having emitted nothing
   (`InitEmissions = 0`), the run ends with **`ModelError`** ("no initial
   states"). The model contract requires at least one initial state.
   - *Why not `Exhausted`:* it would "prove" every invariant over zero
     states, which is vacuously true and almost always a modeling or
     parameter mistake, and it would print like a verification.
   - *Why not invalid configuration:* emptiness is a property of the model's
     behavior, observed only at run time, not of the caller's limits.
   - *Alternative, not proposed:* `Exhausted` with 0 admitted states, for
     anyone who wants vacuous runs to be legal.
   - The check runs as soon as `Init` returns, before the first dequeue
     check, so it takes precedence over a cancellation requested during
     `Init`. A cancellation observed *before* `Init` gives `Incomplete`, and
     `Init` is never called. See CONFORMANCE.md E1–E2.

### Statistics and accounting identities

Proposed counters. Every one counts only what the engine **observed**:

| Counter | Counts |
|---------|--------|
| `InitEmissions` | Initial-state emissions examined |
| `InitAdmitted` | Distinct initial states admitted |
| `InitDuplicates` | Examined initial emissions whose state was already admitted |
| `Admitted` (`StatesDiscovered`) | All admitted states: initial plus newly admitted successors |
| `Transitions` | Successor emissions examined |
| `Duplicates` | Examined successor transitions to an already admitted state |
| `CutoffTransitions` | Examined successor transitions refused by the depth limit |
| `StateLimitRefusals` | 0 or 1, with its phase (initialization or expansion) |

**Counting rule.** An emission is **examined**, and counted in
`InitEmissions` or `Transitions`, at the moment the engine assigns it to
exactly one branch: duplicate, depth cutoff, state-limit refusal, or admit.
The branch counter is incremented in the same step. Nothing is counted
before that. Therefore:
- an emission that fails before a branch is assigned is **never counted**.
  Examples: a contract violation detected on receipt (D-001 3b), or a panic
  in `AppendKey` while computing its key. The run ends with `ModelError`;
- an admitted state is counted **before** its invariants run. A violation,
  or a panic inside an invariant (`ModelError`), leaves it counted as
  admitted;
- emissions the engine never received (the model stopped early) or
  discarded after a terminal condition (3a) are not examined and appear in
  no counter.

These counters are maintained only by engine code, so the rule holds on
every run, including `ModelError` runs, with one exception: a contract
violation that is **undetected** (D-001: an `emit` from another goroutine, or
after the run ended) makes that run's results undefined, counters included.

**Identities and their preconditions.** Let `R_init` and `R_exp` be 1 if the
refusal happened in that phase, else 0.

| # | Identity | Valid when |
|---|----------|------------|
| I1 | `InitEmissions = InitAdmitted + InitDuplicates + R_init` | every run without an undetected contract violation, including `ModelError` runs, by the counting rule. Runs canceled before `Init` and empty-`Init` runs hold trivially (0 = 0). |
| I2 | `Transitions = (Admitted − InitAdmitted) + Duplicates + CutoffTransitions + R_exp` | same as I1. Each counted transition took exactly one branch; the violating transition is counted as admitted; uncounted emissions are excluded on both sides. |
| I3 | `Admitted` = the number of reachable states, and `Transitions` = the number of `(action, successor)` pairs emitted by `Next` summed over all reachable states. Every emitted pair counts, even when distinct actions lead to the same successor; this is not the number of distinct destination states. | only `Exhausted` runs, where every admitted state was fully expanded and nothing was refused. |
| I4 | `Transitions` = Σ over admitted states of the number of their successors | runs that ended **normally**: `Exhausted`, or `Bounded` (`DepthLimit`). Not after a violation, a state-limit refusal, an interruption, or a model error, where the last expansion may be partial and the frontier unexpanded. |

The current normative identity (SEMANTICS.md §10) is I2 with no cutoff or
refusal terms and `|Init distinct|` for `InitAdmitted`. It holds for runs with
no depth or state limit configured.

### Invalid configuration

Invalid limits, such as N = 0, D < 0, or a negative timeout, are a **caller
error, not a model error**. `ModelError` means the model's code misbehaved.
Proposal: reject invalid configuration before `Init` is called, report it
separately from the five outcomes, and examine no state. A limit that is
*unset* means "no limit", and must be distinguishable from 0. D = 0 is valid:
it admits and expands only initial states. The error type and API shape are
deliberately left open (D-001, ARCHITECTURE.md §3.7).

### Run outcomes under this proposal

Every run ends with exactly one outcome. The question is how the run ended,
not only what was observed along the way.

| Outcome | Meaning | Proves |
|---------|---------|--------|
| `Exhausted` | Exploration **ended normally** (the frontier emptied) with `CutoffTransitions = 0`, `StateLimitRefusals = 0`, and no violation. | Every reachable state was admitted and satisfies every invariant. |
| `Bounded` | Either (a) exploration **ended normally** with `CutoffTransitions ≥ 1`, or (b) it ended at a **state-limit refusal**, with no violation in any admitted state. Reason: `DepthLimit` for (a), `StateLimit` for (b). | At least one reachable state was excluded by a configured limit. No admitted state violates an invariant. Nothing about excluded states. |
| `Incomplete` | Exploration was **interrupted** before normal completion and before any terminal condition (state-limit refusal, violation, model error): cancellation, timeout, resource exhaustion, or another interruption. | Nothing conclusive. No claim that excluded states exist, nor that none do. |
| `Violation` | An invariant failed in an **admitted and checked** state, before any other terminal condition ended the run. | The model can reach a violating state. The trace is the evidence. |
| `ModelError` | The model panicked or broke the model contract, for example nondeterminism detected on replay, mutation of an emitted state, an empty initial set (Initialization rule 8), or a detected callback-contract violation (D-001). | Nothing. |

**Precedence.** The first terminal condition reached decides the outcome:

- **Normal completion** happens only when the frontier empties. The result is
  then `Exhausted` or `Bounded` (a), depending on `CutoffTransitions`.
- **A depth cutoff is never terminal.** If a cutoff has occurred and the run
  is then interrupted before normal completion, the result is `Incomplete`,
  not `Bounded`. The counted cutoffs are reported in the statistics, but the
  run did not finish checking the admitted frontier, so it cannot support the
  `DepthLimit` claim "no violation at depth ≤ D".
- **A state-limit refusal is terminal** and returns `Bounded` (b)
  immediately. Interruptions are checked only between expansions, so none can
  intervene once it has happened.
- **A violation** returns `Violation` immediately. The engine does not keep
  exploring to find out whether the run would also have been `Bounded`.
  (Under FIFO BFS, no violation can follow a depth cutoff, because nothing is
  admitted after depth-D expansion begins. The rule is stated for
  completeness and for future search orders.)
- **A model error** returns `ModelError`. If it is detected while building a
  trace after a violation, it replaces `Violation`.
- **Interruptions** are observed only at the scheduled checks (next
  subsection).

### Interruption check schedule

Cancellation, timeout, and resource limits are all observed only at these
points:

1. **C0, once before `Init` is called.** If it fires, the result is
   `Incomplete` with every count 0, and `Init` is never called.
2. **Before dequeues 1, 1+K, 1+2K, …**, where dequeues are numbered from 1
   and K ≥ 1 is the configured interval (ARCHITECTURE.md §3.9). If it fires,
   the result is `Incomplete`, with the counts observed so far.
3. **No check without a dequeue.** If the frontier is empty, no dequeue
   happens and therefore no check. The run has completed normally
   (`Exhausted` or `Bounded`), even if cancellation was requested earlier
   (CONFORMANCE.md J20).
4. **Never inside `Init` or `Next`.** A request made during either call is
   observed at the next scheduled check after the call returns, unless the
   run ends first. With K > 1, a request may wait up to K − 1 further
   expansions.

J19 and J20 use K = 1, so a check precedes every dequeue. J19's request
(after expansion 11) is observed before dequeue 12 with `(0,1)` still queued,
giving `Incomplete`. J20's request (after expansion 12) meets an empty
frontier, giving normal completion.

**A proven violation and an inconclusive run are different results.**
`Violation` is reported only for a state the engine admitted and checked. A
violating state that was refused (cut off or over the state limit), or never
reached because of an interruption, was never checked and is **never reported
as found**. Such runs return `Bounded` or `Incomplete` (CONFORMANCE.md J8,
J13, J18, M4).

**Why `Bounded` does not prove the absence of violations.** `Bounded` means
the invariants hold in every admitted state. The omitted states, and every
state reachable only through them, were never generated or checked. A
violation may exist there. J8 is a concrete example: with D = 5, the run
returns `Bounded`, yet the violating state (4,3) is one step beyond the
limit. A `Bounded` result supports only its stated claim:

- depth limit: "no violation in any state at depth ≤ D". This is exact,
  because BFS admits every state at depth ≤ D;
- state limit: "no violation among the N admitted states", which are all
  states at depth < d plus some at depth d, with d reported.

### Why (b) is sound

When the first depth-D state is expanded, every state at depth ≤ D is already
admitted, because BFS admits states level by level and no state limit
intervened. A successor that is not admitted therefore has true BFS depth
exactly D + 1. Each cutoff transition points at a real, reachable, omitted
state, which is the evidence `Bounded` requires. If the frontier empties with
no cutoff and no refusal, every successor of every admitted state was
admitted. The admitted set is then closed under `Next`, so it equals the
whole reachable set, and `Exhausted` is correct.

### Boundary cases

Every case, with model, limits, outcome, admitted count, and cutoff count, is
in [CONFORMANCE.md](CONFORMANCE.md): water jugs J3–J20 and Grid2 G2–G6. All
were verified with a throwaway script that implements the check order above.

### Consequences if accepted

- **Correctness:** `Bounded` is never reported spuriously. A limit that turns
  out not to matter yields the true and stronger `Exhausted`.
- **Cost:** at most one extra BFS level of `Next` calls and visited-set
  lookups under a depth limit, with no insertions. A state limit adds one
  comparison per unseen successor.
- **Implementation:** the five-step check order, two counters, and one status
  rule. The state limit stops inside an expansion, as violations already do,
  so SEMANTICS.md §8's sentence "limits are checked between state expansions"
  must be narrowed to time, memory, and cancellation.
- **Edits required on acceptance** (done: markers updated 2026-10-04; rule
  text folded into SEMANTICS.md §8 and §10 and ARCHITECTURE.md §2 and §3.9 on
  2026-10-05): SEMANTICS.md §8 rules 2–3, its status
  table row for `Bounded`, its Grid2 bound example, and §10 (new counters,
  identities I1–I4, and replacing "repeated `Init` entries are ignored" with
  `InitDuplicates`); ARCHITECTURE.md §2 (the data flow: initial duplicates
  counted, the depth and state checks, cutoffs, the empty-`Init` check) and
  §3.9 (the check schedule); and removing the pending-decision
  notes ("Pending decision", "pending D-012", "*(D-012)*") from SEMANTICS.md,
  ARCHITECTURE.md, TESTING.md §6–§7, and CONFORMANCE.md.

### Validation

The CONFORMANCE.md bound tables and the named tests in TESTING.md §7. In
random-graph differential tests, use limits equal to the reference
explorer's maximum depth and to its exact state count (expect `Exhausted`),
and one less than each (expect `Bounded`).

## D-013 Readable results and traces — Accepted (2026-10-05)

**Context.** Phase 2 needs `String`/`Format` hooks for states and actions,
and printed results that cannot be mistaken for success.

**Decision.** No new interface. `Trace`, `*Counterexample`, and `Result` gain
`String` methods. States are printed with `%+v` and actions with `%v`, so a
model type that implements `fmt.Stringer` or `fmt.Formatter` controls its own
text, and any other type falls back to fmt's default. `Result.String` starts
with the status. Only `Exhausted` says "verified". `Bounded`, `Incomplete`,
`ModelError`, and unknown statuses say "NOT VERIFIED" and the stop reason. A
`Violation` prints the counterexample. Every result ends with the state,
transition, and terminal-state counts (the D-010 mitigation).

**Alternatives.** A `Formatter[S, A]` field in `Config`: more flexible, but
it adds API that fmt already covers. Requiring `String` on every state:
rejected because Atlas must work with plain types.

**Trace-regression helper.** `internal/tracetest.Expect` is internal, not
public API: it is a test convenience, and its shape may change.

**Accepted 2026-10-05** by the owner as implemented in Phase 2 batch 1, after
reviewing the four deliberate-bug counterexamples printed in this format.

## D-014 TaskQueue task capacity raised to 8 — Accepted (2026-10-06)

**Context.** Benchmark B7 needs a deep counterexample in a large space
([BENCHMARKS.md](BENCHMARKS.md) §3). Its task-queue bug (`EarlyClose` in
`internal/bench`) has a shortest trace that grows with the number of tasks,
but `models.TaskQueue` held at most 4 tasks: 11 steps after 407 states at
most.

**Decision (owner, 2026-10-06).** `QueueState.Tasks` changes from
`[4]QTask` to `[8]QTask`, and `TaskQueue` accepts 1–8 tasks. This is a
public API change to a Phase 2 model. Nothing else changes: the actions,
invariants, broken variants, and key encoding are the same, and the key
still encodes only the first T tasks. Every Phase 2 expected count is
unchanged (`models/taskqueue_test.go`).

**Alternatives.** A copy of the queue inside `internal/bench`, which would
leave B7 on a different model from Phase 2's; or B7 at 4 tasks, which does
not give a large space.

## D-015 `optimize` API for exhaustive assignment search — Accepted (2026-10-21)

**Context.** Phase 5 starts with exhaustive search over assignment problems
(OPTIMIZATION.md §2 shape (a), §4), which needs a public API. OPTIMIZATION.md
§2 sketches one as "illustrative only".

**Implemented (owner authorized Phase 5 work, 2026-10-21).** Package
`optimize`: `Solve(ctx, Problem[V], Config) (Result[V], error)`.
- `Problem[V]` holds `Vars []Var[V]` (a name and an ordered, non-empty
  domain each), a required `Sense` (`Minimize` or `Maximize`; the zero value
  is invalid), `Feasible func([]V) bool` (nil: all feasible), and
  `Objective func([]V) int64`, called only on feasible assignments.
- Enumeration is lexicographic in domain positions, `Vars[0]` slowest. A
  strictly better value replaces the incumbent, so ties go to the first
  optimum enumerated (OPTIMIZATION.md §2). Maximization compares directly
  instead of negating, which would overflow.
- Statuses as in OPTIMIZATION.md §3, minus the bound and gap of §5 (no
  `Bound` yet). `Config.MaxEvaluations` (0: none) and the context stop a
  search as `BestFound` or `NoneFound`, never `Optimal`/`Infeasible`; a limit
  that is never reached changes nothing. The context is checked before
  evaluations 1, 1+K, …, as in `check`. A callback panic is `ModelError`
  with a `*PanicError`; an invalid problem or configuration is an
  `ErrInvalidConfig` error, returned before any callback runs.
- `optimize` imports neither `check` nor `core`: shape (a) needs no visited
  set, so D-009's reuse of `core` is not yet exercised. Its limits,
  cancellation schedule, statistics, and `PanicError` are its own, not
  shared with `check`.
- Exhaustive search evaluates each assignment once, so it does not detect a
  nondeterministic `Feasible` or `Objective`; the result then reflects the
  values returned on that single call. (OPTIMIZATION.md §3 lists
  nondeterminism under `ModelError`; this search does not report it.)

**Choices made here, not in earlier records.** A zero `Sense` and an empty
domain are caller errors (an empty domain would otherwise "prove"
`Infeasible` vacuously, as an empty `Init` would prove `Exhausted`). Each
callback gets the assignment refilled from the engine's positions, so a
callback that writes to it cannot affect the search.

**Not included.** Shape (b), `Prune`, `Bound`, branch-and-bound, a
`Claim`/`String` for results (D-013's counterpart).

## D-016 Branch-and-bound for assignment problems — Accepted (2026-10-21)

**Context.** OPTIMIZATION.md §5 specifies branch-and-bound over the
assignment tree with user-supplied `Prune` and `Bound`, and a debug check.
D-015 left both callbacks out.

**Proposal (implemented, additive to D-015).**
- `Problem` gains optional `Prune(partial []V) bool` and
  `Bound(partial []V) int64`. `partial` holds `Vars[0..d-1]`, 0 <= d < n
  (the internal nodes; never a full assignment), refilled from engine
  positions like every callback.
- `Prune` true means no completion is feasible. `Bound` is optimistic in the
  direction of `Sense` (<= every feasible completion for `Minimize`, >= for
  `Maximize`); it is called only when an incumbent exists, after `Prune` says
  false. A subtree is cut when the bound is not strictly better than the
  incumbent (§5's `≥` for minimization).
- One depth-first search in the existing order; without the callbacks it is
  D-015's exhaustive search. With valid callbacks the result, including the
  tied assignment returned, equals exhaustive search: every assignment before
  the first optimum is strictly worse, so no ancestor of it is cut, and after
  it nothing strictly better exists.
- `Stats` gains `Nodes` (partials passed to a callback), `Pruned`,
  `Bounded`, and `Verified`. The interruption schedule counts nodes and
  verification evaluations as steps; `MaxEvaluations` still counts
  evaluations only, checked just before one, so a limit that cuts make
  unreachable changes nothing. Stopped runs are `BestFound`/`NoneFound`.
- `Config.VerifyPruning` enumerates every cut subtree and reports
  `ModelError` wrapping `ErrInvalidPrune` or `ErrInvalidBound` on a broken
  claim. It checks every cut actually made, deterministically, rather than
  §5's sample; cost is about that of exhaustive search. It does not check
  bounds that caused no cut, or determinism. A panic in `Prune` or `Bound`
  is `ModelError` with a `*PanicError`.

**Not included.** The proven bound and gap for interrupted runs (§5, an
optional report in §3), best-first search, and checking `Prune`/`Bound`
without `VerifyPruning`: an invalid callback then can make `Optimal` or
`Infeasible` wrong, which is the user's obligation (§5).

## D-017 Runnable examples as the first release-packaging item — Accepted (2026-10-21)

**Context.** ROADMAP Phase 6 lists release packaging ("examples compile").
VISION's success criteria include a newcomer writing a small model and
reading its counterexample without help. The repository had no examples.

**Proposal (implemented).** Go `Example` functions, which `go test` runs and
whose `// Output:` it compares, so an example that drifts from the engine
fails the test suite:
- `check`: `ExampleRun` (a two-process lost-update counter; the shortest
  counterexample and how `Result.String` reads) and `ExampleRun_exhausted`
  (the atomic fix, verified).
- `optimize`: `ExampleSolve` (the OPTIMIZATION.md §8 knapsack, with a limited
  run reported as `BestFound`) and `ExampleSolve_branchAndBound` (`Prune`
  and `Bound` returning exhaustive search's assignment on a tied instance).

**Soundness assumptions.** None: examples are tests and add no API. Expected
outputs were derived by hand where stated (§8 table; the counter's state
counts; the knapsack optimum and tie); branch-and-bound's evaluation count is
the engine's own, deterministic.

**Validation.** `go test ./...`.

**Not included.** A versioned API, a CLI, or other release-packaging work.

## D-018 Versioned API and compatibility policy for v0.x — Accepted (2026-10-22)

**Context.** ROADMAP Phase 6 release packaging requires a versioned API.
Facts this record relies on:
- One module, `github.com/stevenstank/atlas`, `go 1.26`, no dependencies
  (D-011). The module path assumes the GitHub location and is costly to
  change once imported. No version has been tagged.
- Public packages: `core`, `check`, `optimize`, `models`. `internal/...` is
  not importable from other modules, so it is outside any policy.
- `core.Store`, `core.Queue`, `core.StateID`, `core.NoParent`, and
  `core.MaxStoreLen` are exported only because `check` uses them; no other
  non-test code does. D-003 leaves the optimized visited-set layout
  unresolved and says Phase 4 may replace it.
- `models` holds the conformance and benchmark models. D-014 already changed
  one of them (TaskQueue capacity) for a benchmark.
- The `String` methods of `Status` and `StopReason`, in both `check` and
  `optimize`, already print values they do not know (`Status(7)`). No value
  has been added to these enumerations since their package's first commit:
  `check.StopReason`'s `CapacityLimit` has existed since the original engine
  commit (`b8addb6`). New values would therefore be new practice, not
  precedent.
- Errors are documented as sentinels to match with `errors.Is`:
  `check.ErrInvalidConfig`, `ErrNoInitialStates`, `ErrCallbackContract`,
  `ErrNondeterministic`, `ErrStateMutated`; `optimize.ErrInvalidConfig`,
  `ErrInvalidPrune`, `ErrInvalidBound`. Callback panics are `*PanicError`
  in each package, for `errors.As`.
- `Result.String` text is pinned by tests (D-013), but nothing promises its
  wording to users.
- Unresolved records that could reshape public API: D-003 (optimized layout),
  D-008 (parallelism), and D-009's reuse of `core` by shape (b).
- Existing rules: every public API change gets a DECISIONS.md note
  (AGENTS.md), and no phase may weaken an established guarantee (ROADMAP).

**Proposal.**
1. *Versions.* Tag `v0.1.0` (the owner tags; agents never do). Under Go's
   module rules a v0 module promises no compatibility; Atlas promises a
   little more: a patch release (`v0.x.y` to `v0.x.y+1`) has no breaking
   change to covered API, and any breaking change bumps the minor version.
2. *Covered API.* `core.Model` and the `core.Append*` key helpers;
   everything exported from `check` and `optimize`; and the documented
   meaning of results (SEMANTICS.md, OPTIMIZATION.md §3, D-006, D-012,
   D-015, D-016).
   Covered errors: the identity of every exported sentinel error and error
   type above, and every documented `errors.Is`/`errors.As` relation (for
   example, that `Solve`'s configuration errors wrap
   `optimize.ErrInvalidConfig`, and that `VerifyPruning` violations wrap
   `ErrInvalidPrune` or `ErrInvalidBound`). Removing a sentinel, or changing
   which documented sentinel an outcome wraps, is breaking.
3. *Not covered*, even in patch releases, and said so in their package
   docs:
   - `core.Store`, `core.Queue`, `core.StateID`, `core.NoParent`, and
     `core.MaxStoreLen`: engine internals exported only for `check`, open to
     change by Phase 4 (D-003) or D-009. They stay in `core` for now; moving
     them under `internal/` is a v1 question.
   - `models`: reference fixtures for tests and benchmarks.
   - The wording of `String` output and of error messages: for people, not
     parsers. This excludes only the text; error identity stays covered
     (item 2).
4. *Additions, allowed in any release.* New exported identifiers and new
   `Status` or `StopReason` values. Callers should handle unknown
   enumeration values. New fields in covered structs (`Config`, `Problem`,
   `Stats`, `Result`, ...) are also allowed, but this is **not** fully
   source-compatible in Go: a new field breaks unkeyed composite literals of
   that struct (`optimize.Var[bool]{"A", d}`), so Atlas supports keyed
   literals only (`optimize.Var[bool]{Name: "A", Domain: d}`) and its
   documentation and examples use them. One specific constraint applies on
   top of that: `check.Stats` and `optimize.Stats`, which are comparable
   today, gain only fields that keep them comparable, so existing `==`
   comparisons of them keep compiling. The constraint covers those two types
   only. It does not make adding fields source-compatible for every caller
   (unkeyed literals still break), and other covered structs carry no
   comparability promise.
5. *Semantics.* A change to a documented verdict, a returned assignment, a
   trace, or a counted statistic for the same model and configuration is a
   breaking change even when no signature changes: it needs its own decision
   record and a minor version bump. A change that weakens a documented
   guarantee is not made at all (ROADMAP rules); a bug fix that restores a
   documented guarantee may ship in a patch release and is called out.
6. *Go version.* Raising the `go` directive is a breaking change (minor
   version) and is recorded in DECISIONS.md, as D-011 requires.
7. *Communication.* Each breaking change keeps its DECISIONS.md record, and
   each tag gets release notes listing breaking changes, semantic changes,
   and fixes, with links to the records. Where practical, an identifier to
   be removed is marked `// Deprecated:` for one minor release first; in
   v0 this is a courtesy, not a promise.

**Criteria for v1.0.0** (all required; none is met yet):
- D-003's optimized layout and D-009's `core` reuse decided, and `core.Store`
  and `core.Queue` either covered or moved under `internal/`;
- D-008 resolved or explicitly deferred with no effect on public API;
- the module path confirmed for the long term;
- the `optimize.Result` readable-output question (D-015 "Not included")
  decided;
- at least one minor release with no breaking change to covered API, and use
  of the API outside this repository's tests.

**Consequences.** On acceptance, documentation only: the `core` package
comment names the excluded identifiers; the `models` package comment says
it is not covered; the README states the policy in a few lines and links
here. No signature changes. `optimize/optimize_test.go` uses unkeyed
`optimize.Var` literals; in-repository tests are not external callers, and
the runnable examples already use keyed literals. The record promises
nothing for v0 beyond patch-release stability, and makes no v1 promise.

**Alternatives.** Moving `core.Store`/`Queue` under `internal/` before the
first tag: cleaner, but an API change that Phase 4 or D-009 might immediately
reshape again. No policy until v1: leaves users unable to tell a patch from a
break. Starting at v1: not justified while D-003, D-008, and D-009 are open.

## D-019 Command-line interface and `check.Result` bound accessors — Proposed (2026-12-01)

**Context.** The CLI milestone exposes `check` and `optimize` from the
command line. Models and problems are Go values with callbacks and type
parameters (D-001, D-015), so they cannot be loaded at runtime: Go cannot
instantiate a generic type dynamically, `plugin` is platform- and
toolchain-bound, a process boundary per `Next` call is too slow, and a data
format for problems would be a DSL. D-011 deferred a public `cmd/` until a CLI
was justified; this record is that justification.

**Decision (implemented).**
1. *Compile-time registration.* A new public package `cli` holds a
   `Registry`. `AddCheck`/`AddSolve` register fixed instances;
   `AddCheckFunc`/`AddSolveFunc` register a build function over declared
   `Param`s, set with `--param name=value` and read through `Params`
   (`String`, `Int`, `IntIn`, `Bool`, `Choice`; errors wrap `ErrParam`).
   Generic types are captured at registration and erased into closures.
   Registration errors wrap `ErrRegistration`; the default parameters must
   build. Problem variable names must be non-empty and unique, since reports
   identify values by name; this is a CLI rule, not an `optimize` rule.
2. *Runner.* `cli.Run(ctx, r, args, stdout, stderr) int` is the testable
   entry point; `cli.Main(r)` adds signal handling and `os.Exit`. Commands:
   `check`, `solve`, `list`, `version`, `help`. `cmd/atlas` is a thin main
   registering `models` and a knapsack problem. A user runs their own models
   by writing the same few lines.
3. *Exit codes.* 0 conclusive success (Exhausted, Optimal); 1 conclusive
   negative (Violation, Infeasible); 2 usage or invalid configuration
   (including `ErrInvalidConfig` and parameter errors); 3 inconclusive
   (Bounded, Incomplete, BestFound, NoneFound); 4 ModelError, or a panic in
   a build function (reported on stderr, with no report); 5 internal
   (including an unwritable stdout or an unknown status); 130 a second
   interrupt ended the process without a report (`Main` only).
4. *Faithful reports.* Statuses and reasons are the libraries' `String`
   values, never remapped. `check` text output is exactly `Result.String`.
   JSON reports carry `schema: 1`; adding a field keeps the number, removing
   or changing the meaning of one bumps it. Values are reported as their
   `fmt` text plus their `encoding/json` encoding, or `null`.
5. *Interruption.* The first SIGINT/SIGTERM cancels the context; the run
   stops at its next scheduled check (D-012) and reports its partial result.
   A second one exits at once, for a callback that never returns.
6. *`check.Result.BoundLimit` and `CompleteBelow`.* Two additive methods
   return the numbers `Claim` already prints for a Bounded result, so the
   CLI reports them as JSON fields instead of parsing text. They change no
   existing behavior.

**Covered API (D-018).** `cli` is covered: its exported identifiers, the
exit-code meanings, and the JSON schema rule above. The two `check` methods
are covered like the rest of `check`. Help and text wording is not covered.

**Not included, and why.**
- *Other check strategies.* `check` implements BFS only (D-004), which is
  what guarantees shortest counterexamples. `--strategy` accepts only `bfs`
  until a DFS or other search is decided under D-004.
- *A heap limit for `solve`.* `optimize.Config` has no memory limit, and
  adding one needs a new `optimize.StopReason`, which D-018 records as new
  practice for enumerations. The search itself uses O(variables) memory.
- *Instant cancellation.* Cancellation is observed between steps; a callback
  that blocks can only be ended by the second interrupt.
- *Building user packages on the fly* (`atlas check ./pkg`): needs the Go
  toolchain at run time and naming conventions; users build a small main
  instead.

**Validation.** `cli` and `cmd/atlas` tests cover registration, parameters,
dispatch, flags, text and JSON output, exit codes, cancellation, timeouts,
the two-stage interrupt, and every built-in; `check` tests cover the new
accessors against `Claim`.
