// Package cli is the command-line runner for Atlas. It exposes models and
// problems registered at compile time through the commands check, solve,
// list, version, and help.
//
// Models and problems are Go values with callbacks and type parameters, so
// they cannot be loaded at runtime. A program registers them and passes
// control to the runner:
//
//	func main() {
//		r := cli.NewRegistry()
//		must(cli.AddCheck(r, "jugs", "water-jug puzzle", models.Jugs{},
//			[]check.Invariant[models.Jug]{{Name: "NotFour", Holds: models.NotFour}}))
//		cli.Main(r)
//	}
//
// AddCheckFunc and AddSolveFunc register a model or problem built from
// runtime parameters, which users set with --param name=value.
//
// The atlas command (cmd/atlas) is such a program with built-in examples.
package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/core"
	"github.com/stevenstank/atlas/optimize"
)

// ErrRegistration is wrapped by every error returned by the Add functions.
var ErrRegistration = errors.New("cli: invalid registration")

// ErrParam is wrapped by errors about parameter values: a value that does
// not parse, or a name that was not declared. The runner reports it as a
// usage error.
var ErrParam = errors.New("invalid parameter")

// Registry holds the models and problems a runner can execute. Names are
// unique within each kind. The zero value is not usable; call NewRegistry.
type Registry struct {
	program string
	checks  []*checkEntry
	solves  []*solveEntry
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{} }

// SetProgram sets the program name used in usage and error messages. Main
// otherwise uses the base name of os.Args[0], and Run uses "atlas".
func (r *Registry) SetProgram(name string) { r.program = name }

// Param declares a runtime parameter. Default is the value used when the
// command line does not set it; it must be accepted by the build function.
type Param struct {
	Name    string
	Default string
	Usage   string
}

// Params holds the values of declared parameters: the defaults, overridden
// by --param flags.
type Params struct {
	vals map[string]string
}

func (p Params) get(name string) (string, error) {
	v, ok := p.vals[name]
	if !ok {
		return "", fmt.Errorf("%w: %q is not a declared parameter", ErrParam, name)
	}
	return v, nil
}

// String returns the value of name.
func (p Params) String(name string) (string, error) { return p.get(name) }

// Int returns the value of name as an int.
func (p Params) Int(name string) (int, error) {
	v, err := p.get(name)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%w: %s=%q is not an integer", ErrParam, name, v)
	}
	return n, nil
}

// IntIn returns the value of name as an int in [lo, hi].
func (p Params) IntIn(name string, lo, hi int) (int, error) {
	n, err := p.Int(name)
	if err == nil && (n < lo || n > hi) {
		err = fmt.Errorf("%w: %s=%d is out of range [%d, %d]", ErrParam, name, n, lo, hi)
	}
	return n, err
}

// Bool returns the value of name as a bool (strconv.ParseBool syntax).
func (p Params) Bool(name string) (bool, error) {
	v, err := p.get(name)
	if err != nil {
		return false, err
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%w: %s=%q is not a boolean", ErrParam, name, v)
	}
	return b, nil
}

// Choice returns the value of name, which must be one of choices.
func (p Params) Choice(name string, choices ...string) (string, error) {
	v, err := p.get(name)
	if err == nil && !contains(choices, v) {
		err = fmt.Errorf("%w: %s=%q must be one of %s", ErrParam, name, v, strings.Join(choices, ", "))
	}
	return v, err
}

// params resolves --param assignments against the declarations.
func params(decl []Param, set []string) (Params, error) {
	p := Params{vals: map[string]string{}}
	for _, d := range decl {
		p.vals[d.Name] = d.Default
	}
	seen := map[string]bool{}
	for _, s := range set {
		name, v, ok := strings.Cut(s, "=")
		switch {
		case !ok:
			return p, fmt.Errorf("%w: %q is not name=value", ErrParam, s)
		case seen[name]:
			return p, fmt.Errorf("%w: %q is set more than once", ErrParam, name)
		}
		if _, ok := p.vals[name]; !ok {
			return p, fmt.Errorf("%w: %q is not a declared parameter", ErrParam, name)
		}
		seen[name], p.vals[name] = true, v
	}
	return p, nil
}

type checkOpts struct {
	cfg        check.Config[struct{}] // limits only; Invariants unused
	invariants []string               // selected names, in registration order
	params     Params
}

