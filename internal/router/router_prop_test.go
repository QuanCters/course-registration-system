package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/quick"
)

func TestPropertyTrustedProxyRateLimitIsolation(t *testing.T) {
	prop := func(a, b, c, d uint8, trustProxy bool) bool {
		// Distinct public client IPs inside 198.51.100.0/24 and 203.0.113.0/24.
		ip1 := fmt.Sprintf("198.51.100.%d", int(a%250)+1)
		ip2 := fmt.Sprintf("203.0.113.%d", int(b%250)+1)
		peer := fmt.Sprintf("127.0.%d.%d:41000", c%250, int(d%250)+1)

		deps := newTestRouterDeps(stubDBPinger{}, stubDBPinger{})
		deps.LoginRateLimitRPS = 0.0001
		deps.LoginRateLimitBurst = 1
		if trustProxy {
			deps.TrustedProxyCIDRs = []string{"127.0.0.0/8"}
		}
		r := New(deps)

		send := func(xff string) int {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(`{}`))
			req.RemoteAddr = peer
			req.Header.Set("X-Forwarded-For", xff)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			return rec.Code
		}

		firstCode := send(ip1)
		secondCode := send(ip2)

		if firstCode == http.StatusTooManyRequests {
			return false
		}
		if trustProxy {
			// Trusted proxy keeps separate rate-limit buckets per client IP.
			return secondCode != http.StatusTooManyRequests
		}
		// Untrusted peer ignores X-Forwarded-For and enforces peer bucket -> 429 on 2nd call.
		return secondCode == http.StatusTooManyRequests
	}

	if err := quick.Check(prop, &quick.Config{MaxCount: 100}); err != nil {
		t.Fatalf("property failed: %v", err)
	}
}
