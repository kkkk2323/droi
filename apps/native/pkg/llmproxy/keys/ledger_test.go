package keys

import (
	"math"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestOutlook(t *testing.T) {
	now := time.Date(2026, 10, 6, 3, 0, 0, 0, time.UTC)
	at := func(h float64) string { return now.Add(time.Duration(h * float64(time.Hour))).Format(time.RFC3339) }
	month := func(used, endsIn float64) *PoolLimits {
		return &PoolLimits{Monthly: &BucketLimit{UsedPercent: used, WindowEnd: at(endsIn)}}
	}

	// Five days left: one more week is all that fits.
	o, ok := Outlook(month(10, 120), "", now)
	if !ok || o.Left != 90 || !near(o.Usable, WeeklyShare) || !near(o.Lost(), 90-WeeklyShare) || len(o.Windows) != 1 || o.Windows[0].Open {
		t.Errorf("five days: %+v", o)
	}
	// Fifteen days left: three weeks fit; started two days later, two do.
	if o, _ = Outlook(month(10, 360), "", now); o.Usable != 90 || len(o.Windows) != 3 {
		t.Errorf("fifteen days: %+v", o)
	}
	if o, _ = Outlook(month(10, 360), "", now.Add(48*time.Hour)); !near(o.Usable, 2*WeeklyShare) {
		t.Errorf("fifteen days, started late: %+v", o)
	}
	// The current week has 40% left and resets before the month ends.
	live := &PoolLimits{Monthly: &BucketLimit{UsedPercent: 10, WindowEnd: at(120)}, Weekly: &BucketLimit{UsedPercent: 60, WindowEnd: at(24)}}
	if o, _ = Outlook(live, "", now); !near(o.Usable, 1.4*WeeklyShare) || !o.Windows[0].Open || o.Windows[1].Open {
		t.Errorf("live week: %+v", o)
	}
	// A Max key's 5-hour windows carry less than a week in 40 hours.
	if o, _ = Outlook(month(50, 40), "max", now); !near(o.Usable, 8*FiveHourShare("max")) {
		t.Errorf("max key, 40 hours: %+v", o)
	}
	if _, ok := Outlook(&PoolLimits{Monthly: &BucketLimit{}}, "", now); ok {
		t.Error("a month that has not started has no outlook")
	}
	if _, ok := Outlook(month(10, -1), "", now); ok {
		t.Error("a month that has ended has no outlook")
	}
}

// The two Max keys of 2026-12-13 (ADR 0042): the second one's month ends in
// six days, the first one's in sixteen, with 95% left and a week that resets
// in six.
func TestLedger(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 13, 15, 30, 0, 0, loc)
	ts := func(d, h, m int) string { return time.Date(2026, 12, d, h, m, 0, 0, loc).Format(time.RFC3339) }
	// A percent of a Max key's month in millions of credits.
	credits := func(percent float64) float64 { return percent / 100 * 10 * MonthlyStandardCredits / 1e6 }

	first := &PoolLimits{
		FiveHour: &BucketLimit{UsedPercent: 3, WindowEnd: ts(13, 20, 13)},
		Weekly:   &BucketLimit{UsedPercent: 2, WindowEnd: ts(19, 10, 49)},
		Monthly:  &BucketLimit{UsedPercent: 5, WindowEnd: ts(29, 11, 50)},
	}
	o, ok := Outlook(first, "max", now)
	if !ok || o.Usable != 95 || o.Lost() != 0 || len(o.Windows) != 3 {
		t.Fatalf("the first key: %+v", o)
	}
	dues := o.Ledger()
	if len(dues) != 3 {
		t.Fatalf("the first key's ledger: %+v", dues)
	}
	// Two weeks fit after the reset, 514M of the 732M left: 218M is due
	// before it, though the month runs ten days more.
	if d := dues[0]; !d.At.Equal(time.Date(2026, 12, 19, 10, 49, 0, 0, loc)) || math.Round(credits(d.Must)) != 218 || d.MonthEnd || !d.Open {
		t.Errorf("the weekly reset: %+v (%.1fM)", d, credits(d.Must))
	}
	if d := dues[1]; !d.At.Equal(time.Date(2026, 12, 26, 10, 49, 0, 0, loc)) || math.Round(credits(d.Must)) != 475 || d.Open {
		t.Errorf("the week after: %+v (%.1fM)", d, credits(d.Must))
	}
	if d := dues[2]; !d.At.Equal(o.End) || d.Must != 95 || !d.MonthEnd {
		t.Errorf("the month's end: %+v", d)
	}
	if by, ok := QuotaDeadline(first, "max", now); !ok || !by.Equal(dues[0].At) {
		t.Errorf("routing's deadline = %v, the ledger's first %v", by, dues[0].At)
	}

	second := &PoolLimits{
		FiveHour: &BucketLimit{UsedPercent: 3, WindowEnd: ts(13, 20, 17)},
		Weekly:   &BucketLimit{UsedPercent: 51, WindowEnd: ts(17, 9, 1)},
		Monthly:  &BucketLimit{UsedPercent: 53, WindowEnd: ts(19, 8, 0)},
	}
	o, _ = Outlook(second, "max", now)
	dues = o.Ledger()
	// What the week has left, then ten 5-hour windows: 36M of the 362M can
	// no longer be spent.
	if len(dues) != 2 || math.Round(credits(dues[0].Must)) != 126 || math.Round(credits(dues[1].Must)) != 326 || math.Round(credits(o.Lost())) != 36 {
		t.Errorf("the second key: %+v, lost %.1fM", dues, credits(o.Lost()))
	}

	// Used up, or with nothing the windows can carry: the month's end alone.
	spent := &PoolLimits{Monthly: &BucketLimit{UsedPercent: 100, WindowEnd: ts(19, 8, 0)}}
	if o, ok := Outlook(spent, "", now); !ok || len(o.Ledger()) != 0 {
		t.Errorf("a used-up month: %+v", o.Ledger())
	}
}

