// Package earnings provides an official earnings-calendar adapter interface with explicit
// unavailable-data semantics. Unknown earnings coverage must remain a recommendation blocker.
package earnings

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	FinnhubSource      = "finnhub"
	ReasonTokenMissing = "FINNHUB_API_KEY_MISSING"
	DefaultSoonDays    = 21
	DefaultBaseURL     = "https://finnhub.io"
)

// Event is a single historical or upcoming earnings record from an official provider.
type Event struct {
	Symbol           string   `json:"symbol"`
	Date             string   `json:"date"`
	Hour             string   `json:"hour,omitempty"`
	Quarter          int      `json:"quarter,omitempty"`
	Year             int      `json:"year,omitempty"`
	EPSActual        *float64 `json:"eps_actual,omitempty"`
	EPSEstimate      *float64 `json:"eps_estimate,omitempty"`
	RevenueActual    *float64 `json:"revenue_actual,omitempty"`
	RevenueEstimate  *float64 `json:"revenue_estimate,omitempty"`
	PointInTimeKnown bool     `json:"point_in_time_known"`
}

// Coverage describes event coverage and point-in-time limitations for one symbol.
type Coverage struct {
	Symbol                      string  `json:"symbol"`
	AsOf                        string  `json:"as_of"`
	Source                      string  `json:"source"`
	Known                       bool    `json:"known"`
	Unavailable                 bool    `json:"unavailable"`
	Reason                      string  `json:"reason,omitempty"`
	PointInTime                 bool    `json:"point_in_time"`
	HistoricalUsableForForecast bool    `json:"historical_usable_for_forecast"`
	CoverageWindowStart         string  `json:"coverage_window_start,omitempty"`
	CoverageWindowEnd           string  `json:"coverage_window_end,omitempty"`
	NextEarningsDate            string  `json:"next_earnings_date,omitempty"`
	EarningsSoon                bool    `json:"earnings_soon"`
	Upcoming                    []Event `json:"upcoming,omitempty"`
	Historical                  []Event `json:"historical,omitempty"`
}

// Provider returns earnings coverage for a symbol as of a point in time.
type Provider interface {
	EarningsCoverage(ctx context.Context, symbol string, asOf time.Time) (Coverage, error)
}

// Unavailable returns an explicit unknown/unavailable coverage state (never "clear").
func Unavailable(symbol string, asOf time.Time, source, reason string) Coverage {
	return Coverage{
		Symbol:      strings.ToUpper(strings.TrimSpace(symbol)),
		AsOf:        asOf.Format(time.RFC3339),
		Source:      source,
		Known:       false,
		Unavailable: true,
		Reason:      reason,
	}
}

// FinnhubProvider implements Provider using Finnhub's official /api/v1/calendar/earnings endpoint.
type FinnhubProvider struct {
	Token          string
	BaseURL        string
	HTTPClient     *http.Client
	NowFn          func() time.Time
	LookbackDays   int
	LookaheadDays  int
	SoonWindowDays int
}

// NewFinnhubFromEnv builds a provider from FINNHUB_API_KEY. If absent it returns a provider that
// reports an explicit unavailable state rather than fabricating coverage.
func NewFinnhubFromEnv() *FinnhubProvider {
	return &FinnhubProvider{Token: strings.TrimSpace(os.Getenv("FINNHUB_API_KEY"))}
}

func (p *FinnhubProvider) soonDays() int {
	if p.SoonWindowDays > 0 {
		return p.SoonWindowDays
	}
	return DefaultSoonDays
}