type checkEntry struct {
	name, desc string
	params     []Param
	invariants []string
	run        func(context.Context, checkOpts) (checkReport, error)
}

type solveOpts struct {
	cfg      optimize.Config
	strategy string // strategyAuto, strategyExhaustive, or strategyBnB
	params   Params
}

type solveEntry struct {
	name, desc string
	params     []Param
	vars       int // with default parameters
	sense      optimize.Sense
	bnb        bool // the default problem has Prune or Bound
	run        func(context.Context, solveOpts) (solveReport, error)
}

// errBnBUnavailable is returned when bnb is requested for a problem with no
// Prune or Bound.
var errBnBUnavailable = errors.New("defines no Prune or Bound, so bnb is unavailable")

// usageError marks an error caused by what the user asked for: a parameter
// value the build function rejects, or a strategy the problem cannot use.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// buildPanic is a panic recovered from a build function. The runner reports
// it as a model error: it comes from model code, not from the runner or the
// user's arguments.
type buildPanic struct{ value any }

func (e *buildPanic) Error() string { return fmt.Sprintf("build panicked: %v", e.value) }

// callBuild runs build, returning a panic as a *buildPanic.
func callBuild[T any](build func(Params) (T, error), p Params) (v T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &buildPanic{r}
		}
	}()
	return build(p)
}

// buildErr wraps an error from build for the runner: a panic stays a model
// error; anything else is a usage error.
func buildErr(kind, name string, err error) error {
	err = fmt.Errorf("%s %q: %w", kind, name, err)
	var bp *buildPanic
	if errors.As(err, &bp) {
		return err
	}
	return usageError{err}
}

// AddCheck registers model m under name with its invariants. Invariant names
// must be non-empty and unique, since --invariant selects them by name.
func AddCheck[S, A any](r *Registry, name, desc string, m core.Model[S, A], invs []check.Invariant[S]) error {
	if m == nil {
		return fmt.Errorf("%w: model %q is nil", ErrRegistration, name)
	}
	return AddCheckFunc(r, name, desc, nil, invs, func(Params) (core.Model[S, A], error) { return m, nil })
}

// AddCheckFunc registers a model built by build from the declared
// parameters. build runs once per check, and once at registration with the
// defaults, which must succeed. An error from build is reported to the user
// as a usage error; a panic in build, as a model error.
func AddCheckFunc[S, A any](r *Registry, name, desc string, decl []Param, invs []check.Invariant[S],
	build func(Params) (core.Model[S, A], error)) error {
	if err := validate(name, decl, r.checkNames()); err != nil {
		return err
	}
	if build == nil {
		return fmt.Errorf("%w: model %q: build is nil", ErrRegistration, name)
	}
	invs = append([]check.Invariant[S](nil), invs...)
	names := make([]string, len(invs))
	for i, inv := range invs {
		if inv.Name == "" || inv.Holds == nil {
			return fmt.Errorf("%w: model %q: invariant %d needs a name and Holds", ErrRegistration, name, i)
		}
		if contains(names[:i], inv.Name) {
			return fmt.Errorf("%w: model %q: duplicate invariant %q", ErrRegistration, name, inv.Name)
		}
		names[i] = inv.Name
	}
	decl = append([]Param(nil), decl...)
	def, _ := params(decl, nil)
	if m, err := callBuild(build, def); err != nil || m == nil {
		return fmt.Errorf("%w: model %q: default parameters: build returned %v, %v", ErrRegistration, name, m, err)
	}
	run := func(ctx context.Context, o checkOpts) (checkReport, error) {
		m, err := callBuild(build, o.params)
		if err == nil && m == nil {
			err = errors.New("build returned a nil model")
		}
		if err != nil {
			return checkReport{}, buildErr("model", name, err)
		}
		cfg := check.Config[S]{
			MaxDepth: o.cfg.MaxDepth, MaxStates: o.cfg.MaxStates, MaxHeapBytes: o.cfg.MaxHeapBytes,
			CheckInterval: o.cfg.CheckInterval, DetectMutation: o.cfg.DetectMutation,
		}
		for _, inv := range invs {
			if contains(o.invariants, inv.Name) {
				cfg.Invariants = append(cfg.Invariants, inv)
			}
		}
		res, err := check.Run(ctx, m, cfg)
		if err != nil {
			return checkReport{}, err
		}
		return newCheckReport(name, res), nil
	}
	r.checks = append(r.checks, &checkEntry{name: name, desc: desc, params: decl, invariants: names, run: run})
	return nil
}