// Whatever routing moves droid to within ExpiringWithin has a deadline on
// the ledger by then, and with a week under way the two name the same
// moment: the Usage page lists what the Key Pool acts on.
func TestLedgerListsWhatRoutingMovesTo(t *testing.T) {
	now := time.Date(2026, 10, 6, 4, 0, 0, 0, time.UTC)
	at := func(h float64) string { return now.Add(time.Duration(h * float64(time.Hour))).Format(time.RFC3339) }
	horizon := now.Add(ExpiringWithin)
	type week struct {
		used, endsIn float64
		none         bool
	}
	weeks := []week{{none: true}}
	for _, used := range []float64{0, 30, 60, 90, 99} {
		for _, endsIn := range []float64{4, 40, 100, 160} {
			weeks = append(weeks, week{used: used, endsIn: endsIn})
		}
	}
	checked, same := 0, 0
	for _, plan := range []string{"", "pro_plus", "max"} {
		for monthUsed := 0.0; monthUsed < 100; monthUsed += 4.5 {
			for _, monthEnds := range []float64{2, 20, 50, 100, 150, 167, 169, 200, 300, 400, 500, 700} {
				for _, w := range weeks {
					for _, five := range []*BucketLimit{nil, {UsedPercent: 50, WindowEnd: at(2)}, {UsedPercent: 100, WindowEnd: at(3)}} {
						limits := &PoolLimits{FiveHour: five, Monthly: &BucketLimit{UsedPercent: monthUsed, WindowEnd: at(monthEnds)}}
						if !w.none {
							limits.Weekly = &BucketLimit{UsedPercent: w.used, WindowEnd: at(w.endsIn)}
						}
						by, ok := QuotaDeadline(limits, plan, now)
						if !ok || by.After(horizon) {
							continue
						}
						checked++
						o, ok := Outlook(limits, plan, now)
						if !ok {
							t.Fatalf("%s %+v %+v: routing has a deadline, the ledger no month", plan, limits.Weekly, limits.Monthly)
						}
						dues := o.Ledger()
						if len(dues) == 0 || dues[0].At.After(horizon) {
							t.Errorf("plan %q week %+v month %+v five %+v: routing moves at %v, the ledger lists %+v", plan, limits.Weekly, limits.Monthly, five, by.Sub(now), dues)
							continue
						}
						if !w.none && five == nil {
							if !dues[0].At.Equal(by) {
								t.Errorf("plan %q week %+v month %+v: routing moves at %v, the ledger's first deadline is %v", plan, limits.Weekly, limits.Monthly, by.Sub(now), dues[0].At.Sub(now))
							}
							same++
						}
					}
				}
			}
		}
	}
	if checked < 1000 || same < 300 {
		t.Fatalf("only %d states had a deadline within the horizon, %d with a week under way", checked, same)
	}
}
