package observe

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/marketcalendar"
)

type Options struct {
	Source                 Source
	Calendar               *marketcalendar.Frame
	Symbols                []string
	StockFeed, OptionsFeed string
	Dir, MetadataDir       string
	Interval, Duration     time.Duration
	MaxObservations        int
	MaxBytes               int64
	DryRun                 bool
	Now                    func() time.Time
}

type Summary struct {
	Decision   string   `json:"decision"`
	Stop       string   `json:"stop"`
	DryRun     bool     `json:"dry_run"`
	Planned    []string `json:"planned,omitempty"`
	Written    int      `json:"written"`
	Duplicates int      `json:"duplicates"`
	Bytes      int64    `json:"compressed_bytes_written"`
	Reserved   int64    `json:"archive_reserved_bytes"`
}

var token = regexp.MustCompile("^[a-zA-Z0-9.]{1,20}$")

func (o Options) validate() error {
	if o.Source == nil || o.Calendar == nil || len(o.Calendar.Sessions) == 0 || len(o.Symbols) == 0 || o.Dir == "" {
		return fmt.Errorf("source, calendar sessions, symbols and dedicated directory required")
	}
	if o.Interval < time.Minute || o.Duration <= 0 || o.MaxObservations < 1 || o.MaxBytes < 1 || o.MaxBytes > PilotBytes {
		return fmt.Errorf("require interval >= 1m, positive duration and count, and storage between 1 and %d bytes", PilotBytes)
	}
	for _, v := range append([]string{o.Source.Name(), o.StockFeed, o.OptionsFeed}, o.Symbols...) {
		if !token.MatchString(v) || v == "." || v == ".." {
			return fmt.Errorf("invalid observation key component %q", v)
		}
	}
	prev := ""
	for _, s := range o.Calendar.Sessions {
		if s.Date <= prev || !s.Open.Before(exitTime(s)) ||
			s.Open.In(marketcalendar.ExchangeLocation()).Format(time.DateOnly) != s.Date ||
			s.Close.In(marketcalendar.ExchangeLocation()).Format(time.DateOnly) != s.Date {
			return fmt.Errorf("invalid or unordered calendar session %s", s.Date)
		}
		prev = s.Date
	}
	return nil
}

// Session-relative buckets survive restarts. Insert a close-minus-30m
// observation even when the ordinary cadence misses it. Never backfill.
func bucket(s marketcalendar.Session, now time.Time, interval time.Duration) (time.Time, time.Time) {
	slot := s.Open.Add(now.Sub(s.Open).Truncate(interval))
	next := slot.Add(interval)
	target := exitTime(s)
	if now.Before(target) && next.After(target) {
		next = target
	}
	if !now.Before(target) && slot.Before(target) {
		slot = target
	}
	if slot.Equal(target) && now.Before(target.Add(5*time.Minute)) && next.After(target.Add(5*time.Minute)) {
		next = target.Add(5 * time.Minute)
	}
	if next.After(s.Close) {
		next = s.Close
	}
	return slot, next
}

func observationKey(source, stock, feed, symbol string, slot time.Time) string {
	return fmt.Sprintf("v1-%s-%s-%s-%s-%d", source, stock, feed, symbol, slot.Unix())
}

func Run(ctx context.Context, o Options) (Summary, error) {
	return run(ctx, o, time.After)
}

// The offline rehearsal advances only the cadence timer. Real context deadlines still apply.
func run(ctx context.Context, o Options, after func(time.Duration) <-chan time.Time) (Summary, error) {
	out := Summary{Decision: "WAIT", DryRun: o.DryRun}
	if err := o.validate(); err != nil {
		return out, err
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	ctx, cancel := context.WithTimeout(ctx, o.Duration)
	defer cancel()
	var a *archive
	for {
		now := o.Now()
		s, ok := o.Calendar.Session(now)
		if !ok || now.Before(s.Open) || !now.Before(s.Close) {
			out.Stop = "outside_cached_session"
			return out, nil
		}
		slot, next := bucket(s, now, o.Interval)
		if !o.DryRun && a == nil {
			var err error
			a, err = openArchive(o.Dir)
			if err != nil {
				return out, err
			}
			defer a.dir.Close()
			out.Reserved = a.used
		}
		for _, symbol := range o.Symbols {
			if ctx.Err() != nil {
				out.Stop = "deadline"
				return out, ctx.Err()
			}
			if !o.Now().Before(next) {
				break
			}
			key := observationKey(o.Source.Name(), o.StockFeed, o.OptionsFeed, symbol, slot)
			if o.DryRun {
				out.Planned = append(out.Planned, key)
				if len(out.Planned) >= o.MaxObservations {
					break
				}
				continue
			}
			if a.keys[key] {
				out.Duplicates++
				continue
			}
			if a.used >= o.MaxBytes {
				out.Stop = "storage_limit"
				return out, nil
			}
			requestCtx, stop := context.WithTimeout(ctx, next.Sub(o.Now()))
			q, ch, err := o.Source.Observe(requestCtx, symbol)
			stop()
			if err != nil {
				return out, fmt.Errorf("observe %s: %w", symbol, err)
			}
			at := o.Now()
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if !at.Before(next) || at.Before(slot) {
				out.Stop = "missed_slot"
				return out, nil
			}
			if q == nil || ch == nil || q.Symbol != symbol || ch.Symbol != symbol || len(ch.Contracts) == 0 ||
				(o.Source.Name() != "replay" && ch.RequestedFeed != o.OptionsFeed) {
				return out, fmt.Errorf("missing or mismatched observation for %s", symbol)
			}
			var metadata *Metadata
			if o.MetadataDir != "" {
				metadata, err = enrich(o.MetadataDir, ch, at)
				if err != nil {
					return out, err
				}
			}
			r, err := o.record(key, slot, at, s, q, ch)
			if err != nil {
				return out, err
			}
			if err := ctx.Err(); err != nil {
				return out, err
			}
			r.Metadata = metadata
			size, err := a.append(ctx, r, o.MaxBytes)
			if err != nil {
				return out, err
			}
			if size == 0 {
				out.Stop = "storage_limit"
				return out, nil
			}
			out.Written++
			out.Bytes += size
			out.Reserved = a.used
			if out.Written >= o.MaxObservations {
				out.Stop = "observation_limit"
				return out, nil
			}
		}
		if o.DryRun || o.Source.Name() == "replay" {
			out.Stop = "single_pass"
			return out, nil
		}
		if !next.Before(s.Close) {
			out.Stop = "last_slot"
			return out, nil
		}
		wait := next.Sub(o.Now())
		if deadline, _ := ctx.Deadline(); wait >= time.Until(deadline) {
			out.Stop = "next_slot_beyond_duration"
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-after(wait):
		}
	}
}
