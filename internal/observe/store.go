package observe

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const PilotBytes int64 = 100_000_000

// One immutable segment per key. Only validated committed records form the checkpoint.
// Incomplete temp files count against the quota but never suppress a retry.
type archive struct {
	dir  *os.File
	keys map[string]bool
	used int64
}

func openArchive(path string) (*archive, error) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	a := &archive{dir: dir, keys: map[string]bool{}}
	if err := a.index(nil); err != nil {
		dir.Close()
		return nil, err
	}
	return a, nil
}

func (a *archive) index(visit func(Record, int64) error) error {
	if err := syscall.Flock(int(a.dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("lock observation directory: %w", err)
	}
	files, err := a.dir.Readdir(-1)
	if err != nil {
		return err
	}
	for _, f := range files {
		if !f.Mode().IsRegular() {
			return fmt.Errorf("expected dedicated flat archive, found %s", f.Name())
		}
		if f.Size() > PilotBytes {
			return fmt.Errorf("archive file exceeds pilot cap: %s", f.Name())
		}
		a.used += reserved(f.Size())
		if strings.HasSuffix(f.Name(), ".jsonl.gz") {
			record, err := checkpoint(filepath.Join(a.dir.Name(), f.Name()))
			if err != nil {
				return fmt.Errorf("invalid checkpoint %s: %w", f.Name(), err)
			}
			key := record.Key
			if a.keys[key] {
				return fmt.Errorf("duplicate checkpoint %s", key)
			}
			a.keys[key] = true
			if visit != nil {
				if err := visit(*record, f.Size()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Decode through EOF to verify the gzip trailer and reject a second record.
// A damaged checkpoint must neither suppress a retry nor be overwritten.
func checkpoint(path string) (*Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	limited := &io.LimitedReader{R: z, N: PilotBytes + 1}
	dec := json.NewDecoder(limited)
	var r Record
	if err := dec.Decode(&r); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF || limited.N == 0 {
		return nil, fmt.Errorf("expected one intact record")
	}
	if r.Version != 1 || r.Decision != "WAIT" || r.Chain == nil || r.Underlying == nil || r.Underlying.Symbol != r.Chain.Symbol ||
		len(r.Chain.Contracts) == 0 || r.Slot.IsZero() || r.Observed.Before(r.Slot) || r.Class != classify(r.Source, r.Chain) {
		return nil, fmt.Errorf("inconsistent record")
	}
	feed := r.OptionsFeed
	if feed == "" {
		// Earlier v1 records did not store the key's options feed separately.
		feed = r.Chain.RequestedFeed
		if r.Source == "replay" {
			feed = "fixture"
		}
	}
	if r.Source != "replay" && feed != r.Chain.RequestedFeed {
		return nil, fmt.Errorf("feed mismatch")
	}
	if r.Key != observationKey(r.Source, r.StockFeed, feed, r.Chain.Symbol, r.Slot) || filepath.Base(path) != r.Class+"_"+r.Key+".jsonl.gz" {
		return nil, fmt.Errorf("identity mismatch")
	}
	return &r, nil
}

// Reserve at least one 4 KiB block per nonempty file.
func reserved(n int64) int64 { return (n + 4095) / 4096 * 4096 }

func (a *archive) append(ctx context.Context, r Record, limit int64) (int64, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	data, err := json.Marshal(r)
	if err != nil {
		return 0, err
	}
	if int64(len(data))+1 > PilotBytes {
		return 0, fmt.Errorf("record exceeds checkpoint decode bound")
	}
	if _, err := w.Write(append(data, '\n')); err != nil {
		return 0, err
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	size := int64(buf.Len())
	if reserved(size) > limit-a.used {
		return 0, nil
	}
	tmp, err := os.CreateTemp(a.dir.Name(), ".incomplete-*")
	if err != nil {
		return 0, err
	}
	if _, err = tmp.Write(buf.Bytes()); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	path := filepath.Join(a.dir.Name(), r.Class+"_"+r.Key+".jsonl.gz")
	if err = os.Rename(tmp.Name(), path); err != nil {
		return 0, err
	}
	a.used += reserved(size)
	a.keys[r.Key] = true
	return size, a.dir.Sync()
}
