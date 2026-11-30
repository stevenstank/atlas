package check_test

import (
	"context"
	"testing"

	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/core"
	"github.com/stevenstank/atlas/models"
)

// The engine holds the guard of the current Next call and tells callbacks
// apart by a generation each one captures (D-001). These tests cover the
// lifetimes that design adds: callbacks outliving the run, callbacks from
// another run, and a run nested inside a Next call.

// cleanOrigin is the result of an unhooked Origin run.
func cleanOrigin(t *testing.T) check.Result[models.Cell, string] {
	t.Helper()
	res := run(t, context.Background(), core.Model[models.Cell, string](models.Origin), cellCfg{})
	if res.Status != check.Exhausted {
		t.Fatalf("clean run: %v", res.Status)
	}
	return res
}

func sameRun(t *testing.T, got, want check.Result[models.Cell, string]) {
	t.Helper()
	if got.Status != want.Status || got.Err != nil {
		t.Errorf("got %v %v, want %v", got.Status, got.Err, want.Status)
	}
	got.Stats.WallTime, want.Stats.WallTime = 0, 0
	if got.Stats != want.Stats {
		t.Errorf("stats\n got %+v\nwant %+v", got.Stats, want.Stats)
	}
}

// Every callback, including the last Next call's (whose generation is still
// the engine's current one), is refused once the run has returned, without
// panicking, and the run's own result is untouched. Each callback is probed
// on a fresh run: the first refused call ends its engine, which would hide
// whether a later one is refused on its own.
func TestRegression_CallbacksUsedAfterRunReturns(t *testing.T) {
	want := cleanOrigin(t)
	retain := func() (func(models.Cell) bool, []func(string, models.Cell) bool) {
		var initEmit func(models.Cell) bool
		var nextEmits []func(string, models.Cell) bool
		m := hooked[models.Cell, string]{Model: models.Origin,
			init: func(emit func(models.Cell) bool) { initEmit = emit; models.Origin.Init(emit) },
			next: func(s models.Cell, emit func(string, models.Cell) bool) {
				nextEmits = append(nextEmits, emit)
				models.Origin.Next(s, emit)
			}}
		sameRun(t, run(t, context.Background(), core.Model[models.Cell, string](m), cellCfg{}), want)
		if len(nextEmits) != 9 {
			t.Fatalf("%d Next calls, want 9", len(nextEmits))
		}
		return initEmit, nextEmits
	}
	for _, i := range []int{8, 0, 4} { // the last call's callback first
		_, next := retain()
		for range 2 {
			if next[i]("late", models.Cell{X: 5}) {
				t.Errorf("Next callback %d returned true after Run", i)
			}
		}
	}
	if initEmit, _ := retain(); initEmit(models.Cell{X: 5}) {
		t.Error("retained Init callback returned true after Run")
	}
}

// A callback retained from one run and called during another belongs to the
// first run's engine: it is refused there and does not affect the second
// run, whichever of the first run's calls it came from.
func TestRegression_CallbackFromAnotherRun(t *testing.T) {
	var first []func(string, models.Cell) bool
	collect := hooked[models.Cell, string]{Model: models.Origin, next: func(s models.Cell, emit func(string, models.Cell) bool) {
		first = append(first, emit)
		models.Origin.Next(s, emit)
	}}
	run(t, context.Background(), core.Model[models.Cell, string](collect), cellCfg{})
	want := cleanOrigin(t)
	for _, i := range []int{0, len(first) - 1} {
		foreign := first[i]
		var rets []bool
		m := hooked[models.Cell, string]{Model: models.Origin, next: func(s models.Cell, emit func(string, models.Cell) bool) {
			rets = append(rets, foreign("foreign", models.Cell{X: 7}))
			models.Origin.Next(s, emit)
			rets = append(rets, foreign("foreign", models.Cell{Y: 7}))
		}}
		sameRun(t, run(t, context.Background(), core.Model[models.Cell, string](m), cellCfg{}), want)
		for j, ok := range rets {
			if ok {
				t.Errorf("callback %d of the first run: call %d returned true", i, j)
			}
		}
	}
}

// A run started inside a Next call has its own engine: its Next calls do not
// disturb the outer call's guard, generation, or ordinals, and the outer
// callback stays valid after the inner run returns.
func TestRegression_RunNestedInsideNext(t *testing.T) {
	inner := 0
	m := hooked[models.Cell, string]{Model: models.Origin, next: func(s models.Cell, emit func(string, models.Cell) bool) {
		if s.X < 2 && !emit("IncX", models.Cell{X: s.X + 1, Y: s.Y}) {
			return
		}
		res, err := check.Run(context.Background(), core.Model[models.Cell, string](models.Origin), cellCfg{})
		if err != nil || res.Status != check.Exhausted {
			t.Errorf("inner run: %v %v", res.Status, err)
		}
		inner++
		if s.Y < 2 {
			emit("IncY", models.Cell{X: s.X, Y: s.Y + 1})
		}
	}}
	want := cleanOrigin(t)
	res := run(t, context.Background(), core.Model[models.Cell, string](m), cellCfg{})
	sameRun(t, res, want)
	if inner != 9 {
		t.Errorf("%d inner runs, want 9", inner)
	}
	// The trace replays Next, so ordinals must match the clean run's.
	target := models.Cell{X: 2, Y: 1}
	inv := []check.Invariant[models.Cell]{{Name: "NotTarget", Holds: func(c models.Cell) bool { return c != target }}}
	got := run(t, context.Background(), core.Model[models.Cell, string](m), cellCfg{Invariants: inv})
	ref := run(t, context.Background(), core.Model[models.Cell, string](models.Origin), cellCfg{Invariants: inv})
	if got.Status != check.Violation || ref.Status != check.Violation {
		t.Fatalf("got %v %v, want Violation (reference %v)", got.Status, got.Err, ref.Status)
	}
	if g, r := got.Violation.Trace.String(), ref.Violation.Trace.String(); g != r {
		t.Errorf("trace\n%s\nwant\n%s", g, r)
	}
}

// line is an allocation-free model: 0 → 1 → ... → n.
type line struct{ n uint32 }

func (l line) Init(emit func(uint32) bool) { emit(0) }
func (l line) Next(s uint32, emit func(struct{}, uint32) bool) {
	if s < l.n {
		emit(struct{}{}, s+1)
	}
}
func (line) AppendKey(buf []byte, s uint32) []byte {
	return append(buf, byte(s), byte(s>>8), byte(s>>16), byte(s>>24))
}

// The engine allocates at most one object per expanded state (the emit
// callback); the guard of a Next call is not allocated. Measured as the
// difference between two run sizes, so fixed costs cancel; store and queue
// growth add a few allocations per doubling.
func TestExpansionAllocatesOnlyTheCallback(t *testing.T) {
	allocs := func(n uint32) float64 {
		return testing.AllocsPerRun(5, func() {
			res, err := check.Run(context.Background(), core.Model[uint32, struct{}](line{n}), check.Config[uint32]{})
			if err != nil || res.Status != check.Exhausted || res.Stats.Expanded != int64(n)+1 {
				t.Fatalf("line %d: %v %v %+v", n, res.Status, err, res.Stats)
			}
		})
	}
	const small, large = 4000, 8000
	if per := (allocs(large) - allocs(small)) / (large - small); per > 1.05 {
		t.Errorf("%.3f allocations per expanded state, want at most 1", per)
	}
}
