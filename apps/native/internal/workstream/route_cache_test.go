package workstream

import (
	"fmt"
	"testing"
)

func TestRouteTitleRegexCacheIsBounded(t *testing.T) {
	c := newOwnershipTestCoordinator(t)
	total := maxRouteTitleRegexCache + 50
	for i := 0; i < total; i++ {
		expr := fmt.Sprintf("^route-expr-%d$", i)
		re, ok := c.routeTitleRegexp(expr)
		if !ok || re == nil {
			t.Fatalf("regex %q did not compile", expr)
		}
	}
	last := fmt.Sprintf("^route-expr-%d$", total-1)
	c.routeRegex.mu.Lock()
	size := len(c.routeRegex.items)
	_, hasLast := c.routeRegex.items[last]
	c.routeRegex.mu.Unlock()
	if size > maxRouteTitleRegexCache || size == 0 {
		t.Fatalf("regex cache size = %d, want 1..%d", size, maxRouteTitleRegexCache)
	}
	if !hasLast {
		t.Fatalf("latest regex %q was not cached; size=%d", last, size)
	}
	if _, ok := c.routeTitleRegexp("("); ok {
		t.Fatal("invalid regex compiled")
	}
}
