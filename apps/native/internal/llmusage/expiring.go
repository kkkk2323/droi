package llmusage

import (
	"math"
	"strings"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/keys"
)

const (
	// expiringHorizon is how far ahead the Usage page lists deadlines: as
	// far as routing looks when it moves droid to a key about to lose quota.
	expiringHorizon = keys.ExpiringWithin
	// minLossPercent hides losses too small to act on.
	minLossPercent = 1.0
)

// ExpiringState is the verdict on the deadlines of the next days (ADR 0042).
type ExpiringState uint8

const (
	// ExpiringNone: no deadline within the horizon.
	ExpiringNone ExpiringState = iota
	// ExpiringUnknown: the quota log does not hold a day yet to judge by.
	ExpiringUnknown
	// ExpiringEnough: the last days' average spend meets every deadline.
	ExpiringEnough
	// ExpiringSpeedUp: the average does not, the fastest stretch as long as
	// the time left did.
	ExpiringSpeedUp
	// ExpiringTooMuch: not even that stretch meets them.
	ExpiringTooMuch
)

// ExpiringView is the pool's Deadline Ledger for the next days: what each
// key must spend by which reset for none of its month to be lost, and
// whether the keys' own pace gets there.
type ExpiringView struct {
	State ExpiringState
	// Summary is the section's note, "2 keys · 3 deadlines in the next 7
	// days"; empty when nothing is due.
	Summary string
	// Headline is the verdict in a few words, Tone its colour. It is empty
	// without a log to judge by.
	Headline string
	Tone     Tone
	// Need is the deadline that asks for the most a day.
	Need string
	// Pace is what the keys spent lately, to set Need against.
	Pace string
	// Outcome is where that pace leads.
	Outcome string
	// Short is the verdict for the menu bar panel's line.
	Short string
	Rows  []ExpiringRowView
	// Alert: spending faster than lately, as fast as the keys have been
	// spent before, saves quota that is otherwise lost.
	Alert bool
	Help  string
	// Empty explains an empty list.
	Empty string
}

// ExpiringRowView is one deadline of one key.
type ExpiringRowView struct {
	Index  int
	Key    string
	Plan   string
	Active bool
	// When is the deadline, In how far off it is.
	When string
	In   string
	// Kind says which reset it is.
	Kind string
	// Must is what the key has to spend by then, counted from now; Total
	// what all the keys have to, empty when one key is listed.
	Must  string
	Total string
	// Lost is what the key can no longer spend, on its last row.
	Lost string
	Help string
}

