package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/optimize"
)

// Exit codes. Every outcome maps to exactly one code; the report gives the
// status and reason behind it.
const (
	ExitSuccess      = 0 // conclusive success: check Exhausted, solve Optimal
	ExitNegative     = 1 // conclusive negative: check Violation, solve Infeasible
	ExitUsage        = 2 // bad arguments, unknown name, or invalid configuration
	ExitInconclusive = 3 // check Bounded or Incomplete, solve BestFound or NoneFound
	ExitModelError   = 4 // the model or problem panicked or broke its contract
	ExitInternal     = 5 // a runner failure, such as an unwritable output
)

const (
	strategyBFS        = "bfs"
	strategyAuto       = "auto"
	strategyExhaustive = "exhaustive"
	strategyBnB        = "bnb"
	atlasModule        = "github.com/stevenstank/atlas"
)

// Main runs the command line in os.Args and exits with its exit code. The
// first SIGINT or SIGTERM cancels the run, which then reports its partial
// result; a second one terminates the process immediately.
func Main(r *Registry) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() { <-ctx.Done(); stop() }()
	code := Run(ctx, r, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// Run executes one command line (without the program name) and returns its
// exit code. Results go to stdout; diagnostics go to stderr. Canceling ctx
// interrupts check and solve, which still report their partial results.
func Run(ctx context.Context, r *Registry, args []string, stdout, stderr io.Writer) (code int) {
	out := &errWriter{w: stdout}
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(stderr, "atlas: internal error: %v\n", p)
			code = ExitInternal
		}
		if out.err != nil && code != ExitInternal {
			fmt.Fprintf(stderr, "atlas: writing output: %v\n", out.err)
			code = ExitInternal
		}
	}()
	if len(args) == 0 {
		fmt.Fprint(stderr, topUsage)
		return ExitUsage
	}
	switch cmd, rest := args[0], args[1:]; cmd {
	case "check":
		return runCheck(ctx, r, rest, out, stderr)
	case "solve":
		return runSolve(ctx, r, rest, out, stderr)
	case "list":
		return runList(r, rest, out, stderr)
	case "version":
		return runVersion(rest, out, stderr)
	case "help", "-h", "-help", "--help":
		return runHelp(rest, out, stderr)
	default:
		return usageErr(stderr, "", fmt.Errorf("unknown command %q", cmd))
	}
}

type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	if e.err != nil {
		return 0, e.err
	}
	n, err := e.w.Write(p)
	e.err = err
	return n, err
}

func usageErr(stderr io.Writer, cmd string, err error) int {
	topic := "atlas help"
	if cmd != "" {
		topic += " " + cmd
		cmd = " " + cmd
	}
	fmt.Fprintf(stderr, "atlas%s: %v\nRun '%s' for usage.\n", cmd, err, topic)
	return ExitUsage
}

// common holds the flags shared by check and solve.
type common struct {
	format   string
	timeout  time.Duration
	interval int
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.format, "format", "text", "")
	fs.DurationVar(&c.timeout, "timeout", 0, "")
	fs.IntVar(&c.interval, "check-interval", 0, "")
}

func (c *common) validate() error {
	if c.format != "text" && c.format != "json" {
		return fmt.Errorf("--format is %q, must be text or json", c.format)
	}
	if c.timeout < 0 {
		return fmt.Errorf("--timeout is %v, must be positive", c.timeout)
	}
	return nil
}

func (c *common) context(ctx context.Context) (context.Context, context.CancelFunc, *int64) {
	if c.timeout == 0 {
		return ctx, func() {}, nil
	}
	ns := c.timeout.Nanoseconds()
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	return ctx, cancel, &ns
}

type limitFlag struct {
	n   int
	set bool
}

func (l *limitFlag) String() string { return strconv.Itoa(l.n) }

func (l *limitFlag) Set(s string) error {
	n, err := strconv.Atoi(s)
	if err != nil {
		return errors.New("not an integer")
	}
	l.n, l.set = n, true
	return nil
}

func (l *limitFlag) ptr() *int {
	if !l.set {
		return nil
	}
	n := l.n
	return &n
}

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(s string) error { *l = append(*l, s); return nil }

