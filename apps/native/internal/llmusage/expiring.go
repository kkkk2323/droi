package llmusage

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/config"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/keys"
)

const (
	// minExpiringPercent is the unspendable tail below 100% left by
	// SpilloverThreshold. At 1.0 it is 0, so a key stays listed until used up.
	minExpiringPercent = (1 - config.SpilloverThreshold) * 100
	// expiringHorizon lists months that end this soon, plus any key that
	// needs attention earlier.
	expiringHorizon = keys.ExpiringWithin
	// alertRest is the warning lead: a key is flagged when resting it this
	// long would lose part of its month.
	alertRest = 72 * time.Hour
	// minLossPercent hides losses too small to act on.
	minLossPercent = 1.0
	// expiringGroupSpan merges deadlines this close into one group within
	// the next day; later deadlines group by date.
	expiringGroupSpan = 30 * time.Minute
)

// ExpiringView is the monthly Standard quota each key still has before its
// month ends. Spending a key shrinks its number; a key leaves the list once
// used up or past its month.
type ExpiringView struct {
	// Urgent lists keys that already have guaranteed monthly loss or must
	// start being used soon before weekly/5-hour caps cause loss.
	Urgent        []ExpiringUrgentView
	UrgentSummary string
	UrgentTone    Tone
	UrgentHelp    string

	Pools []ExpiringPoolView
	// Summary is the one-line version for the menu bar; empty when nothing expires.
	Summary     string
	SummaryTone Tone
	// MonthlySummary is the subtitle for the monthly Expiring section.
	MonthlySummary string
	// Credits is the monthly credits left on the listed keys; Loss is what
	// is lost even if use starts now, empty when all of it can be used.
	Credits string
	Loss    string
	// RiskLoss is the idle loss shown in the menu bar when Loss is empty
	// but urgent keys will lose quota if not started in time.
	RiskLoss string
	// Alert: some key must start being used within alertRest, or part of
	// its month is lost.
	Alert bool
	Help  string
	// Empty explains an empty list.
	Empty string
}

// ExpiringUrgentView is one key that needs early use or already has
// guaranteed monthly loss, shown as a full-width detail row.
type ExpiringUrgentView struct {
	Index     int
	Key       string
	Plan      string
	Active    bool
	Bar       Bar
	Percent   string
	Credits   string
	Tokens    string
	MonthEnd  string
	Headline  string
	Tone      Tone
	Reason    string
	Breakdown []ExpiringSegmentView
	Help      string
}

// ExpiringSegmentView is one weekly or tail window in a key's breakdown.
type ExpiringSegmentView struct {
	Label string
	Value string
	Tone  Tone
}

// ExpiringPoolView is one pool: the daily pace the deadlines need, key
// counts by how soon they expire, then the keys grouped by deadline.
type ExpiringPoolView struct {
	Title    string
	Note     string
	Pace     string
	Recent   string
	PaceTone Tone
	PaceHelp string
	Buckets  []ExpiringBucketView
	Groups   []ExpiringGroupView
}

type ExpiringBucketView struct {
	Label string
	// Value is the monthly credits left in the bucket, or "—" when nothing
	// expires in it; Note counts the keys and sums what is lost.
	Value string
	Note  string
	Tone  Tone
}

type ExpiringGroupView struct {
	// Countdown is "in 4 h 19 min" within a day, else the date.
	Countdown string
	At        string
	Note      string
	Tone      Tone
	Keys      []ExpiringChipView
}

// ExpiringChipView is one key in a group, most left first.
type ExpiringChipView struct {
	Index  int
	Key    string
	Active bool
	Bar    Bar
	// Percent is what is left of the monthly quota.
	Percent string
	// Credits is "≈ 38.5M"; Tokens spells it out per model.
	Credits string
	Tokens  string
	// Note is what is lost, or when the key must start; empty when the
	// month can be used up without urgency.
	Note     string
	NoteTone Tone
	Help     string
}

// expiringTone: red within a day, orange within three days.
func expiringTone(deadline, now time.Time) Tone {
	switch left := deadline.Sub(now); {
	case left < 24*time.Hour:
		return ToneDanger
	case left < 72*time.Hour:
		return ToneWarning
	}
	return ToneSecondary
}

