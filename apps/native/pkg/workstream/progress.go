package workstream

import (
	"encoding/json"
	"math"
)

// NormalizeProgressEstimate converts a ledger's progressEstimate to Droi's
// 0..1 scale. Values above 1 are read as percentages (0..100), so official
// ledgers that write 65 are read as 0.65; values at or below 1 stay as ratios.
// NaN and infinity become 0, and the result is clamped to 0..1.
func NormalizeProgressEstimate(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v > 1 {
		v /= 100
	}
	return max(0, min(1, v))
}

// ParseProgressEstimate reads progressEstimate from a decoded JSON value.
// It accepts JSON numbers and Go numeric values; ok is false for missing,
// non-numeric, NaN or infinite values.
func ParseProgressEstimate(raw any) (float64, bool) {
	var v float64
	switch n := raw.(type) {
	case float64:
		v = n
	case float32:
		v = float64(n)
	case int:
		v = float64(n)
	case int64:
		v = float64(n)
	case json.Number:
		f, err := n.Float64()
		if err != nil {
			return 0, false
		}
		v = f
	default:
		return 0, false
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return NormalizeProgressEstimate(v), true
}
