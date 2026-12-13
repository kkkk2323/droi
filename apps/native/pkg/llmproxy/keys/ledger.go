package keys

import (
	"math"
	"time"
)

// A Pro key's Standard windows in credits, Factory's billable tokens:
//
//	credits = mult × (input + 1.25×cacheWrite + crMult×cacheRead + outMult×output)
//
// Factory does not publish the size of a window. These sizes were fitted from
// droid-proxy's request log against the keys' usedPercent snapshots
// (MonthlyStandardCredits from 2026-10, error under 4%; WeeklyStandardCredits
// and FiveHourStandardCredits updated for 2026-11, when a month shifted from
// two weeks of quota to three); a bigger plan's weekly and monthly windows are
// its PlanScale times them, its 5-hour window is not (FiveHourShare).
const (
	FiveHourStandardCredits     = 8_570_000
	PlusFiveHourStandardCredits = 15_000_000
	MaxFiveHourStandardCredits  = 20_000_000
	WeeklyStandardCredits       = 25_700_000
	MonthlyStandardCredits      = 77_100_000
)

// weeksPerMonth is how many full weekly windows one monthly window holds
// (three since 2026-11, up from two in 2026-10).
const weeksPerMonth = 3

// WeeklyShare is the percent of a key's monthly Standard quota one weekly
// window holds.
const WeeklyShare = 100.0 / weeksPerMonth

const (
	fiveHourWindow = 5 * time.Hour
	weeklyWindow   = 7 * 24 * time.Hour
)

// FiveHourShare is the percent of a key's monthly Standard quota that one
// 5-hour window holds. Unlike the weekly and monthly windows, Factory's
// 5-hour burst cap grows slower than PlanScale: a Pro key's holds about a
// third of a week (~8.57M / 77.1M ≈ 11.1%), while on a Max key (2026-11
// request log) it holds about 20M of the 771M month (≈ 2.6%), so draining a
// full Max week takes ~13 five-hour windows (~65 hours).
func FiveHourShare(plan string) float64 {
	switch plan {
	case "pro_plus":
		return float64(PlusFiveHourStandardCredits) / (5 * MonthlyStandardCredits) * 100
	case "max", "ultra":
		return float64(MaxFiveHourStandardCredits) / (10 * MonthlyStandardCredits) * 100
	default:
		return float64(FiveHourStandardCredits) / MonthlyStandardCredits * 100
	}
}

// End is when the window ends; ok is false for a window Factory has not
// started yet.
func (b *BucketLimit) End() (time.Time, bool) {
	if b == nil || b.WindowEnd == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, b.WindowEnd)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// Left is 100 - used, clamped to 0…100; a window nothing reports is whole.
func (b *BucketLimit) Left() float64 {
	if b == nil {
		return 100
	}
	return math.Min(math.Max(100-b.UsedPercent, 0), 100)
}

// Live is a window that has started and is not exhausted with its end
// already past. Factory opens the next window lazily on the first request,
// so a window without an end has not started and carries no usage, and an
// exhausted one keeps reading 100% after its end until that request.
func (b *BucketLimit) Live(now time.Time) bool {
	end, started := b.End()
	if !started {
		return false
	}
	return b.UsedPercent < 100 || end.After(now)
}

// QuotaWindow is one weekly window of a key's live Standard month, the last
// one cut at the month's end, with the most of the month it can carry under
// the weekly and 5-hour limits. Cap is in percent of the key's month.
type QuotaWindow struct {
	Start, End time.Time
	Cap        float64
	// Open is a week Factory has started: its End is fixed. A week that is
	// not open starts with the key's next request, and is counted as
	// starting at Start.
	Open bool
}

// MonthOutlook is a live Standard month from some moment on: what is left
// of it, when it ends, the weekly windows until then, and the most of Left
// they let through (Usable). Percentages are of the key's monthly quota.
type MonthOutlook struct {
	Left    float64
	Usable  float64
	End     time.Time
	Windows []QuotaWindow
}

// Lost is what no spending can save any more.
func (o MonthOutlook) Lost() float64 { return o.Left - o.Usable }