// expiringItem is a key's month: o in percent of the key's own month, the
// methods in percent of a Pro key's (Scale).
type expiringItem struct {
	key   keys.KeyState
	o     MonthlyOutlook
	scale float64
}

func (it expiringItem) left() float64   { return it.o.Left * it.scale }
func (it expiringItem) usable() float64 { return it.o.Usable * it.scale }

// loss is what is lost even if use starts now.
func (it expiringItem) loss() float64 { return (it.o.Left - it.o.Usable) * it.scale }

// hasLoss reports whether at least minLossPercent of this key's own month
// is already unspendable even if use starts now.
func (it expiringItem) hasLoss() bool {
	return it.o.Left-it.o.Usable >= minLossPercent
}

// restLoss is what resting the key for alertRest would lose.
func (it expiringItem) restLoss() float64 { return (it.o.Left - it.o.UsableAfterRest) * it.scale }

// atRisk: resting the key for alertRest loses at least minLossPercent of
// this key's own usable monthly quota. A key already within alertRest of
// its month end whose quota is already capped shows its loss and countdown
// directly rather than the early-start warning.
func (it expiringItem) atRisk(now time.Time) bool {
	return it.o.Usable-it.o.UsableAfterRest >= minLossPercent && (!it.hasLoss() || it.o.End.Sub(now) > alertRest)
}

// liveWeekMustSpend returns the current weekly reset and the minimum monthly
// percent (in Pro-key units) that must be spent before that reset so the
// remaining weeks can still carry the rest of the month. ok is false when no
// live weekly window ends before the monthly expiry or nothing is forced.
func (it expiringItem) liveWeekMustSpend() (wReset time.Time, need float64, ok bool) {
	if len(it.o.Segments) < 2 || !it.o.Segments[0].LiveWeekly || !it.o.Segments[0].End.Before(it.o.End) {
		return time.Time{}, 0, false
	}
	laterCap := 0.0
	for _, seg := range it.o.Segments[1:] {
		laterCap += seg.Cap
	}
	needOwn := it.o.Left - laterCap
	if needOwn < minLossPercent {
		return time.Time{}, 0, false
	}
	return it.o.Segments[0].End, math.Min(needOwn, it.o.Segments[0].Cap) * it.scale, true
}

// idleRiskAmount is the quota at risk if this key is not started in time:
// the required spend before a live weekly reset when applicable, else restLoss.
func (it expiringItem) idleRiskAmount() float64 {
	if _, need, ok := it.liveWeekMustSpend(); ok {
		return need
	}
	return it.restLoss()
}

