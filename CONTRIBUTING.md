# Contributing

Read [README.md](README.md) and [docs/SEMANTICS.md](docs/SEMANTICS.md) first.
Changes to search, deduplication, traces, or results also need
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) and the relevant records in
[docs/DECISIONS.md](docs/DECISIONS.md).

> **Never commit or push on the owner's behalf.** This applies to people
> working in the owner's checkout and to every assistant, agent, script,
> hook, or CI job. Don't commit, amend, rebase, cherry-pick, or push. Leave
> changes uncommitted and report what you changed. If about 700 lines of
> uncommitted changes build up, stop and ask the owner to commit.

## Workflow

1. Check that the work is in scope. New features and new phases need the
   owner's go-ahead first ([docs/ROADMAP.md](docs/ROADMAP.md)).
2. If the change touches a decided item, update or cite its record. A public
   API change needs a note in DECISIONS.md explaining why.
3. Write the test first where you can. For semantic behavior, write the
   expected outcome down before the code.
4. Make the smallest change that passes it, and keep refactoring out of
   behavior changes.
5. Run the checks below and report the files changed, the commands run, and
   their output.

## Code

- `gofmt` everything; `go vet ./...` must be clean. The Go version is the one
  in `go.mod`.
- Standard library only, unless a dependency comes with a written, measured
  justification.
- Exported identifiers get doc comments that state guarantees and
  preconditions, not just what the code does.
- Return errors for expected failures. Panics are for broken internal
  invariants, and never cross a package boundary for an expected failure.
- Add an interface when the second implementation shows up, not before.

## Tests

See [docs/TESTING.md](docs/TESTING.md).

- `go test ./...` passes, and so does `go test -race ./...` for anything
  touching concurrency.
- New search or deduplication behavior is tested against the reference
  explorer on a model with a known state count.
- Every bug fix comes with a regression test that fails without the fix.
- Tests check outcomes (state counts, verdicts, traces, completion status),
  not just that a line ran.

## Performance

See [docs/BENCHMARKS.md](docs/BENCHMARKS.md).

- A performance claim needs before and after results from the fixed suite on
  the same machine, compared with `benchstat`, with hardware, OS, Go version,
  build flags, and the exact command recorded.
- Every benchmark run checks its semantic result. A faster run with a
  different answer is a bug.
- Profile first, change the measured bottleneck, then measure again.
- No comparison with another tool without equivalent models, verified equal
  results, and a published method.

## Review

Reviewers check, in this order: does the change keep every guarantee in
SEMANTICS.md, and could an incomplete run now be mistaken for an exhaustive
one? Would the tests fail if the change were wrong? Are performance claims
backed by numbers? Does the change do only what it says? Is new complexity
justified by a measured need?

## Bugs

Include the model (or a minimized version), the configuration, the expected
and actual results, and the Go version and platform. A counterexample that
fails to replay, or a wrong state count, is a critical bug.
