// Package expectedmove implements frozen SPY magnitude protocol v1. It has no
// execution path. Its input is an independently audited, normalized archive.
package expectedmove

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const Digest = "d01a54d05835994f2b73d15ab2e2d62c1136630a455e71019041a03a45efe95c"
const limit = 100_000_000
const day = time.DateOnly

var ny = func() *time.Location {
	z, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return z
}()

func Verify() error {
	const path = "docs/research/phase4_spy_expected_move_protocol_v1"
	b, e := os.ReadFile(path + ".md")
	if e != nil {
		return e
	}
	j, e := os.ReadFile(path + ".json")
	if e != nil {
		return e
	}
	var ledger struct{ File, SHA256 string }
	if json.Unmarshal(j, &ledger) != nil || ledger.File != "phase4_spy_expected_move_protocol_v1.md" || ledger.SHA256 != Digest || fmt.Sprintf("%x", sha256.Sum256(b)) != Digest {
		return errors.New("frozen protocol digest mismatch")
	}
	return nil
}

// Evidence references point to external audit records. A request parameter
// or a vendor's file name alone does not certify a dataset.
type Archive struct {
	Protocol, Origin, Vintage, Calendar            string
	Rights, ClockAudit, CoverageAudit, ActionAudit string
	PriceBasis, StockSchema, OptionSchema          string
	ClosedWeekdays                                 []string
	Actions                                        []Action
	Sessions                                       []Session
}
type Session struct {
	Date, Close, Revision, Vintage string
	CalendarAvailable              int64
	FullJoint, Verified, Halted    bool
	Stock                          []Update
	InventoryComplete              bool
	// Full expiration dates on the calendar known at the decision.
	Scheduled   []string
	Definitions []Definition
	Options     map[string][]Update
}
type Action struct {
	Effective, Kind string
	Published       int64
}
type Definition struct {
	Available, Sequence                                                         int64
	ID, Change, Expiry, Right, Underlying, Root, Style, Settlement, Deliverable string
	StrikeMilli, Multiplier                                                     int64
	Verified, Adjusted                                                          bool
}
type Update struct {
	Feed, Instrument, Kind, Condition string
	Event, Receipt, Sequence          int64
	Bid, Ask                          string
	BidSize, AskSize                  int64
	Verified                          bool
}
type Clock struct{ Event, Receipt, Sequence int64 }
type state struct {
	Clock
	twice int64
}

func (s state) price() float64 { return float64(s.twice) / 2e9 }