// Outlook reads a pool's month as it stands when use starts at from; ok is
// false without a live month.
func Outlook(p *PoolLimits, plan string, from time.Time) (MonthOutlook, bool) {
	if p == nil || !p.Monthly.Live(from) {
		return MonthOutlook{}, false
	}
	end, _ := p.Monthly.End()
	if !end.After(from) {
		return MonthOutlook{}, false
	}
	o := MonthOutlook{Left: p.Monthly.Left(), End: end}
	five := FiveHourShare(plan)
	t := from
	if p.Weekly.Live(t) {
		if reset, _ := p.Weekly.End(); reset.After(t) {
			segEnd := reset
			if end.Before(segEnd) {
				segEnd = end
			}
			cap := math.Min(p.Weekly.Left()/100*WeeklyShare, fiveHourCapacity(p.FiveHour, five, t, segEnd))
			o.Windows = append(o.Windows, QuotaWindow{Start: t, End: segEnd, Cap: cap, Open: true})
			t = segEnd
		}
	}
	var running *BucketLimit
	if t.Equal(from) {
		running = p.FiveHour
	}
	o.Windows = append(o.Windows, weeksBetween(t, end, five, running)...)
	total := 0.0
	for _, w := range o.Windows {
		total += w.Cap
	}
	o.Usable = math.Min(o.Left, total)
	return o, true
}

// weeksBetween are the weekly windows that open one after another from from
// until end, none of them started yet: a week's quota each, or what its
// 5-hour windows carry when that is less. running is the 5-hour window under
// way at from, if any.
func weeksBetween(from, end time.Time, five float64, running *BucketLimit) []QuotaWindow {
	var out []QuotaWindow
	for t := from; t.Before(end); {
		segEnd := t.Add(weeklyWindow)
		if end.Before(segEnd) {
			segEnd = end
		}
		out = append(out, QuotaWindow{Start: t, End: segEnd, Cap: math.Min(WeeklyShare, fiveHourCapacity(running, five, t, segEnd))})
		running = nil
		t = segEnd
	}
	return out
}

// fiveHourCapacity is the most the 5-hour windows let through from from
// until end when the key is not used before from: what the window under way
// has left, then one full window after another. Factory opens the next
// window on the first request, so it can follow the last one at once.
func fiveHourCapacity(running *BucketLimit, share float64, from, end time.Time) float64 {
	if !end.After(from) {
		return 0
	}
	total := 0.0
	if running.Live(from) {
		if reset, _ := running.End(); reset.After(from) {
			total = running.Left() / 100 * share
			from = reset
		}
	}
	if end.After(from) {
		total += math.Ceil(float64(end.Sub(from))/float64(fiveHourWindow)) * share
	}
	return total
}

// Due is one deadline of a key's month: by At, Must percent of the month
// has to be spent, counted from the outlook's start, or the windows after At
// cannot carry what is left.
type Due struct {
	At   time.Time
	Must float64
	// MonthEnd is the month's own end; otherwise At is a weekly reset.
	MonthEnd bool
	// Open is false for the reset of a week that has not started: At moves
	// until the key's next request starts that week.
	Open bool
}

// dueEpsilon keeps float noise from making a deadline of its own.
const dueEpsilon = 1e-9

// Ledger is the month's deadlines, soonest first: each window's end that
// asks for more than the one before it, and the month's end, which asks for
// everything still spendable.
func (o MonthOutlook) Ledger() []Due {
	later := 0.0
	for _, w := range o.Windows {
		later += w.Cap
	}
	var out []Due
	prev := 0.0
	for i, w := range o.Windows {
		later -= w.Cap
		last := i == len(o.Windows)-1
		must := math.Max(0, o.Usable-math.Max(later, 0))
		if last {
			must = o.Usable
		}
		if must > prev+dueEpsilon || last && o.Left > 0 {
			out = append(out, Due{At: w.End, Must: must, MonthEnd: last, Open: w.Open})
			prev = must
		}
	}
	return out
}

// QuotaDeadline is when the Key Pool counts a pool's quota as lost next,
// which is what routing orders the keys by; ok is false when none is known.
func QuotaDeadline(limits *PoolLimits, plan string, now time.Time) (time.Time, bool) {
	ms := quotaDeadlineMs(limits, plan, now)
	if ms <= 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(ms)), true
}
