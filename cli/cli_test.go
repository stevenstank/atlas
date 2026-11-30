package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/stevenstank/atlas/check"
	"github.com/stevenstank/atlas/cli"
	"github.com/stevenstank/atlas/core"
	"github.com/stevenstank/atlas/optimize"
)

// counter counts from 0 up to Max (forever if Max < 0). Panic makes Next
// panic at that value.
type counter struct{ Max, Panic int }

func (c counter) Init(emit func(int) bool) { emit(0) }
func (c counter) Next(n int, emit func(string, int) bool) {
	if c.Panic > 0 && n == c.Panic {
		panic("boom")
	}
	if c.Max < 0 || n < c.Max {
		emit("inc", n+1)
	}
}
func (counter) AppendKey(buf []byte, n int) []byte { return core.AppendInt(buf, int64(n)) }

// opaque has no JSON encoding.
type opaque struct {
	N int
	C chan int
}

type opaqueModel struct{}

func (opaqueModel) Init(emit func(opaque) bool) { emit(opaque{}) }
func (opaqueModel) Next(s opaque, emit func(string, opaque) bool) {
	if s.N < 2 {
		emit("inc", opaque{N: s.N + 1})
	}
}
func (opaqueModel) AppendKey(buf []byte, s opaque) []byte { return core.AppendInt(buf, int64(s.N)) }

func below(k int) func(int) bool { return func(n int) bool { return n < k } }

func bools(n int) []optimize.Var[bool] {
	vs := make([]optimize.Var[bool], n)
	for i := range vs {
		vs[i] = optimize.Var[bool]{Name: string(rune('a' + i)), Domain: []bool{false, true}}
	}
	return vs
}

func count(a []bool) (n int64) {
	for _, b := range a {
		if b {
			n++
		}
	}
	return n
}

