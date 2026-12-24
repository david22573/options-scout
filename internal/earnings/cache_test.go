package earnings

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCachedFinnhubHitMissStaleForceRefreshAndPermissions(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Query().Get("token") != "" {
			t.Errorf("token must NEVER appear in query string: %v", r.URL.RawQuery)
		}
		if r.Header.Get("X-Finnhub-Token") != "secret-finnhub-token" {
			t.Errorf("missing or wrong X-Finnhub-Token header")
		}
		sym := r.URL.Query().Get("symbol")
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"earningsCalendar":[{"date":"2026-08-04","symbol":"%s","epsEstimate":0.71,"quarter":2,"year":2026}]}`, sym)
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "earnings", "cache.json")
	now := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)

	p := &CachedFinnhubProvider{
		Inner:     &FinnhubProvider{Token: "secret-finnhub-token", BaseURL: srv.URL},
		CachePath: cachePath,
		TTL:       2 * time.Hour,
		NowFn:     func() time.Time { return now },
	}

	// 1. First call fetches from Finnhub and writes cache.
	cov, cached, err := p.EarningsCoverageWithCacheInfo(context.Background(), "AAPL", now)
	if err != nil {
		t.Fatal(err)
	}
	if cached || !cov.Known || cov.Unavailable || cov.NextEarningsDate != "2026-08-04" {
		t.Fatalf("first fetch unexpected: cached=%v cov=%+v", cached, cov)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1", hits.Load())
	}
	if !p.HasFreshCache("AAPL") {
		t.Fatal("expected HasFreshCache(AAPL) == true")
	}

	// Verify file perms (no group/other bits) and that secret/URL is not written to disk.
	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Fatalf("cache file perms = %o, want no group/other bits (0600)", perm)
	}
	rawDisk, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawDisk), "secret-finnhub-token") || strings.Contains(string(rawDisk), srv.URL) {
		t.Fatalf("cache file leaked token or URL: %s", rawDisk)
	}

	// 2. Second call within TTL uses cache with ZERO HTTP calls, even with empty token.
	now2 := now.Add(30 * time.Minute)
	pNoToken := &CachedFinnhubProvider{
		Inner:     &FinnhubProvider{Token: "", BaseURL: srv.URL},
		CachePath: cachePath,
		TTL:       2 * time.Hour,
		NowFn:     func() time.Time { return now2 },
	}
	cov2, cached2, err := pNoToken.EarningsCoverageWithCacheInfo(context.Background(), "AAPL", now2)
	if err != nil {
		t.Fatal(err)
	}
	if !cached2 || !cov2.Known || cov2.AsOf != now2.Format(time.RFC3339) {
		t.Fatalf("cache hit unexpected: cached=%v cov=%+v", cached2, cov2)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected zero extra HTTP calls on cache hit, got %d", hits.Load())
	}

	// 3. Stale entry: empty token must NOT serve stale.
	nowStale := now.Add(3 * time.Hour)
	pNoToken.NowFn = func() time.Time { return nowStale }
	if pNoToken.HasFreshCache("AAPL") {
		t.Fatal("stale cache entry must not report fresh")
	}
	covStaleNoTok, cachedStaleNoTok, err := pNoToken.EarningsCoverageWithCacheInfo(context.Background(), "AAPL", nowStale)
	if err != nil {
		t.Fatal(err)
	}
	if cachedStaleNoTok || covStaleNoTok.Known || !covStaleNoTok.Unavailable || covStaleNoTok.Reason != ReasonTokenMissing {
		t.Fatalf("stale with missing token must return unavailable: cached=%v cov=%+v", cachedStaleNoTok, covStaleNoTok)
	}

	// 4. Stale entry with token refetches.
	p.NowFn = func() time.Time { return nowStale }
	cov3, cached3, err := p.EarningsCoverageWithCacheInfo(context.Background(), "AAPL", nowStale)
	if err != nil {
		t.Fatal(err)
	}
	if cached3 || !cov3.Known || hits.Load() != 2 {
		t.Fatalf("stale refetch failed: cached=%v hits=%d cov=%+v", cached3, hits.Load(), cov3)
	}

	// 5. ForceRefresh bypasses fresh cache read.
	p.ForceRefresh = true
	cov4, cached4, err := p.EarningsCoverageWithCacheInfo(context.Background(), "AAPL", nowStale)
	if err != nil {
		t.Fatal(err)
	}
	if cached4 || !cov4.Known || hits.Load() != 3 {
		t.Fatalf("ForceRefresh should refetch: cached=%v hits=%d", cached4, hits.Load())
	}
}

func TestCachedFinnhubErrorUnavailableAndCorruptFileHandling(t *testing.T) {
	var failMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMode.Load() {
			http.Error(w, "rate limit", http.StatusTooManyRequests)
			return
		}
		// Return empty earningsCalendar (unavailable).
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"earningsCalendar":[]}`))
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "cache.json")
	now := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)

	// Corrupt cache file is treated as empty without crashing.
	if err := os.WriteFile(cachePath, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &CachedFinnhubProvider{
		Inner:     &FinnhubProvider{Token: "tok", BaseURL: srv.URL},
		CachePath: cachePath,
		TTL:       time.Hour,
		NowFn:     func() time.Time { return now },
	}
	if p.HasFreshCache("MSFT") {
		t.Fatal("corrupt cache must not report fresh")
	}

	// Empty Finnhub response -> unavailable and NOT written to cache.
	cov, cached, err := p.EarningsCoverageWithCacheInfo(context.Background(), "MSFT", now)
	if err != nil {
		t.Fatal(err)
	}
	if cached || cov.Known || !cov.Unavailable {
		t.Fatalf("empty response must be unavailable: %+v", cov)
	}
	rawAfterEmpty, _ := os.ReadFile(cachePath)
	if string(rawAfterEmpty) != "{corrupt json" {
		t.Fatalf("unavailable response must not overwrite cache file: %q", rawAfterEmpty)
	}

	// HTTP error -> error returned, does not write cache, does not leak URL or token.
	failMode.Store(true)
	if _, err := p.EarningsCoverage(context.Background(), "MSFT", now); err == nil {
		t.Fatal("expected HTTP error")
	} else if strings.Contains(err.Error(), srv.URL) || strings.Contains(err.Error(), "tok") {
		t.Fatalf("error leaked URL or token: %v", err)
	}
}

