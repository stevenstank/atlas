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
