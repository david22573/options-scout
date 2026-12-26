package optionsdata

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	exchangeLocOnce sync.Once
	exchangeLoc     *time.Location
)

// ExchangeLocation returns the US equity/options exchange timezone (America/New_York).
func ExchangeLocation() *time.Location {
	exchangeLocOnce.Do(func() {
		loc, err := time.LoadLocation("America/New_York")
		if err != nil {
			// Fallback to fixed EST only if tzdata is missing in the host OS.
			exchangeLoc = time.FixedZone("EST", -5*3600)
			return
		}
		exchangeLoc = loc
	})
	return exchangeLoc
}

// CalendarDTE returns the exchange-local calendar day difference between expiration and asOf.
// Pure (year, month, day) values are compared in UTC midnight space so 23h/25h DST transitions
// and intraday clock hours never skew DTE.
func CalendarDTE(asOf, expiration time.Time) int {
	if asOf.IsZero() || expiration.IsZero() {
		return -1
	}
	ny := ExchangeLocation()
	a := asOf.In(ny)
	// Treat expiration date as a pure calendar date (YYYY-MM-DD); if it carries a non-UTC zone
	// with a specific timestamp, preserve its calendar date as parsed (e.g. time.Parse("2006-01-02", ...)).
	ey, em, ed := expiration.Date()
	asOfMidnight := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	expMidnight := time.Date(ey, em, ed, 0, 0, 0, 0, time.UTC)
	return int(expMidnight.Sub(asOfMidnight) / (24 * time.Hour))
}

// EarlyCloseTime returns the 13:00 ET early-close timestamp if date is a standard US equity
// half-day session (weekday July 3, Friday after Thanksgiving, weekday Dec 24).
// Additional override dates can be passed in overrides (keyed by "YYYY-MM-DD").
func EarlyCloseTime(date time.Time, overrides ...map[string]time.Time) (time.Time, bool) {
	ny := ExchangeLocation()
	d := date.In(ny)
	key := d.Format("2006-01-02")
	for _, ov := range overrides {
		if ov != nil {
			if t, ok := ov[key]; ok {
				return t.In(ny), true
			}
		}
	}
	if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
		return time.Time{}, false
	}
	m, day, wd := d.Month(), d.Day(), d.Weekday()
	// Independence Day eve (July 3 weekday Mon-Thu; if July 4 is Saturday, Fri July 3 is an observed full holiday).
	if m == time.July && day == 3 && wd >= time.Monday && wd <= time.Thursday {
		return time.Date(d.Year(), m, day, 13, 0, 0, 0, ny), true
	}
	// Christmas Eve early close applies only Mon-Thu; a Friday Dec 24 before a
	// Saturday Dec 25 is the observed full Christmas holiday instead.
	if m == time.December && day == 24 && wd >= time.Monday && wd <= time.Thursday {
		return time.Date(d.Year(), m, day, 13, 0, 0, 0, ny), true
	}
	// Day after Thanksgiving (4th Thursday of November + 1 day = Friday between Nov 23 and Nov 29)
	if m == time.November && wd == time.Friday {
		tday := nthWeekdayOfMonth(d.Year(), time.November, time.Thursday, 4)
		if day == tday+1 {
			return time.Date(d.Year(), m, day, 13, 0, 0, 0, ny), true
		}
	}
	return time.Time{}, false
}

// IsMarketHoliday reports whether date (in exchange-local time) is an observed major US equity/options holiday.
// Covers observed fixed holidays (New Year's Day, Juneteenth, Independence Day, Christmas Day) and Thanksgiving.
func IsMarketHoliday(date time.Time) bool {
	ny := ExchangeLocation()
	d := date.In(ny)
	m, day, wd := d.Month(), d.Day(), d.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false
	}
	if isObservedFixedHoliday(m, day, wd, time.January, 1) ||
		isObservedFixedHoliday(m, day, wd, time.June, 19) ||
		isObservedFixedHoliday(m, day, wd, time.July, 4) ||
		isObservedFixedHoliday(m, day, wd, time.December, 25) {
		return true
	}
	// MLK Day (3rd Monday of January).
	if m == time.January && wd == time.Monday && day == nthWeekdayOfMonth(d.Year(), time.January, time.Monday, 3) {
		return true
	}
	// Presidents' Day (3rd Monday of February).
	if m == time.February && wd == time.Monday && day == nthWeekdayOfMonth(d.Year(), time.February, time.Monday, 3) {
		return true
	}
	// Good Friday (Friday before Easter Sunday).
	if wd == time.Friday {
		easter := easterSunday(d.Year())
		gf := easter.AddDate(0, 0, -2)
		if d.Year() == gf.Year() && d.Month() == gf.Month() && d.Day() == gf.Day() {
			return true
		}
	}
	// Memorial Day (last Monday of May).
	if m == time.May && wd == time.Monday && day == lastWeekdayOfMonth(d.Year(), time.May, time.Monday) {
		return true
	}
	// Labor Day (1st Monday of September).
	if m == time.September && wd == time.Monday && day == nthWeekdayOfMonth(d.Year(), time.September, time.Monday, 1) {
		return true
	}
	// Thanksgiving Day (4th Thursday of November).
	if m == time.November && wd == time.Thursday {
		return day == nthWeekdayOfMonth(d.Year(), time.November, time.Thursday, 4)
	}
	return false
}

