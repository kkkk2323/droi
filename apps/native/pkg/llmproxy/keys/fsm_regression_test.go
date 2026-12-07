package keys

import (
	"net/http"
	"sync"
	"testing"

	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/config"
)

func TestKeyRotatorConcurrentMarkSelectAndDoubleStop(t *testing.T) {
	cfg := config.New()
	k1, k2 := "fk-race-1111111111", "fk-race-2222222222"
	r := NewKeyRotator(cfg, []string{k1, k2})
	pct := 10.0
	r.SetUsageForTest(&KeyUsage{Key: k1, StandardPercent: &pct, CorePercent: &pct})
	r.SetUsageForTest(&KeyUsage{Key: k2, StandardPercent: &pct, CorePercent: &pct})

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 100 {
				r.SelectKeyForModel(k1, "claude-sonnet-4-5", nil)
				r.CanServePool(k1, PoolStandard)
			}
		})
		wg.Go(func() {
			for range 100 {
				r.MarkKeyPoolError(k1, PoolStandard, http.StatusTooManyRequests)
				r.MarkKeyHTTPError(k1, http.StatusUnauthorized)
			}
		})
	}
	wg.Wait()

	// Calling Stop() multiple times must not panic.
	r.Stop()
	r.Stop()
}
