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
	"path/filepath"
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
	ExitSuccess      = 0   // conclusive success: check Exhausted, solve Optimal
	ExitNegative     = 1   // conclusive negative: check Violation, solve Infeasible
	ExitUsage        = 2   // bad arguments, unknown name, or invalid configuration
	ExitInconclusive = 3   // check Bounded or Incomplete, solve BestFound or NoneFound
	ExitModelError   = 4   // the model, problem, or its build function panicked or broke its contract
	ExitInternal     = 5   // a runner failure, such as an unwritable output
	ExitInterrupted  = 130 // a second interrupt ended the process without a report (Main only)
)

const (
	strategyBFS        = "bfs"
	strategyAuto       = "auto"
	strategyExhaustive = "exhaustive"
	strategyBnB        = "bnb"
	atlasModule        = "github.com/stevenstank/atlas"
)

// Main runs the command line in os.Args and exits with its exit code.
//
// The first SIGINT or SIGTERM cancels the run, which stops at its next
// scheduled check (--check-interval) and reports its partial result. A
// second one exits at once with ExitInterrupted and no report, for a model
// callback that never returns.
func Main(r *Registry) {
	if r != nil && r.program == "" {
		r.program = strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	}
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	ctx := watch(context.Background(), sig, os.Stderr, os.Exit, program(r))
	code := Run(ctx, r, os.Args[1:], os.Stdout, os.Stderr)
	signal.Stop(sig)
	os.Exit(code)
}

// watch returns a context canceled by the first value on sig. The second
// value calls exit(ExitInterrupted).
func watch(ctx context.Context, sig <-chan os.Signal, stderr io.Writer, exit func(int), prog string) context.Context {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		<-sig
		fmt.Fprintf(stderr, "%s: interrupted; stopping at the next check to report partial results (interrupt again to exit now)\n", prog)
		cancel()
		<-sig
		fmt.Fprintf(stderr, "%s: interrupted again; exiting without a report\n", prog)
		exit(ExitInterrupted)
	}()
	return ctx
}

func program(r *Registry) string {
	if r == nil || r.program == "" {
		return "atlas"
	}
	return r.program
}

// Run executes one command line (without the program name) and returns its
// exit code. Results go to stdout; diagnostics go to stderr. Canceling ctx
// interrupts check and solve, which still report their partial results.
func Run(ctx context.Context, r *Registry, args []string, stdout, stderr io.Writer) (code int) {
	x := &runner{r: r, prog: program(r), out: &errWriter{w: stdout}, stderr: stderr}
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(stderr, "%s: internal error: %v\n", x.prog, p)
			code = ExitInternal
		}
		if x.out.err != nil && code != ExitInternal {
			fmt.Fprintf(stderr, "%s: writing output: %v\n", x.prog, x.out.err)
			code = ExitInternal
		}
	}()
	if len(args) == 0 {
		fmt.Fprint(stderr, x.help(topUsage))
		return ExitUsage
	}
	switch cmd, rest := args[0], args[1:]; cmd {
	case "check":
		return x.check(ctx, rest)
	case "solve":
		return x.solve(ctx, rest)
	case "list":
		return x.list(rest)
	case "version":
		return x.version(rest)
	case "help", "-h", "-help", "--help":
		return x.helpCmd(rest)
	default:
		return x.usageErr("", fmt.Errorf("unknown command %q", cmd))
	}
}

type runner struct {
	r      *Registry
	prog   string
	out    *errWriter
	stderr io.Writer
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

func (x *runner) help(text string) string { return strings.ReplaceAll(text, "{prog}", x.prog) }

func (x *runner) usageErr(cmd string, err error) int {
	topic := x.prog + " help"
	if cmd != "" {
		topic += " " + cmd
		cmd = " " + cmd
	}
	fmt.Fprintf(x.stderr, "%s%s: %v\nRun '%s' for usage.\n", x.prog, cmd, err, topic)
	return ExitUsage
}

func (x *runner) internalErr(err error) int {
	fmt.Fprintf(x.stderr, "%s: internal error: %v\n", x.prog, err)
	return ExitInternal
}

// runErr reports an error from a registered run function: a model error (a
// build function panicked), a usage error (bad parameter, unavailable
// strategy, or a configuration the library rejects as invalid), or an
// internal error.
func (x *runner) runErr(cmd string, err, invalid error) int {
	var (
		ue usageError
		bp *buildPanic
	)
	switch {
	case errors.As(err, &bp):
		fmt.Fprintf(x.stderr, "%s %s: %v\n", x.prog, cmd, err)
		return ExitModelError
	case errors.As(err, &ue) || errors.Is(err, invalid):
		fmt.Fprintf(x.stderr, "%s %s: %v\n", x.prog, cmd, err)
		return ExitUsage
	}
	return x.internalErr(err)
}

// common holds the flags shared by check and solve.
type common struct {
	format   string
	timeout  time.Duration
	interval int
	params   listFlag
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.format, "format", "text", "")
	fs.DurationVar(&c.timeout, "timeout", 0, "")
	fs.IntVar(&c.interval, "check-interval", 0, "")
	fs.Var(&c.params, "param", "")
}