func lastWeekdayOfMonth(year int, month time.Month, wd time.Weekday) int {
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC)
	return last.Day() - (int(last.Weekday())-int(wd)+7)%7
}

// easterSunday returns Gregorian Easter Sunday for the given year (anonymous algorithm).
func easterSunday(year int) time.Time {
	a := year % 19
	b := year / 100
	c := year % 100
	d := b / 4
	e := b % 4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i := c / 4
	k := c % 4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := ((h + l - 7*m + 114) % 31) + 1
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

func isObservedFixedHoliday(m time.Month, day int, wd time.Weekday, hm time.Month, hd int) bool {
	if m == hm && day == hd {
		return true
	}
	// Saturday holiday observed on preceding Friday. New Year's Day is the NYSE
	// Rule 7.2 exception: when Jan 1 falls on Saturday the market stays open on
	// Friday Dec 31 of the prior year.
	if wd == time.Friday {
		prev := time.Date(2001, m, day, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
		if prev.Month() == hm && prev.Day() == hd {
			if hm == time.January && hd == 1 {
				return false
			}
			return true
		}
	}
	// Sunday holiday observed on following Monday.
	if wd == time.Monday {
		next := time.Date(2001, m, day, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
		if next.Month() == hm && next.Day() == hd {
			return true
		}
	}
	return false
}

func nthWeekdayOfMonth(year int, month time.Month, wd time.Weekday, n int) int {
	first := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	offset := (int(wd) - int(first.Weekday()) + 7) % 7
	return 1 + offset + (n-1)*7
}

// SessionCloseTime returns the exchange-local regular session close time for date
// (13:00 ET on early-close days, 16:00 ET otherwise).
func SessionCloseTime(date time.Time, overrides ...map[string]time.Time) time.Time {
	if early, ok := EarlyCloseTime(date, overrides...); ok {
		return early
	}
	ny := ExchangeLocation()
	d := date.In(ny)
	return time.Date(d.Year(), d.Month(), d.Day(), 16, 0, 0, 0, ny)
}

// IsContractExpired returns true if the contract has already expired as of asOf in exchange-local time.
// On expiration day (DTE == 0), the contract is considered expired at or after the session close time
// (respecting early closes and optional closeOverride).
func IsContractExpired(asOf, expiration time.Time, closeOverride *time.Time) bool {
	dte := CalendarDTE(asOf, expiration)
	if dte < 0 {
		return true
	}
	if dte > 0 {
		return false
	}
	ny := ExchangeLocation()
	closeTime := SessionCloseTime(asOf.In(ny))
	if closeOverride != nil && !closeOverride.IsZero() {
		ov := closeOverride.In(ny)
		if ov.Format("2006-01-02") == asOf.In(ny).Format("2006-01-02") {
			closeTime = ov
		}
	}
	return !asOf.In(ny).Before(closeTime)
}

// FormatTradeWindow encodes exact DTE bounds while preserving legacy enum names for standard windows.
func FormatTradeWindow(minDTE, maxDTE int) string {
	switch {
	case minDTE == 0 && maxDTE == 0:
		return "SAME_DAY"
	case minDTE == 1 && maxDTE == 3:
		return "DTE_1_3"
	case minDTE == 1 && maxDTE == 7:
		return "DTE_1_7"
	case minDTE == 14 && maxDTE == 45:
		return "DTE_14_45"
	default:
		if minDTE < 0 {
			minDTE = 0
		}
		if maxDTE < minDTE {
			maxDTE = minDTE
		}
		return fmt.Sprintf("DTE_%d_%d", minDTE, maxDTE)
	}
}

// ParseTradeWindowBounds parses legacy TradeWindow enums and exact DTE_<min>_<max> strings.
func ParseTradeWindowBounds(tw string) (minDTE, maxDTE int, ok bool) {
	s := strings.ToUpper(strings.TrimSpace(tw))
	switch s {
	case "SAME_DAY":
		return 0, 0, true
	case "DTE_1_3":
		return 1, 3, true
	case "DTE_1_7":
		return 1, 7, true
	case "DTE_14_45":
		return 14, 45, true
	}
	if !strings.HasPrefix(s, "DTE_") {
		return 0, 0, false
	}
	parts := strings.Split(strings.TrimPrefix(s, "DTE_"), "_")
	if len(parts) != 2 {
		return 0, 0, false
	}
	lo, err1 := strconv.Atoi(parts[0])
	hi, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || lo < 0 || hi < lo {
		return 0, 0, false
	}
	return lo, hi, true
}