// BuildExpiring lists the keys whose month ends soon. spend, when known,
// gives the recent spend per day to compare the pace with.
func BuildExpiring(pool []keys.KeyState, now time.Time, spend *Spend) ExpiringView {
	v := ExpiringView{
		UrgentHelp: l10n.L("Keys whose monthly quota cannot wait: either some quota is already unspendable before expiry, or weekly and 5-hour caps require starting use before a cutoff.\nEach row shows the real start-by countdown, what must be used before the next cutoff, and the cap of each remaining weekly or tail window.\nOnly the Standard pool is counted."),
		Help:       l10n.L("What each key's monthly quota still holds before it is lost. Spending a key lowers it; a key leaves the list once it is used up or its month is over.\nThe weekly quota caps what a key can spend each week, so a key with much left has to start early. Keys that already have loss or must start soon are listed separately above.\nOnly the Standard pool is counted."),
		Empty:      l10n.L("No monthly quota is lost in the next 7 days."),
	}
	var items []expiringItem
	var urgentItems []expiringItem
	var alertItems []expiringItem
	for _, key := range pool {
		if key.Status != "ok" {
			continue
		}
		o, ok := MonthlyOutlookForPlan(PoolOf(key, Standard), key.Plan, now, alertRest)
		if !ok || o.Left <= minExpiringPercent {
			continue
		}
		it := expiringItem{key, o, Scale(key)}
		risk := it.atRisk(now)
		loss := it.hasLoss()
		if risk {
			alertItems = append(alertItems, it)
		}
		if risk || loss {
			urgentItems = append(urgentItems, it)
		}
		if o.End.Sub(now) <= expiringHorizon || risk || loss {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		return v
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].o.End.Before(items[j].o.End) })
	first := items[0].o.End
	p := ExpiringPoolView{
		Title:    Standard.Title(),
		Note:     KeyCount(len(items)),
		PaceTone: ToneSecondary,
		PaceHelp: l10n.L("At least a day: add up what the listed keys can still use before they are lost, deadline by deadline from the earliest, divide by the days until each deadline, and take the largest.\nLast 7 days: the monthly quota all keys spent each day, from the Key Pool's quota log.\nCredits are converted from monthly quota percentages and are estimates."),
		Buckets:  expiringBuckets(items, now),
		Groups:   expiringGroups(items, now),
	}
	need := requiredPace(items, now)
	p.Pace = l10n.L("Use at least %s a day to lose none", monthCredits(need))
	if spend != nil && spend.HasRecent {
		p.Recent = l10n.L("Last 7 days: %s a day on average", monthCredits(spend.Recent))
		if need > spend.Recent {
			p.PaceTone = ToneDanger
		}
	}
	v.Pools = []ExpiringPoolView{p}
	left, loss := 0.0, 0.0
	for _, it := range items {
		left += it.left()
		if it.hasLoss() {
			loss += it.loss()
		}
	}
	v.Credits = monthCredits(left)
	if loss > 0 {
		v.Loss = l10n.L("%s will be lost", monthCredits(loss))
	}
	v.MonthlySummary = l10n.L("%s · first %s", KeyCount(len(items)), whenLost(first, now))
	v.Summary = v.MonthlySummary
	v.SummaryTone = expiringTone(first, now)

	if len(urgentItems) > 0 {
		sortUrgent(urgentItems, now)
		for _, it := range urgentItems {
			v.Urgent = append(v.Urgent, expiringUrgent(it, now))
		}
		v.UrgentTone = ToneWarning
		for _, u := range v.Urgent {
			if u.Tone == ToneDanger {
				v.UrgentTone = ToneDanger
				break
			}
		}
		v.UrgentSummary = urgentSummary(urgentItems, alertItems, loss, now)
	}

	if len(alertItems) > 0 {
		v.Alert = true
		sortUrgent(alertItems, now)
		earliest := alertItems[0]
		v.SummaryTone = ToneDanger
		v.Summary = alertMenuSummary(alertItems, earliest, now)
		if loss == 0 {
			riskSum := 0.0
			for _, it := range alertItems {
				riskSum += it.idleRiskAmount()
			}
			if riskSum > 0 {
				v.RiskLoss = l10n.L("or lose %s", monthCredits(riskSum))
			}
		}
	}
	return v
}

func sortUrgent(items []expiringItem, now time.Time) {
	deadline := func(it expiringItem) time.Time {
		if it.o.HasStartBy {
			return it.o.StartBy
		}
		return it.o.End
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		da, db := deadline(a), deadline(b)
		if !da.Equal(db) {
			return da.Before(db)
		}
		if a.hasLoss() != b.hasLoss() {
			return a.hasLoss()
		}
		if la, lb := a.loss(), b.loss(); la != lb {
			return la > lb
		}
		if ra, rb := a.idleRiskAmount(), b.idleRiskAmount(); ra != rb {
			return ra > rb
		}
		return a.o.End.Before(b.o.End)
	})
}

func urgentSummary(urgent, alerts []expiringItem, totalLoss float64, now time.Time) string {
	count := KeyCount(len(urgent))
	var earliestStart time.Time
	hasStart := false
	for _, it := range alerts {
		if it.o.HasStartBy && (!hasStart || it.o.StartBy.Before(earliestStart)) {
			earliestStart = it.o.StartBy
			hasStart = true
		}
	}
	switch {
	case totalLoss > 0 && hasStart:
		if !earliestStart.After(now) {
			return l10n.L("%s · %s will be lost · start now", count, monthCredits(totalLoss))
		}
		return l10n.L("%s · %s will be lost · start earliest within %s", count, monthCredits(totalLoss), FormatSpan(earliestStart.Sub(now)))
	case totalLoss > 0:
		return l10n.L("%s · %s will be lost", count, monthCredits(totalLoss))
	case hasStart && !earliestStart.After(now):
		return l10n.L("%s · start now", count)
	case hasStart:
		return l10n.L("%s · start earliest within %s", count, FormatSpan(earliestStart.Sub(now)))
	default:
		return count
	}
}