// BuildExpiring lists the deadlines within expiringHorizon. spend, when it
// holds the last days' spend, is what they are judged against.
func BuildExpiring(pool []keys.KeyState, now time.Time, spend *Spend) ExpiringView {
	v := ExpiringView{
		Tone:  ToneSecondary,
		Help:  l10n.L("A key's monthly quota is lost at the month's end, and a week lets through only a third of it. So a key with much left must spend part of it before a weekly reset, or the weeks after cannot carry the rest.\nEach row is one such deadline in the next 7 days: by then the key has to have spent that much, counted from now. The sum is over all the keys. This follows from Factory's windows alone, whoever spends and however fast.\nThe verdict sets what the deadlines need against what the keys spent, from the Key Pool's quota log, which counts every computer that uses them. Normal use is enough: the last 7 days' average meets every deadline. Speed up: the average does not, the fastest stretch of that length in the log did. More than can be used: not even that stretch does.\nOnly the Standard pool is counted. Credits are converted from monthly quota percentages and are estimates."),
		Empty: l10n.L("No monthly quota is lost in the next 7 days."),
	}
	l := buildLedger(pool, now, expiringHorizon)
	if len(l.rows) == 0 {
		return v
	}
	v.Summary = l10n.L("%s · %s in the next 7 days", KeyCount(l.keys), deadlineCount(len(l.rows)))
	for _, r := range l.rows {
		v.Rows = append(v.Rows, expiringRow(r, l.keys > 1, now))
	}

	perDay, binding := l.pace(now)
	b := l.rows[binding]
	paced := b.due.At.Sub(now) >= 24*time.Hour
	v.Need = l10n.L("By %s, use %s", FormatShortDate(b.due.At), monthCredits(b.total))
	if paced {
		v.Need = l10n.L("By %s, use %s (%s a day)", FormatShortDate(b.due.At), monthCredits(b.total), monthCredits(perDay))
	}
	lost := l.lost()
	if lost < minLossPercent {
		lost = 0
	}
	certain := ""
	if lost > 0 {
		certain = l10n.L("%s cannot be used any more", monthCredits(lost))
	}

	var atUsual float64
	v.State, atUsual = l.verdict(spend, now)
	if v.State == ExpiringUnknown {
		v.Outcome = joinSentences(l10n.L("Compares once the log holds a whole day"), certain)
		return v
	}
	usual := spend.Recent
	v.Pace = l10n.L("Last 7 days: %s a day on average", monthCredits(usual))
	if v.State == ExpiringEnough {
		v.Tone = ToneGreen
		v.Headline = l10n.L("Normal use is enough")
		v.Short = v.Headline
		v.Outcome = joinSentences(l10n.L("At that pace every deadline is met"), certain)
		return v
	}
	// The stretch the verdict looked at for the deadline that asks the most,
	// when it shows more than the average does.
	if rate, got := spend.BestRun(int(math.Ceil(b.days(now)))); got > 0 && monthCredits(rate) != monthCredits(usual) && rate > usual {
		whole := len(spend.Daily) - 1
		if got == 1 {
			v.Pace += " · " + l10n.L("highest day of the last %d: %s", whole, monthCredits(rate))
		} else {
			v.Pace += " · " + l10n.L("fastest %d days of the last %d: %s a day", got, whole, monthCredits(rate))
		}
	}
	v.Outcome = l10n.L("At that pace about %s is lost at these deadlines", monthCredits(atUsual+lost))
	if lost > 0 {
		v.Outcome = l10n.L("At that pace about %s is lost at these deadlines, %s of it for certain", monthCredits(atUsual+lost), monthCredits(lost))
	}
	if v.State == ExpiringSpeedUp {
		v.Tone, v.Alert = ToneWarning, true
		v.Headline = l10n.L("Speed up: use %s by %s", monthCredits(b.total), FormatShortDate(b.due.At))
		if paced {
			v.Headline = l10n.L("Speed up to %s a day", monthCredits(perDay))
		}
		v.Short = v.Headline
		return v
	}
	v.Headline = l10n.L("More than can be used")
	v.Short = l10n.L("%s · about %s lost", v.Headline, monthCredits(atUsual+lost))
	return v
}

func deadlineCount(n int) string {
	if n == 1 {
		return l10n.L("%d deadline", n)
	}
	return l10n.L("%d deadlines", n)
}

// joinSentences joins the parts that are not empty.
func joinSentences(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, l10n.L("; "))
}

func expiringRow(r ledgerRow, several bool, now time.Time) ExpiringRowView {
	o := r.o
	row := ExpiringRowView{
		Index:  r.key.Index,
		Key:    r.key.Key,
		Plan:   keys.PlanName(r.key.Plan),
		Active: r.key.Active,
		When:   FormatShortDate(r.due.At),
		In:     l10n.L("in %s", FormatSpan(r.due.At.Sub(now))),
		Must:   l10n.L("use %s", monthCredits(r.must)),
	}
	if several {
		row.Total = l10n.L("%s across keys", monthCredits(r.total))
	}
	switch {
	case r.due.MonthEnd:
		row.Kind = l10n.L("Monthly quota ends")
	case r.due.Open:
		row.Kind = l10n.L("Weekly quota resets")
	default:
		// The week starts with the key's next request; until then its
		// reset moves with now, and routing's deadline is the latest start
		// that still fits the weeks the month needs.
		row.Kind = l10n.L("Week not started: counted from now")
		if by, ok := keys.QuotaDeadline(PoolOf(r.key, Standard), r.key.Plan, now); ok && by.Before(r.due.At) {
			row.Kind = l10n.L("Week not started: start by %s", FormatShortDate(by))
		}
	}
	if r.last && o.Lost() >= minLossPercent {
		row.Lost = l10n.L("%s more cannot be used any more", monthCredits(o.Lost()*r.scale))
	}
	help := []string{
		r.key.Key,
		l10n.L("%s of the monthly quota left (about %s credits), expires %s", FormatPercent(o.Left), monthCredits(o.Left*r.scale), o.End.Local().Format("1/2 15:04")),
		l10n.L("The weekly and 5-hour quotas let at most %s through before then", monthCredits(o.Usable*r.scale)),
	}
	for _, w := range o.Windows {
		help = append(help, l10n.L("%s to %s: at most %s", FormatShortDate(w.Start), FormatShortDate(w.End), monthCredits(w.Cap*r.scale)))
	}
	row.Help = strings.Join(help, "\n")
	return row
}
