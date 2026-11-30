// Command atlas runs the Atlas command-line interface with built-in example
// models and problems. Run "atlas help" for usage. To run your own models,
// write a program that registers them with package cli and calls cli.Main.
package main

import (
	"fmt"
	"os"

	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/cli"
	"github.com/stevenstank/atlas/core"
	"github.com/stevenstank/atlas/models"
	"github.com/stevenstank/atlas/optimize"
)

func main() {
	r, err := registry()
	if err != nil {
		fmt.Fprintf(os.Stderr, "atlas: internal error: %v\n", err)
		os.Exit(cli.ExitInternal)
	}
	cli.Main(r)
}

func registry() (*cli.Registry, error) {
	r := cli.NewRegistry()
	r.SetProgram("atlas")
	jugs := []check.Invariant[models.Jug]{{Name: "NotFour", Holds: models.NotFour}}
	reg := []check.Invariant[models.RegState]{{Name: "NoStaleRead", Holds: models.NoStaleRead}}
	abp := []check.Invariant[models.ABPState]{
		{Name: "InOrderDelivery", Holds: models.InOrderDelivery},
		{Name: "AckedDelivered", Holds: models.AckedDelivered},
	}
	tq := []check.Invariant[models.QueueState]{
		{Name: "NoLostTask", Holds: models.NoLostTask},
		{Name: "AtMostOnce", Holds: models.AtMostOnce},
	}
	for _, err := range []error{
		cli.AddCheck(r, "jugs", "water-jug puzzle: can the 5 L jug hold 4 L?", models.Jugs{}, jugs),
		cli.AddCheckFunc(r, "register", "cached register shared by clients", []cli.Param{
			{Name: "clients", Default: "3", Usage: "clients, 2 to 3"},
			{Name: "ops", Default: "2", Usage: "operations per client, 1 to 5"},
			{Name: "noinvalidate", Default: "false", Usage: "the bug: writes do not invalidate other caches"},
		}, reg, register),
		cli.AddCheck(r, "register-noinval", "register whose writes skip cache invalidation", models.Register{Clients: 3, Ops: 2, NoInvalidate: true}, reg),
		cli.AddCheckFunc(r, "abp", "alternating-bit protocol", []cli.Param{
			{Name: "msgs", Default: "3", Usage: "messages to transfer, 1 to 255"},
			{Name: "cap", Default: "2", Usage: "channel capacity, 1 to 4"},
			{Name: "ignoreackbit", Default: "false", Usage: "the bug: the sender advances on any ack"},
		}, abp, abpModel),
		cli.AddCheck(r, "abp-ignoreackbit", "alternating-bit protocol whose sender ignores the ack bit", models.ABP{Msgs: 3, Cap: 2, IgnoreAckBit: true}, abp),
		cli.AddCheckFunc(r, "taskqueue", "task queue with crashing workers", []cli.Param{
			{Name: "tasks", Default: "3", Usage: "tasks, 1 to 8"},
			{Name: "workers", Default: "2", Usage: "workers, 1 to 3"},
			{Name: "crashes", Default: "1", Usage: "worker crashes allowed, 0 to 9"},
			{Name: "bug", Default: "none", Usage: "none, ackondelivery, or nonidempotent"},
		}, tq, taskQueue),
		cli.AddCheck(r, "taskqueue-ackondelivery", "task queue that acks on delivery", models.TaskQueue{Tasks: 3, Workers: 2, Crashes: 1, Bug: models.AckOnDelivery}, tq),
		cli.AddCheckFunc(r, "grid", "d-dimensional grid with k values per axis: k^d states, for trying limits and interrupts", []cli.Param{
			{Name: "d", Default: "3", Usage: "dimensions, 1 to 64"},
			{Name: "k", Default: "4", Usage: "values per axis, 1 to 256"},
		}, nil, grid),
		cli.AddSolveFunc(r, "knapsack", "0/1 knapsack over 10 items", []cli.Param{
			{Name: "capacity", Default: "30", Usage: "weight capacity, 0 to 1000"},
		}, knapsackFunc),
		cli.AddSolve(r, "knapsack-overfull", "0/1 knapsack that must take every item; infeasible", overfull()),
	} {
		if err != nil {
			return nil, err
		}
	}
	return r, nil
}