// bytesFlag accepts a byte count with an optional KiB, MiB, or GiB suffix.
type bytesFlag uint64

func (b *bytesFlag) String() string { return strconv.FormatUint(uint64(*b), 10) }

func (b *bytesFlag) Set(s string) error {
	mult := uint64(1)
	for i, suf := range []string{"KiB", "MiB", "GiB"} {
		if strings.HasSuffix(s, suf) {
			s, mult = strings.TrimSuffix(s, suf), 1<<(10*(i+1))
			break
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n > ^uint64(0)/mult {
		return errors.New("not a byte count (examples: 1048576, 512MiB, 2GiB)")
	}
	*b = bytesFlag(n * mult)
	return nil
}

// parse parses flags that may appear before or after positional arguments.
// "--" ends flag parsing. It returns flag.ErrHelp for -h.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			return append(pos, rest...), nil
		}
		if len(rest) == 0 {
			return pos, nil
		}
		pos, args = append(pos, rest[0]), rest[1:]
	}
}

// parseCommand parses args for cmd, which takes exactly one name. done is
// true when the caller should return code.
func parseCommand(fs *flag.FlagSet, cmd, what string, c *common, args []string, out, stderr io.Writer) (name string, code int, done bool) {
	pos, err := parse(fs, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(out, commandHelp[cmd])
		return "", ExitSuccess, true
	case err != nil:
		return "", usageErr(stderr, cmd, err), true
	case len(pos) != 1:
		return "", usageErr(stderr, cmd, fmt.Errorf("want exactly one %s name, got %d arguments", what, len(pos))), true
	}
	if err := c.validate(); err != nil {
		return "", usageErr(stderr, cmd, err), true
	}
	return pos[0], 0, false
}

func runCheck(ctx context.Context, r *Registry, args []string, out, stderr io.Writer) int {
	var (
		c                   common
		strategy            string
		invs                listFlag
		maxDepth, maxStates limitFlag
		maxHeap             bytesFlag
		detect              bool
	)
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	c.register(fs)
	fs.StringVar(&strategy, "strategy", strategyBFS, "")
	fs.Var(&invs, "invariant", "")
	fs.Var(&maxDepth, "max-depth", "")
	fs.Var(&maxStates, "max-states", "")
	fs.Var(&maxHeap, "max-heap", "")
	fs.BoolVar(&detect, "detect-mutation", false, "")
	name, code, done := parseCommand(fs, "check", "model", &c, args, out, stderr)
	if done {
		return code
	}
	if strategy != strategyBFS {
		return usageErr(stderr, "check", fmt.Errorf("--strategy is %q; check supports only bfs", strategy))
	}
	e := r.check(name)
	if e == nil {
		return usageErr(stderr, "check", fmt.Errorf("unknown model %q (run 'atlas list')", name))
	}
	selected := e.invariants
	if len(invs) > 0 {
		selected = nil
		for _, inv := range e.invariants {
			for _, s := range invs {
				if s == inv {
					selected = append(selected, inv)
					break
				}
			}
		}
		for _, s := range invs {
			if !contains(e.invariants, s) {
				return usageErr(stderr, "check", fmt.Errorf("model %q has no invariant %q (has: %s)", name, s, strings.Join(e.invariants, ", ")))
			}
		}
	}
	opts := checkOpts{invariants: selected}
	opts.cfg.CheckInterval, opts.cfg.DetectMutation, opts.cfg.MaxHeapBytes = c.interval, detect, uint64(maxHeap)
	if maxDepth.set {
		opts.cfg.MaxDepth = check.Max(maxDepth.n)
	}
	if maxStates.set {
		opts.cfg.MaxStates = check.Max(maxStates.n)
	}
	ctx, cancel, timeout := c.context(ctx)
	defer cancel()
	rep, err := e.run(ctx, opts)
	if err != nil {
		return runErr(stderr, "check", err, check.ErrInvalidConfig)
	}
	rep.Invariants = append([]string{}, selected...)
	rep.Limits = checkLimits{MaxDepth: maxDepth.ptr(), MaxStates: maxStates.ptr(), TimeoutNS: timeout,
		CheckInterval: interval(c.interval, check.DefaultCheckInterval), DetectMutation: detect}
	if maxHeap > 0 {
		h := uint64(maxHeap)
		rep.Limits.MaxHeapBytes = &h
	}
	if err := emit(out, c.format, rep, rep.text); err != nil {
		return internalErr(stderr, err)
	}
	switch rep.status {
	case check.Exhausted:
		return ExitSuccess
	case check.Violation:
		return ExitNegative
	case check.Bounded, check.Incomplete:
		return ExitInconclusive
	case check.ModelError:
		return ExitModelError
	}
	return internalErr(stderr, fmt.Errorf("unknown check status %s", rep.Status))
}

