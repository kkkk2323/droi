package llmusage

import (
	"strings"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/keys"
)

// proDay is a spend a day in percent of a Pro key's month, from millions of
// credits.
func proDay(millions float64) float64 { return millions * 1e6 / MonthlyStandardCredits * 100 }

// sharedKeys are the two Max keys of 2026-12-13 (ADR 0042) and what they had
// spent: the quota log's days in tenths of a Pro key's month, today last.
func sharedKeys(loc *time.Location) (pool []keys.KeyState, now time.Time, spend *Spend) {
	now = time.Date(2026, 12, 13, 15, 30, 0, 0, loc)
	ts := func(d, h, m int) string { return time.Date(2026, 12, d, h, m, 0, 0, loc).Format(time.RFC3339) }
	key := func(index int, active bool, five, week, month float64, fiveEnd, weekEnd, monthEnd string) keys.KeyState {
		return keys.KeyState{Index: index, Key: "fk-key" + string(rune('0'+index)), Status: "ok", Plan: "max", Active: active,
			Limits: &keys.KeyLimits{Standard: &keys.PoolLimits{
				FiveHour: &keys.BucketLimit{UsedPercent: five, WindowEnd: fiveEnd},
				Weekly:   &keys.BucketLimit{UsedPercent: week, WindowEnd: weekEnd},
				Monthly:  &keys.BucketLimit{UsedPercent: month, WindowEnd: monthEnd},
			}}}
	}
	pool = []keys.KeyState{
		key(1, false, 3, 2, 5, ts(13, 20, 13), ts(19, 10, 49), ts(29, 11, 50)),
		key(2, true, 3, 51, 53, ts(13, 20, 17), ts(17, 9, 1), ts(19, 8, 0)),
	}
	spend = &Spend{Recent: proDay(24.2), HasRecent: true}
	midnight := time.Date(2026, 12, 13, 0, 0, 0, 0, loc)
	for i, tenths := range []float64{4, 0, 2, 2, 2, 4, 1, 0, 3, 1, 3, 3, 5, 7, 1} {
		spend.Daily = append(spend.Daily, DaySpend{Day: midnight.AddDate(0, 0, i-14), Spent: tenths * 10})
	}
	return pool, now, spend
}

// The case that started the ledger: the first key's month ends in sixteen
// days, so the old list left it out, yet 218M of it is due at its weekly
// reset in six.
func TestExpiringListsTheLedger(t *testing.T) {
	chinese(t)
	loc := time.FixedZone("CST", 8*3600)
	pool, now, spend := sharedKeys(loc)
	on := func(d, h, m int) string { return FormatShortDate(time.Date(2026, 12, d, h, m, 0, 0, loc)) }

	v := BuildExpiring(pool, now, spend)
	if v.Summary != "2 把 key · 未来 7 天 3 个期限" || len(v.Rows) != 3 {
		t.Fatalf("summary = %q, rows = %+v", v.Summary, v.Rows)
	}
	want := []ExpiringRowView{
		{Index: 2, Active: true, When: on(17, 9, 1), In: "3 天 17 小时后", Kind: "周额度重置", Must: "要用 126M", Total: "累计 126M"},
		{Index: 2, Active: true, When: on(19, 8, 0), In: "5 天 16 小时后", Kind: "月额度到期", Must: "要用 326M", Total: "累计 326M", Lost: "另有 36.4M 已确定作废"},
		{Index: 1, When: on(19, 10, 49), In: "5 天 19 小时后", Kind: "周额度重置", Must: "要用 218M", Total: "累计 544M"},
	}
	for i, w := range want {
		got := v.Rows[i]
		if got.Plan != "Max" || !strings.Contains(got.Help, got.Key) {
			t.Errorf("row %d: plan %q, help %q", i, got.Plan, got.Help)
		}
		got.Key, got.Plan, got.Help = "", "", ""
		if got != w {
			t.Errorf("row %d = %+v, want %+v", i, got, w)
		}
	}
	// The windows behind the first key's 218M, for whoever asks why.
	if help := v.Rows[2].Help; !strings.Contains(help, on(19, 10, 49)+" 到 "+on(26, 10, 49)+"：最多 257M") || !strings.Contains(help, "到期前最多还能用 732M") {
		t.Errorf("the first key's help = %q", help)
	}

	// 544M in under six days is 93.8M a day; the keys spent 24.2M a day, and
	// 28.3M a day in their fastest six days. Nobody is asked to do that.
	if v.State != ExpiringTooMuch || v.Alert || v.Tone != ToneSecondary || v.Headline != "用不完" {
		t.Errorf("verdict = %v %q, alert %v, tone %v", v.State, v.Headline, v.Alert, v.Tone)
	}
	if v.Need != on(19, 10, 49)+" 前要用 544M（每天 93.8M）" {
		t.Errorf("need = %q", v.Need)
	}
	if v.Pace != "近 7 天平均每天 24.2M · 近 14 天最快的 6 天每天 28.3M" {
		t.Errorf("pace = %q", v.Pace)
	}
	if v.Outcome != "按这个速度，这些期限预计作废约 440M，其中 36.4M 已确定" || v.Short != "用不完 · 预计作废约 440M" {
		t.Errorf("outcome = %q, short = %q", v.Outcome, v.Short)
	}
	if icon := BuildMenuBar(pool, v, now).Icon; icon == TrayExpiring {
		t.Errorf("the menu bar icon = %v for deadlines nobody can meet", icon)
	}

	// The cycle card reads the same ledger, so it names the same pace.
	if c := BuildCycle(pool, spend, now); c.Target != "到重置前匀速每天 93.8M" {
		t.Errorf("the cycle card's pace = %q", c.Target)
	}
}