// encoding/json accepts repeated names (even with different case). A second
// value must never replace an earlier adjustment flag, clock or book.
func uniqueNames(d *json.Decoder, depth int) error {
	if depth > 16 {
		return errors.New("unexpected JSON depth")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	names := map[string]bool{}
	for d.More() {
		if delimiter == '{' {
			key, e := d.Token()
			if e != nil {
				return e
			}
			name := strings.ToLower(key.(string))
			if names[name] {
				return fmt.Errorf("duplicate field %q", key)
			}
			names[name] = true
		}
		if e := uniqueNames(d, depth+1); e != nil {
			return e
		}
	}
	_, err = d.Token()
	return err
}

func Import(r io.Reader) (Archive, string, error) {
	var a Archive
	b, e := io.ReadAll(io.LimitReader(r, limit+1))
	if e != nil {
		return a, "", e
	}
	if len(b) > limit {
		return a, "", errors.New("archive exceeds 100 MB")
	}
	if e = uniqueNames(json.NewDecoder(bytes.NewReader(b)), 0); e != nil {
		return a, "", e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(&a); e != nil {
		return a, "", e
	}
	if d.Decode(new(any)) != io.EOF {
		return a, "", errors.New("trailing archive content")
	}
	return a, fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

var decimal = regexp.MustCompile(`^([0-9]{1,9})(?:[.]([0-9]{1,9}))?$`)

// Exact nanodollars per share. Retain twice the midpoint for half ticks.
func nanos(s string) int64 {
	p := decimal.FindStringSubmatch(s)
	if p == nil {
		return 0
	}
	v, _ := strconv.ParseInt(p[1]+(p[2] + "000000000")[:9], 10, 64)
	return v
}

func latest(items []Update, id string, t int64) (state, string) {
	var last Update
	var seq int64
	for _, q := range items {
		if q.Receipt >= t {
			continue
		}
		if q.Receipt <= 0 || q.Event <= 0 || q.Event > q.Receipt || !q.Verified || q.Instrument != id {
			return state{}, "unverified_update"
		}
		if q.Sequence <= 0 || seq != 0 && q.Sequence != seq+1 {
			return state{}, "sequence"
		}
		seq = q.Sequence
		if q.Kind == "trade" {
			continue
		}
		if q.Kind != "quote" {
			return state{}, "unknown_update"
		}
		last = q
	}
	s := state{Clock: Clock{last.Event, last.Receipt, last.Sequence}}
	if last.Sequence == 0 {
		return s, "missing"
	}
	if last.Event < t-5e9 || last.Receipt < t-5e9 {
		return s, "stale"
	}
	feed, div := "OPRA", int64(20)
	if id == "SPY" {
		feed, div = "SIP", 2000
	}
	if last.Feed != feed || last.Condition != "firm_regular" {
		return s, "origin_or_condition"
	}
	b, a := nanos(last.Bid), nanos(last.Ask)
	if b <= 0 || a <= b || last.BidSize <= 0 || last.AskSize <= 0 {
		return s, "book"
	}
	if a-b > (a+b)/div {
		return s, "width"
	}
	s.twice = a + b
	return s, ""
}
func syncClocks(s, c, p Clock) bool {
	return max(s.Event, c.Event, p.Event)-min(s.Event, c.Event, p.Event) <= 1e9 && max(s.Receipt, c.Receipt, p.Receipt)-min(s.Receipt, c.Receipt, p.Receipt) <= 1e9
}
func date(s string) (time.Time, error) { return time.Parse(day, s) }
func days(d time.Time, n int) string   { return d.AddDate(0, 0, n).Format(day) }
func cutoff(s Session) (int64, error) {
	c, e := time.ParseInLocation("2006-01-02 15:04", s.Date+" "+s.Close, ny)
	if e != nil || c.Format("15:04") != s.Close || s.Close > "16:00" || s.Close <= "09:45" {
		return 0, fmt.Errorf("invalid session %s", s.Date)
	}
	return c.Add(-15 * time.Minute).UnixNano(), nil
}
func (s Session) full() bool   { return s.FullJoint && s.Close == "16:00" }
func (s Session) usable() bool { return s.full() && s.Verified && !s.Halted }

type Pair struct {
	D           int
	Expiry      string
	StrikeMilli int64
	Call, Put   string
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
func standard(d Definition) bool {
	return d.Underlying == "SPY" && d.Root == "SPY" && d.Style == "American" && d.Settlement == "physical" && d.Deliverable == "100 SPY" && d.Multiplier == 100 && !d.Adjusted
}
func selectPair(s Session, t, spot int64) (Pair, string) {
	var p Pair
	if !s.InventoryComplete {
		return p, "inventory"
	}
	active := map[string]Definition{}
	var seq int64
	for _, d := range s.Definitions {
		if d.Available >= t {
			continue
		}
		if d.Available <= 0 || !d.Verified || d.ID == "" || d.ID == "SPY" || d.Sequence <= 0 || seq != 0 && d.Sequence != seq+1 {
			return p, "definition"
		}
		seq = d.Sequence
		_, exists := active[d.ID]
		switch d.Change {
		case "delete":
			if !exists {
				return p, "unknown_delete"
			}
			delete(active, d.ID)
			continue
		case "add", "replace":
			if exists != (d.Change == "replace") {
				return p, "ambiguous_identity"
			}
		default:
			return p, "definition_change"
		}
		if _, err := date(d.Expiry); err != nil || d.Right != "C" && d.Right != "P" || d.StrikeMilli <= 0 || d.StrikeMilli >= 1e12 || d.Underlying == "" || d.Root == "" || d.Style == "" || d.Settlement == "" || d.Deliverable == "" || d.Multiplier <= 0 {
			return p, "terms"
		}
		active[d.ID] = d
	}
	start, _ := date(s.Date)
	for _, n := range []int{14, 13, 15, 12, 16} {
		expiry := days(start, n)
		scheduled := false
		for _, v := range s.Scheduled {
			if v == expiry && start.AddDate(0, 0, n).Weekday() != time.Saturday && start.AddDate(0, 0, n).Weekday() != time.Sunday {
				scheduled = true
			}
		}
		if !scheduled {
			continue
		}
		var best int64
		for _, d := range active {
			if !standard(d) || d.Expiry != expiry {
				continue
			}
			dist := abs(2_000_000*d.StrikeMilli - spot)
			if p.D == 0 || dist < best || dist == best && d.StrikeMilli < p.StrikeMilli {
				p.D, p.Expiry, p.StrikeMilli, best = n, expiry, d.StrikeMilli, dist
			}
		}
		if p.D != 0 {
			break
		}
	}
	if p.D == 0 {
		return p, "expiry"
	}
	count := map[string]int{}
	for _, d := range active {
		if !standard(d) || d.Expiry != p.Expiry || d.StrikeMilli != p.StrikeMilli {
			continue
		}
		count[d.Right]++
		if d.Right == "C" {
			if p.Call == "" || d.ID < p.Call {
				p.Call = d.ID
			}
		} else if p.Put == "" || d.ID < p.Put {
			p.Put = d.ID
		}
	}
	if count["C"] != 1 || count["P"] != 1 {
		return p, "missing_or_duplicate_leg"
	}
	return p, ""
}
