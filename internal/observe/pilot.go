package observe

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/marketcalendar"
)

// Fixed independently of the contents of the archive. Never replace a gap
// with the next observed day.
var pilotSymbols = []string{"SPY", "QQQ", "IWM", "F", "PFE", "SOFI", "NU", "T", "BAC", "INTC"}
var pilotDates = []string{
	"2027-01-04", "2027-01-05", "2027-01-06", "2027-01-07", "2027-01-08",
	"2027-01-11", "2027-01-12", "2027-01-13", "2027-01-14", "2027-01-15",
	"2027-01-19", "2027-01-20", "2027-01-21", "2027-01-22", "2027-01-25",
	"2027-01-26", "2027-01-27", "2027-01-28", "2027-01-29", "2027-02-01",
}

const pilotSlots = 13

func pilotOpen(day string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", day+" 09:30", marketcalendar.ExchangeLocation())
	if err != nil {
		panic(err)
	}
	return t
}

type PilotReport struct {
	Evidence           string                    `json:"evidence"`
	Decision           string                    `json:"decision"`
	Status             string                    `json:"status"`
	Scheduled          int                       `json:"scheduled"`
	ByClass            map[string]int            `json:"scheduled_records_by_class"`
	Unconfirmed        int                       `json:"selected_without_full_returned_feed_proof"`
	BySymbol           map[string]int            `json:"complete_sessions_by_symbol"`
	Excluded           int                       `json:"outside_schedule_or_source"`
	Recorded           int                       `json:"recorded"`
	Completed          int                       `json:"completed"`
	PlannedSymbolDays  int                       `json:"planned_symbol_sessions"`
	CompleteSymbolDays int                       `json:"complete_symbol_sessions"`
	CompleteDays       int                       `json:"complete_watchlist_sessions"`
	Gaps               map[string]map[string]int `json:"incomplete_symbol_sessions_by_slot_cause"`
	Pairs              int                       `json:"recorded_pair_diagnostics"`
	Rejections         map[string]int            `json:"individual_pair_rejections"`
	RecordWarnings     map[string]int            `json:"record_reasons"`
	Bytes              int64                     `json:"compressed_record_bytes"`
	Reserved           int64                     `json:"archive_reserved_bytes"`
	Results            []*PilotArm               `json:"complete_only"`
	MarketFrequency    *float64                  `json:"market_opportunity_frequency"`
	ExpectedValue      *float64                  `json:"expected_value_usd"`
}

type pilotSession struct {
	slots map[time.Time]string
	hits  []pilotHit
}

// PilotReportFor reads the same locked, verified checkpoints as Run without
// creating a directory or modifying the archive. Only the prespecified
// indicative stream contributes. Synthetic data requires explicit selection.
func PilotReportFor(path string, synthetic bool, causes map[string]string) (*PilotReport, error) {
	source, stock, evidence := "alpaca", "iex", "INDICATIVE_EXPLORATORY_ONLY"
	if synthetic {
		source, stock, evidence = "synthetic", "fixture", "SYNTHETIC_EXPLORATORY_ONLY"
	}
	n := len(pilotDates) * len(pilotSymbols)
	p := &PilotReport{Evidence: evidence, Decision: "WAIT", Status: "INCONCLUSIVE", Scheduled: n * pilotSlots, PlannedSymbolDays: n,
		ByClass:  map[string]int{"indicative": 0, "verified-opra": 0, "unverified": 0, "replay": 0, "synthetic": 0},
		BySymbol: map[string]int{}, Gaps: map[string]map[string]int{}, Rejections: map[string]int{}, RecordWarnings: map[string]int{}}
	sessions := map[string]*pilotSession{}
	for _, day := range pilotDates {
		for _, sym := range pilotSymbols {
			p.BySymbol[sym] = 0
			sessions[day+"/"+sym] = &pilotSession{slots: map[time.Time]string{}}
		}
	}
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	a := archive{dir: dir, keys: map[string]bool{}}
	err = a.index(func(r Record, size int64) error {
		p.Bytes += size
		local := r.Slot.In(marketcalendar.ExchangeLocation())
		day := local.Format(time.DateOnly)
		ss := sessions[day+"/"+r.Chain.Symbol]
		if ss == nil {
			p.Excluded++
			return nil
		}
		offset := local.Sub(pilotOpen(day))
		if offset < 0 || offset >= pilotSlots*30*time.Minute || offset%(30*time.Minute) != 0 {
			p.Excluded++
			return nil
		}
		class := r.Class
		switch r.Source {
		case "synthetic":
			class = "synthetic"
		case "alpaca", "replay":
		default:
			p.Excluded++
			return nil
		}
		p.ByClass[class]++
		if r.Source != source || r.StockFeed != stock || r.Class != "indicative" || r.Chain.RequestedFeed != "indicative" {
			return nil
		}
		if _, seen := ss.slots[local]; seen {
			return fmt.Errorf("duplicate pilot slot %s", r.Key)
		}
		p.Recorded++
		if r.Chain.ReturnedFeed != "indicative" || r.Chain.FeedProvenance != "RETURNED" || r.Chain.Entitlement != "VERIFIED" {
			p.Unconfirmed++
		}
		p.addRecord(r, ss, local, offset)
		return nil
	})
	if err != nil {
		return nil, err
	}
	p.Reserved = a.used
	if err := p.finish(sessions, causes); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *PilotReport) addRecord(r Record, ss *pilotSession, local time.Time, offset time.Duration) {
	cause := pilotGap(r, offset)
	ss.slots[local] = cause
	for _, reason := range r.Reasons {
		p.RecordWarnings[reason]++
	}
	for _, ev := range r.Pairs {
		p.Pairs++
		for _, reason := range ev.Reasons {
			p.Rejections[reason]++
		}
		if cause == "" {
			if hit, ok := pricedHit(ev, local); ok {
				ss.hits = append(ss.hits, hit)
			}
		}
	}
	if cause == "" {
		p.Completed++
	}
}