func TestExpiringVerdicts(t *testing.T) {
	chinese(t)
	now := sampleNow
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	// A Pro key with a fifth of its month left and five days to spend it:
	// 15.4M, 3.08M a day.
	pool := []keys.KeyState{{Index: 1, Key: "fk-a", Status: "ok", Limits: &keys.KeyLimits{Standard: &keys.PoolLimits{
		Monthly: &keys.BucketLimit{UsedPercent: 80, WindowEnd: at(5 * 24 * time.Hour)},
	}}}}
	need := FormatShortDate(now.Add(5*24*time.Hour)) + " 前要用 15.4M（每天 3.08M）"
	days := func(spent ...float64) []DaySpend {
		var out []DaySpend
		for i, s := range append(spent, 0) {
			out = append(out, DaySpend{Day: now.AddDate(0, 0, i-len(spent)), Spent: s})
		}
		return out
	}

	v := BuildExpiring(pool, now, nil)
	if v.State != ExpiringUnknown || v.Headline != "" || v.Need != need || v.Pace != "" || v.Outcome != "记录满 1 天后可以对比" || v.Alert || v.Short != "" {
		t.Errorf("without a log = %+v", v)
	}
	if v.Summary != "1 把 key · 未来 7 天 1 个期限" || len(v.Rows) != 1 || v.Rows[0].Kind != "月额度到期" || v.Rows[0].Total != "" || v.Rows[0].Lost != "" {
		t.Errorf("rows = %+v, summary %q", v.Rows, v.Summary)
	}

	// 5% of a Pro month a day covers the 4% the deadline needs.
	v = BuildExpiring(pool, now, &Spend{Recent: 5, HasRecent: true})
	if v.State != ExpiringEnough || v.Tone != ToneGreen || v.Headline != "正常使用就够" || v.Short != v.Headline || v.Alert ||
		v.Need != need || v.Pace != "近 7 天平均每天 3.85M" || v.Outcome != "按这个速度，每个期限都能赶上" {
		t.Errorf("enough = %+v", v)
	}

	// 3% a day leaves 5% of the month unspent; the log holds five days at 6%.
	fast := &Spend{Recent: 3, HasRecent: true, Daily: days(1, 1, 6, 6, 6, 6, 6, 1)}
	v = BuildExpiring(pool, now, fast)
	if v.State != ExpiringSpeedUp || v.Tone != ToneWarning || !v.Alert || v.Headline != "要加快到每天 3.08M" || v.Short != v.Headline ||
		v.Pace != "近 7 天平均每天 2.31M · 近 8 天最快的 5 天每天 4.63M" || v.Outcome != "按这个速度，这些期限预计作废约 3.85M" {
		t.Errorf("speed up = %+v", v)
	}
	if icon := BuildMenuBar(pool, v, now).Icon; icon != TrayExpiring {
		t.Errorf("the menu bar icon = %v when spending faster saves quota", icon)
	}

	// One day at 6% is not five of them: the fastest five days held 3.6%.
	slow := &Spend{Recent: 3, HasRecent: true, Daily: days(3, 3, 3, 3, 6, 3, 3, 3)}
	v = BuildExpiring(pool, now, slow)
	if v.State != ExpiringTooMuch || v.Alert || v.Tone != ToneSecondary || v.Headline != "用不完" || v.Short != "用不完 · 预计作废约 3.85M" ||
		v.Pace != "近 7 天平均每天 2.31M · 近 8 天最快的 5 天每天 2.78M" || v.Outcome != "按这个速度，这些期限预计作废约 3.85M" {
		t.Errorf("too much = %+v", v)
	}
	// An average without days to look through has nothing faster to show.
	if v = BuildExpiring(pool, now, &Spend{Recent: 3, HasRecent: true}); v.State != ExpiringTooMuch || v.Pace != "近 7 天平均每天 2.31M" {
		t.Errorf("no days = %+v", v)
	}

	// Within a day the pace a day says nothing: the amount and the hour do.
	soon := []keys.KeyState{{Index: 1, Key: "fk-a", Status: "ok", Limits: &keys.KeyLimits{Standard: &keys.PoolLimits{
		Monthly: &keys.BucketLimit{UsedPercent: 80, WindowEnd: at(12 * time.Hour)},
	}}}}
	by := FormatShortDate(now.Add(12 * time.Hour))
	v = BuildExpiring(soon, now, &Spend{Recent: 10, HasRecent: true, Daily: days(2, 50, 2)})
	if v.State != ExpiringSpeedUp || v.Need != by+" 前要用 15.4M" || v.Headline != "要加快："+by+" 前用掉 15.4M" ||
		v.Pace != "近 7 天平均每天 7.71M · 近 3 天最高的一天 38.5M" {
		t.Errorf("within a day = %+v", v)
	}
}

