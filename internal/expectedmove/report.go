package expectedmove

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"
)

type Report struct {
	Protocol, Window, Decision, Status, Origin, InputSHA256, Vintage, Calendar string
	Coverage                                                                   *Coverage
	Metrics                                                                    *Metrics
	Signals                                                                    []Signal
	Outcomes                                                                   []Outcome
	Declarations                                                               []Action
}

func Blocked() Report {
	return Report{Protocol: Digest, Window: "evaluation", Decision: "WAIT", Status: "DATA_ACCESS_BLOCKED"}
}

type Request struct {
	Confirmation  bool
	Authorization string
	Ledger        io.Reader
	Prior         *Report
}

func (q Request) bounds() (int, int) {
	if q.Confirmation {
		return confirmStart, confirmEnd
	}
	return evalStart, evalEnd
}
func (q Request) check(a Archive) error {
	if !q.Confirmation || a.Origin == "synthetic" {
		return nil
	}
	p := q.Prior
	if q.Authorization == "" || p == nil || p.Window != "evaluation" || p.Protocol != Digest || p.Origin != "historical" || p.Status != "EVALUATION_PASSED" || len(p.Signals) != 504 || len(p.Outcomes) != 504 {
		return errors.New("confirmation requires prior passing evaluation and separate authorization")
	}
	return nil
}

// Reconstruct the first window from the same historical prefix. A status
// string alone cannot admit a confirmation or mix different histories.
func (q Request) verifyPrior(g grid, origin string) error {
	if !q.Confirmation || origin == "synthetic" {
		return nil
	}
	p := q.Prior
	for j := range p.Signals {
		f := g.forecast(evalStart + j)
		if !reflect.DeepEqual(f, p.Signals[j]) || !reflect.DeepEqual(g.label(f, false), p.Outcomes[j]) {
			return errors.New("prior evaluation ledger does not match archive")
		}
	}
	c, m, status := score(p.Signals, p.Outcomes)
	if status != "PASSED" || !reflect.DeepEqual(&c, p.Coverage) || !reflect.DeepEqual(m, p.Metrics) {
		return errors.New("prior evaluation failed verification")
	}
	return nil
}

// Record emits only the last origin from a prefix. Retain its canonical
// JSON line before obtaining the target. Run checks every line before scoring.
func Record(a Archive, q Request, now time.Time) (Signal, error) {
	var zero Signal
	start, end := q.bounds()
	i := len(a.Sessions) - 1
	if i < start || i >= end {
		return zero, errors.New("prefix must end on a decision grid session")
	}
	if err := q.check(a); err != nil {
		return zero, err
	}
	g, err := prepare(a, now)
	if err != nil {
		return zero, err
	}
	if err = q.verifyPrior(g, a.Origin); err != nil {
		return zero, err
	}
	return g.forecast(i), nil
}
func Run(a Archive, hash string, q Request, now time.Time) (Report, error) {
	r := Blocked()
	start, end := q.bounds()
	if q.Confirmation {
		r.Window = "confirmation"
	}
	if err := q.check(a); err != nil {
		return r, err
	}
	if len(a.Sessions) < end || len(a.Sessions) > end+16 {
		return r, errors.New("require fixed window plus runoff only")
	}
	g, err := prepare(a, now)
	if err != nil {
		return r, err
	}
	if err = q.verifyPrior(g, a.Origin); err != nil {
		return r, err
	}
	var saved bytes.Buffer
	enc := json.NewEncoder(&saved)
	fs := make([]Signal, end-start)
	for i := range fs {
		f := g.forecast(start + i)
		fs[i] = f
		if f.F != nil && f.Expiry > a.Sessions[len(a.Sessions)-1].Date {
			return r, errors.New("unmatured forecast")
		}
		if err = enc.Encode(f); err != nil {
			return r, err
		}
	}
	if q.Ledger != nil {
		b, e := io.ReadAll(io.LimitReader(q.Ledger, int64(saved.Len()+1)))
		if e != nil || !bytes.Equal(b, saved.Bytes()) {
			return r, errors.New("forecast ledger mismatch")
		}
	} else if a.Origin != "synthetic" {
		return r, errors.New("historical forecast ledger required")
	}
	ys := make([]Outcome, len(fs))
	for i, f := range fs {
		ys[i] = g.label(f, q.Confirmation)
	}
	c, m, status := score(fs, ys)
	if status == "PASSED" {
		status = "EVALUATION_PASSED"
		if q.Confirmation {
			status = "MAGNITUDE_IMPROVEMENT"
		}
	}
	if a.Origin == "synthetic" {
		// Synthetic runs exercise every step but never publish a study estimate.
		status = "DATA_ACCESS_BLOCKED"
		m = nil
	}
	if c.Paired == 0 {
		status = "DATA_ACCESS_BLOCKED"
	}
	r.Status, r.Origin, r.InputSHA256, r.Vintage, r.Calendar = status, a.Origin, hash, a.Vintage, a.Calendar
	r.Coverage, r.Metrics, r.Signals, r.Outcomes = &c, m, fs, ys
	for _, x := range g.actions {
		if x.Published < g.points[len(g.points)-1].t {
			r.Declarations = append(r.Declarations, x)
		}
	}
	return r, nil
}

func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# SPY expected move · %s\n\n**%s · %s**\n\nProtocol SHA-256 `%s`\n\n", r.Window, r.Status, r.Decision, r.Protocol)
	if r.Origin == "" {
		b.WriteString("No eligible archive supplied. The first prospective session is in 2027. No evaluation or confirmation has run. Coverage, MAEs, paired difference, interval and calibration are all null.\n\nSee [data readiness](phase4_data_readiness.md) for evidence requirements and [economic translation](economic_translation.md) for execution limits.\n\n")
	} else {
		fmt.Fprintf(&b, "Source %s · SHA-256 `%s` · %s · %s\n\n", r.Origin, r.InputSHA256, r.Vintage, r.Calendar)
	}
	b.WriteString("Midpoints measure the signal only. No fill, direction, EV or trading authorization follows. Residuals use prediction minus outcome in fractional units.\n\n")
	summary, _ := json.MarshalIndent(struct {
		Coverage *Coverage
		Metrics  *Metrics
	}{r.Coverage, r.Metrics}, "", "  ")
	fmt.Fprintf(&b, "```json\n%s\n```\n", summary)
	return b.String()
}
