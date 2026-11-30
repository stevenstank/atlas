package cli_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/cli"
	"github.com/stevenstank/atlas/core"
	"github.com/stevenstank/atlas/optimize"
)

// paramRegistry has a model and a problem built from parameters.
func paramRegistry(t *testing.T) *cli.Registry {
	t.Helper()
	r := cli.NewRegistry()
	decl := []cli.Param{
		{Name: "max", Default: "2", Usage: "count up to max, 0 to 50"},
		{Name: "bad", Default: "5", Usage: "the invariant fails at bad"},
		{Name: "panic", Default: "false"},
		{Name: "mode", Default: "plain"},
	}
	build := func(p cli.Params) (core.Model[int, string], error) {
		max, e1 := p.IntIn("max", 0, 50)
		pan, e2 := p.Bool("panic")
		_, e3 := p.Choice("mode", "plain", "fancy")
		if err := errors.Join(e1, e2, e3); err != nil {
			return nil, err
		}
		c := counter{Max: max}
		if pan {
			c.Panic = 1
		}
		return c, nil
	}
	// Invariants are fixed at registration. "bad" is declared but unused by
	// build, to check that every declared parameter is listed and reported.
	invs := []check.Invariant[int]{{Name: "Below5", Holds: below(5)}}
	probDecl := []cli.Param{{Name: "n", Default: "3"}, {Name: "prune", Default: "false"}}
	prob := func(p cli.Params) (optimize.Problem[bool], error) {
		n, e1 := p.IntIn("n", 1, 20)
		pr, e2 := p.Bool("prune")
		if err := errors.Join(e1, e2); err != nil {
			return optimize.Problem[bool]{}, err
		}
		q := optimize.Problem[bool]{Vars: bools(n), Sense: optimize.Maximize,
			Feasible: func(a []bool) bool { return count(a) <= 2 }, Objective: count}
		if pr {
			q.Prune = func(a []bool) bool { return count(a) > 2 }
		}
		return q, nil
	}
	for _, err := range []error{
		cli.AddCheckFunc(r, "count", "parameterized counter", decl, invs, build),
		cli.AddSolveFunc(r, "pick", "parameterized pick", probDecl, prob),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func TestParams(t *testing.T) {
	r := paramRegistry(t)
	cases := []struct {
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{[]string{"check", "count"}, cli.ExitSuccess, "Exhausted", ""},
		{[]string{"check", "count", "--param", "max=9"}, cli.ExitNegative, `"Below5" is violated; counterexample has 5 steps`, ""},
		{[]string{"check", "count", "--param", "max=9", "--param", "mode=fancy"}, cli.ExitNegative, "Violation", ""},
		{[]string{"check", "count", "--param", "panic=true", "--param", "max=9"}, cli.ExitModelError, "ModelError", ""},
		{[]string{"check", "count", "--param", "max=51"}, cli.ExitUsage, "", `model "count": invalid parameter: max=51 is out of range [0, 50]`},
		{[]string{"check", "count", "--param", "max=x"}, cli.ExitUsage, "", `max="x" is not an integer`},
		{[]string{"check", "count", "--param", "panic=maybe"}, cli.ExitUsage, "", `panic="maybe" is not a boolean`},
		{[]string{"check", "count", "--param", "mode=odd"}, cli.ExitUsage, "", `mode="odd" must be one of plain, fancy`},
		{[]string{"check", "count", "--param", "nope=1"}, cli.ExitUsage, "", `"nope" is not a declared parameter`},
		{[]string{"check", "count", "--param", "max"}, cli.ExitUsage, "", `"max" is not name=value`},
		{[]string{"check", "count", "--param", "max=1", "--param", "max=2"}, cli.ExitUsage, "", `"max" is set more than once`},
		{[]string{"solve", "pick"}, cli.ExitSuccess, "strategy exhaustive", ""},
		{[]string{"solve", "pick", "--param", "n=5", "--param", "prune=true"}, cli.ExitSuccess, "strategy bnb", ""},
		{[]string{"solve", "pick", "--strategy", "bnb"}, cli.ExitUsage, "", `problem "pick" defines no Prune or Bound, so bnb is unavailable`},
		{[]string{"solve", "pick", "--strategy", "bnb", "--param", "prune=true"}, cli.ExitSuccess, "Optimal", ""},
		{[]string{"solve", "pick", "--param", "n=0"}, cli.ExitUsage, "", `problem "pick": invalid parameter: n=0 is out of range [1, 20]`},
		{[]string{"solve", "maxtwo", "--param", "n=1"}, cli.ExitUsage, "", "not a declared parameter"},
	}
	if err := cli.AddSolve(r, "maxtwo", "", optimize.Problem[bool]{Vars: bools(1), Sense: optimize.Maximize, Objective: count}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			code, out, errs := run(context.Background(), r, tc.args...)
			if code != tc.code || !strings.Contains(out, tc.stdout) || !strings.Contains(errs, tc.stderr) ||
				(tc.stdout == "" && out != "") || (tc.stderr == "" && errs != "") {
				t.Errorf("code %d (want %d)\nstdout %q\nstderr %q", code, tc.code, out, errs)
			}
		})
	}
}

