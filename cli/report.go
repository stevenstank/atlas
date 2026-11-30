package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/optimize"
)

// SchemaVersion identifies the layout of JSON reports. It changes when a
// field is removed or its meaning changes; adding a field does not change it.
const SchemaVersion = 1

// value is a state, action, or variable value: its fmt rendering, and its
// encoding/json encoding, or null when it has none.
type value struct {
	Text  string          `json:"text"`
	Value json.RawMessage `json:"value"`
}

func newValue(v any, verb string) value {
	return value{Text: fmt.Sprintf(verb, v), Value: marshal(v)}
}

func marshal(v any) (raw json.RawMessage) {
	defer func() {
		if recover() != nil {
			raw = json.RawMessage("null")
		}
	}()
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

type checkStep struct {
	Index  int    `json:"index"`
	Action *value `json:"action"` // null for step 0
	State  value  `json:"state"`
}

type counterexample struct {
	Invariant string      `json:"invariant"`
	Length    int         `json:"length"` // steps after the initial state
	Steps     []checkStep `json:"steps"`
}

type checkStats struct {
	InitEmissions      int64  `json:"init_emissions"`
	InitAdmitted       int64  `json:"init_admitted"`
	InitDuplicates     int64  `json:"init_duplicates"`
	Admitted           int64  `json:"admitted"`
	Expanded           int64  `json:"expanded"`
	Transitions        int64  `json:"transitions"`
	Duplicates         int64  `json:"duplicates"`
	CutoffTransitions  int64  `json:"cutoff_transitions"`
	StateLimitRefusals int64  `json:"state_limit_refusals"`
	RefusalPhase       string `json:"refusal_phase"`
	TerminalStates     int64  `json:"terminal_states"`
	MaxDepth           int    `json:"max_depth"`
	FrontierPeak       int    `json:"frontier_peak"`
	WallTimeNS         int64  `json:"wall_time_ns"`
}

// checkReport is the JSON report of atlas check.
type checkReport struct {
	Schema         int               `json:"schema"`
	Command        string            `json:"command"`
	Model          string            `json:"model"`
	Strategy       string            `json:"strategy"`
	Invariants     []string          `json:"invariants"` // checked, in order
	Params         map[string]string `json:"params"`
	Status         string            `json:"status"`
	Reason         string            `json:"reason"`
	Verified       bool              `json:"verified"` // Status == Exhausted
	Claim          string            `json:"claim"`
	Bound          *checkBound       `json:"bound"` // set when Status is Bounded
	Counterexample *counterexample   `json:"counterexample"`
	Error          *string           `json:"error"`
	ErrorKind      *string           `json:"error_kind"`
	Limits         checkLimits       `json:"limits"`
	Stats          checkStats        `json:"stats"`

	status check.Status
	text   string // Result.String()
}

// checkBound is what a Bounded result covers (check.Result.BoundLimit and
// CompleteBelow).
type checkBound struct {
	Limit         int  `json:"limit"`
	CompleteBelow *int `json:"complete_below"` // set when Reason is StateLimit
}

type checkLimits struct {
	MaxDepth       *int    `json:"max_depth"`
	MaxStates      *int    `json:"max_states"`
	MaxHeapBytes   *uint64 `json:"max_heap_bytes"`
	TimeoutNS      *int64  `json:"timeout_ns"`
	CheckInterval  int     `json:"check_interval"`
	DetectMutation bool    `json:"detect_mutation"`
}

func newCheckReport[S, A any](name string, r check.Result[S, A]) checkReport {
	s := r.Stats
	rep := checkReport{
		Schema: SchemaVersion, Command: "check", Model: name, Strategy: strategyBFS,
		Status: r.Status.String(), Reason: r.Reason.String(), Verified: r.Status == check.Exhausted,
		Claim: r.Claim(), status: r.Status, text: r.String(),
		Stats: checkStats{
			InitEmissions: s.InitEmissions, InitAdmitted: s.InitAdmitted, InitDuplicates: s.InitDuplicates,
			Admitted: s.Admitted, Expanded: s.Expanded, Transitions: s.Transitions, Duplicates: s.Duplicates,
			CutoffTransitions: s.CutoffTransitions, StateLimitRefusals: s.StateLimitRefusals,
			RefusalPhase: phaseName(s.RefusalPhase), TerminalStates: s.TerminalStates, MaxDepth: s.MaxDepth,
			FrontierPeak: s.FrontierPeak, WallTimeNS: s.WallTime.Nanoseconds(),
		},
	}
	if n, ok := r.BoundLimit(); ok {
		rep.Bound = &checkBound{Limit: n}
		if d, ok := r.CompleteBelow(); ok {
			rep.Bound.CompleteBelow = &d
		}
	}
	if v := r.Violation; v != nil {
		cx := &counterexample{Invariant: v.Invariant, Length: len(v.Trace.Steps) - 1, Steps: []checkStep{}}
		for i, st := range v.Trace.Steps {
			step := checkStep{Index: i, State: newValue(st.State, "%+v")}
			if i > 0 {
				a := newValue(st.Action, "%v")
				step.Action = &a
			}
			cx.Steps = append(cx.Steps, step)
		}
		rep.Counterexample = cx
	}
	if r.Err != nil {
		msg, kind := r.Err.Error(), checkErrorKind(r.Err)
		rep.Error, rep.ErrorKind = &msg, &kind
	}
	return rep
}

func phaseName(p check.Phase) string {
	switch p {
	case check.NoPhase:
		return "none"
	case check.InitPhase:
		return "init"
	case check.ExpansionPhase:
		return "expansion"
	}
	return fmt.Sprintf("Phase(%d)", int(p))
}

func checkErrorKind(err error) string {
	var pe *check.PanicError
	switch {
	case errors.As(err, &pe):
		return "panic"
	case errors.Is(err, check.ErrNoInitialStates):
		return "no_initial_states"
	case errors.Is(err, check.ErrCallbackContract):
		return "callback_contract"
	case errors.Is(err, check.ErrNondeterministic):
		return "nondeterministic"
	case errors.Is(err, check.ErrStateMutated):
		return "state_mutated"
	}
	return "other"
}

type assignedVar struct {
	Variable string `json:"variable"`
	value
}

type solveStats struct {
	Evaluations int64 `json:"evaluations"`
	Feasible    int64 `json:"feasible"`
	Nodes       int64 `json:"nodes"`
	Pruned      int64 `json:"pruned"`
	Bounded     int64 `json:"bounded"`
	Verified    int64 `json:"verified"`
}

type solveLimits struct {
	MaxEvaluations *int64 `json:"max_evaluations"`
	TimeoutNS      *int64 `json:"timeout_ns"`
	CheckInterval  int    `json:"check_interval"`
	VerifyPruning  bool   `json:"verify_pruning"`
}

// solveReport is the JSON report of atlas solve.
type solveReport struct {
	Schema     int               `json:"schema"`
	Command    string            `json:"command"`
	Problem    string            `json:"problem"`
	Strategy   string            `json:"strategy"`
	Params     map[string]string `json:"params"`
	Sense      string            `json:"sense"`
	Status     string            `json:"status"`
	Reason     string            `json:"reason"`
	Proven     bool              `json:"proven"` // Optimal or Infeasible
	Assignment []assignedVar     `json:"assignment"`
	Objective  *int64            `json:"objective"` // set with Assignment
	Error      *string           `json:"error"`
	ErrorKind  *string           `json:"error_kind"`
	Limits     solveLimits       `json:"limits"`
	Stats      solveStats        `json:"stats"`

	status optimize.Status
}

func newSolveReport[V any](name string, p optimize.Problem[V], r optimize.Result[V]) solveReport {
	s := r.Stats
	rep := solveReport{
		Schema: SchemaVersion, Command: "solve", Problem: name, Strategy: strategyExhaustive,
		Sense: senseName(p.Sense), Status: r.Status.String(), Reason: r.Reason.String(),
		Proven: r.Status == optimize.Optimal || r.Status == optimize.Infeasible, status: r.Status,
		Stats: solveStats{Evaluations: s.Evaluations, Feasible: s.Feasible, Nodes: s.Nodes,
			Pruned: s.Pruned, Bounded: s.Bounded, Verified: s.Verified},
	}
	if p.Prune != nil || p.Bound != nil {
		rep.Strategy = strategyBnB
	}
	if r.Status == optimize.Optimal || r.Status == optimize.BestFound { // Result documents Assignment as set
		rep.Assignment = []assignedVar{}
		for i, v := range r.Assignment {
			rep.Assignment = append(rep.Assignment, assignedVar{Variable: p.Vars[i].Name, value: newValue(v, "%v")})
		}
		obj := r.Value
		rep.Objective = &obj
	}
	if r.Err != nil {
		msg, kind := r.Err.Error(), solveErrorKind(r.Err)
		rep.Error, rep.ErrorKind = &msg, &kind
	}
	return rep
}

func senseName(s optimize.Sense) string {
	switch s {
	case optimize.Minimize:
		return "minimize"
	case optimize.Maximize:
		return "maximize"
	}
	return fmt.Sprintf("Sense(%d)", int(s))
}

func solveErrorKind(err error) string {
	var pe *optimize.PanicError
	switch {
	case errors.As(err, &pe):
		return "panic"
	case errors.Is(err, optimize.ErrInvalidPrune):
		return "invalid_prune"
	case errors.Is(err, optimize.ErrInvalidBound):
		return "invalid_bound"
	}
	return "other"
}

// solveText renders a solve report for people. Only Optimal and Infeasible
// are proofs; every other status says so on its first line.
func solveText(r solveReport) string {
	var b strings.Builder
	switch r.status {
	case optimize.Optimal:
		fmt.Fprintf(&b, "Optimal: proven: the objective is optimal (%s) over the declared domains\n", r.Sense)
	case optimize.Infeasible:
		fmt.Fprintf(&b, "Infeasible: proven: no assignment in the declared domains is feasible\n")
	case optimize.BestFound:
		fmt.Fprintf(&b, "BestFound: NOT PROVEN (%s): best assignment found before the search stopped\n", r.Reason)
	case optimize.NoneFound:
		fmt.Fprintf(&b, "NoneFound: NOT PROVEN (%s): no feasible assignment found before the search stopped; feasibility is unknown\n", r.Reason)
	default:
		fmt.Fprintf(&b, "%s: NOT PROVEN", r.Status)
		if r.Error != nil {
			fmt.Fprintf(&b, ": %s", *r.Error)
		}
		b.WriteString("\n")
	}
	if r.Objective != nil {
		fmt.Fprintf(&b, "objective %d\n", *r.Objective)
		for _, a := range r.Assignment {
			fmt.Fprintf(&b, "  %s = %s\n", a.Variable, a.Text)
		}
	}
	s := r.Stats
	fmt.Fprintf(&b, "strategy %s, evaluations %d, feasible %d, nodes %d, pruned %d, bounded %d, verified %d\n",
		r.Strategy, s.Evaluations, s.Feasible, s.Nodes, s.Pruned, s.Bounded, s.Verified)
	return b.String()
}
