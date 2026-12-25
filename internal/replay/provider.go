package replay

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/risk"
)

// ReplayProvider implements autodata.Provider strictly from local replay files (zero network calls).
type ReplayProvider struct {
	dir  string
	asOf time.Time
}

// NewReplayProvider returns an offline provider reading from dir with an optional asOf override.
func NewReplayProvider(dir string, asOf time.Time) *ReplayProvider {
	return &ReplayProvider{
		dir:  dir,
		asOf: asOf,
	}
}

func (r *ReplayProvider) Name() string {
	return "replay"
}

func (r *ReplayProvider) Dir() string {
	return r.dir
}

func (r *ReplayProvider) Quote(symbol string) (*marketdata.Quote, error) {
	uf, err := r.loadUnderlying(symbol)
	if err != nil {
		return nil, err
	}
	if uf.Quote == nil {
		return nil, fmt.Errorf("replay: missing quote for %s", symbol)
	}
	q := *uf.Quote
	return &q, nil
}

func (r *ReplayProvider) DailyCandles(symbol string, count int) ([]marketdata.Candle, error) {
	uf, err := r.loadUnderlying(symbol)
	if err != nil {
		return nil, err
	}
	return tailCandles(uf.Daily, count), nil
}

func (r *ReplayProvider) IntradayCandles(symbol, resolution string, count int) ([]marketdata.Candle, error) {
	uf, err := r.loadUnderlying(symbol)
	if err != nil {
		return nil, err
	}
	return tailCandles(uf.Intraday, count), nil
}

func (r *ReplayProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	path := filepath.Join(r.dir, "chains", sym+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("replay: read chain %s: %w", path, err)
	}
	asOf := r.effectiveAsOf()
	return optionsdata.ParseChainJSON(data, asOf)
}

func (r *ReplayProvider) MarketClock() (*autodata.ClockInfo, error) {
	path := filepath.Join(r.dir, "clock.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if !r.asOf.IsZero() {
			return &autodata.ClockInfo{Timestamp: r.asOf}, nil
		}
		return nil, fmt.Errorf("replay: read clock %s: %w", path, err)
	}
	var cf ClockFixture
	if err := json.Unmarshal(data, &cf); err != nil {
		return nil, fmt.Errorf("replay: parse clock %s: %w", path, err)
	}
	ts := cf.Timestamp
	if !r.asOf.IsZero() {
		ts = r.asOf
	}
	return &autodata.ClockInfo{
		Timestamp: ts,
		IsOpen:    cf.IsOpen,
		NextOpen:  cf.NextOpen,
		NextClose: cf.NextClose,
	}, nil
}

// EventCoverage loads optional earnings/news coverage metadata for a symbol.
// Returns (nil, nil) if no event file exists so callers treat coverage as UNKNOWN rather than fabricating clear status.
func (r *ReplayProvider) EventCoverage(symbol string) (*EventFixture, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	path := filepath.Join(r.dir, "events", sym+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("replay: read events %s: %w", path, err)
	}
	var ef EventFixture
	if err := json.Unmarshal(data, &ef); err != nil {
		return nil, fmt.Errorf("replay: parse events %s: %w", path, err)
	}
	// Enforce invariant: news annotations can never override hard gates.
	for i := range ef.News {
		ef.News[i].CannotOverrideHardGates = true
	}
	return &ef, nil
}

// AccountState loads an optional account_state.json from the replay directory.
func (r *ReplayProvider) AccountState() (*risk.AccountState, error) {
	path := filepath.Join(r.dir, "account_state.json")
	state, err := risk.LoadAccountState(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return state, nil
}

// ExposureEvents loads an optional exposure_ledger.jsonl from the replay directory.
func (r *ReplayProvider) ExposureEvents() ([]risk.ExposureEvent, error) {
	path := filepath.Join(r.dir, "exposure_ledger.jsonl")
	events, err := risk.LoadExposureEvents(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return events, err
}

// Manifest loads an optional manifest.json from the replay directory.
func (r *ReplayProvider) Manifest() (*Manifest, error) {
	path := filepath.Join(r.dir, "manifest.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// LoadExitQuotes loads an exit quote snapshot if present for symbol.
func (r *ReplayProvider) LoadExitQuotes(symbol string) (*ExitQuoteSnapshot, error) {
	return r.loadExitQuoteFile(strings.ToUpper(strings.TrimSpace(symbol)) + ".json")
}

// LoadExitQuotesFor looks up exit quotes in specificity order:
// <OBSERVATION_ID>.json, <SYMBOL>_<EXIT_DATE>.json, then <SYMBOL>.json.
func (r *ReplayProvider) LoadExitQuotesFor(obsID, symbol, exitDate string) (*ExitQuoteSnapshot, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	candidates := []string{}
	if id := strings.TrimSpace(obsID); id != "" {
		candidates = append(candidates, id+".json")
	}
	if ed := strings.TrimSpace(exitDate); ed != "" && sym != "" {
		candidates = append(candidates, sym+"_"+ed+".json")
	}
	if sym != "" {
		candidates = append(candidates, sym+".json")
	}
	for _, name := range candidates {
		eq, err := r.loadExitQuoteFile(name)
		if err != nil {
			return nil, err
		}
		if eq != nil {
			return eq, nil
		}
	}
	return nil, nil
}

func (r *ReplayProvider) loadExitQuoteFile(name string) (*ExitQuoteSnapshot, error) {
	path := filepath.Join(r.dir, "exit_quotes", name)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var eq ExitQuoteSnapshot
	if err := json.Unmarshal(data, &eq); err != nil {
		return nil, err
	}
	return &eq, nil
}

func (r *ReplayProvider) effectiveAsOf() time.Time {
	if !r.asOf.IsZero() {
		return r.asOf
	}
	if clock, err := r.MarketClock(); err == nil && clock != nil && !clock.Timestamp.IsZero() {
		return clock.Timestamp
	}
	return time.Now()
}

func (r *ReplayProvider) loadUnderlying(symbol string) (*UnderlyingFixture, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	path := filepath.Join(r.dir, "underlying", sym+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("replay: read underlying %s: %w", path, err)
	}
	var uf UnderlyingFixture
	if err := json.Unmarshal(data, &uf); err != nil {
		return nil, fmt.Errorf("replay: parse underlying %s: %w", path, err)
	}
	return &uf, nil
}

func tailCandles(in []marketdata.Candle, count int) []marketdata.Candle {
	if count <= 0 || len(in) <= count {
		out := make([]marketdata.Candle, len(in))
		copy(out, in)
		return out
	}
	out := make([]marketdata.Candle, count)
	copy(out, in[len(in)-count:])
	return out
}