func TestParamsInReports(t *testing.T) {
	r := paramRegistry(t)
	_, out, _ := run(context.Background(), r, "check", "count", "--param", "max=4", "--format", "json")
	got := fmt.Sprint(decode(t, out)["params"])
	if want := "map[bad:5 max:4 mode:plain panic:false]"; got != want {
		t.Errorf("check params = %s, want %s", got, want)
	}
	_, out, _ = run(context.Background(), r, "solve", "pick", "--format", "json")
	if got := fmt.Sprint(decode(t, out)["params"]); got != "map[n:3 prune:false]" {
		t.Errorf("solve params = %s", got)
	}
	// A model without parameters reports an empty object, not null.
	_, out, _ = run(context.Background(), testRegistry(t), "check", "safe", "--format", "json")
	if p, ok := decode(t, out)["params"].(map[string]any); !ok || len(p) != 0 {
		t.Errorf("params = %v", p)
	}
	_, out, _ = run(context.Background(), r, "list", "--format", "json")
	m := decode(t, out)["models"].([]any)[0].(map[string]any)
	ps := m["params"].([]any)
	if len(ps) != 4 || fmt.Sprint(ps[0]) != "map[default:2 name:max usage:count up to max, 0 to 50]" {
		t.Errorf("list params = %v", ps)
	}
	_, out, _ = run(context.Background(), r, "list")
	if !strings.Contains(out, "params: max=2 bad=5 panic=false mode=plain") {
		t.Errorf("list text:\n%s", out)
	}
}

func TestParamRegistration(t *testing.T) {
	ok := func(cli.Params) (core.Model[int, string], error) { return counter{}, nil }
	okP := func(cli.Params) (optimize.Problem[bool], error) {
		return optimize.Problem[bool]{Vars: bools(1), Sense: optimize.Maximize, Objective: count}, nil
	}
	cases := []struct {
		name string
		add  func(*cli.Registry) error
	}{
		{"param without name", func(r *cli.Registry) error {
			return cli.AddCheckFunc(r, "m", "", []cli.Param{{Default: "1"}}, nil, ok)
		}},
		{"param name with =", func(r *cli.Registry) error {
			return cli.AddCheckFunc(r, "m", "", []cli.Param{{Name: "a=b"}}, nil, ok)
		}},
		{"param name with space", func(r *cli.Registry) error {
			return cli.AddSolveFunc(r, "p", "", []cli.Param{{Name: "a b"}}, okP)
		}},
		{"duplicate param", func(r *cli.Registry) error {
			return cli.AddCheckFunc(r, "m", "", []cli.Param{{Name: "a"}, {Name: "a"}}, nil, ok)
		}},
		{"default rejected", func(r *cli.Registry) error {
			return cli.AddCheckFunc(r, "m", "", []cli.Param{{Name: "a", Default: "x"}}, nil,
				func(p cli.Params) (core.Model[int, string], error) { _, err := p.Int("a"); return counter{}, err })
		}},
		{"build returns nil model", func(r *cli.Registry) error {
			return cli.AddCheckFunc(r, "m", "", nil, nil, func(cli.Params) (core.Model[int, string], error) { return nil, nil })
		}},
		{"undeclared parameter read", func(r *cli.Registry) error {
			return cli.AddSolveFunc(r, "p", "", nil, func(p cli.Params) (optimize.Problem[bool], error) {
				_, err := p.String("x")
				return optimize.Problem[bool]{}, err
			})
		}},
		{"duplicate variable names", func(r *cli.Registry) error {
			vs := []optimize.Var[bool]{{Name: "x", Domain: []bool{true}}, {Name: "x", Domain: []bool{true}}}
			return cli.AddSolve(r, "p", "", optimize.Problem[bool]{Vars: vs, Sense: optimize.Maximize, Objective: count})
		}},
		{"unnamed variable", func(r *cli.Registry) error {
			vs := []optimize.Var[bool]{{Domain: []bool{true}}}
			return cli.AddSolve(r, "p", "", optimize.Problem[bool]{Vars: vs, Sense: optimize.Maximize, Objective: count})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.add(cli.NewRegistry()); !errors.Is(err, cli.ErrRegistration) {
				t.Fatalf("err = %v, want ErrRegistration", err)
			}
		})
	}
}

