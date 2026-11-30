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
// The atlas command (cmd/atlas) is such a program with built-in examples.
package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/core"
	"github.com/stevenstank/atlas/optimize"
)

// ErrRegistration is wrapped by every error returned by AddCheck and AddSolve.
var ErrRegistration = errors.New("cli: invalid registration")

// Registry holds the models and problems a runner can execute. Names are
// unique within each kind. The zero value is not usable; call NewRegistry.
type Registry struct {
	checks []*checkEntry
	solves []*solveEntry
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{} }

type checkOpts struct {
	cfg        check.Config[struct{}] // limits only; Invariants unused
	invariants []string               // selected names, in registration order
}

type checkEntry struct {
	name, desc string
	invariants []string
	run        func(context.Context, checkOpts) (checkReport, error)
}

type solveOpts struct {
	cfg      optimize.Config
	strategy string // strategyExhaustive or strategyBnB
}

type solveEntry struct {
	name, desc string
	vars       int
	sense      optimize.Sense
	bnb        bool // the problem has Prune or Bound
	run        func(context.Context, solveOpts) (solveReport, error)
}

// AddCheck registers model m under name with its invariants. Invariant names
// must be non-empty and unique, since --invariant selects them by name.
func AddCheck[S, A any](r *Registry, name, desc string, m core.Model[S, A], invs []check.Invariant[S]) error {
	if err := validName(name); err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("%w: model %q is nil", ErrRegistration, name)
	}
	for _, e := range r.checks {
		if e.name == name {
			return fmt.Errorf("%w: duplicate model %q", ErrRegistration, name)
		}
	}
	invs = append([]check.Invariant[S](nil), invs...)
	names := make([]string, len(invs))
	for i, inv := range invs {
		if inv.Name == "" || inv.Holds == nil {
			return fmt.Errorf("%w: model %q: invariant %d needs a name and Holds", ErrRegistration, name, i)
		}
		for _, n := range names[:i] {
			if n == inv.Name {
				return fmt.Errorf("%w: model %q: duplicate invariant %q", ErrRegistration, name, n)
			}
		}
		names[i] = inv.Name
	}
	run := func(ctx context.Context, o checkOpts) (checkReport, error) {
		cfg := check.Config[S]{
			MaxDepth: o.cfg.MaxDepth, MaxStates: o.cfg.MaxStates, MaxHeapBytes: o.cfg.MaxHeapBytes,
			CheckInterval: o.cfg.CheckInterval, DetectMutation: o.cfg.DetectMutation,
		}
		for _, inv := range invs {
			for _, sel := range o.invariants {
				if inv.Name == sel {
					cfg.Invariants = append(cfg.Invariants, inv)
				}
			}
		}
		res, err := check.Run(ctx, m, cfg)
		if err != nil {
			return checkReport{}, err
		}
		return newCheckReport(name, res), nil
	}
	r.checks = append(r.checks, &checkEntry{name: name, desc: desc, invariants: names, run: run})
	return nil
}

// AddSolve registers optimization problem p under name. The problem itself is
// validated by optimize.Solve when it runs.
func AddSolve[V any](r *Registry, name, desc string, p optimize.Problem[V]) error {
	if err := validName(name); err != nil {
		return err
	}
	for _, e := range r.solves {
		if e.name == name {
			return fmt.Errorf("%w: duplicate problem %q", ErrRegistration, name)
		}
	}
	run := func(ctx context.Context, o solveOpts) (solveReport, error) {
		q := p
		if o.strategy == strategyExhaustive {
			q.Prune, q.Bound = nil, nil
		}
		res, err := optimize.Solve(ctx, q, o.cfg)
		if err != nil {
			return solveReport{}, err
		}
		return newSolveReport(name, q, res), nil
	}
	r.solves = append(r.solves, &solveEntry{name: name, desc: desc, vars: len(p.Vars), sense: p.Sense,
		bnb: p.Prune != nil || p.Bound != nil, run: run})
	return nil
}

func validName(name string) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsFunc(name, func(r rune) bool { return r <= ' ' }) {
		return fmt.Errorf("%w: name %q must be non-empty, not start with '-', and contain no spaces", ErrRegistration, name)
	}
	return nil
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
