// Run from the repository root. This command has no network or order client.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	em "github.com/davidmiguel22573/options-scout/internal/expectedmove"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func run() error {
	path := flag.String("input", "", "normalized JSON archive")
	ledger := flag.String("ledger", "", "sealed JSON lines from -record")
	record := flag.Bool("record", false, "emit only the last signal for a prefix")
	md := flag.Bool("markdown", false, "emit Markdown summary")
	prior := flag.String("prior", "", "evaluation JSON for authorized confirmation")
	q := em.Request{}
	flag.BoolVar(&q.Confirmation, "confirmation", false, "separate confirmation window")
	flag.StringVar(&q.Authorization, "authorization", "", "confirmation authorization reference")
	flag.Parse()
	if e := em.Verify(); e != nil {
		return e
	}
	if flag.NArg() != 0 || *record && *md {
		return errors.New("invalid arguments")
	}
	r := em.Blocked()
	if *path != "" {
		f, e := os.Open(*path)
		if e != nil {
			return e
		}
		defer f.Close()
		a, hash, e := em.Import(f)
		if e != nil {
			return e
		}
		if *prior != "" {
			p, e := os.Open(*prior)
			if e != nil {
				return e
			}
			defer p.Close()
			if e = json.NewDecoder(p).Decode(&q.Prior); e != nil {
				return e
			}
		}
		if *record {
			s, e := em.Record(a, q, time.Now())
			if e != nil {
				return e
			}
			return json.NewEncoder(os.Stdout).Encode(s)
		}
		if *ledger != "" {
			l, e := os.Open(*ledger)
			if e != nil {
				return e
			}
			defer l.Close()
			q.Ledger = l
		}
		r, e = em.Run(a, hash, q, time.Now())
		if e != nil {
			return e
		}
	} else if *record || q.Confirmation {
		return errors.New("archive required")
	}
	if *md {
		_, e := fmt.Print(r.Markdown())
		return e
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}
