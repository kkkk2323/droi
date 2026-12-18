package app

import (
	"testing"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func num(v float64) *float64 { return &v }

func whole(v int) *int { return &v }

func TestExperimentsReadInTheOrderARunIsRead(t *testing.T) {
	list := []gateway.WorkstreamExperiment{
		{ID: "E-05", Status: "discarded"},
		{ID: "E-07", Status: "queued"},
		{ID: "E-03", Status: "kept", Rank: whole(2)},
		{ID: "E-06", Status: "running"},
		{ID: "E-04", Status: "kept", Rank: whole(1)},
		{ID: "E-08", Status: "a status a newer skill writes"},
		{ID: "E-00", Status: "baseline"},
		{ID: "E-02", Status: "kept"},
		{ID: "E-01", Status: "discarded"},
	}
	var got []string
	for _, e := range sortedExperiments(list) {
		got = append(got, e.ID)
	}
	want := []string{"E-00", "E-04", "E-03", "E-02", "E-06", "E-07", "E-08", "E-01", "E-05"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
	if list[0].ID != "E-05" {
		t.Error("the list given was reordered")
	}
}

func TestAMetricIsWrittenInItsUnit(t *testing.T) {
	type m = gateway.WorkstreamExperimentMetric
	for _, c := range []struct {
		m     m
		value string
		delta string
	}{
		{m{Unit: "s", Value: num(281), Delta: num(-31.8), Decimals: whole(0)}, "281 s", "−31.8%"},
		{m{Unit: "s", Value: num(58.25), Delta: num(3)}, "58.25 s", "+3%"},
		{m{Unit: "percent", Value: num(97.5), Delta: num(1.5)}, "97.5%", "+1.5 pp"},
		{m{Unit: "percent", Value: num(100), Delta: num(0)}, "100%", "0 pp"},
		{m{Unit: "usd", Value: num(0.42)}, "$0.42", ""},
		{m{Unit: "USD", Value: num(-1.5)}, "−$1.5", ""},
		{m{Value: num(1412)}, "1412", ""},
		{m{Unit: "ms", Value: num(0.00123)}, "0.00123 ms", ""},
		{m{Unit: "MB", Value: num(512.004), Decimals: whole(2)}, "512.00 MB", ""},
		{m{Unit: "s", Value: num(1.0 / 3), Decimals: whole(40)}, "0.333333 s", ""},
		{m{Unit: "s", Delta: num(-2)}, "", "−2%"},
	} {
		if got := metricValue(c.m, c.m.Value); got != c.value {
			t.Errorf("value of %+v: %q, want %q", c.m, got, c.value)
		}
		if got := metricDelta(c.m); got != c.delta {
			t.Errorf("delta of %+v: %q, want %q", c.m, got, c.delta)
		}
	}
}

func TestAMetricIsJudgedByItsDirectionNoiseAndLimit(t *testing.T) {
	type m = gateway.WorkstreamExperimentMetric
	for name, c := range map[string]struct {
		m       m
		want    int
		limited bool
	}{
		"a build that got faster":                  {m{Direction: "min", Baseline: num(412), Value: num(281), Noise: num(6)}, standingBetter, false},
		"a build that got slower":                  {m{Direction: "min", Baseline: num(412), Value: num(440), Noise: num(6)}, standingWorse, false},
		"a change inside the noise":                {m{Direction: "min", Baseline: num(412), Value: num(408), Noise: num(6)}, standingNoise, false},
		"a change the size of the noise":           {m{Direction: "min", Baseline: num(412), Value: num(406), Noise: num(6)}, standingNoise, false},
		"a score that rose":                        {m{Direction: "max", Baseline: num(71), Value: num(74)}, standingBetter, false},
		"a score that fell under its limit":        {m{Direction: "max", Baseline: num(100), Value: num(98), Limit: num(100)}, standingWorse, true},
		"memory above its limit":                   {m{Direction: "min", Baseline: num(510), Value: num(640), Limit: num(600)}, standingWorse, true},
		"memory at its limit":                      {m{Direction: "min", Baseline: num(510), Value: num(600), Limit: num(600)}, standingWorse, false},
		"no change":                                {m{Direction: "max", Baseline: num(100), Value: num(100), Limit: num(100)}, standingNoise, false},
		"only a delta":                             {m{Direction: "min", Delta: num(-12)}, standingBetter, false},
		"a direction a newer skill writes":         {m{Direction: "sideways", Baseline: num(1), Value: num(2), Limit: num(0)}, standingUnknown, false},
		"a value that was not measured":            {m{Direction: "min", Baseline: num(412), Limit: num(400)}, standingUnknown, false},
		"the baseline itself, measured with noise": {m{Direction: "min", Baseline: num(412), Value: num(412), Noise: num(6)}, standingNoise, false},
	} {
		if got := metricStanding(c.m); got != c.want {
			t.Errorf("%s stands %d, want %d", name, got, c.want)
		}
		if got := breaksLimit(c.m); got != c.limited {
			t.Errorf("%s breaks its limit: %v, want %v", name, got, c.limited)
		}
	}
}

func TestARowShowsTheKeyMetricsOrTheFirst(t *testing.T) {
	e := gateway.WorkstreamExperiment{Metrics: []gateway.WorkstreamExperimentMetric{{Name: "a"}, {Name: "b", Key: true}, {Name: "c", Key: true}}}
	if got := keyMetrics(e); len(got) != 2 || got[0].Name != "b" || got[1].Name != "c" {
		t.Errorf("key metrics %+v", got)
	}
	e.Metrics[1].Key, e.Metrics[2].Key = false, false
	if got := keyMetrics(e); len(got) != 1 || got[0].Name != "a" {
		t.Errorf("no key metric: %+v", got)
	}
	if got := keyMetrics(gateway.WorkstreamExperiment{}); len(got) != 0 {
		t.Errorf("no metrics: %+v", got)
	}
}
