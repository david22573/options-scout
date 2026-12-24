package autodata

import (
	"context"
	"testing"
)

func TestObservationDoesNotFetchTradingMetadata(t *testing.T) {
	p, queries := newProvenanceFixture(t, "", nil)
	_, ch, err := p.Observe(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	if len(*queries) != 0 || ch.Entitlement != "UNVERIFIED" || ch.Contracts[0].OpenInterestKnown || ch.Contracts[0].DeliverableKnown || ch.Contracts[0].Rho != -.003 {
		t.Fatal(ch)
	}
}
