package llmusage

import (
	"math"
	"sort"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/config"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/keys"
)

// minExpiringPercent is the unspendable tail below 100% left by
// SpilloverThreshold. At 1.0 it is 0, so a key stays listed until used up.
const minExpiringPercent = (1 - config.SpilloverThreshold) * 100

// ledgerRow is one deadline of one key on the pool's Deadline Ledger
// (ADR 0042).
type ledgerRow struct {
	key   keys.KeyState
	o     keys.MonthOutlook
	due   keys.Due
	scale float64
	// must is what the key has to spend by due.At, total what all the keys
	// have to by then, in percent of a Pro key's month.
	must, total float64
	// last is the key's last row on the ledger.
	last bool
	pos  int
}

// days is how long is left until the deadline, an hour at least.
func (r ledgerRow) days(now time.Time) float64 {
	return math.Max(r.due.At.Sub(now).Hours(), 1) / 24
}

// poolLedger is the routable keys' deadlines, soonest first. left and
// usable sum the listed keys' months, in percent of a Pro key's month.
type poolLedger struct {
	rows         []ledgerRow
	keys         int
	left, usable float64
}

// buildLedger reads the live Standard months of pool. within, when positive,
// keeps the deadlines that soon and the keys that have one.
func buildLedger(pool []keys.KeyState, now time.Time, within time.Duration) poolLedger {
	var l poolLedger
	for pos, key := range pool {
		if key.Status != "ok" {
			continue
		}
		o, ok := keys.Outlook(PoolOf(key, Standard), key.Plan, now)
		if !ok || o.Left <= minExpiringPercent {
			continue
		}
		scale := Scale(key)
		listed := 0
		for _, due := range o.Ledger() {
			if within > 0 && due.At.Sub(now) > within {
				break
			}
			l.rows = append(l.rows, ledgerRow{key: key, o: o, due: due, scale: scale, must: due.Must * scale, pos: pos})
			listed++
		}
		if listed == 0 {
			continue
		}
		l.rows[len(l.rows)-1].last = true
		l.keys++
		l.left += o.Left * scale
		l.usable += o.Usable * scale
	}
	sort.SliceStable(l.rows, func(i, j int) bool { return l.rows[i].due.At.Before(l.rows[j].due.At) })
	owed := map[int]float64{}
	total := 0.0
	for i := range l.rows {
		r := &l.rows[i]
		total += r.must - owed[r.pos]
		owed[r.pos] = r.must
		r.total = total
	}
	return l
}

// lost is what the listed keys can no longer spend, whatever the pace.
func (l poolLedger) lost() float64 { return l.left - l.usable }

// pace is the least spend a day that meets every deadline, and the row that
// asks for it.
func (l poolLedger) pace(now time.Time) (perDay float64, binding int) {
	for i, r := range l.rows {
		if p := r.total / r.days(now); p > perDay {
			perDay, binding = p, i
		}
	}
	return perDay, binding
}

// shortfall is what is lost at the deadlines, beyond lost, when the keys
// spend rate(days) a day until a deadline days away: unmet spend is gone at
// its deadline, so the largest gap over the deadlines is the whole of it.
func (l poolLedger) shortfall(now time.Time, rate func(days float64) float64) float64 {
	short := 0.0
	for _, r := range l.rows {
		d := r.days(now)
		short = math.Max(short, r.total-rate(d)*d)
	}
	return short
}

// verdict sets the deadlines against what the keys spent (ADR 0042): the
// last days' average meets them, or the fastest stretch of the log as long
// as the time left does, or neither. atUsual is what the average leaves
// unspent at the deadlines.
func (l poolLedger) verdict(spend *Spend, now time.Time) (state ExpiringState, atUsual float64) {
	if len(l.rows) == 0 {
		return ExpiringNone, 0
	}
	if spend == nil || !spend.HasRecent {
		return ExpiringUnknown, 0
	}
	usual := spend.Recent
	atUsual = l.shortfall(now, func(float64) float64 { return usual })
	if atUsual < minLossPercent {
		return ExpiringEnough, atUsual
	}
	best := func(days float64) float64 {
		rate, _ := spend.BestRun(int(math.Ceil(days)))
		return math.Max(rate, usual)
	}
	if l.shortfall(now, best) < minLossPercent {
		return ExpiringSpeedUp, atUsual
	}
	return ExpiringTooMuch, atUsual
}
