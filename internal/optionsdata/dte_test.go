package optionsdata

import (
	"testing"
	"time"
)

func TestCalendarDTEDSTAndBounds(t *testing.T) {
	ny := ExchangeLocation()
	// Spring forward DST weekend (2026-03-08): 23-hour day must still be 1 calendar day.
	asOfSpring := time.Date(2026, 3, 7, 15, 0, 0, 0, ny)
	expSpring := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	if got := CalendarDTE(asOfSpring, expSpring); got != 1 {
		t.Fatalf("spring DST DTE = %d, want 1", got)
	}

	// Fall back DST weekend (2026-11-01): 25-hour day must still be 1 calendar day.
	asOfFall := time.Date(2026, 10, 31, 15, 0, 0, 0, ny)
	expFall := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if got := CalendarDTE(asOfFall, expFall); got != 1 {
		t.Fatalf("fall DST DTE = %d, want 1", got)
	}

	// Cover 7, 8, 13, 14, 21 days exactly.
	base := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	for _, days := range []int{7, 8, 13, 14, 21} {
		exp := time.Date(2026, 7, 6+days, 0, 0, 0, 0, time.UTC)
		if got := CalendarDTE(base, exp); got != days {
			t.Fatalf("CalendarDTE(+%d) = %d", days, got)
		}
		tw := FormatTradeWindow(7, days)
		lo, hi, ok := ParseTradeWindowBounds(tw)
		if !ok || lo != 7 || hi != days {
			t.Fatalf("roundtrip trade window %q -> (%d,%d,%v), want (7,%d,true)", tw, lo, hi, ok, days)
		}
	}
}

func TestEarlyCloseExpiration(t *testing.T) {
	ny := ExchangeLocation()
	// Day after Thanksgiving 2026: Friday Nov 27, 2026 (early close 13:00 ET).
	exp := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	beforeClose := time.Date(2026, 11, 27, 12, 45, 0, 0, ny)
	afterEarlyClose := time.Date(2026, 11, 27, 13, 5, 0, 0, ny)

	if IsContractExpired(beforeClose, exp, nil) {
		t.Fatal("contract should NOT be expired at 12:45 ET on early close day")
	}
	if !IsContractExpired(afterEarlyClose, exp, nil) {
		t.Fatal("contract SHOULD be expired at 13:05 ET on early close day")
	}

	// Dec 24, 2026 is a Thursday early close.
	if _, ok := EarlyCloseTime(time.Date(2026, 12, 24, 10, 0, 0, 0, ny)); !ok {
		t.Fatal("expected Dec 24, 2026 to be recognized as early close")
	}
}

func TestIsStandard100ShareContract(t *testing.T) {
	adj := true
	std := false
	cases := []struct {
		name            string
		c               Contract
		requireExplicit bool
		wantOK          bool
		wantReason      string
	}{
		{"explicit standard", Contract{ContractID: "PFE260717P00025500", DeliverableShares: 100, Multiplier: 100, DeliverableType: "standard", Adjusted: &std}, true, true, ""},
		{"adjusted flag", Contract{ContractID: "PFE260717P00025500", DeliverableShares: 100, Adjusted: &adj}, true, false, "ADJUSTED_CONTRACT"},
		{"adjusted occ root", Contract{ContractID: "PFE1260717P00025500", DeliverableShares: 100}, true, false, "ADJUSTED_CONTRACT"},
		{"non-standard shares", Contract{ContractID: "XYZ260717C00050000", DeliverableShares: 50}, true, false, "NON_STANDARD_DELIVERABLE"},
		{"unknown deliverable strict", Contract{ContractID: "PFE260717P00025500"}, true, false, "UNKNOWN_DELIVERABLE"},
		{"unknown deliverable relaxed", Contract{ContractID: "PFE260717P00025500"}, false, true, ""},
	}
	for _, tc := range cases {
		ok, reason := IsStandard100ShareContract(tc.c, tc.requireExplicit)
		if ok != tc.wantOK || reason != tc.wantReason {
			t.Fatalf("%s: got (%v, %q), want (%v, %q)", tc.name, ok, reason, tc.wantOK, tc.wantReason)
		}
	}
}

func TestMarketHolidayCoverage2026(t *testing.T) {
	ny := ExchangeLocation()
	cases := map[string]bool{
		"2026-01-01": true,  // New Year
		"2026-01-19": true,  // MLK
		"2026-02-16": true,  // Presidents
		"2026-04-03": true,  // Good Friday
		"2026-05-25": true,  // Memorial
		"2026-06-19": true,  // Juneteenth
		"2026-07-03": true,  // observed Independence Day
		"2026-09-07": true,  // Labor
		"2026-11-26": true,  // Thanksgiving
		"2026-12-25": true,  // Christmas
		"2026-01-20": false, // ordinary Tuesday
		"2026-08-19": false,
	}
	for day, want := range cases {
		parsed, err := time.ParseInLocation(time.DateOnly, day, ny)
		if err != nil {
			t.Fatal(err)
		}
		if got := IsMarketHoliday(parsed); got != want {
			t.Errorf("IsMarketHoliday(%s)=%v want %v", day, got, want)
		}
	}
}

func TestMarketHolidayAndEarlyClose2027Edges(t *testing.T) {
	ny := ExchangeLocation()
	check := func(day string, want bool) {
		t.Helper()
		d, err := time.ParseInLocation(time.DateOnly, day, ny)
		if err != nil {
			t.Fatal(err)
		}
		if got := IsMarketHoliday(d); got != want {
			t.Errorf("IsMarketHoliday(%s)=%v want %v", day, got, want)
		}
	}
	// NYSE Rule 7.2: Saturday New Year's Day 2028 is NOT observed on Friday 2027-12-31.
	check("2027-12-31", false)
	check("2028-01-03", false)
	// Saturday Christmas 2027 is observed on Friday 2027-12-24 (full holiday).
	check("2027-12-24", true)
	check("2027-12-25", false)
	check("2027-03-26", true) // Good Friday 2027
	holiday, _ := time.ParseInLocation(time.DateOnly, "2027-12-24", ny)
	if tm, ok := EarlyCloseTime(holiday); ok {
		t.Fatalf("observed Christmas Friday 2027-12-24 must be a full holiday, not early close at %v", tm)
	}
	eve, _ := time.ParseInLocation(time.DateOnly, "2026-12-24", ny) // Thursday
	if tm, ok := EarlyCloseTime(eve); !ok || tm.Hour() != 13 {
		t.Fatalf("Thursday 2026-12-24 should be a 13:00 early close, got %v ok=%v", tm, ok)
	}
}