func runSolve(ctx context.Context, r *Registry, args []string, out, stderr io.Writer) int {
	var (
		c        common
		strategy string
		maxEvals limitFlag
		verify   bool
	)
	fs := flag.NewFlagSet("solve", flag.ContinueOnError)
	c.register(fs)
	fs.StringVar(&strategy, "strategy", strategyAuto, "")
	fs.Var(&maxEvals, "max-evals", "")
	fs.BoolVar(&verify, "verify-pruning", false, "")
	name, code, done := parseCommand(fs, "solve", "problem", &c, args, out, stderr)
	if done {
		return code
	}
	if maxEvals.set && maxEvals.n < 1 {
		return usageErr(stderr, "solve", fmt.Errorf("--max-evals is %d, must be >= 1 (omit it for no limit)", maxEvals.n))
	}
	e := r.solve(name)
	if e == nil {
		return usageErr(stderr, "solve", fmt.Errorf("unknown problem %q (run 'atlas list')", name))
	}
	switch {
	case strategy == strategyAuto && e.bnb, strategy == strategyBnB && e.bnb:
		strategy = strategyBnB
	case strategy == strategyAuto, strategy == strategyExhaustive:
		strategy = strategyExhaustive
	case strategy == strategyBnB:
		return usageErr(stderr, "solve", fmt.Errorf("problem %q defines no Prune or Bound, so bnb is unavailable", name))
	default:
		return usageErr(stderr, "solve", fmt.Errorf("--strategy is %q, must be auto, exhaustive, or bnb", strategy))
	}
	opts := solveOpts{strategy: strategy,
		cfg: optimize.Config{MaxEvaluations: int64(maxEvals.n), CheckInterval: c.interval, VerifyPruning: verify}}
	ctx, cancel, timeout := c.context(ctx)
	defer cancel()
	rep, err := e.run(ctx, opts)
	if err != nil {
		return runErr(stderr, "solve", err, optimize.ErrInvalidConfig)
	}
	rep.Limits = solveLimits{TimeoutNS: timeout, CheckInterval: interval(c.interval, optimize.DefaultCheckInterval), VerifyPruning: verify}
	if maxEvals.set {
		n := int64(maxEvals.n)
		rep.Limits.MaxEvaluations = &n
	}
	if err := emit(out, c.format, rep, solveText(rep)); err != nil {
		return internalErr(stderr, err)
	}
	switch rep.status {
	case optimize.Optimal:
		return ExitSuccess
	case optimize.Infeasible:
		return ExitNegative
	case optimize.BestFound, optimize.NoneFound:
		return ExitInconclusive
	case optimize.ModelError:
		return ExitModelError
	}
	return internalErr(stderr, fmt.Errorf("unknown solve status %s", rep.Status))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func interval(set, def int) int {
	if set == 0 {
		return def
	}
	return set
}

// runErr reports an error returned by check.Run or optimize.Solve. Those
// return errors only for invalid configuration.
func runErr(stderr io.Writer, cmd string, err, invalid error) int {
	if errors.Is(err, invalid) {
		fmt.Fprintf(stderr, "atlas %s: %v\n", cmd, err)
		return ExitUsage
	}
	return internalErr(stderr, err)
}

func internalErr(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "atlas: internal error: %v\n", err)
	return ExitInternal
}

