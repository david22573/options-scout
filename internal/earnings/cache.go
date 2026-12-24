package earnings

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultCachePath       = "data/earnings/finnhub_earnings_cache.json"
	DefaultCacheTTLMinutes = 720
	cacheFileVersion       = 1
)

type cacheFile struct {
	Version int                       `json:"version"`
	Source  string                    `json:"source"`
	Entries map[string]cacheFileEntry `json:"entries"`
}

type cacheFileEntry struct {
	FetchedAt string   `json:"fetched_at"`
	Coverage  Coverage `json:"coverage"`
}

// CachedFinnhubProvider wraps FinnhubProvider with a concurrency-safe disk TTL cache.
// Only verified known (non-unavailable) coverage entries are cached; errors and unavailable
// states are never cached and stale entries are never served as fresh.
type CachedFinnhubProvider struct {
	Inner        *FinnhubProvider
	CachePath    string
	TTL          time.Duration
	NowFn        func() time.Time
	ForceRefresh bool

	mu sync.Mutex
}

// NewCachedFinnhubFromEnv constructs a CachedFinnhubProvider using FINNHUB_API_KEY,
// EARNINGS_CACHE_PATH (default data/earnings/finnhub_earnings_cache.json), and
// EARNINGS_CACHE_TTL_MINUTES (default 720; invalid/non-positive values fall back to default).
func NewCachedFinnhubFromEnv() *CachedFinnhubProvider {
	cachePath := strings.TrimSpace(os.Getenv("EARNINGS_CACHE_PATH"))
	if cachePath == "" {
		cachePath = DefaultCachePath
	}
	ttlMinutes := DefaultCacheTTLMinutes
	if raw := strings.TrimSpace(os.Getenv("EARNINGS_CACHE_TTL_MINUTES")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			ttlMinutes = parsed
		}
	}
	return &CachedFinnhubProvider{
		Inner:     NewFinnhubFromEnv(),
		CachePath: cachePath,
		TTL:       time.Duration(ttlMinutes) * time.Minute,
	}
}

func (p *CachedFinnhubProvider) now() time.Time {
	if p != nil && p.NowFn != nil {
		return p.NowFn()
	}
	return time.Now()
}

func (p *CachedFinnhubProvider) effectiveTTL() time.Duration {
	if p == nil {
		return 0
	}
	if p.TTL < 0 {
		return 0
	}
	if p.TTL == 0 {
		return time.Duration(DefaultCacheTTLMinutes) * time.Minute
	}
	return p.TTL
}

func (p *CachedFinnhubProvider) cacheEnabled() bool {
	return p != nil && strings.TrimSpace(p.CachePath) != "" && p.effectiveTTL() > 0
}

// EffectiveTTLMinutes returns the active cache TTL rounded to minutes for CLI reporting.
func (p *CachedFinnhubProvider) EffectiveTTLMinutes() int {
	ttl := p.effectiveTTL()
	if ttl <= 0 {
		return 0
	}
	return int(ttl / time.Minute)
}

// HasFreshCache reports whether symbol currently has a valid, unexpired entry on disk.
func (p *CachedFinnhubProvider) HasFreshCache(symbol string) bool {
	if !p.cacheEnabled() {
		return false
	}
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if sym == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.lookupFreshLocked(sym, p.now())
	return ok
}

// EarningsCoverage implements Provider using the disk cache when fresh and falling back
// to FinnhubProvider on cache miss, expiry, or ForceRefresh.
func (p *CachedFinnhubProvider) EarningsCoverage(ctx context.Context, symbol string, asOf time.Time) (Coverage, error) {
	cov, _, err := p.EarningsCoverageWithCacheInfo(ctx, symbol, asOf)
	return cov, err
}

// EarningsCoverageWithCacheInfo returns coverage along with whether it was satisfied from a fresh cache hit.
func (p *CachedFinnhubProvider) EarningsCoverageWithCacheInfo(ctx context.Context, symbol string, asOf time.Time) (Coverage, bool, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	now := p.now()
	if asOf.IsZero() {
		asOf = now
	}

	if p.cacheEnabled() && !p.ForceRefresh {
		p.mu.Lock()
		cachedCov, ok := p.lookupFreshLocked(sym, now)
		p.mu.Unlock()
		if ok {
			cachedCov.AsOf = asOf.Format(time.RFC3339)
			return cachedCov, true, nil
		}
	}

	if p.Inner == nil || strings.TrimSpace(p.Inner.Token) == "" {
		return Unavailable(sym, asOf, FinnhubSource, ReasonTokenMissing), false, nil
	}

	cov, err := p.Inner.EarningsCoverage(ctx, sym, asOf)
	if err != nil {
		return Coverage{}, false, err
	}

	if p.cacheEnabled() && cov.Known && !cov.Unavailable {
		p.mu.Lock()
		saveErr := p.saveEntryLocked(sym, cov, p.now())
		p.mu.Unlock()
		if saveErr != nil {
			return Coverage{}, false, saveErr
		}
	}
	return cov, false, nil
}

func (p *CachedFinnhubProvider) lookupFreshLocked(sym string, now time.Time) (Coverage, bool) {
	cf := readCacheFileBestEffort(p.CachePath)
	entry, ok := cf.Entries[sym]
	if !ok {
		return Coverage{}, false
	}
	if !entry.Coverage.Known || entry.Coverage.Unavailable {
		return Coverage{}, false
	}
	fetchedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(entry.FetchedAt))
	if err != nil {
		return Coverage{}, false
	}
	elapsed := now.Sub(fetchedAt)
	if elapsed < 0 || elapsed > p.effectiveTTL() {
		return Coverage{}, false
	}
	return entry.Coverage, true
}

func (p *CachedFinnhubProvider) saveEntryLocked(sym string, cov Coverage, now time.Time) error {
	path := strings.TrimSpace(p.CachePath)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("earnings cache: mkdir: %w", err)
	}

	// Merge-on-save so concurrent processes or symbols do not clobber each other.
	cf := readCacheFileBestEffort(path)
	cf.Version = cacheFileVersion
	cf.Source = FinnhubSource
	if cf.Entries == nil {
		cf.Entries = make(map[string]cacheFileEntry)
	}
	cf.Entries[sym] = cacheFileEntry{
		FetchedAt: now.UTC().Format(time.RFC3339),
		Coverage:  cov,
	}

	encoded, err := json.MarshalIndent(cf, "", "  ")
	if err != nil {
		return fmt.Errorf("earnings cache: encode: %w", err)
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, ".finnhub-earnings-cache-*.tmp")
	if err != nil {
		return fmt.Errorf("earnings cache: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("earnings cache: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(encoded); err != nil {
		cleanup()
		return fmt.Errorf("earnings cache: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("earnings cache: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("earnings cache: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("earnings cache: rename temp file: %w", err)
	}
	return nil
}

func readCacheFileBestEffort(path string) cacheFile {
	empty := cacheFile{
		Version: cacheFileVersion,
		Source:  FinnhubSource,
		Entries: make(map[string]cacheFileEntry),
	}
	data, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil || len(data) == 0 {
		return empty
	}
	var cf cacheFile
	if err := json.Unmarshal(data, &cf); err != nil {
		return empty
	}
	if cf.Version != cacheFileVersion {
		return empty
	}
	if cf.Entries == nil {
		cf.Entries = make(map[string]cacheFileEntry)
	}
	if cf.Source == "" {
		cf.Source = FinnhubSource
	}
	return cf
}