func alertMenuSummary(alerts []expiringItem, earliest expiringItem, now time.Time) string {
	if len(alerts) == 1 {
		if !earliest.o.HasStartBy || !earliest.o.StartBy.After(now) {
			return l10n.L("#%d start now", earliest.key.Index)
		}
		return l10n.L("#%d start within %s", earliest.key.Index, FormatSpan(earliest.o.StartBy.Sub(now)))
	}
	if !earliest.o.HasStartBy || !earliest.o.StartBy.After(now) {
		return l10n.L("%s start soon · start now", KeyCount(len(alerts)))
	}
	return l10n.L("%s start soon · earliest %s", KeyCount(len(alerts)), FormatSpan(earliest.o.StartBy.Sub(now)))
}

func expiringUrgent(it expiringItem, now time.Time) ExpiringUrgentView {
	o := it.o
	credits, tokens := standardCredits(Standard, Monthly, it.left())
	u := ExpiringUrgentView{
		Index:    it.key.Index,
		Key:      it.key.Key,
		Plan:     keys.PlanName(it.key.Plan),
		Active:   it.key.Active,
		Bar:      Bar{Value: o.Left, Tone: ToneWarning},
		Percent:  l10n.L("%s monthly left", FormatPercent(o.Left)),
		Credits:  credits,
		Tokens:   tokens,
		MonthEnd: whenLost(o.End, now),
	}
	wReset, mustThisWeek, hasWeekTarget := it.liveWeekMustSpend()

	if it.hasLoss() {
		u.Tone = ToneDanger
		u.Bar.Tone = ToneDanger
		u.Headline = l10n.L("%s will be lost (%s usable at most)", monthCredits(it.loss()), monthCredits(it.usable()))
		switch {
		case !o.HasStartBy:
			u.Reason = l10n.L("No usable window left before expiry")
		case !o.StartBy.After(now):
			u.Reason = l10n.L("Start now to keep the remaining %s", monthCredits(it.usable()))
		case it.atRisk(now) && o.End.After(now.Add(alertRest)):
			u.Reason = l10n.L("Start within %s (by %s), or 3 days idle loses %s in total", FormatSpan(o.StartBy.Sub(now)), FormatShortDate(o.StartBy), monthCredits(it.restLoss()))
		default:
			u.Reason = l10n.L("Start within %s (by %s), or the remaining %s also starts expiring", FormatSpan(o.StartBy.Sub(now)), FormatShortDate(o.StartBy), monthCredits(it.usable()))
		}
	} else {
		if !o.HasStartBy || !o.StartBy.After(now) {
			u.Tone = ToneDanger
			u.Headline = l10n.L("Start using now")
		} else {
			u.Tone = expiringTone(o.StartBy, now)
			if u.Tone == ToneSecondary {
				u.Tone = ToneWarning
			}
			u.Headline = l10n.L("Start within %s (by %s)", FormatSpan(o.StartBy.Sub(now)), FormatShortDate(o.StartBy))
		}
		u.Bar.Tone = u.Tone
		switch {
		case hasWeekTarget:
			u.Reason = l10n.L("Before weekly reset (%s), use at least %s or lose %s", FormatShortDate(wReset), monthCredits(mustThisWeek), monthCredits(mustThisWeek))
		case o.End.After(now.Add(alertRest)):
			minSpan := o.End.Sub(o.StartBy)
			u.Reason = l10n.L("Spending %s takes at least %s; 3 days idle loses %s", monthCredits(it.left()), FormatSpan(minSpan), monthCredits(it.restLoss()))
		default:
			minSpan := o.End.Sub(o.StartBy)
			u.Reason = l10n.L("Spending %s takes at least %s before expiry (%s)", monthCredits(it.left()), FormatSpan(minSpan), FormatShortDate(o.End))
		}
	}

	u.Breakdown = urgentBreakdown(it, hasWeekTarget, mustThisWeek, u.Tone)
	help := []string{
		it.key.Key,
		l10n.L("%s of the monthly quota left (about %s credits), expires %s", FormatPercent(o.Left), monthCredits(it.left()), o.End.Local().Format("1/2 15:04")),
		l10n.L("The weekly and 5-hour quotas let at most %s through before then", monthCredits(it.usable())),
		u.Headline,
		u.Reason,
	}
	u.Help = strings.Join(help, "\n")
	return u
}