// AddSolve registers optimization problem p under name. Variable names must
// be non-empty and unique, since reports identify values by name; the rest
// of the problem is validated by optimize.Solve when it runs.
func AddSolve[V any](r *Registry, name, desc string, p optimize.Problem[V]) error {
	return AddSolveFunc(r, name, desc, nil, func(Params) (optimize.Problem[V], error) { return p, nil })
}

// AddSolveFunc registers a problem built by build from the declared
// parameters, under the same rules as AddCheckFunc.
func AddSolveFunc[V any](r *Registry, name, desc string, decl []Param, build func(Params) (optimize.Problem[V], error)) error {
	if err := validate(name, decl, r.solveNames()); err != nil {
		return err
	}
	if build == nil {
		return fmt.Errorf("%w: problem %q: build is nil", ErrRegistration, name)
	}
	decl = append([]Param(nil), decl...)
	def, _ := params(decl, nil)
	p, err := callBuild(build, def)
	if err == nil {
		err = varNames(p)
	}
	if err != nil {
		return fmt.Errorf("%w: problem %q: default parameters: %v", ErrRegistration, name, err)
	}
	run := func(ctx context.Context, o solveOpts) (solveReport, error) {
		q, err := callBuild(build, o.params)
		if err == nil {
			err = varNames(q)
		}
		if err != nil {
			return solveReport{}, buildErr("problem", name, err)
		}
		switch hasBnB := q.Prune != nil || q.Bound != nil; {
		case o.strategy == strategyBnB && !hasBnB:
			return solveReport{}, usageError{fmt.Errorf("problem %q %w", name, errBnBUnavailable)}
		case o.strategy == strategyExhaustive:
			q.Prune, q.Bound = nil, nil
		}
		res, err := optimize.Solve(ctx, q, o.cfg)
		if err != nil {
			return solveReport{}, err
		}
		return newSolveReport(name, q, res), nil
	}
	r.solves = append(r.solves, &solveEntry{name: name, desc: desc, params: decl, vars: len(p.Vars), sense: p.Sense,
		bnb: p.Prune != nil || p.Bound != nil, run: run})
	return nil
}

func varNames[V any](p optimize.Problem[V]) error {
	for i, v := range p.Vars {
		if v.Name == "" {
			return fmt.Errorf("variable %d has no name", i)
		}
		for _, w := range p.Vars[:i] {
			if w.Name == v.Name {
				return fmt.Errorf("duplicate variable name %q", v.Name)
			}
		}
	}
	return nil
}

func validate(name string, decl []Param, taken []string) error {
	if err := validName(name); err != nil {
		return err
	}
	if contains(taken, name) {
		return fmt.Errorf("%w: duplicate name %q", ErrRegistration, name)
	}
	for i, d := range decl {
		if err := validName(d.Name); err != nil || strings.Contains(d.Name, "=") {
			return fmt.Errorf("%w: %q: parameter %d has an invalid name %q", ErrRegistration, name, i, d.Name)
		}
		for _, e := range decl[:i] {
			if e.Name == d.Name {
				return fmt.Errorf("%w: %q: duplicate parameter %q", ErrRegistration, name, d.Name)
			}
		}
	}
	return nil
}

func validName(name string) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsFunc(name, func(r rune) bool { return r <= ' ' }) {
		return fmt.Errorf("%w: name %q must be non-empty, not start with '-', and contain no spaces", ErrRegistration, name)
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (r *Registry) checkNames() (ns []string) {
	for _, e := range r.checks {
		ns = append(ns, e.name)
	}
	return ns
}

func (r *Registry) solveNames() (ns []string) {
	for _, e := range r.solves {
		ns = append(ns, e.name)
	}
	return ns
}

func (r *Registry) check(name string) *checkEntry {
	for _, e := range r.checks {
		if e.name == name {
			return e
		}
	}
	return nil
}

func (r *Registry) solve(name string) *solveEntry {
	for _, e := range r.solves {
		if e.name == name {
			return e
		}
	}
	return nil
}