// EarningsCoverage implements Provider. It returns an explicit Unavailable coverage (nil error)
// when credentials are missing, and never treats an empty response as verified clear coverage.
func (p *FinnhubProvider) EarningsCoverage(ctx context.Context, symbol string, asOf time.Time) (Coverage, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if asOf.IsZero() {
		asOf = time.Now()
	}
	if strings.TrimSpace(p.Token) == "" {
		return Unavailable(sym, asOf, FinnhubSource, ReasonTokenMissing), nil
	}
	lookback := p.LookbackDays
	if lookback <= 0 {
		lookback = 400
	}
	lookahead := p.LookaheadDays
	if lookahead <= 0 {
		lookahead = 120
	}
	from := asOf.AddDate(0, 0, -lookback).Format("2006-01-02")
	to := asOf.AddDate(0, 0, lookahead).Format("2006-01-02")
	base := strings.TrimRight(defaultStr(p.BaseURL, DefaultBaseURL), "/")
	u, err := url.Parse(base + "/api/v1/calendar/earnings")
	if err != nil {
		return Coverage{}, err
	}
	q := u.Query()
	q.Set("from", from)
	q.Set("to", to)
	q.Set("symbol", sym)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Coverage{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Finnhub-Token", p.Token)
	client := p.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		// Unwrap *url.Error so request URLs are never included in error messages or logs.
		if ue, ok := err.(*url.Error); ok && ue.Err != nil {
			err = ue.Err
		}
		return Coverage{}, fmt.Errorf("earnings: finnhub request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Coverage{}, err
	}
	if resp.StatusCode >= 400 {
		// Do not include request URL (it is token-free via header, but keep errors minimal).
		return Coverage{}, fmt.Errorf("earnings: finnhub http %d", resp.StatusCode)
	}
	cov, err := ParseFinnhubEarningsJSON(body, sym, asOf, p.soonDays())
	if err != nil {
		return Coverage{}, err
	}
	cov.CoverageWindowStart = from
	cov.CoverageWindowEnd = to
	return cov, nil
}

// ParseFinnhubEarningsJSON parses the official Finnhub earnings-calendar response for one symbol.
// Finnhub does not expose announcement revision timestamps, so all records are marked
// PointInTimeKnown=false and historical forecasts must not consume revised actuals.
func ParseFinnhubEarningsJSON(data []byte, symbol string, asOf time.Time, soonWindowDays int) (Coverage, error) {
	var payload struct {
		EarningsCalendar []struct {
			Date            string   `json:"date"`
			Hour            string   `json:"hour"`
			Quarter         int      `json:"quarter"`
			Year            int      `json:"year"`
			Symbol          string   `json:"symbol"`
			EPSActual       *float64 `json:"epsActual"`
			EPSEstimate     *float64 `json:"epsEstimate"`
			RevenueActual   *float64 `json:"revenueActual"`
			RevenueEstimate *float64 `json:"revenueEstimate"`
		} `json:"earningsCalendar"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return Coverage{}, fmt.Errorf("earnings: parse finnhub response: %w", err)
	}
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if sym == "" && len(payload.EarningsCalendar) > 0 {
		sym = strings.ToUpper(strings.TrimSpace(payload.EarningsCalendar[0].Symbol))
	}
	cov := Coverage{
		Symbol:                      sym,
		AsOf:                        asOf.Format(time.RFC3339),
		Source:                      FinnhubSource,
		Known:                       false,
		PointInTime:                 false,
		HistoricalUsableForForecast: false,
	}
	loc := time.FixedZone("ET", -5*3600)
	if l, err := time.LoadLocation("America/New_York"); err == nil {
		loc = l
	}
	asOfDate := asOf.In(loc).Format("2006-01-02")
	soonDays := soonWindowDays
	if soonDays <= 0 {
		soonDays = DefaultSoonDays
	}
	cutoff := asOf.In(loc).AddDate(0, 0, soonDays).Format("2006-01-02")
	for _, row := range payload.EarningsCalendar {
		rsym := strings.ToUpper(strings.TrimSpace(row.Symbol))
		if rsym != "" && rsym != sym {
			continue
		}
		date := strings.TrimSpace(row.Date)
		if _, err := time.Parse("2006-01-02", date); err != nil {
			continue
		}
		ev := Event{
			Symbol:           sym,
			Date:             date,
			Hour:             strings.ToLower(strings.TrimSpace(row.Hour)),
			Quarter:          row.Quarter,
			Year:             row.Year,
			EPSActual:        row.EPSActual,
			EPSEstimate:      row.EPSEstimate,
			RevenueActual:    row.RevenueActual,
			RevenueEstimate:  row.RevenueEstimate,
			PointInTimeKnown: false,
		}
		if date < asOfDate {
			cov.Historical = append(cov.Historical, ev)
		} else {
			cov.Upcoming = append(cov.Upcoming, ev)
		}
	}
	if len(cov.Historical) == 0 && len(cov.Upcoming) == 0 {
		cov.Unavailable = true
		cov.Reason = "NO_EARNINGS_DATA_RETURNED"
		return cov, nil
	}
	cov.Known = true
	// Pick the nearest upcoming event on/after the as-of date.
	var next *Event
	for i := range cov.Upcoming {
		ev := &cov.Upcoming[i]
		if next == nil || ev.Date < next.Date {
			next = ev
		}
	}
	if next != nil {
		cov.NextEarningsDate = next.Date
		cov.EarningsSoon = next.Date <= cutoff
	}
	return cov, nil
}

func defaultStr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