func urgentBreakdown(it expiringItem, hasWeekTarget bool, mustThisWeek float64, alertTone Tone) []ExpiringSegmentView {
	segs := it.o.Segments
	if len(segs) == 0 {
		return nil
	}
	hasLiveWeekly := segs[0].LiveWeekly
	out := make([]ExpiringSegmentView, 0, len(segs))
	weekNum := 0
	for i, seg := range segs {
		capCredits := monthCredits(seg.Cap * it.scale)
		dur := seg.End.Sub(seg.Start)
		isFullWeek := dur >= Weekly.Length()-time.Minute
		var label, value string
		tone := TonePrimary
		switch {
		case seg.LiveWeekly && seg.End.Before(it.o.End):
			label = l10n.L("This week to %s", FormatShortDate(seg.End))
			if !it.hasLoss() && hasWeekTarget {
				value = l10n.L("Need %s / cap %s", monthCredits(mustThisWeek), capCredits)
				tone = alertTone
			} else {
				value = l10n.L("Cap %s", capCredits)
			}
		case len(segs) == 1:
			label = l10n.L("Before expiry (%s)", FormatSpan(dur))
			value = l10n.L("Cap %s", capCredits)
		case hasLiveWeekly && isFullWeek:
			label = seg.Start.Local().Format("1/2") + "–" + seg.End.Local().Format("1/2")
			value = l10n.L("Cap %s", capCredits)
		case !hasLiveWeekly && isFullWeek:
			weekNum++
			label = l10n.L("Week %d", weekNum)
			value = l10n.L("Cap %s", capCredits)
		default:
			label = l10n.L("Tail %s", FormatSpan(dur))
			value = l10n.L("Cap %s", capCredits)
			_ = i
		}
		out = append(out, ExpiringSegmentView{Label: label, Value: value, Tone: tone})
	}
	return out
}

// requiredPace is the least spend per day that uses every listed key's usable
// rest before its month ends: for each deadline, everything due by then over the
// days until then; the largest wins. items are sorted by end.
func requiredPace(items []expiringItem, now time.Time) float64 {
	need, due := 0.0, 0.0
	for _, it := range items {
		due += it.usable()
		days := math.Max(it.o.End.Sub(now).Hours(), 1) / 24
		need = math.Max(need, due/days)
	}
	return need
}

func expiringBuckets(items []expiringItem, now time.Time) []ExpiringBucketView {
	buckets := []struct {
		label string
		until time.Duration
		tone  Tone
	}{
		{l10n.L("Expires within 24 hours"), 24 * time.Hour, ToneDanger},
		{l10n.L("Expires within 3 days"), 72 * time.Hour, ToneWarning},
		{l10n.L("Expires later"), 1 << 62, TonePrimary},
	}
	out := make([]ExpiringBucketView, len(buckets))
	from := time.Duration(-1)
	for i, b := range buckets {
		n, sum, loss := 0, 0.0, 0.0
		var first time.Time
		for _, it := range items {
			if left := it.o.End.Sub(now); left > from && left <= b.until {
				if n == 0 {
					first = it.o.End
				}
				n++
				sum += it.left()
				if it.hasLoss() {
					loss += it.loss()
				}
			}
		}
		out[i] = ExpiringBucketView{Label: b.label, Value: "—", Note: l10n.L("None"), Tone: ToneTertiary}
		if n > 0 {
			note := KeyCount(n)
			if loss > 0 {
				note += " · " + l10n.L("%s will be lost", monthCredits(loss))
			}
			out[i] = ExpiringBucketView{Label: b.label, Value: monthCredits(sum), Note: note + " · " + l10n.L("first %s", whenLost(first, now)), Tone: b.tone}
		}
		from = b.until
	}
	return out
}