func emit(out io.Writer, format string, rep any, text string) error {
	if format == "json" {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	_, err := io.WriteString(out, text)
	return err
}

func formatOnly(cmd string, args []string, out, stderr io.Writer) (format string, code int, done bool) {
	var c common
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.StringVar(&c.format, "format", "text", "")
	pos, err := parse(fs, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(out, commandHelp[cmd])
		return "", ExitSuccess, true
	case err != nil:
		return "", usageErr(stderr, cmd, err), true
	case len(pos) != 0:
		return "", usageErr(stderr, cmd, fmt.Errorf("unexpected argument %q", pos[0])), true
	}
	if err := c.validate(); err != nil {
		return "", usageErr(stderr, cmd, err), true
	}
	return c.format, 0, false
}

type listModel struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Invariants  []string `json:"invariants"`
}

type listProblem struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Variables   int      `json:"variables"`
	Sense       string   `json:"sense"`
	Strategies  []string `json:"strategies"`
}

type listReport struct {
	Schema   int           `json:"schema"`
	Models   []listModel   `json:"models"`
	Problems []listProblem `json:"problems"`
}

func runList(r *Registry, args []string, out, stderr io.Writer) int {
	format, code, done := formatOnly("list", args, out, stderr)
	if done {
		return code
	}
	rep := listReport{Schema: SchemaVersion, Models: []listModel{}, Problems: []listProblem{}}
	var b strings.Builder
	b.WriteString("models (atlas check):\n")
	for _, e := range r.checks {
		rep.Models = append(rep.Models, listModel{e.name, e.desc, append([]string{}, e.invariants...)})
		fmt.Fprintf(&b, "  %-24s %s [invariants: %s]\n", e.name, e.desc, strings.Join(e.invariants, ", "))
	}
	b.WriteString("problems (atlas solve):\n")
	for _, e := range r.solves {
		strats := []string{strategyExhaustive}
		if e.bnb {
			strats = append(strats, strategyBnB)
		}
		rep.Problems = append(rep.Problems, listProblem{e.name, e.desc, e.vars, senseName(e.sense), strats})
		fmt.Fprintf(&b, "  %-24s %s [%d variables, %s; strategies: %s]\n", e.name, e.desc, e.vars, senseName(e.sense), strings.Join(strats, ", "))
	}
	if err := emit(out, format, rep, b.String()); err != nil {
		return internalErr(stderr, err)
	}
	return ExitSuccess
}

type versionReport struct {
	Schema    int    `json:"schema"`
	Program   string `json:"program"`  // main module path
	Atlas     string `json:"atlas"`    // Atlas module version
	Revision  string `json:"revision"` // VCS revision, if recorded
	Modified  bool   `json:"modified"` // the build had uncommitted changes
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

func buildVersion() versionReport {
	v := versionReport{Schema: SchemaVersion, Atlas: "unknown", GoVersion: runtime.Version(),
		Platform: runtime.GOOS + "/" + runtime.GOARCH}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return v
	}
	v.Program = bi.Main.Path
	if bi.Main.Path == atlasModule {
		v.Atlas = bi.Main.Version
	}
	for _, d := range bi.Deps {
		if d.Path == atlasModule {
			v.Atlas = d.Version
		}
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			v.Revision = s.Value
		case "vcs.modified":
			v.Modified = s.Value == "true"
		}
	}
	return v
}

func runVersion(args []string, out, stderr io.Writer) int {
	format, code, done := formatOnly("version", args, out, stderr)
	if done {
		return code
	}
	v := buildVersion()
	text := "atlas " + v.Atlas
	if v.Revision != "" {
		text += " (revision " + v.Revision
		if v.Modified {
			text += ", modified"
		}
		text += ")"
	}
	text += " " + v.GoVersion + " " + v.Platform + "\n"
	if err := emit(out, format, v, text); err != nil {
		return internalErr(stderr, err)
	}
	return ExitSuccess
}

func runHelp(args []string, out, stderr io.Writer) int {
	switch {
	case len(args) == 0:
		fmt.Fprint(out, topUsage)
	case len(args) == 1 && commandHelp[args[0]] != "":
		fmt.Fprint(out, commandHelp[args[0]])
	case len(args) == 1:
		return usageErr(stderr, "help", fmt.Errorf("unknown help topic %q", args[0]))
	default:
		return usageErr(stderr, "help", errors.New("want at most one topic"))
	}
	return ExitSuccess
}
