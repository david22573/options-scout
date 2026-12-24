package observe

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const PilotBytes int64 = 100_000_000

// One immutable segment per key. The committed filenames ARE the checkpoint.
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
	if err := a.index(); err != nil {
		dir.Close()
		return nil, err
	}
	return a, nil
}

func (a *archive) index() error {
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
		if f.Size() > PilotBytes-a.used {
			a.used = PilotBytes
			return nil
		}
		a.used += reserved(f.Size())
		if strings.HasSuffix(f.Name(), ".jsonl.gz") {
			_, key, ok := strings.Cut(f.Name(), "_")
			if ok {
				a.keys[strings.TrimSuffix(key, ".jsonl.gz")] = true
			}
		}
	}
	return nil
}

// Reserve at least one 4 KiB block per nonempty file.
func reserved(n int64) int64 { return (n + 4095) / 4096 * 4096 }

func (a *archive) append(ctx context.Context, r Record, limit int64) (int64, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if err := json.NewEncoder(w).Encode(r); err != nil {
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
