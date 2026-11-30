package optimize_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stevenstank/atlas/optimize"
)

// benchInstance is a deterministic 0/1 knapsack: weights and values in
// 1..100, capacity half the total weight.
type benchInstance struct {
	w, v []int64
	cap  int64
}

func newBenchInstance(n int) benchInstance {
	r := rand.New(rand.NewPCG(uint64(n), 0x9e3779b97f4a7c15))
	in := benchInstance{w: make([]int64, n), v: make([]int64, n)}
	var tw int64
	for i := range n {
		in.w[i], in.v[i] = 1+r.Int64N(100), 1+r.Int64N(100)
		tw += in.w[i]
	}
	in.cap = tw / 2
	return in
}

// dp is the independent oracle: the optimal value by dynamic programming.
func (in benchInstance) dp() int64 {
	best := make([]int64, in.cap+1)
	for i := range in.w {
		for c := in.cap; c >= in.w[i]; c-- {
			best[c] = max(best[c], best[c-in.w[i]]+in.v[i])
		}
	}
	return best[in.cap]
}

func benchSum(a []bool, x []int64) (s int64) {
	for i, in := range a {
		if in {
			s += x[i]
		}
	}
	return s
}

// problem is the knapsack; bb adds the valid Prune and Bound of items.
func (in benchInstance) problem(bb bool) optimize.Problem[bool] {
	vars := make([]optimize.Var[bool], len(in.w))
	for i := range vars {
		vars[i] = optimize.Var[bool]{Name: fmt.Sprint("x", i), Domain: []bool{false, true}}
	}
	p := optimize.Problem[bool]{
		Vars:      vars,
		Sense:     optimize.Maximize,
		Feasible:  func(a []bool) bool { return benchSum(a, in.w) <= in.cap },
		Objective: func(a []bool) int64 { return benchSum(a, in.v) },
	}
	if bb {
		p.Prune = func(a []bool) bool { return benchSum(a, in.w) > in.cap }
		p.Bound = func(a []bool) int64 {
			b := benchSum(a, in.v)
			for _, v := range in.v[len(a):] {
				b += v
			}
			return b
		}
	}
	return p
}

// nullProblem has n binary variables, no Feasible, and an O(1) Objective,
// so it measures Solve's own cost per evaluation.
func nullProblem(n int) optimize.Problem[bool] {
	vars := make([]optimize.Var[bool], n)
	for i := range vars {
		vars[i] = optimize.Var[bool]{Domain: []bool{false, true}}
	}
	return optimize.Problem[bool]{Vars: vars, Sense: optimize.Minimize,
		Objective: func(a []bool) int64 {
			if a[0] {
				return 1
			}
			return 0
		}}
}

func benchSolve(b *testing.B, p optimize.Problem[bool]) optimize.Result[bool] {
	res, err := optimize.Solve(context.Background(), p, optimize.Config{})
	if err != nil {
		b.Fatal(err)
	}
	return res
}

// benchRun times Solve on p, checks every result, and reports the (fixed)
// evaluation and node counts and the time per step.
func benchRun(b *testing.B, p optimize.Problem[bool], check func(optimize.Result[bool]) error) {
	b.ReportAllocs()
	var st optimize.Stats
	for b.Loop() {
		res := benchSolve(b, p)
		if err := check(res); err != nil {
			b.Fatal(err)
		}
		st = res.Stats
	}
	ns := float64(b.Elapsed().Nanoseconds()) / float64(b.N)
	b.ReportMetric(float64(st.Evaluations), "evals/op")
	b.ReportMetric(float64(st.Nodes), "nodes/op")
	b.ReportMetric(ns/float64(st.Evaluations+st.Nodes), "ns/step")
}

// BenchmarkSolve measures exhaustive search and branch-and-bound on
// knapsack, and Solve's own overhead on nullProblem. Every iteration is
// checked: the value against dp, the assignment against exhaustive search
// (branch-and-bound must return the same one), and the statistics against
// a run made before timing. Exhaustive and branch-and-bound do different
// work and are not compared with each other.
func BenchmarkSolve(b *testing.B) {
	for _, n := range []int{16, 20, 24} {
		in := newBenchInstance(n)
		want := in.dp()
		ref := benchSolve(b, in.problem(false))
		if ref.Status != optimize.Optimal || ref.Value != want {
			b.Fatalf("n=%d: exhaustive %v value %d, dp %d", n, ref.Status, ref.Value, want)
		}
		refBB := benchSolve(b, in.problem(true)).Stats
		same := func(stats optimize.Stats) func(optimize.Result[bool]) error {
			return func(r optimize.Result[bool]) error {
				if r.Status != optimize.Optimal || r.Value != want || !slices.Equal(r.Assignment, ref.Assignment) || r.Stats != stats {
					return fmt.Errorf("wrong result: %v %d %v %+v", r.Status, r.Value, r.Assignment, r.Stats)
				}
				return nil
			}
		}
		b.Run(fmt.Sprintf("knapsack/exhaustive/n=%d", n), func(b *testing.B) { benchRun(b, in.problem(false), same(ref.Stats)) })
		b.Run(fmt.Sprintf("knapsack/bb/n=%d", n), func(b *testing.B) { benchRun(b, in.problem(true), same(refBB)) })
	}
	for _, n := range []int{16, 20, 24} {
		evals := int64(1) << n
		b.Run(fmt.Sprintf("null/n=%d", n), func(b *testing.B) {
			benchRun(b, nullProblem(n), func(r optimize.Result[bool]) error {
				if r.Status != optimize.Optimal || r.Value != 0 || r.Stats.Evaluations != evals || r.Stats.Feasible != evals {
					return fmt.Errorf("wrong result: %v %d %+v", r.Status, r.Value, r.Stats)
				}
				return nil
			})
		})
	}
}
