package replay

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

func TestCapturePreservesFutureNanosecondAndContractEvidence(t *testing.T) {
	at := time.Date(2026, 7, 6, 14, 30, 0, 500, time.UTC)
	ch := &optionsdata.Chain{
		Symbol: "PFE", Feed: "indicative", RequestedFeed: "indicative", FeedProvenance: "UNVERIFIED",
		Contracts: []optionsdata.Contract{{
			ContractID: "PFE260717P00025000", Expiration: at.AddDate(0, 0, 11), Strike: 25, OptionType: "put",
			QuoteTimestamp: at.Add(time.Nanosecond), RequestedFeed: "indicative", QuoteFeedProvenance: "UNVERIFIED", Indicative: true,
			Multiplier: 100, DeliverableKnown: true, DeliverableDetails: []optionsdata.Deliverable{{Symbol: "OTHER", Type: "equity", Amount: "100"}},
		}},
	}
	data, err := json.Marshal(serializeChain(ch, at))
	if err != nil {
		t.Fatal(err)
	}
	got, err := optionsdata.ParseChainJSON(data, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	c := got.Contracts[0]
	if !got.AsOf.Equal(at) || !c.QuoteTimestamp.Equal(at.Add(time.Nanosecond)) || !c.QuoteTimestamp.After(got.AsOf) {
		t.Fatalf("lost precision %v vs %v", got.AsOf, c.QuoteTimestamp)
	}
	if c.QuoteFeed != "" || c.QuoteFeedProvenance != "UNVERIFIED" || c.RequestedFeed != "indicative" || got.FeedProvenance != "UNVERIFIED" {
		t.Fatalf("changed provenance %+v", c)
	}
	if ok, reason := optionsdata.IsStandard100ShareContract(c, true); ok || reason != "NON_STANDARD_DELIVERABLE" {
		t.Fatalf("lost deliverable evidence %+v", c)
	}
}
