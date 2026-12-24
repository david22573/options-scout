// Package marketcalendar integrates the official Alpaca /v2/calendar endpoint, caches
// trading sessions and early closes, and supports deterministic offline calendar replay.
package marketcalendar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultBaseURL = "https://paper-api.alpaca.markets"
	DefaultSource  = "alpaca:/v2/calendar"
)

var locOnce sync.Once
var exchangeLoc *time.Location

// ExchangeLocation returns America/New_York with a fixed EST fallback if tzdata is unavailable.
func ExchangeLocation() *time.Location {
	locOnce.Do(func() {
		loc, err := time.LoadLocation("America/New_York")
		if err != nil {
			exchangeLoc = time.FixedZone("EST", -5*3600)
			return
		}
		exchangeLoc = loc
	})
	return exchangeLoc
}

// Session is a single exchange trading session in exchange-local time.
type Session struct {
	Date           string    `json:"date"`
	Open           time.Time `json:"open"`
	Close          time.Time `json:"close"`
	SettlementDate string    `json:"settlement_date,omitempty"`
	EarlyClose     bool      `json:"early_close,omitempty"`
}

// Frame is a cached, deterministic trading calendar snapshot.
type Frame struct {
	Source         string    `json:"source"`
	FetchedAt      time.Time `json:"fetched_at"`
	RequestedStart string    `json:"requested_start,omitempty"`
	RequestedEnd   string    `json:"requested_end,omitempty"`
	Timezone       string    `json:"timezone"`
	Sessions       []Session `json:"sessions"`
}

type indexCache struct {
	once sync.Once
	by   map[string]Session
}

var frameIndexes sync.Map // *Frame -> *indexCache

func (f *Frame) index() map[string]Session {
	if f == nil {
		return nil
	}
	ic := &indexCache{}
	got, _ := frameIndexes.LoadOrStore(f, ic)
	c := got.(*indexCache)
	c.once.Do(func() {
		c.by = make(map[string]Session, len(f.Sessions))
		for _, s := range f.Sessions {
			c.by[s.Date] = s
		}
	})
	return c.by
}

// Session returns the trading session for the exchange-local calendar date.
func (f *Frame) Session(date time.Time) (Session, bool) {
	if f == nil || date.IsZero() {
		return Session{}, false
	}
	s, ok := f.index()[date.In(ExchangeLocation()).Format("2006-01-02")]
	return s, ok
}

// IsTradingDay reports whether the exchange-local date has a trading session.
func (f *Frame) IsTradingDay(date time.Time) bool {
	_, ok := f.Session(date)
	return ok
}

// CloseTime returns the session close time for the exchange-local date.
func (f *Frame) CloseTime(date time.Time) (time.Time, bool) {
	s, ok := f.Session(date)
	if !ok {
		return time.Time{}, false
	}
	return s.Close, true
}

// OpenTime returns the session open time for the exchange-local date.
func (f *Frame) OpenTime(date time.Time) (time.Time, bool) {
	s, ok := f.Session(date)
	if !ok {
		return time.Time{}, false
	}
	return s.Open, true
}

