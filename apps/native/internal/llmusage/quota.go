package llmusage

import (
	"strings"

	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/keys"
)

// Credits are Factory's billable tokens, what the quota windows count. The
// sizes of a Pro key's windows are the Key Pool's (keys.MonthlyStandardCredits
// says how they were fitted), which routes on them too.
const (
	FiveHourStandardCredits     = keys.FiveHourStandardCredits
	PlusFiveHourStandardCredits = keys.PlusFiveHourStandardCredits
	MaxFiveHourStandardCredits  = keys.MaxFiveHourStandardCredits
	WeeklyStandardCredits       = keys.WeeklyStandardCredits
	MonthlyStandardCredits      = keys.MonthlyStandardCredits
)

// FiveHourShare is the percent of a key's monthly Standard quota that one
// 5-hour window holds.
func FiveHourShare(plan string) float64 { return keys.FiveHourShare(plan) }

// WindowCredits is the Standard credits behind percent of a window; ok is
// false for the 5-hour window, whose size is the least certain.
func WindowCredits(w Window, percent float64) (float64, bool) {
	switch w {
	case Weekly:
		return percent / 100 * WeeklyStandardCredits, true
	case Monthly:
		return percent / 100 * MonthlyStandardCredits, true
	}
	return 0, false
}

// TokenWeight is a model's credit weight per input, output and cache-read
// token; a cache write weighs 1.25 input tokens. ID matches the model's ID
// or a dated suffix in requests. A variant with its own price (a "-fast")
// needs its own row. Common marks the models TokenEquivalents spells out:
// a few, so that its tooltip stays short.
type TokenWeight struct {
	Model, ID                string
	Input, Output, CacheRead float64
	Common                   bool
}

// StandardTokenWeights are Factory's weights of the models the request log
// has shown, from the droid CLI's cost table: an input token weighs the
// model's multiplier, an output token that times its output multiplier, and
// a cache read that times its cache-read multiplier. The CLI applies a
// running promotion on top, which this table leaves out. The registry of the
// droid in use (UseDroidModels) comes first, promotions included; a model in
// neither is counted as unpriced.
var StandardTokenWeights = []TokenWeight{
	{"Opus 5.5", "claude-opus-5-5", 1.6, 8, 0.08, true},
	{"Opus 5", "claude-opus-5", 2, 10, 0.2, false},
	// Droid 1.7.0: 3.2 input, 5x output and the default 0.1x cache
	// read, not Fable 5.1's 0.025x cache read.
	{"Fable 5.2", "claude-fable-5.2", 3.2, 16, 0.32, false},
	{"Fable 5.1", "claude-fable-5.1", 4, 20, 0.1, true},
	{"Sonnet 5.5", "claude-sonnet-5-5", 0.8, 4, 0.04, true},
	{"Haiku 5.5", "claude-haiku-5-5", 0.04, 0.2, 0.004, false},
	{"Haiku 4.5", "claude-haiku-4-5", 0.4, 2, 0.04, true},
	{"DeepSeek V4.1 Flash", "deepseek-v4.1-flash", 0.12, 0.48, 0.00288, false},
	{"DeepSeek V4 Flash 0731", "deepseek-v4-flash-0731", 0.176, 0.528, 0.005632, false},
	{"GLM-5.3-Flash", "glm-5.3-flash", 0.06, 0.2004, 0.012, false},
	{"GLM-5.3", "glm-5.3", 0.56, 1.764, 0.056, false},
	{"GPT-6.1 Sol", "gpt-6.1-sol", 0.8, 4, 0.04, false},
	{"GPT-6 Astra", "gpt-6-astra", 4, 20, 0.4, false},
	{"GPT-6 Luna", "gpt-6-luna", 0.04, 0.2, 0.004, false},
	{"GPT-6 Sol", "gpt-6-sol", 0.8, 4, 0.08, false},
	{"GPT-5.6 Luna", "gpt-5.6-luna", 0.08, 0.48, 0.008, false},
	{"GPT-5.6 Sol", "gpt-5.6-sol", 2, 10, 0.2, false},
	{"Gemini 4 Carbon", "gemini-4-carbon", 1.6, 8, 0.08, false},
	{"Gemini 4 Argon", "gemini-4-argon", 1.6, 8, 0.08, false},
	{"Gemini 3.8 Flash", "gemini-3.8-flash", 0.6, 3, 0.06, false},
	{"Kimi K3", "kimi-k3", 1.2, 6, 0.12, false},
	{"Qwen3.8 Max", "qwen3.8-max", 0.8, 2.4, 0.08, false},
	{"Muse Spark 1.2", "muse-spark-1.2", 0.5, 1.7, 0.06, false},
}

// TokenEquivalents spells out what credits buy on each common model.
func TokenEquivalents(credits float64) string {
	lines := []string{l10n.L("About %s credits, which is:", FormatCredits(credits))}
	for _, w := range StandardTokenWeights {
		if !w.Common {
			continue
		}
		lines = append(lines, l10n.L("%s: %s input tokens, or %s output tokens", w.Model, FormatCredits(credits/w.Input), FormatCredits(credits/w.Output)))
	}
	lines = append(lines, l10n.L("All cache reads: about %s tokens on Opus 5.5", FormatCredits(credits/0.08)))
	lines = append(lines, l10n.L("A Pro key's weekly quota is about %s credits, estimated from the request log; a Plus key's holds 5 times that, a Max key's 10.", FormatCredits(WeeklyStandardCredits)))
	return strings.Join(lines, "\n")
}
