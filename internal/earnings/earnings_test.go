package earnings

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFinnhubCoverageParsesEventsAndFlagsPointInTimeUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/calendar/earnings" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Finnhub-Token") != "test-token" {
			t.Errorf("missing token header")
		}
		if r.URL.Query().Get("symbol") != "PFE" || r.URL.Query().Get("from") != "2025-11-18" || r.URL.Query().Get("to") != "2027-04-22" {
			t.Errorf("unexpected query: %v", r.URL.Query())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"earningsCalendar":[
			{"date":"2026-04-29","epsActual":0.82,"epsEstimate":0.78,"hour":"bmo","quarter":1,"revenueActual":15000000000,"revenueEstimate":14800000000,"symbol":"PFE","year":2026},
			{"date":"2026-08-04","epsActual":null,"epsEstimate":0.71,"hour":"bmo","quarter":2,"revenueActual":null,"revenueEstimate":14700000000,"symbol":"PFE","year":2026},
			{"date":"2027-02-02","epsActual":null,"epsEstimate":0.7,"hour":"bmo","quarter":3,"revenueActual":null,"revenueEstimate":14600000000,"symbol":"PFE","year":2027}
		]}`))
	}))
	defer srv.Close()
	asOf := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	p := &FinnhubProvider{Token: "test-token", BaseURL: srv.URL, SoonWindowDays: 7}
	cov, err := p.EarningsCoverage(context.Background(), "PFE", asOf)
	if err != nil {
		t.Fatal(err)
	}
	if !cov.Known || cov.Unavailable || cov.PointInTime || cov.HistoricalUsableForForecast {
		t.Fatalf("coverage flags wrong: %+v", cov)
	}
	if len(cov.Historical) != 2 || len(cov.Upcoming) != 1 || cov.NextEarningsDate != "2027-02-02" {
		t.Fatalf("event partition wrong: hist=%d up=%d next=%q", len(cov.Historical), len(cov.Upcoming), cov.NextEarningsDate)
	}
	if cov.EarningsSoon {
		t.Fatalf("past next date should not be soon: %+v", cov)
	}
	// Upcoming event within 21-day window becomes soon.
	asOf2 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	cov2, err := ParseFinnhubEarningsJSON([]byte(`{"earningsCalendar":[{"date":"2026-12-20","symbol":"PFE","epsEstimate":0.7,"quarter":4,"year":2026}]}`), "PFE", asOf2, 21)
	if err != nil {
		t.Fatal(err)
	}
	if !cov2.Known || !cov2.EarningsSoon || cov2.NextEarningsDate != "2026-12-20" {
		t.Fatalf("soon event not flagged: %+v", cov2)
	}
}

func TestFinnhubMissingTokenIsExplicitUnavailableNotClear(t *testing.T) {
	asOf := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	p := &FinnhubProvider{}
	cov, err := p.EarningsCoverage(context.Background(), "PFE", asOf)
	if err != nil {
		t.Fatal(err)
	}
	if cov.Known || !cov.Unavailable || cov.Reason != ReasonTokenMissing {
		t.Fatalf("missing token must be explicit unavailable: %+v", cov)
	}
	// Empty response must not be treated as verified clear coverage either.
	covEmpty, err := ParseFinnhubEarningsJSON([]byte(`{"earningsCalendar":[]}`), "PFE", asOf, 21)
	if err != nil {
		t.Fatal(err)
	}
	if covEmpty.Known || !covEmpty.Unavailable || covEmpty.Reason == "" {
		t.Fatalf("empty response must stay unknown/unavailable: %+v", covEmpty)
	}
}

func TestFinnhubHTTPErrorIsReturned(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	p := &FinnhubProvider{Token: "tok", BaseURL: srv.URL}
	if _, err := p.EarningsCoverage(context.Background(), "PFE", time.Now()); err == nil {
		t.Fatal("expected HTTP error")
	}
}