func validFormat(f string) error {
	if f != "text" && f != "json" {
		return fmt.Errorf("--format is %q, must be text or json", f)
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

// parseArgs parses args for cmd and checks the positional count. done is
// true when the caller should return code.
func (x *runner) parseArgs(fs *flag.FlagSet, cmd string, args []string, npos int, what string) (pos []string, code int, done bool) {
	pos, err := parse(fs, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(x.out, x.help(commandHelp[cmd]))
		return nil, ExitSuccess, true
	case err != nil:
		return nil, x.usageErr(cmd, err), true
	case npos == 0 && len(pos) > 0:
		return nil, x.usageErr(cmd, fmt.Errorf("unexpected argument %q", pos[0])), true
	case npos == 1 && len(pos) != 1:
		return nil, x.usageErr(cmd, fmt.Errorf("want exactly one %s name, got %d arguments", what, len(pos))), true
	}
	return pos, 0, false
}

func (c *common) validate() error {
	if err := validFormat(c.format); err != nil {
		return err
	}
	if c.timeout < 0 {
		return fmt.Errorf("--timeout is %v, must be positive", c.timeout)
	}
	return nil
}

func (x *runner) check(ctx context.Context, args []string) int {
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
	pos, code, done := x.parseArgs(fs, "check", args, 1, "model")
	if done {
		return code
	}
	if err := c.validate(); err != nil {
		return x.usageErr("check", err)
	}
	name := pos[0]
	if strategy != strategyBFS {
		return x.usageErr("check", fmt.Errorf("--strategy is %q; check supports only bfs, the only search the check package provides", strategy))
	}
	e := x.r.check(name)
	if e == nil {
		return x.usageErr("check", fmt.Errorf("unknown model %q (run '%s list')", name, x.prog))
	}
	selected := e.invariants
	if len(invs) > 0 {
		for _, s := range invs {
			if !contains(e.invariants, s) {
				return x.usageErr("check", fmt.Errorf("model %q has no invariant %q (has: %s)", name, s, strings.Join(e.invariants, ", ")))
			}
		}
		selected = nil
		for _, inv := range e.invariants {
			if contains(invs, inv) {
				selected = append(selected, inv)
			}
		}
	}
	ps, err := params(e.params, c.params)
	if err != nil {
		return x.usageErr("check", fmt.Errorf("model %q: %w", name, err))
	}
	opts := checkOpts{invariants: selected, params: ps}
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
		return x.runErr("check", err, check.ErrInvalidConfig)
	}
	rep.Invariants = append([]string{}, selected...)
	rep.Params = ps.vals
	rep.Limits = checkLimits{MaxDepth: maxDepth.ptr(), MaxStates: maxStates.ptr(), TimeoutNS: timeout,
		CheckInterval: interval(c.interval, check.DefaultCheckInterval), DetectMutation: detect}
	if maxHeap > 0 {
		h := uint64(maxHeap)
		rep.Limits.MaxHeapBytes = &h
	}
	if err := emit(x.out, c.format, rep, rep.text); err != nil {
		return x.internalErr(err)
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
	return x.internalErr(fmt.Errorf("unknown check status %s", rep.Status))
}

func (x *runner) solve(ctx context.Context, args []string) int {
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
	pos, code, done := x.parseArgs(fs, "solve", args, 1, "problem")
	if done {
		return code
	}
	if err := c.validate(); err != nil {
		return x.usageErr("solve", err)
	}
	name := pos[0]
	if maxEvals.set && maxEvals.n < 1 {
		return x.usageErr("solve", fmt.Errorf("--max-evals is %d, must be >= 1 (omit it for no limit)", maxEvals.n))
	}
	if !contains([]string{strategyAuto, strategyExhaustive, strategyBnB}, strategy) {
		return x.usageErr("solve", fmt.Errorf("--strategy is %q, must be auto, exhaustive, or bnb", strategy))
	}
	e := x.r.solve(name)
	if e == nil {
		return x.usageErr("solve", fmt.Errorf("unknown problem %q (run '%s list')", name, x.prog))
	}
	ps, err := params(e.params, c.params)
	if err != nil {
		return x.usageErr("solve", fmt.Errorf("problem %q: %w", name, err))
	}
	opts := solveOpts{strategy: strategy, params: ps,
		cfg: optimize.Config{MaxEvaluations: int64(maxEvals.n), CheckInterval: c.interval, VerifyPruning: verify}}
	ctx, cancel, timeout := c.context(ctx)
	defer cancel()
	rep, err := e.run(ctx, opts)
	if err != nil {
		return x.runErr("solve", err, optimize.ErrInvalidConfig)
	}
	rep.Params = ps.vals
	rep.Limits = solveLimits{TimeoutNS: timeout, CheckInterval: interval(c.interval, optimize.DefaultCheckInterval), VerifyPruning: verify}
	if maxEvals.set {
		n := int64(maxEvals.n)
		rep.Limits.MaxEvaluations = &n
	}
	if err := emit(x.out, c.format, rep, solveText(rep)); err != nil {
		return x.internalErr(err)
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
	return x.internalErr(fmt.Errorf("unknown solve status %s", rep.Status))
}

func interval(set, def int) int {
	if set == 0 {
		return def
	}
	return set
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

// formatOnly parses the arguments of a command that takes only --format.
func (x *runner) formatOnly(cmd string, args []string) (format string, code int, done bool) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.StringVar(&format, "format", "text", "")
	_, code, done = x.parseArgs(fs, cmd, args, 0, "")
	if !done {
		if err := validFormat(format); err != nil {
			return "", x.usageErr(cmd, err), true
		}
	}
	return format, code, done
}

type listParam struct {
	Name    string `json:"name"`
	Default string `json:"default"`
	Usage   string `json:"usage"`
}

type listModel struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Invariants  []string    `json:"invariants"`
	Params      []listParam `json:"params"`
}

type listProblem struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Variables   int         `json:"variables"`  // with default parameters
	Sense       string      `json:"sense"`      // with default parameters
	Strategies  []string    `json:"strategies"` // with default parameters
	Params      []listParam `json:"params"`
}

type listReport struct {
	Schema   int           `json:"schema"`
	Models   []listModel   `json:"models"`
	Problems []listProblem `json:"problems"`
}

func listParams(decl []Param) ([]listParam, string) {
	ps, texts := []listParam{}, []string{}
	for _, d := range decl {
		ps = append(ps, listParam{d.Name, d.Default, d.Usage})
		texts = append(texts, d.Name+"="+d.Default)
	}
	if len(texts) == 0 {
		return ps, ""
	}
	return ps, "; params: " + strings.Join(texts, " ")
}

func (x *runner) list(args []string) int {
	format, code, done := x.formatOnly("list", args)
	if done {
		return code
	}
	rep := listReport{Schema: SchemaVersion, Models: []listModel{}, Problems: []listProblem{}}
	var b strings.Builder
	fmt.Fprintf(&b, "models (%s check):\n", x.prog)
	for _, e := range x.r.checks {
		ps, pt := listParams(e.params)
		rep.Models = append(rep.Models, listModel{e.name, e.desc, append([]string{}, e.invariants...), ps})
		invs := strings.Join(e.invariants, ", ")
		if invs == "" {
			invs = "none"
		}
		fmt.Fprintf(&b, "  %-24s %s [invariants: %s%s]\n", e.name, e.desc, invs, pt)
	}
	fmt.Fprintf(&b, "problems (%s solve):\n", x.prog)
	for _, e := range x.r.solves {
		strats := []string{strategyExhaustive}
		if e.bnb {
			strats = append(strats, strategyBnB)
		}
		ps, pt := listParams(e.params)
		rep.Problems = append(rep.Problems, listProblem{e.name, e.desc, e.vars, senseName(e.sense), strats, ps})
		fmt.Fprintf(&b, "  %-24s %s [%d variables, %s; strategies: %s%s]\n", e.name, e.desc, e.vars, senseName(e.sense), strings.Join(strats, ", "), pt)
	}
	if err := emit(x.out, format, rep, b.String()); err != nil {
		return x.internalErr(err)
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

func (x *runner) version(args []string) int {
	format, code, done := x.formatOnly("version", args)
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
	if err := emit(x.out, format, v, text); err != nil {
		return x.internalErr(err)
	}
	return ExitSuccess
}

func (x *runner) helpCmd(args []string) int {
	switch {
	case len(args) == 0:
		fmt.Fprint(x.out, x.help(topUsage))
	case len(args) == 1 && commandHelp[args[0]] != "":
		fmt.Fprint(x.out, x.help(commandHelp[args[0]]))
	case len(args) == 1:
		return x.usageErr("help", fmt.Errorf("unknown help topic %q", args[0]))
	default:
		return x.usageErr("help", errors.New("want at most one topic"))
	}
	return ExitSuccess
}