// errs returns the first non-nil error.
func errs(es ...error) error {
	for _, e := range es {
		if e != nil {
			return e
		}
	}
	return nil
}

func register(p cli.Params) (core.Model[models.RegState, models.RegAction], error) {
	c, e1 := p.IntIn("clients", 2, 3)
	o, e2 := p.IntIn("ops", 1, 5)
	bug, e3 := p.Bool("noinvalidate")
	return models.Register{Clients: c, Ops: o, NoInvalidate: bug}, errs(e1, e2, e3)
}

func abpModel(p cli.Params) (core.Model[models.ABPState, models.ABPAction], error) {
	m, e1 := p.IntIn("msgs", 1, 255)
	c, e2 := p.IntIn("cap", 1, 4)
	bug, e3 := p.Bool("ignoreackbit")
	return models.ABP{Msgs: m, Cap: c, IgnoreAckBit: bug}, errs(e1, e2, e3)
}

func taskQueue(p cli.Params) (core.Model[models.QueueState, models.QAction], error) {
	t, e1 := p.IntIn("tasks", 1, 8)
	w, e2 := p.IntIn("workers", 1, 3)
	c, e3 := p.IntIn("crashes", 0, 9)
	b, e4 := p.Choice("bug", "none", "ackondelivery", "nonidempotent")
	bug := map[string]models.QueueBug{"none": models.NoBug, "ackondelivery": models.AckOnDelivery, "nonidempotent": models.NonIdempotent}[b]
	return models.TaskQueue{Tasks: t, Workers: w, Crashes: c, Bug: bug}, errs(e1, e2, e3, e4)
}

func grid(p cli.Params) (core.Model[[]int, int], error) {
	d, e1 := p.IntIn("d", 1, 64)
	k, e2 := p.IntIn("k", 1, 256)
	return models.GridN{D: d, K: k}, errs(e1, e2)
}

func knapsackFunc(p cli.Params) (optimize.Problem[bool], error) {
	c, err := p.IntIn("capacity", 0, 1000)
	return knapsack(int64(c), true), err
}

var (
	itemNames  = []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	itemWeight = []int64{12, 7, 11, 8, 9, 6, 5, 14, 3, 10}
	itemValue  = []int64{24, 13, 23, 15, 16, 11, 9, 28, 5, 20}
)

// knapsack is the branch-and-bound example of optimize's documentation
// (capacity 30). Prune cuts partials already over capacity; Bound adds every
// remaining item's value, which no feasible completion can exceed.
func knapsack(capacity int64, bnb bool) optimize.Problem[bool] {
	vars := make([]optimize.Var[bool], len(itemNames))
	for i, n := range itemNames {
		vars[i] = optimize.Var[bool]{Name: n, Domain: []bool{false, true}}
	}
	p := optimize.Problem[bool]{
		Vars:      vars,
		Sense:     optimize.Maximize,
		Feasible:  func(a []bool) bool { return total(a, itemWeight) <= capacity },
		Objective: func(a []bool) int64 { return total(a, itemValue) },
	}
	if bnb {
		p.Prune = func(a []bool) bool { return total(a, itemWeight) > capacity }
		p.Bound = func(a []bool) int64 {
			b := total(a, itemValue)
			for _, v := range itemValue[len(a):] {
				b += v
			}
			return b
		}
	}
	return p
}

// overfull is knapsack with every item required, so nothing is feasible.
func overfull() optimize.Problem[bool] {
	const capacity = 30
	p := knapsack(capacity, false)
	p.Feasible = func(a []bool) bool {
		for _, in := range a {
			if !in {
				return false
			}
		}
		return total(a, itemWeight) <= capacity
	}
	return p
}

func total(a []bool, of []int64) (s int64) {
	for i, in := range a {
		if in {
			s += of[i]
		}
	}
	return s
}
