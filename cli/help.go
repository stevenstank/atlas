package cli

const topUsage = `Atlas explores bounded models and searches finite assignment spaces.

Usage:
  {prog} check [flags] <model>     check a registered model's invariants
  {prog} solve [flags] <problem>   solve a registered optimization problem
  {prog} list [--format json]      list registered models and problems
  {prog} version [--format json]   print version information
  {prog} help [command]            show help

Flags may come before or after the name. Results go to stdout, diagnostics
to stderr.

Exit codes:
  0    conclusive success   check Exhausted, solve Optimal
  1    conclusive negative  check Violation, solve Infeasible
  2    usage error, unknown name, or invalid configuration
  3    inconclusive         check Bounded or Incomplete, solve BestFound or NoneFound
  4    model error          the model or problem (or its build function)
                            panicked or broke its contract
  5    internal error
  130  a second interrupt ended the run without a report

Interrupt (Ctrl-C) once to stop a run at its next check and report its
partial result; interrupt again to exit immediately.
`

var commandHelp = map[string]string{
	"check": `Usage: {prog} check [flags] <model>

Explores every reachable state of the model breadth-first and checks its
invariants. Only Exhausted verifies the model. A run stopped by a limit is
Bounded; a run stopped by --timeout, --max-heap, or an interrupt (Ctrl-C) is
Incomplete and still reports what it examined.

Flags:
  --param NAME=VALUE    set a model parameter; repeatable (see '{prog} list')
  --invariant NAME      check only this invariant; repeatable (default: all)
  --max-depth N         admit states at depth <= N (N >= 0)
  --max-states N        admit at most N states (N >= 1)
  --max-heap SIZE       stop when the live heap exceeds SIZE (e.g. 512MiB)
  --timeout DURATION    stop after DURATION (e.g. 30s, 5m)
  --check-interval K    check limits every K expansions (default 1024)
  --detect-mutation     detect states mutated after emission (slower)
  --strategy bfs        search strategy; only bfs is available (it finds
                        shortest counterexamples)
  --format text|json    output format (default text)
`,
	"solve": `Usage: {prog} solve [flags] <problem>

Searches every assignment of the problem's variables for the best feasible
one. Only Optimal and Infeasible are proofs. A run stopped by a limit or an
interrupt (Ctrl-C) is BestFound or NoneFound and still reports its result.

Flags:
  --param NAME=VALUE    set a problem parameter; repeatable (see '{prog} list')
  --strategy S          auto (default), exhaustive, or bnb; auto uses
                        branch-and-bound when the problem defines Prune or Bound
  --max-evals N         evaluate at most N complete assignments (N >= 1)
  --timeout DURATION    stop after DURATION (e.g. 30s, 5m)
  --check-interval K    check limits every K search steps (default 1024)
  --verify-pruning      check every Prune and Bound cut by enumeration (slow)
  --format text|json    output format (default text)
`,
	"list": `Usage: {prog} list [--format text|json]

Lists the registered models (for check) and problems (for solve), with
their invariants, parameters, and default parameter values. A problem's
variable count, sense, and strategies are those of its default parameters;
other parameter values may change them.
`,
	"version": `Usage: {prog} version [--format text|json]

Prints the Atlas module version, VCS revision, Go version, and platform.
`,
	"help": `Usage: {prog} help [command]
`,
}