// SessionsBetween returns trading sessions with dates in [startDate, endDate] inclusive.
func (f *Frame) SessionsBetween(startDate, endDate string) []Session {
	if f == nil {
		return nil
	}
	out := make([]Session, 0)
	for _, s := range f.Sessions {
		if s.Date >= startDate && s.Date <= endDate {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

// CountTradingSessions counts sessions strictly after startDate and up to endDate.
func (f *Frame) CountTradingSessions(afterDate, throughDate string) int {
	if f == nil {
		return 0
	}
	n := 0
	for _, s := range f.Sessions {
		if s.Date > afterDate && s.Date <= throughDate {
			n++
		}
	}
	return n
}

// ParseAlpacaCalendarJSON parses GET /v2/calendar output into a deterministic Frame.
// Accepts the documented array response and an object wrapper with "calendar" (defensive).
func ParseAlpacaCalendarJSON(data []byte, fetchedAt time.Time, source string) (*Frame, error) {
	type row struct {
		Date           string `json:"date"`
		Open           string `json:"open"`
		Close          string `json:"close"`
		SettlementDate string `json:"settlement_date,omitempty"`
	}
	var rows []row
	if err := json.Unmarshal(data, &rows); err != nil {
		var wrapped struct {
			Calendar []row `json:"calendar"`
		}
		if err2 := json.Unmarshal(data, &wrapped); err2 != nil || len(wrapped.Calendar) == 0 {
			return nil, fmt.Errorf("marketcalendar: parse alpaca calendar: %w", err)
		}
		rows = wrapped.Calendar
	}
	loc := ExchangeLocation()
	frame := &Frame{
		Source:    defaultStr(source, DefaultSource),
		FetchedAt: fetchedAt,
		Timezone:  "America/New_York",
		Sessions:  make([]Session, 0, len(rows)),
	}
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		d := strings.TrimSpace(r.Date)
		if _, err := time.Parse("2006-01-02", d); err != nil {
			return nil, fmt.Errorf("marketcalendar: invalid session date %q: %w", r.Date, err)
		}
		if seen[d] {
			return nil, fmt.Errorf("marketcalendar: duplicate date %s", d)
		}
		open, err := parseDateClock(d, r.Open, loc)
		if err != nil {
			return nil, fmt.Errorf("marketcalendar: invalid open %q on %s: %w", r.Open, d, err)
		}
		closeT, err := parseDateClock(d, r.Close, loc)
		if err != nil {
			return nil, fmt.Errorf("marketcalendar: invalid close %q on %s: %w", r.Close, d, err)
		}
		if !closeT.After(open) {
			return nil, fmt.Errorf("marketcalendar: close not after open on %s", d)
		}
		early := closeT.Hour() < 16
		frame.Sessions = append(frame.Sessions, Session{
			Date:           d,
			Open:           open,
			Close:          closeT,
			SettlementDate: strings.TrimSpace(r.SettlementDate),
			EarlyClose:     early,
		})
		seen[d] = true
	}
	sort.Slice(frame.Sessions, func(i, j int) bool { return frame.Sessions[i].Date < frame.Sessions[j].Date })
	return frame, nil
}

func parseDateClock(dateStr, clock string, loc *time.Location) (time.Time, error) {
	c := strings.TrimSpace(clock)
	if c == "" {
		return time.Time{}, fmt.Errorf("empty clock")
	}
	if strings.Contains(c, "T") {
		if ts, err := time.Parse(time.RFC3339, c); err == nil {
			if ts.In(loc).Format(time.DateOnly) != dateStr {
				return time.Time{}, fmt.Errorf("clock outside session date")
			}
			return ts.In(loc), nil
		}
	}
	parts := strings.Split(c, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return time.Time{}, fmt.Errorf("unsupported clock format %q", clock)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil {
		return time.Time{}, err
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil {
		return time.Time{}, err
	}
	sec := 0
	if len(parts) == 3 {
		sec, err = strconv.Atoi(parts[2])
		if err != nil {
			return time.Time{}, err
		}
	}
	if h < 0 || h > 23 || m < 0 || m > 59 || sec < 0 || sec > 59 {
		return time.Time{}, fmt.Errorf("invalid clock %q", clock)
	}
	y, _ := strconv.Atoi(dateStr[0:4])
	mo, _ := strconv.Atoi(dateStr[5:7])
	d, _ := strconv.Atoi(dateStr[8:10])
	return time.Date(y, time.Month(mo), d, h, m, sec, 0, loc), nil
}

// AlpacaClient fetches /v2/calendar read-only with configured credentials.
type AlpacaClient struct {
	APIKey     string
	APISecret  string
	BaseURL    string
	HTTPClient *http.Client
	NowFn      func() time.Time
}

// Fetch retrieves the official Alpaca trading calendar for [startDate, endDate] (YYYY-MM-DD).
func (c *AlpacaClient) Fetch(ctx context.Context, startDate, endDate string) (*Frame, error) {
	if _, err := time.Parse("2006-01-02", startDate); err != nil {
		return nil, fmt.Errorf("invalid start date %q (want YYYY-MM-DD)", startDate)
	}
	if _, err := time.Parse("2006-01-02", endDate); err != nil {
		return nil, fmt.Errorf("invalid end date %q (want YYYY-MM-DD)", endDate)
	}
	base := defaultStr(strings.TrimRight(c.BaseURL, "/"), DefaultBaseURL)
	u, err := url.Parse(base + "/v2/calendar")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("start", startDate)
	q.Set("end", endDate)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.APIKey != "" {
		req.Header.Set("APCA-API-KEY-ID", c.APIKey)
	}
	if c.APISecret != "" {
		req.Header.Set("APCA-API-SECRET-KEY", c.APISecret)
	}
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("marketcalendar: request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		var apiErr struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &apiErr)
		if apiErr.Message != "" {
			return nil, fmt.Errorf("marketcalendar: http %d: %s", resp.StatusCode, apiErr.Message)
		}
		return nil, fmt.Errorf("marketcalendar: http %d", resp.StatusCode)
	}
	nowFn := c.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	frame, err := ParseAlpacaCalendarJSON(body, nowFn().UTC(), "GET /v2/calendar?start="+startDate+"&end="+endDate)
	if err != nil {
		return nil, err
	}
	frame.RequestedStart = startDate
	frame.RequestedEnd = endDate
	return frame, nil
}

// FetchAndCache fetches the calendar and atomically writes the cache file.
func (c *AlpacaClient) FetchAndCache(ctx context.Context, cachePath, startDate, endDate string) (*Frame, error) {
	frame, err := c.Fetch(ctx, startDate, endDate)
	if err != nil {
		return nil, err
	}
	if err := SaveFrame(cachePath, frame); err != nil {
		return nil, err
	}
	return frame, nil
}

// SaveFrame writes the calendar frame atomically to path.
func SaveFrame(path string, frame *Frame) error {
	if frame == nil {
		return fmt.Errorf("marketcalendar: nil frame")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(frame, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadFrame reads a cached calendar frame for deterministic offline replay (no network).
func LoadFrame(path string) (*Frame, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var frame Frame
	if err := json.Unmarshal(data, &frame); err != nil {
		return nil, fmt.Errorf("marketcalendar: parse cache %s: %w", path, err)
	}
	if frame.Timezone == "" {
		frame.Timezone = "America/New_York"
	}
	for i := range frame.Sessions {
		frame.Sessions[i].Date = strings.TrimSpace(frame.Sessions[i].Date)
	}
	return &frame, nil
}

func defaultStr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
