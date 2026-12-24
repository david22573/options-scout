package optionsdata

import "testing"

func TestStandardDeliverableDetails(t *testing.T) {
	base := Contract{ContractID: "PFE260717P00025000", Multiplier: 100, DeliverableShares: 100,
		DeliverableKnown:   true,
		DeliverableDetails: []Deliverable{{Type: "equity", Symbol: "PFE", Amount: "100", AllocationPercentage: "100"}}}
	if ok, r := IsStandard100ShareContract(base, true); !ok {
		t.Fatalf("100-share equity deliverable should pass: %s", r)
	}
	cases := map[string]Deliverable{
		"short": {Type: "equity", Amount: "50", AllocationPercentage: "100"},
		"cash":  {Type: "cash", Amount: "100", AllocationPercentage: "100"},
		"alloc": {Type: "equity", Amount: "100", AllocationPercentage: "50"},
	}
	for name, d := range cases {
		c := base
		c.DeliverableDetails = []Deliverable{d}
		if ok, _ := IsStandard100ShareContract(c, true); ok {
			t.Fatalf("%s deliverable should be rejected", name)
		}
	}
	multi := base
	multi.DeliverableDetails = []Deliverable{
		{Type: "equity", Amount: "100", AllocationPercentage: "50"},
		{Type: "cash", Amount: "100", AllocationPercentage: "50"},
	}
	if ok, _ := IsStandard100ShareContract(multi, true); ok {
		t.Fatalf("multi deliverable should be rejected")
	}
	knownEmpty := base
	knownEmpty.DeliverableDetails = nil
	knownEmpty.DeliverableKnown = true
	if ok, _ := IsStandard100ShareContract(knownEmpty, false); ok {
		t.Fatalf("known-empty deliverables should be rejected")
	}
}

func TestSpreadUsesCurrentSides(t *testing.T) {
	c := Contract{Bid: .2, Ask: .3, Mid: 1}
	if c.BidAskSpreadPct() < .39 {
		t.Fatal("stale midpoint understated current spread")
	}
}