func testRegistry(t *testing.T) *cli.Registry {
	t.Helper()
	r := cli.NewRegistry()
	invs := []check.Invariant[int]{{Name: "Below3", Holds: below(3)}, {Name: "Below5", Holds: below(5)}}
	maxTwo := optimize.Problem[bool]{Vars: bools(3), Sense: optimize.Maximize,
		Feasible: func(a []bool) bool { return count(a) <= 2 }, Objective: count}
	maxTwoBnB := maxTwo
	maxTwoBnB.Prune = func(a []bool) bool { return count(a) > 2 }
	badPrune := maxTwo
	badPrune.Prune = func(a []bool) bool { return len(a) == 1 }
	for _, err := range []error{
		cli.AddCheck(r, "safe", "", counter{Max: 2}, invs),
		cli.AddCheck(r, "unsafe", "", counter{Max: 9}, invs),
		cli.AddCheck(r, "forever", "", counter{Max: -1}, nil),
		cli.AddCheck(r, "panics", "", counter{Max: 9, Panic: 1}, invs),
		cli.AddCheck(r, "opaque", "", core.Model[opaque, string](opaqueModel{}), nil),
		cli.AddSolve(r, "maxtwo", "at most two of three", maxTwo),
		cli.AddSolve(r, "maxtwo-bnb", "", maxTwoBnB),
		cli.AddSolve(r, "badprune", "", badPrune),
		cli.AddSolve(r, "none", "", optimize.Problem[bool]{Vars: bools(2), Sense: optimize.Minimize,
			Feasible: func([]bool) bool { return false }, Objective: count}),
		cli.AddSolve(r, "huge", "", optimize.Problem[bool]{Vars: bools(60), Sense: optimize.Maximize, Objective: count}),
		cli.AddSolve(r, "hugenone", "", optimize.Problem[bool]{Vars: bools(60), Sense: optimize.Maximize,
			Feasible: func([]bool) bool { return false }, Objective: count}),
		cli.AddSolve(r, "panics", "", optimize.Problem[bool]{Vars: bools(2), Sense: optimize.Maximize,
			Objective: func([]bool) int64 { panic("bad objective") }}),
		cli.AddSolve(r, "invalid", "", optimize.Problem[bool]{Vars: bools(1), Sense: optimize.Maximize}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func run(ctx context.Context, r *cli.Registry, args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	code = cli.Run(ctx, r, args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestRegistration(t *testing.T) {
	ok := []check.Invariant[int]{{Name: "I", Holds: below(1)}}
	p := optimize.Problem[bool]{Vars: bools(1), Sense: optimize.Maximize, Objective: count}
	cases := []struct {
		name string
		add  func(*cli.Registry) error
	}{
		{"empty name", func(r *cli.Registry) error { return cli.AddCheck(r, "", "", counter{}, ok) }},
		{"space in name", func(r *cli.Registry) error { return cli.AddCheck(r, "a b", "", counter{}, ok) }},
		{"leading dash", func(r *cli.Registry) error { return cli.AddSolve(r, "-x", "", p) }},
		{"nil model", func(r *cli.Registry) error { return cli.AddCheck[int, string](r, "m", "", nil, ok) }},
		{"unnamed invariant", func(r *cli.Registry) error {
			return cli.AddCheck(r, "m", "", counter{}, []check.Invariant[int]{{Holds: below(1)}})
		}},
		{"nil Holds", func(r *cli.Registry) error {
			return cli.AddCheck(r, "m", "", counter{}, []check.Invariant[int]{{Name: "I"}})
		}},
		{"duplicate invariant", func(r *cli.Registry) error {
			return cli.AddCheck(r, "m", "", counter{}, append(ok, ok...))
		}},
		{"duplicate model", func(r *cli.Registry) error {
			_ = cli.AddCheck(r, "m", "", counter{}, ok)
			return cli.AddCheck(r, "m", "", counter{}, ok)
		}},
		{"duplicate problem", func(r *cli.Registry) error {
			_ = cli.AddSolve(r, "p", "", p)
			return cli.AddSolve(r, "p", "", p)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.add(cli.NewRegistry()); !errors.Is(err, cli.ErrRegistration) {
				t.Fatalf("err = %v, want ErrRegistration", err)
			}
		})
	}
	// A model and a problem may share a name: the command disambiguates.
	r := cli.NewRegistry()
	if err := cli.AddCheck(r, "x", "", counter{}, ok); err != nil {
		t.Fatal(err)
	}
	if err := cli.AddSolve(r, "x", "", p); err != nil {
		t.Fatal(err)
	}
}

// TestRegistrationCopiesInvariants: changing the caller's slice after
// registration does not change what is checked.
func TestRegistrationCopiesInvariants(t *testing.T) {
	r := cli.NewRegistry()
	invs := []check.Invariant[int]{{Name: "I", Holds: below(100)}}
	if err := cli.AddCheck(r, "m", "", counter{Max: 3}, invs); err != nil {
		t.Fatal(err)
	}
	invs[0].Holds = below(0)
	if code, out, _ := run(context.Background(), r, "check", "m"); code != cli.ExitSuccess {
		t.Fatalf("code %d, output %q", code, out)
	}
}

func TestCommands(t *testing.T) {
	r := testRegistry(t)
	cases := []struct {
		args           []string
		code           int
		stdout, stderr string // substrings; "" means must be empty
	}{
		// check outcomes
		{[]string{"check", "safe"}, cli.ExitSuccess, "Exhausted: verified", ""},
		{[]string{"check", "unsafe"}, cli.ExitNegative, `Violation: invariant "Below3" is violated; counterexample has 3 steps`, ""},
		{[]string{"check", "unsafe", "--invariant", "Below5"}, cli.ExitNegative, `invariant "Below5"`, ""},
		{[]string{"check", "--invariant", "Below5", "--invariant", "Below3", "unsafe"}, cli.ExitNegative, `invariant "Below3"`, ""},
		{[]string{"check", "unsafe", "--max-depth", "2"}, cli.ExitInconclusive, "Bounded: NOT VERIFIED (DepthLimit)", ""},
		{[]string{"check", "unsafe", "--max-states", "2"}, cli.ExitInconclusive, "Bounded: NOT VERIFIED (StateLimit)", ""},
		{[]string{"check", "panics"}, cli.ExitModelError, "ModelError: NOT VERIFIED", ""},
		{[]string{"check", "opaque", "--detect-mutation", "--check-interval", "1", "--max-heap", "1GiB"}, cli.ExitSuccess, "Exhausted", ""},
		{[]string{"check", "--", "safe"}, cli.ExitSuccess, "Exhausted", ""},
		{[]string{"check", "safe", "--strategy", "bfs"}, cli.ExitSuccess, "Exhausted", ""},
		// solve outcomes
		{[]string{"solve", "maxtwo"}, cli.ExitSuccess, "Optimal: proven", ""},
		{[]string{"solve", "maxtwo-bnb"}, cli.ExitSuccess, "strategy bnb", ""},
		{[]string{"solve", "maxtwo-bnb", "--strategy", "exhaustive"}, cli.ExitSuccess, "strategy exhaustive, evaluations 8", ""},
		{[]string{"solve", "maxtwo-bnb", "--strategy", "bnb", "--verify-pruning"}, cli.ExitSuccess, "Optimal", ""},
		{[]string{"solve", "none"}, cli.ExitNegative, "Infeasible: proven", ""},
		{[]string{"solve", "maxtwo", "--max-evals", "2"}, cli.ExitInconclusive, "BestFound: NOT PROVEN (EvaluationLimit)", ""},
		{[]string{"solve", "none", "--max-evals", "2"}, cli.ExitInconclusive, "NoneFound: NOT PROVEN (EvaluationLimit)", ""},
		{[]string{"solve", "panics"}, cli.ExitModelError, "ModelError: NOT PROVEN: optimize: callback panicked: bad objective", ""},
		{[]string{"solve", "badprune", "--verify-pruning"}, cli.ExitModelError, "Prune cut", ""},
		// list, version, help
		{[]string{"list"}, cli.ExitSuccess, "safe", ""},
		{[]string{"version"}, cli.ExitSuccess, "atlas ", ""},
		{[]string{"help"}, cli.ExitSuccess, "Exit codes:", ""},
		{[]string{"--help"}, cli.ExitSuccess, "Usage:", ""},
		{[]string{"help", "check"}, cli.ExitSuccess, "--max-depth", ""},
		{[]string{"check", "-h"}, cli.ExitSuccess, "Usage: atlas check", ""},
		{[]string{"solve", "maxtwo", "--help"}, cli.ExitSuccess, "Usage: atlas solve", ""},
		{[]string{"list", "-h"}, cli.ExitSuccess, "Usage: atlas list", ""},
		// usage and configuration errors
		{nil, cli.ExitUsage, "", "Usage:"},
		{[]string{"frobnicate"}, cli.ExitUsage, "", `unknown command "frobnicate"`},
		{[]string{"help", "nope"}, cli.ExitUsage, "", "unknown help topic"},
		{[]string{"help", "a", "b"}, cli.ExitUsage, "", "at most one topic"},
		{[]string{"check"}, cli.ExitUsage, "", "want exactly one model name, got 0"},
		{[]string{"check", "safe", "unsafe"}, cli.ExitUsage, "", "got 2"},
		{[]string{"check", "nope"}, cli.ExitUsage, "", `unknown model "nope"`},
		{[]string{"check", "safe", "--bogus"}, cli.ExitUsage, "", "flag provided but not defined: -bogus"},
		{[]string{"check", "safe", "--format", "yaml"}, cli.ExitUsage, "", "must be text or json"},
		{[]string{"check", "safe", "--timeout", "-1s"}, cli.ExitUsage, "", "must be positive"},
		{[]string{"check", "safe", "--timeout", "soon"}, cli.ExitUsage, "", "invalid value"},
		{[]string{"check", "safe", "--max-depth", "x"}, cli.ExitUsage, "", "not an integer"},
		{[]string{"check", "safe", "--max-depth", "-1"}, cli.ExitUsage, "", "MaxDepth is -1"},
		{[]string{"check", "safe", "--max-states", "0"}, cli.ExitUsage, "", "MaxStates is 0"},
		{[]string{"check", "safe", "--check-interval", "-1"}, cli.ExitUsage, "", "CheckInterval is -1"},
		{[]string{"check", "safe", "--max-heap", "-5"}, cli.ExitUsage, "", "not a byte count"},
		{[]string{"check", "safe", "--max-heap", "99999999999999999GiB"}, cli.ExitUsage, "", "not a byte count"},
		{[]string{"check", "safe", "--invariant", "Nope"}, cli.ExitUsage, "", `has no invariant "Nope" (has: Below3, Below5)`},
		{[]string{"check", "safe", "--strategy", "dfs"}, cli.ExitUsage, "", "only bfs"},
		{[]string{"solve"}, cli.ExitUsage, "", "want exactly one problem name"},
		{[]string{"solve", "nope"}, cli.ExitUsage, "", `unknown problem "nope"`},
		{[]string{"solve", "maxtwo", "--strategy", "bnb"}, cli.ExitUsage, "", "bnb is unavailable"},
		{[]string{"solve", "maxtwo", "--strategy", "greedy"}, cli.ExitUsage, "", "must be auto, exhaustive, or bnb"},
		{[]string{"solve", "maxtwo", "--max-evals", "0"}, cli.ExitUsage, "", "must be >= 1"},
		{[]string{"solve", "invalid"}, cli.ExitUsage, "", "optimize: invalid configuration: Objective is nil"},
		{[]string{"list", "extra"}, cli.ExitUsage, "", `unexpected argument "extra"`},
		{[]string{"version", "--format", "xml"}, cli.ExitUsage, "", "must be text or json"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			code, out, errs := run(context.Background(), r, tc.args...)
			if code != tc.code {
				t.Errorf("exit code %d, want %d\nstdout: %s\nstderr: %s", code, tc.code, out, errs)
			}
			for _, c := range []struct{ name, got, want string }{{"stdout", out, tc.stdout}, {"stderr", errs, tc.stderr}} {
				if c.want == "" && c.got != "" {
					t.Errorf("%s = %q, want empty", c.name, c.got)
				}
				if !strings.Contains(c.got, c.want) {
					t.Errorf("%s = %q, want it to contain %q", c.name, c.got, c.want)
				}
			}
		})
	}
}

// TestCheckTextIsResultString: text output is exactly check.Result.String.
func TestCheckTextIsResultString(t *testing.T) {
	invs := []check.Invariant[int]{{Name: "Below3", Holds: below(3)}}
	res, err := check.Run(context.Background(), counter{Max: 9}, check.Config[int]{Invariants: invs})
	if err != nil {
		t.Fatal(err)
	}
	_, out, _ := run(context.Background(), testRegistry(t), "check", "unsafe", "--invariant", "Below3")
	if out != res.String() {
		t.Fatalf("got\n%s\nwant\n%s", out, res.String())
	}
}

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, s)
	}
	return m
}

func keys(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// TestJSONSchema pins the top-level keys of every JSON report.
func TestJSONSchema(t *testing.T) {
	r := testRegistry(t)
	cases := []struct {
		args []string
		keys string
	}{
		{[]string{"check", "unsafe"}, "bound claim command counterexample error error_kind invariants limits model params reason schema stats status strategy verified"},
		{[]string{"solve", "maxtwo"}, "assignment command error error_kind limits objective params problem proven reason schema sense stats status strategy"},
		{[]string{"list"}, "models problems schema"},
		{[]string{"version"}, "atlas go_version modified platform program revision schema"},
	}
	for _, tc := range cases {
		_, out, _ := run(context.Background(), r, append(tc.args, "--format", "json")...)
		m := decode(t, out)
		if got := strings.Join(keys(m), " "); got != tc.keys {
			t.Errorf("%v keys:\n got %s\nwant %s", tc.args, got, tc.keys)
		}
		if m["schema"] != float64(cli.SchemaVersion) {
			t.Errorf("%v: schema = %v", tc.args, m["schema"])
		}
	}
}

func TestCheckJSON(t *testing.T) {
	r := testRegistry(t)
	_, out, _ := run(context.Background(), r, "check", "unsafe", "--format", "json", "--max-states", "100", "--invariant", "Below5", "--invariant", "Below3")
	m := decode(t, out)
	if m["status"] != "Violation" || m["verified"] != false || m["reason"] != "none" || m["error"] != nil {
		t.Errorf("report: %v", m)
	}
	// Selected invariants are checked in registration order.
	if got := m["invariants"].([]any); len(got) != 2 || got[0] != "Below3" || got[1] != "Below5" {
		t.Errorf("invariants = %v", got)
	}
	cx := m["counterexample"].(map[string]any)
	steps := cx["steps"].([]any)
	if cx["invariant"] != "Below3" || cx["length"] != float64(3) || len(steps) != 4 {
		t.Fatalf("counterexample = %v", cx)
	}
	first, last := steps[0].(map[string]any), steps[3].(map[string]any)
	if first["action"] != nil {
		t.Errorf("step 0 action = %v, want null", first["action"])
	}
	if s := last["state"].(map[string]any); s["text"] != "3" || s["value"] != float64(3) {
		t.Errorf("last state = %v", s)
	}
	if a := last["action"].(map[string]any); a["text"] != "inc" || a["value"] != "inc" {
		t.Errorf("last action = %v", a)
	}
	lim := m["limits"].(map[string]any)
	if lim["max_states"] != float64(100) || lim["max_depth"] != nil || lim["check_interval"] != float64(check.DefaultCheckInterval) {
		t.Errorf("limits = %v", lim)
	}
	if st := m["stats"].(map[string]any); st["admitted"] != float64(4) || st["refusal_phase"] != "none" {
		t.Errorf("stats = %v", st)
	}

	// Exhausted with no violation: counterexample is null.
	_, out, _ = run(context.Background(), r, "check", "safe", "--format", "json")
	if m := decode(t, out); m["status"] != "Exhausted" || m["verified"] != true || m["counterexample"] != nil {
		t.Errorf("report: %v", m)
	}
	// ModelError: error and error_kind are set.
	_, out, _ = run(context.Background(), r, "check", "panics", "--format", "json")
	if m := decode(t, out); m["status"] != "ModelError" || m["error_kind"] != "panic" || !strings.Contains(m["error"].(string), "boom") {
		t.Errorf("report: %v", m)
	}
	// A state with no JSON encoding keeps its text and has value null.
	if err := cli.AddCheck(r, "opaque-bad", "", core.Model[opaque, string](opaqueModel{}),
		[]check.Invariant[opaque]{{Name: "Small", Holds: func(s opaque) bool { return s.N < 1 }}}); err != nil {
		t.Fatal(err)
	}
	_, out, _ = run(context.Background(), r, "check", "opaque-bad", "--format", "json")
	st := decode(t, out)["counterexample"].(map[string]any)["steps"].([]any)[1].(map[string]any)["state"].(map[string]any)
	if st["value"] != nil || !strings.HasPrefix(st["text"].(string), "{N:1 C:") {
		t.Errorf("opaque state = %v", st)
	}
}

func TestSolveJSON(t *testing.T) {
	r := testRegistry(t)
	_, out, _ := run(context.Background(), r, "solve", "maxtwo", "--format", "json")
	m := decode(t, out)
	if m["status"] != "Optimal" || m["proven"] != true || m["objective"] != float64(2) || m["sense"] != "maximize" || m["strategy"] != "exhaustive" {
		t.Errorf("report: %v", m)
	}
	a := m["assignment"].([]any)
	if len(a) != 3 || a[0].(map[string]any)["variable"] != "a" || a[0].(map[string]any)["value"] != false {
		t.Errorf("assignment = %v", a)
	}
	// Infeasible: no assignment, no objective.
	_, out, _ = run(context.Background(), r, "solve", "none", "--format", "json")
	if m := decode(t, out); m["status"] != "Infeasible" || m["proven"] != true || m["assignment"] != nil || m["objective"] != nil {
		t.Errorf("report: %v", m)
	}
	_, out, _ = run(context.Background(), r, "solve", "badprune", "--format", "json", "--verify-pruning", "--max-evals", "5")
	m = decode(t, out)
	if m["status"] != "ModelError" || m["error_kind"] != "invalid_prune" || m["limits"].(map[string]any)["max_evaluations"] != float64(5) {
		t.Errorf("report: %v", m)
	}
}

func TestListJSON(t *testing.T) {
	_, out, _ := run(context.Background(), testRegistry(t), "list", "--format", "json")
	var l struct {
		Models []struct {
			Name       string
			Invariants []string
		}
		Problems []struct {
			Name       string
			Variables  int
			Sense      string
			Strategies []string
		}
	}
	if err := json.Unmarshal([]byte(out), &l); err != nil {
		t.Fatal(err)
	}
	if len(l.Models) != 5 || l.Models[0].Name != "safe" || !slices.Equal(l.Models[0].Invariants, []string{"Below3", "Below5"}) {
		t.Errorf("models = %+v", l.Models)
	}
	if p := l.Problems[1]; p.Name != "maxtwo-bnb" || p.Variables != 3 || p.Sense != "maximize" || !slices.Equal(p.Strategies, []string{"exhaustive", "bnb"}) {
		t.Errorf("problem = %+v", p)
	}
}

// TestInterrupted: canceled and timed-out runs exit inconclusive and still
// report their partial results, with the library's status and reason.
func TestInterrupted(t *testing.T) {
	r := testRegistry(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		ctx    context.Context
		args   []string
		status string
		reason string
	}{
		{canceled, []string{"check", "forever"}, "Incomplete", "Canceled"},
		{context.Background(), []string{"check", "forever", "--timeout", "20ms"}, "Incomplete", "DeadlineExceeded"},
		{canceled, []string{"solve", "huge"}, "NoneFound", "Canceled"},
		{context.Background(), []string{"solve", "huge", "--timeout", "20ms"}, "BestFound", "DeadlineExceeded"},
		{context.Background(), []string{"solve", "hugenone", "--timeout", "20ms"}, "NoneFound", "DeadlineExceeded"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			code, out, errs := run(tc.ctx, r, append(tc.args, "--format", "json")...)
			if code != cli.ExitInconclusive || errs != "" {
				t.Fatalf("code %d, stderr %q", code, errs)
			}
			m := decode(t, out)
			if m["status"] != tc.status || m["reason"] != tc.reason {
				t.Errorf("status %v (%v), want %s (%s)", m["status"], m["reason"], tc.status, tc.reason)
			}
			if tc.status == "BestFound" && m["objective"] == nil {
				t.Error("BestFound without an objective")
			}
			if strings.Contains(strings.Join(tc.args, " "), "--timeout") && m["limits"].(map[string]any)["timeout_ns"] != float64(20e6) {
				t.Errorf("limits = %v", m["limits"])
			}
		})
	}
	// Text output of an interrupted check says it is not verified.
	code, out, _ := run(canceled, r, "check", "forever")
	if code != cli.ExitInconclusive || !strings.HasPrefix(out, "Incomplete: NOT VERIFIED (Canceled)") {
		t.Errorf("code %d, output %q", code, out)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestOutputFailureIsInternal(t *testing.T) {
	r := testRegistry(t)
	for _, args := range [][]string{{"check", "safe"}, {"solve", "maxtwo", "--format", "json"}, {"list"}, {"version"}, {"help"}} {
		var errb bytes.Buffer
		if code := cli.Run(context.Background(), r, args, failWriter{}, &errb); code != cli.ExitInternal || !strings.Contains(errb.String(), "disk full") {
			t.Errorf("%v: code %d, stderr %q", args, code, errb.String())
		}
	}
}

func TestPanicInRunnerIsInternal(t *testing.T) {
	code, _, errs := run(context.Background(), nil, "list")
	if code != cli.ExitInternal || !strings.Contains(errs, "internal error") {
		t.Errorf("code %d, stderr %q", code, errs)
	}
}