// TestBuildErrorsAtRunTime: a build that fails or yields an invalid problem
// for non-default parameters is a usage error, not a model error.
func TestBuildErrorsAtRunTime(t *testing.T) {
	r := cli.NewRegistry()
	err := errors.Join(
		cli.AddSolveFunc(r, "dup", "", []cli.Param{{Name: "dup", Default: "false"}}, func(p cli.Params) (optimize.Problem[bool], error) {
			d, err := p.Bool("dup")
			vs := []optimize.Var[bool]{{Name: "x", Domain: []bool{true}}, {Name: "y", Domain: []bool{true}}}
			if d {
				vs[1].Name = "x"
			}
			return optimize.Problem[bool]{Vars: vs, Sense: optimize.Maximize, Objective: count}, err
		}),
		cli.AddCheckFunc(r, "nilm", "", []cli.Param{{Name: "nil", Default: "false"}}, nil, func(p cli.Params) (core.Model[int, string], error) {
			if n, _ := p.Bool("nil"); n {
				return nil, nil
			}
			return counter{}, nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errs := run(context.Background(), r, "solve", "dup", "--param", "dup=true")
	if code != cli.ExitUsage || !strings.Contains(errs, `problem "dup": duplicate variable name "x"`) {
		t.Errorf("code %d, stderr %q", code, errs)
	}
	code, _, errs = run(context.Background(), r, "check", "nilm", "--param", "nil=true")
	if code != cli.ExitUsage || !strings.Contains(errs, "nil model") {
		t.Errorf("code %d, stderr %q", code, errs)
	}
}

// TestBoundReport: the JSON bound comes from Result.BoundLimit and
// CompleteBelow, and is null for results that are not Bounded.
func TestBoundReport(t *testing.T) {
	r := testRegistry(t)
	invs := []check.Invariant[int]{{Name: "Below3", Holds: below(3)}, {Name: "Below5", Holds: below(5)}}
	lib, err := check.Run(context.Background(), counter{Max: 9}, check.Config[int]{Invariants: invs, MaxStates: check.Max(2)})
	if err != nil {
		t.Fatal(err)
	}
	wantBelow, _ := lib.CompleteBelow()
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--max-depth", "2"}, "map[complete_below:<nil> limit:2]"},
		{[]string{"--max-states", "2"}, fmt.Sprintf("map[complete_below:%d limit:2]", wantBelow)},
		{nil, "<nil>"},
	}
	for _, tc := range cases {
		_, out, _ := run(context.Background(), r, append([]string{"check", "unsafe", "--format", "json"}, tc.args...)...)
		if got := fmt.Sprint(decode(t, out)["bound"]); got != tc.want {
			t.Errorf("%v: bound = %s, want %s", tc.args, got, tc.want)
		}
	}
}

func TestProgramName(t *testing.T) {
	r := testRegistry(t)
	r.SetProgram("mytool")
	_, out, _ := run(context.Background(), r, "help")
	if !strings.Contains(out, "mytool check [flags] <model>") || strings.Contains(out, "{prog}") || strings.Contains(out, "atlas check") {
		t.Errorf("help:\n%s", out)
	}
	_, _, errs := run(context.Background(), r, "check", "nope")
	if !strings.HasPrefix(errs, "mytool check: unknown model") || !strings.Contains(errs, "Run 'mytool help check'") {
		t.Errorf("stderr %q", errs)
	}
	for _, cmd := range []string{"check", "solve", "list", "version", "help"} {
		if _, out, _ := run(context.Background(), r, "help", cmd); strings.Contains(out, "{prog}") || !strings.Contains(out, "mytool "+cmd) {
			t.Errorf("help %s:\n%s", cmd, out)
		}
	}
}

// TestBuildFailures: a nil or panicking build function is a registration
// error, never a panic across the package boundary; a panic at run time is a
// model error with no report on stdout.
func TestBuildFailures(t *testing.T) {
	r := cli.NewRegistry()
	reg := []error{
		cli.AddCheckFunc[int, string](r, "nilc", "", nil, nil, nil),
		cli.AddSolveFunc[bool](r, "nils", "", nil, nil),
		cli.AddCheckFunc(r, "panicc", "", nil, nil, func(cli.Params) (core.Model[int, string], error) { panic("no") }),
		cli.AddSolveFunc(r, "panics", "", nil, func(cli.Params) (optimize.Problem[bool], error) { panic("no") }),
	}
	for i, err := range reg {
		if !errors.Is(err, cli.ErrRegistration) {
			t.Errorf("registration %d: err = %v, want ErrRegistration", i, err)
		}
	}

	decl := []cli.Param{{Name: "boom", Default: "false"}}
	boom := func(p cli.Params) bool { b, _ := p.Bool("boom"); return b }
	err := errors.Join(
		cli.AddCheckFunc(r, "c", "", decl, nil, func(p cli.Params) (core.Model[int, string], error) {
			if boom(p) {
				panic("build exploded")
			}
			return counter{}, nil
		}),
		cli.AddSolveFunc(r, "s", "", decl, func(p cli.Params) (optimize.Problem[bool], error) {
			if boom(p) {
				panic("build exploded")
			}
			return optimize.Problem[bool]{Vars: bools(1), Sense: optimize.Maximize, Objective: count}, nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"check", "c"}, {"solve", "s"}} {
		code, out, errs := run(context.Background(), r, append(args, "--param", "boom=true", "--format", "json")...)
		if code != cli.ExitModelError || out != "" || !strings.Contains(errs, "build panicked: build exploded") || strings.Contains(errs, "internal error") {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, out, errs)
		}
	}
}