func TestCachedFinnhubConcurrencyAndMergeOnSave(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sym := r.URL.Query().Get("symbol")
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"earningsCalendar":[{"date":"2026-08-15","symbol":"%s","epsEstimate":1.0,"quarter":2,"year":2026}]}`, sym)
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "concurrent.json")
	now := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	p := &CachedFinnhubProvider{
		Inner:     &FinnhubProvider{Token: "tok", BaseURL: srv.URL},
		CachePath: cachePath,
		TTL:       time.Hour,
		NowFn:     func() time.Time { return now },
	}

	syms := []string{"AAPL", "MSFT", "NVDA", "AMD", "META", "AMZN", "TSLA", "SOFI"}
	var wg sync.WaitGroup
	errCh := make(chan error, len(syms)*2)
	for _, s := range syms {
		for rep := 0; rep < 2; rep++ {
			wg.Add(1)
			go func(symbol string) {
				defer wg.Done()
				cov, err := p.EarningsCoverage(context.Background(), symbol, now)
				if err != nil {
					errCh <- err
					return
				}
				if !cov.Known || cov.Symbol != symbol {
					errCh <- fmt.Errorf("unexpected coverage for %s: %+v", symbol, cov)
				}
			}(s)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	// All symbols must be present in merged cache file.
	for _, s := range syms {
		if !p.HasFreshCache(s) {
			t.Fatalf("expected %s to remain cached after concurrent saves", s)
		}
	}
}

func TestNewCachedFinnhubFromEnvFallbacks(t *testing.T) {
	t.Setenv("EARNINGS_CACHE_PATH", "/tmp/custom_cache.json")
	t.Setenv("EARNINGS_CACHE_TTL_MINUTES", "invalid")
	p := NewCachedFinnhubFromEnv()
	if p.CachePath != "/tmp/custom_cache.json" {
		t.Fatalf("CachePath = %q, want /tmp/custom_cache.json", p.CachePath)
	}
	if p.EffectiveTTLMinutes() != DefaultCacheTTLMinutes {
		t.Fatalf("EffectiveTTLMinutes = %d, want %d on invalid env", p.EffectiveTTLMinutes(), DefaultCacheTTLMinutes)
	}

	t.Setenv("EARNINGS_CACHE_TTL_MINUTES", "90")
	p2 := NewCachedFinnhubFromEnv()
	if p2.EffectiveTTLMinutes() != 90 {
		t.Fatalf("EffectiveTTLMinutes = %d, want 90", p2.EffectiveTTLMinutes())
	}
}
