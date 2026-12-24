package marketcalendar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestParseAlpacaCalendarAndEarlyCloseDST(t *testing.T) {
	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	raw := []byte(`[
		{"date":"2026-03-06","open":"09:30","close":"16:00","settlement_date":"2026-03-09"},
		{"date":"2026-03-09","open":"09:30","close":"16:00","settlement_date":"2026-03-10"},
		{"date":"2026-11-27","open":"09:30","close":"13:00","settlement_date":"2026-11-30"},
		{"date":"2026-07-03","open":"09:30","close":"13:00","settlement_date":"2026-07-07"}
	]`)
	frame, err := ParseAlpacaCalendarJSON(raw, now, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.Sessions) != 4 {
		t.Fatalf("sessions=%d want 4", len(frame.Sessions))
	}
	mar6, ok := frame.Session(time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC))
	if !ok {
		t.Fatal("2026-03-06 missing")
	}
	if _, off := mar6.Open.Zone(); off != -5*3600 {
		t.Fatalf("pre-DST open offset=%d want -18000", off)
	}
	mar9, ok := frame.Session(time.Date(2026, 3, 9, 12, 0, 0, 0, time.UTC))
	if !ok {
		t.Fatal("2026-03-09 missing")
	}
	if _, off := mar9.Open.Zone(); off != -4*3600 {
		t.Fatalf("post-DST open offset=%d want -14400", off)
	}
	nov27, ok := frame.Session(time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC))
	if !ok || !nov27.EarlyClose || nov27.Close.Hour() != 13 {
		t.Fatalf("early close not parsed: %+v", nov27)
	}
	if frame.IsTradingDay(time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("Saturday must not be a trading day")
	}
	if n := frame.CountTradingSessions("2026-03-06", "2026-03-09"); n != 1 {
		t.Fatalf("sessions after 03-06 through 03-09 = %d want 1", n)
	}
	if _, ok := frame.CloseTime(time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)); !ok {
		t.Fatal("July 3 early close missing")
	}
}

func TestAlpacaCalendarFetchCacheAndDeterministicReplay(t *testing.T) {
	var gotStart, gotEnd, gotKey, gotSecret string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/calendar" {
			http.NotFound(w, r)
			return
		}
		gotStart = r.URL.Query().Get("start")
		gotEnd = r.URL.Query().Get("end")
		gotKey = r.Header.Get("APCA-API-KEY-ID")
		gotSecret = r.Header.Get("APCA-API-SECRET-KEY")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"date":"2026-12-21","open":"09:30","close":"16:00"},{"date":"2026-12-22","open":"09:30","close":"16:00"},{"date":"2026-12-24","open":"09:30","close":"13:00"}]`))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 23, 4, 0, 0, 0, time.UTC)
	client := &AlpacaClient{APIKey: "test-key", APISecret: "test-secret", BaseURL: srv.URL, NowFn: func() time.Time { return now }}
	cache := filepath.Join(t.TempDir(), "calendar", "alpaca.json")
	frame, err := client.FetchAndCache(context.Background(), cache, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if gotStart != "2026-12-01" || gotEnd != "2026-12-31" || gotKey != "test-key" || gotSecret != "test-secret" {
		t.Fatalf("request params/auth wrong: %s %s %s %s", gotStart, gotEnd, gotKey, gotSecret)
	}
	if frame.Source != "GET /v2/calendar?start=2026-12-01&end=2026-12-31" || frame.RequestedStart != "2026-12-01" {
		t.Fatalf("frame metadata wrong: %+v", frame)
	}
	// Close test server so any replay network call would fail.
	srv.Close()
	replayed, err := LoadFrame(cache)
	if err != nil {
		t.Fatal(err)
	}
	if !replayed.IsTradingDay(time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("replayed calendar missing 2026-12-21")
	}
	c24, ok := replayed.Session(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))
	if !ok || !c24.EarlyClose || c24.Close.Hour() != 13 {
		t.Fatalf("replayed early close wrong: %+v", c24)
	}
	if replayed.IsTradingDay(time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("holiday absent from calendar must replay as non-trading day")
	}
}

func TestInvalidSessionClocks(t *testing.T) {
	for _, raw := range []string{
		`[{"date":"2026-07-06","open":"09:30","close":"15:75"}]`,
		`[{"date":"2026-07-06","open":"09:30","close":"2026-07-07T20:00:00Z"}]`,
		`[{"date":"2026-07-06","open":"09:30","close":"16:00"},{"date":"2026-07-06","open":"09:30","close":"13:00"}]`,
	} {
		if _, err := ParseAlpacaCalendarJSON([]byte(raw), time.Time{}, "test"); err == nil {
			t.Error(raw)
		}
	}
}
