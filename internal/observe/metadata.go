package observe

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

// Metadata identifies an optional, already authorized same-session file.
// Never source quote fields from this file.
type Metadata struct {
	Source  string    `json:"source"`
	AsOf    time.Time `json:"as_of"`
	Matched int       `json:"matched"`
}

func enrich(dir string, ch *optionsdata.Chain, at time.Time) (*Metadata, error) {
	data, err := os.ReadFile(filepath.Join(dir, ch.Symbol+".json"))
	if err != nil {
		return nil, err
	}
	var m Metadata
	if err = json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	date := at.In(optionsdata.ExchangeLocation()).Format(time.DateOnly)
	if m.Source == "" || m.AsOf.After(at) || m.AsOf.In(optionsdata.ExchangeLocation()).Format(time.DateOnly) != date {
		return nil, fmt.Errorf("require sourced, same-day metadata available by observation time")
	}
	ref, err := optionsdata.ParseChainJSON(data, at)
	if err != nil {
		return nil, err
	}
	if ref.Symbol != ch.Symbol {
		return nil, fmt.Errorf("metadata symbol mismatch")
	}
	index := map[string]optionsdata.Contract{}
	for _, c := range ref.Contracts {
		if _, ok := index[c.ContractID]; ok || c.ContractID == "" {
			return nil, fmt.Errorf("missing or duplicate metadata ID")
		}
		if c.OpenInterestKnown {
			if _, err := time.Parse(time.DateOnly, c.OpenInterestDate); err != nil || c.OpenInterestDate > date || c.OpenInterest < 0 {
				return nil, fmt.Errorf("invalid dated OI for %s", c.ContractID)
			}
		}
		index[c.ContractID] = c
	}
	m.Matched = 0
	for i := range ch.Contracts {
		c := &ch.Contracts[i]
		v, ok := index[c.ContractID]
		if !ok {
			continue
		}
		if c.Strike != v.Strike || c.OptionType != v.OptionType || c.Expiration.Format(time.DateOnly) != v.Expiration.Format(time.DateOnly) {
			return nil, fmt.Errorf("metadata conflict for %s", c.ContractID)
		}
		if !c.OpenInterestKnown && v.OpenInterestKnown {
			c.OpenInterest, c.OpenInterestDate, c.OpenInterestKnown = v.OpenInterest, v.OpenInterestDate, true
		}
		if !c.DeliverableKnown && len(v.DeliverableDetails) > 0 {
			c.DeliverableDetails, c.DeliverableKnown = v.DeliverableDetails, true
			c.DeliverableShares, c.DeliverableType, c.Multiplier = v.DeliverableShares, v.DeliverableType, v.Multiplier
		}
		// Positive evidence from either source survives missing or contrary metadata.
		if v.Adjusted != nil && *v.Adjusted {
			c.Adjusted = v.Adjusted
		}
		m.Matched++
	}
	return &m, nil
}