func (p *PilotReport) finish(sessions map[string]*pilotSession, causes map[string]string) error {
	used := 0
	for _, day := range pilotDates {
		whole := true
		open := pilotOpen(day)
		for _, sym := range pilotSymbols {
			key := day + "/" + sym
			ss := sessions[key]
			gaps := map[string]int{}
			for i := range pilotSlots {
				slot := open.Add(time.Duration(i) * 30 * time.Minute)
				cause, found := ss.slots[slot]
				if !found {
					cause = "missing_slot"
					if v, ok := causes[key+"/"+slot.Format("15:04")]; ok {
						if !slices.Contains([]string{"failed_request", "stopped_pass", "storage_stop", "missed_slot"}, v) {
							return fmt.Errorf("invalid gap cause")
						}
						cause = v
						used++
					}
				}
				if cause != "" {
					gaps[cause]++
				}
			}
			if len(gaps) > 0 {
				whole = false
				p.Gaps[key] = gaps
				continue
			}
			p.CompleteSymbolDays++
			p.BySymbol[sym]++
		}
		if whole {
			p.CompleteDays++
		}
	}
	if used != len(causes) {
		return fmt.Errorf("cause does not refer to a missing scheduled slot")
	}
	if p.CompleteDays == len(pilotDates) {
		p.Status = "COMPLETE_EXPLORATORY_ONLY"
	}
	if p.CompleteSymbolDays > 0 {
		p.Results = pilotResults(sessions, p.Gaps)
	}
	return nil
}

func pilotGap(r Record, offset time.Duration) string {
	ch := r.Chain
	if ch.Partial || ch.CoverageStatus != "COMPLETE" {
		return "partial_chain"
	}
	if ch.ReturnedFeed != "" && ch.ReturnedFeed != "indicative" || ch.Entitlement == "MISMATCH" {
		return "feed_mismatch"
	}
	age := r.Observed.Sub(r.Slot)
	if age >= 30*time.Minute || offset == 6*time.Hour && (age >= 5*time.Minute || r.Exit == nil || !r.Exit.Target.Equal(r.Slot)) {
		return "late_or_missing_slot_target"
	}
	if ch.AsOf.IsZero() || r.Underlying.Timestamp.IsZero() {
		return "unknown_timestamp"
	}
	if r.Underlying.Last <= 0 || ch.AsOf.After(r.Observed) || r.Underlying.Timestamp.After(r.Observed) {
		return "invalid_snapshot"
	}
	if r.Observed.Sub(r.Underlying.Timestamp) > 5*time.Minute || r.Observed.Sub(ch.AsOf) > 5*time.Minute {
		return "stale_snapshot"
	}
	for _, c := range ch.Contracts {
		if c.QuoteFeed != "" && c.QuoteFeed != "indicative" {
			return "feed_mismatch"
		}
		if c.QuoteTimestamp.IsZero() {
			return "unknown_timestamp"
		}
		if c.QuoteTimestamp.After(r.Observed) {
			return "future_quote"
		}
	}
	return ""
}
