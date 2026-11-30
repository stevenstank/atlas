// Command atlas runs the Atlas command-line interface with built-in example
// models and problems. Run "atlas help" for usage. To run your own models,
// write a program that registers them with package cli and calls cli.Main.
package main

import (
	"fmt"
	"os"

	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/cli"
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
		cli.AddCheck(r, "register", "cached register, 3 clients x 2 ops", models.Register{Clients: 3, Ops: 2}, reg),
		cli.AddCheck(r, "register-noinval", "register whose writes skip cache invalidation", models.Register{Clients: 3, Ops: 2, NoInvalidate: true}, reg),
		cli.AddCheck(r, "abp", "alternating-bit protocol, 3 messages, capacity 2", models.ABP{Msgs: 3, Cap: 2}, abp),
		cli.AddCheck(r, "abp-ignoreackbit", "alternating-bit protocol whose sender ignores the ack bit", models.ABP{Msgs: 3, Cap: 2, IgnoreAckBit: true}, abp),
		cli.AddCheck(r, "taskqueue", "task queue, 3 tasks, 2 workers, 1 crash", models.TaskQueue{Tasks: 3, Workers: 2, Crashes: 1}, tq),
		cli.AddCheck(r, "taskqueue-ackondelivery", "task queue that acks on delivery", models.TaskQueue{Tasks: 3, Workers: 2, Crashes: 1, Bug: models.AckOnDelivery}, tq),
		cli.AddSolve(r, "knapsack", "0/1 knapsack, 10 items, capacity 30", knapsack(true)),
		cli.AddSolve(r, "knapsack-overfull", "0/1 knapsack that must take every item; infeasible", overfull()),
	} {
		if err != nil {
			return nil, err
		}
	}
	return r, nil
}

var (
	itemNames  = []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	itemWeight = []int64{12, 7, 11, 8, 9, 6, 5, 14, 3, 10}
	itemValue  = []int64{24, 13, 23, 15, 16, 11, 9, 28, 5, 20}
)

const capacity = 30

// knapsack is the branch-and-bound example of optimize's documentation.
// Prune cuts partials already over capacity; Bound adds every remaining
// item's value, which no feasible completion can exceed.
func knapsack(bnb bool) optimize.Problem[bool] {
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
	p := knapsack(false)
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
