package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stevenstank/atlas/cli"
)

// TestBuiltins runs every built-in model and problem and checks its outcome.
func TestBuiltins(t *testing.T) {
	r, err := registry()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		args []string
		code int
		head string
	}{
		{[]string{"check", "jugs"}, cli.ExitNegative, `Violation: invariant "NotFour" is violated; counterexample has 6 steps`},
		{[]string{"check", "register"}, cli.ExitSuccess, "Exhausted"},
		{[]string{"check", "register-noinval"}, cli.ExitNegative, `Violation: invariant "NoStaleRead"`},
		{[]string{"check", "abp"}, cli.ExitSuccess, "Exhausted"},
		{[]string{"check", "abp-ignoreackbit"}, cli.ExitNegative, `Violation: invariant "AckedDelivered"`},
		{[]string{"check", "taskqueue"}, cli.ExitSuccess, "Exhausted"},
		{[]string{"check", "taskqueue-ackondelivery"}, cli.ExitNegative, `Violation: invariant "NoLostTask"`},
		{[]string{"solve", "knapsack"}, cli.ExitSuccess, "Optimal"},
		{[]string{"solve", "knapsack", "--strategy", "exhaustive"}, cli.ExitSuccess, "Optimal"},
		{[]string{"solve", "knapsack-overfull"}, cli.ExitNegative, "Infeasible"},
		// parameters
		{[]string{"check", "register", "--param", "clients=2", "--param", "ops=3"}, cli.ExitSuccess, "Exhausted"},
		{[]string{"check", "register", "--param", "noinvalidate=true"}, cli.ExitNegative, `Violation: invariant "NoStaleRead"`},
		{[]string{"check", "abp", "--param", "msgs=2", "--param", "cap=1"}, cli.ExitSuccess, "Exhausted"},
		{[]string{"check", "abp", "--param", "ignoreackbit=true"}, cli.ExitNegative, `Violation: invariant "AckedDelivered"`},
		{[]string{"check", "taskqueue", "--param", "bug=ackondelivery"}, cli.ExitNegative, `Violation: invariant "NoLostTask"`},
		{[]string{"check", "taskqueue", "--param", "bug=nonidempotent"}, cli.ExitNegative, `Violation: invariant "AtMostOnce"`},
		{[]string{"check", "taskqueue", "--param", "crashes=0"}, cli.ExitSuccess, "Exhausted"},
		{[]string{"check", "grid"}, cli.ExitSuccess, "Exhausted: verified: no reachable state violates any invariant\nstates 64,"},
		{[]string{"check", "grid", "--param", "d=2", "--param", "k=3"}, cli.ExitSuccess, "Exhausted: verified: no reachable state violates any invariant\nstates 9,"},
		{[]string{"check", "grid", "--param", "d=12", "--param", "k=10", "--max-states", "1000"}, cli.ExitInconclusive, "Bounded: NOT VERIFIED (StateLimit)"},
		{[]string{"solve", "knapsack", "--param", "capacity=10"}, cli.ExitSuccess, "Optimal"},
		{[]string{"solve", "knapsack", "--param", "capacity=0"}, cli.ExitSuccess, "Optimal: proven: the objective is optimal (maximize) over the declared domains\nobjective 0"},
	}
	for _, tc := range cases {
		var out, errb bytes.Buffer
		code := cli.Run(context.Background(), r, tc.args, &out, &errb)
		if code != tc.code || !strings.HasPrefix(out.String(), tc.head) || errb.Len() != 0 {
			t.Errorf("%v: code %d, stdout %q, stderr %q", tc.args, code, out.String(), errb.String())
		}
	}
}

// TestKnapsackStrategiesAgree: branch-and-bound returns exhaustive search's
// result, assignment included, and its cuts survive VerifyPruning.
func TestKnapsackStrategiesAgree(t *testing.T) {
	r, err := registry()
	if err != nil {
		t.Fatal(err)
	}
	result := func(args ...string) string {
		var out bytes.Buffer
		if code := cli.Run(context.Background(), r, args, &out, &bytes.Buffer{}); code != cli.ExitSuccess {
			t.Fatalf("%v: exit %d", args, code)
		}
		lines := strings.Split(out.String(), "\n")
		return strings.Join(lines[:len(lines)-2], "\n") // drop the statistics line
	}
	exh := result("solve", "knapsack", "--strategy", "exhaustive")
	if bnb := result("solve", "knapsack", "--strategy", "bnb", "--verify-pruning"); bnb != exh {
		t.Errorf("bnb:\n%s\nexhaustive:\n%s", bnb, exh)
	}
	if !strings.Contains(exh, "objective 60") {
		t.Errorf("exhaustive:\n%s", exh)
	}
}

// TestBuiltinParamErrors: out-of-range or malformed values are usage errors,
// never model panics.
func TestBuiltinParamErrors(t *testing.T) {
	r, err := registry()
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"check", "register", "--param", "clients=1"},
		{"check", "register", "--param", "ops=6"},
		{"check", "register", "--param", "noinvalidate=sometimes"},
		{"check", "abp", "--param", "msgs=0"},
		{"check", "abp", "--param", "cap=5"},
		{"check", "taskqueue", "--param", "tasks=9"},
		{"check", "taskqueue", "--param", "workers=0"},
		{"check", "taskqueue", "--param", "crashes=10"},
		{"check", "taskqueue", "--param", "bug=other"},
		{"check", "grid", "--param", "k=257"},
		{"check", "grid", "--param", "d=0"},
		{"check", "jugs", "--param", "x=1"},
		{"solve", "knapsack", "--param", "capacity=-1"},
	} {
		var out, errb bytes.Buffer
		if code := cli.Run(context.Background(), r, args, &out, &errb); code != cli.ExitUsage || out.Len() != 0 || !strings.Contains(errb.String(), "invalid parameter") {
			t.Errorf("%v: code %d, stdout %q, stderr %q", args, code, out.String(), errb.String())
		}
	}
}