func TestExpiringKeys(t *testing.T) {
	chinese(t)
	now := sampleNow
	if v := BuildExpiring(nil, now, nil); v.State != ExpiringNone || len(v.Rows) != 0 || v.Summary != "" || v.Need != "" || v.Empty == "" || v.Alert {
		t.Fatalf("no keys; got %+v", v)
	}
	// The sample's first key has two weeks of its month to go and 88% left:
	// the two weeks after this one carry 66.7%, so what this week has left,
	// a fifth of the month, is due at its reset.
	if v := BuildExpiring(sample(t).Keys, now, nil); len(v.Rows) != 1 || v.Rows[0].Kind != "周额度重置" || v.Rows[0].Must != "要用 "+FormatCredits(MonthlyStandardCredits*0.2) {
		t.Fatalf("the sample; got %+v", v.Rows)
	}
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	month := func(used float64, end time.Duration) *keys.KeyLimits {
		return &keys.KeyLimits{Standard: &keys.PoolLimits{Monthly: &keys.BucketLimit{UsedPercent: used, WindowEnd: at(end)}}}
	}
	day := 24 * time.Hour
	pool := []keys.KeyState{
		// The week under way outlasts the month: what it has left is all
		// that can be spent, and the rest of the 80% is gone.
		{Index: 1, Key: "a", Status: "ok", Limits: &keys.KeyLimits{Standard: &keys.PoolLimits{
			Monthly: &keys.BucketLimit{UsedPercent: 20, WindowEnd: at(70 * time.Hour)},
			Weekly:  &keys.BucketLimit{UsedPercent: 0, WindowEnd: at(120 * time.Hour)},
		}}},
		{Index: 2, Key: "b", Status: "ok", Limits: month(70, 2*time.Hour)},
		// The Key Pool does not route it.
		{Index: 3, Key: "c", Status: "http_403", Limits: month(0, time.Hour)},
		// Used up.
		{Index: 4, Key: "d", Status: "ok", Limits: month(100, time.Hour)},
		// Beyond the horizon, and one week covers it.
		{Index: 5, Key: "e", Status: "ok", Limits: month(70, 9*day)},
		// 2% left still counts until it is spent.
		{Index: 6, Key: "f", Status: "ok", Limits: month(98, 3*time.Hour)},
		// Fifteen days and 90% left: three weeks fit only if the first one
		// starts within 14 hours, and it must carry 23.3% of the month.
		{Index: 7, Key: "g", Status: "ok", Limits: month(10, 15*day)},
	}
	v := BuildExpiring(pool, now, nil)
	var got []string
	for _, r := range v.Rows {
		got = append(got, strings.Join([]string{"#" + string(rune('0'+r.Index)), r.In, r.Kind, r.Must, r.Total, r.Lost}, " | "))
	}
	// In credits: b's two hours hold one 5-hour window, the rest of its
	// 30% is gone; f's 2% fits; a's week; g's first week.
	week, five := float64(WeeklyStandardCredits), float64(FiveHourStandardCredits)
	b, f, g := five, MonthlyStandardCredits*0.02, MonthlyStandardCredits*0.9-2*week
	bLost, aLost := MonthlyStandardCredits*0.3-five, MonthlyStandardCredits*0.8-week
	want := []string{
		"#2 | 2 小时后 | 月额度到期 | 要用 " + FormatCredits(b) + " | 累计 " + FormatCredits(b) + " | 另有 " + FormatCredits(bLost) + " 已确定作废",
		"#6 | 3 小时后 | 月额度到期 | 要用 " + FormatCredits(f) + " | 累计 " + FormatCredits(b+f) + " | ",
		"#1 | 2 天 22 小时后 | 月额度到期 | 要用 " + FormatCredits(week) + " | 累计 " + FormatCredits(b+f+week) + " | 另有 " + FormatCredits(aLost) + " 已确定作废",
		"#7 | 7 天后 | 周额度未开始，最晚 " + FormatShortDate(now.Add(14*time.Hour)) + " 开始用 | 要用 " + FormatCredits(g) + " | 累计 " + FormatCredits(b+f+week+g) + " | ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if v.Summary != "4 把 key · 未来 7 天 4 个期限" || v.Outcome != "记录满 1 天后可以对比；"+FormatCredits(bLost+aLost)+" 已确定作废" {
		t.Errorf("summary = %q, outcome = %q", v.Summary, v.Outcome)
	}

	// A Max key ten days from its month's end with 95% left and no week
	// under way: two weeks fit whenever it starts, so no start is the last
	// one, and 218M is gone already.
	idle := []keys.KeyState{{Index: 1, Key: "m", Plan: "max", Status: "ok", Limits: month(5, 10*day)}}
	v = BuildExpiring(idle, now, nil)
	if len(v.Rows) != 1 || v.Rows[0].Kind != "周额度未开始，按现在开始算" || v.Rows[0].Must != "要用 257M" || v.Rows[0].Lost != "另有 218M 已确定作废" {
		t.Errorf("an idle key = %+v", v.Rows)
	}
}

func TestBestRun(t *testing.T) {
	day := func(spent ...float64) Spend {
		var s Spend
		for _, v := range spent {
			s.Daily = append(s.Daily, DaySpend{Spent: v})
		}
		return s
	}
	// Today, the last one, is not a whole day.
	s := day(1, 9, 2, 4, 6, 100)
	for _, tc := range []struct {
		days int
		rate float64
		got  int
	}{{1, 9, 1}, {2, 5.5, 2}, {3, 5, 3}, {5, 4.4, 5}, {9, 4.4, 5}, {0, 9, 1}} {
		if rate, got := s.BestRun(tc.days); rate != tc.rate || got != tc.got {
			t.Errorf("BestRun(%d) = %v over %d days, want %v over %d", tc.days, rate, got, tc.rate, tc.got)
		}
	}
	if rate, got := day(7).BestRun(3); rate != 0 || got != 0 {
		t.Errorf("only today: %v over %d days", rate, got)
	}
	if rate, got := (Spend{}).BestRun(3); rate != 0 || got != 0 {
		t.Errorf("no days: %v over %d days", rate, got)
	}
}