// whenLost is when a month expires: "expires in 3 h 5 min" within a day, else
// "expires 10/24 11:56".
func whenLost(t, now time.Time) string {
	if t.Sub(now) < 24*time.Hour {
		return l10n.L("expires in %s", FormatCountdown(t, now))
	}
	return l10n.L("expires %s", FormatShortDate(t))
}

// sameGroup: within the next day deadlines group by a short span, later by
// local date.
func sameGroup(first, t, now time.Time) bool {
	if first.Sub(now) < 24*time.Hour {
		return t.Sub(first) < expiringGroupSpan
	}
	return t.Local().Format("2006-01-02") == first.Local().Format("2006-01-02")
}

func expiringGroups(items []expiringItem, now time.Time) []ExpiringGroupView {
	var groups []ExpiringGroupView
	for start := 0; start < len(items); {
		first := items[start].o.End
		end := start
		for end < len(items) && sameGroup(first, items[end].o.End, now) {
			end++
		}
		members := append([]expiringItem(nil), items[start:end]...)
		sort.SliceStable(members, func(i, j int) bool { return members[i].left() > members[j].left() })
		left := first.Sub(now)
		sum := 0.0
		for _, it := range members {
			sum += it.left()
		}
		g := ExpiringGroupView{
			Countdown: first.Local().Format("1/2"),
			At:        l10n.L("expires in %d d %d h", int(left.Hours())/24, int(left.Hours())%24),
			Note:      KeyCount(len(members)) + " · " + monthCredits(sum),
			Tone:      expiringTone(first, now),
		}
		if left < 24*time.Hour {
			g.Countdown = l10n.L("in %s", FormatCountdown(first, now))
			g.At = l10n.L("expires at %s", first.Local().Format("15:04"))
		}
		for _, it := range members {
			g.Keys = append(g.Keys, expiringChip(it, now))
		}
		groups = append(groups, g)
		start = end
	}
	return groups
}

func expiringChip(it expiringItem, now time.Time) ExpiringChipView {
	o := it.o
	credits, tokens := standardCredits(Standard, Monthly, it.left())
	chip := ExpiringChipView{
		Index:   it.key.Index,
		Key:     it.key.Key,
		Active:  it.key.Active,
		Bar:     Bar{Value: o.Left, Tone: ToneSecondary},
		Percent: FormatPercent(o.Left),
		Credits: credits,
		Tokens:  tokens,
	}
	help := []string{
		it.key.Key,
		l10n.L("%s of the monthly quota left (about %s credits), expires %s", FormatPercent(o.Left), monthCredits(it.left()), o.End.Local().Format("1/2 15:04")),
		l10n.L("The weekly and 5-hour quotas let at most %s through before then", monthCredits(it.usable())),
	}
	switch {
	case it.hasLoss():
		chip.Note, chip.NoteTone = l10n.L("%s will be lost", monthCredits(it.loss())), ToneDanger
		chip.Bar.Tone = ToneDanger
		if it.atRisk(now) && o.HasStartBy {
			if !o.StartBy.After(now) {
				help = append(help, l10n.L("Start now to keep the remaining %s", monthCredits(it.usable())))
			} else {
				help = append(help, l10n.L("Start within %s (by %s), or 3 days idle loses %s in total", FormatSpan(o.StartBy.Sub(now)), FormatShortDate(o.StartBy), monthCredits(it.restLoss())))
			}
		}
	case it.atRisk(now):
		if !o.HasStartBy || !o.StartBy.After(now) {
			chip.Note, chip.NoteTone = l10n.L("Start now"), ToneDanger
			help = append(help, l10n.L("Start using now"))
		} else {
			tone := expiringTone(o.StartBy, now)
			if tone == ToneSecondary {
				tone = ToneWarning
			}
			chip.Note, chip.NoteTone = l10n.L("Start within %s", FormatSpan(o.StartBy.Sub(now))), tone
			help = append(help, l10n.L("Start within %s (by %s)", FormatSpan(o.StartBy.Sub(now)), FormatShortDate(o.StartBy)))
		}
		chip.Bar.Tone = chip.NoteTone
	}
	chip.Help = strings.Join(help, "\n")
	return chip
}
