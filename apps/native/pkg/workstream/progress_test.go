package workstream

import (
	"encoding/json"
	"math"
	"testing"
)

func TestNormalizeProgressEstimate(t *testing.T) {
	cases := []struct {
		in   float64
		want float64
	}{
		{0, 0},
		{0.4, 0.4},
		{0.65, 0.65},
		{1, 1},
		{65, 0.65},
		{100, 1},
		{150, 1},
		{-5, 0},
		{math.NaN(), 0},
		{math.Inf(1), 0},
		{math.Inf(-1), 0},
	}
	for _, c := range cases {
		if got := NormalizeProgressEstimate(c.in); got != c.want {
			t.Errorf("NormalizeProgressEstimate(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestParseProgressEstimate(t *testing.T) {
	cases := []struct {
		name   string
		raw    any
		want   float64
		wantOK bool
	}{
		{"json 65", float64(65), 0.65, true},
		{"json ratio", 0.4, 0.4, true},
		{"int percent", int(65), 0.65, true},
		{"int64 ratio", int64(1), 1, true},
		{"json.Number", json.Number("65"), 0.65, true},
		{"negative clamps to 0", -0.2, 0, true},
		{"over 100 clamps to 1", float64(250), 1, true},
		{"string rejected", "65", 0, false},
		{"nil rejected", nil, 0, false},
		{"NaN rejected", math.NaN(), 0, false},
		{"Inf rejected", math.Inf(1), 0, false},
		{"bad json.Number rejected", json.Number("x"), 0, false},
	}
	for _, c := range cases {
		got, ok := ParseProgressEstimate(c.raw)
		if ok != c.wantOK || got != c.want {
			t.Errorf("%s: ParseProgressEstimate(%#v) = (%v, %v), want (%v, %v)", c.name, c.raw, got, ok, c.want, c.wantOK)
		}
	}
}
