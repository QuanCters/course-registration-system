package middleware

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"course-registration-system/internal/httpx"

	"github.com/gin-gonic/gin"
)

const (
	defaultBucketIdleTTL = 10 * time.Minute
	defaultSweepInterval = 1 * time.Minute
	maxRateLimitBuckets  = 4096
)

type tokenBucket struct {
	tokens   float64
	lastSeen time.Time
}

type ipRateLimiter struct {
	mu            sync.Mutex
	rps           float64
	burst         float64
	idleTTL       time.Duration
	sweepInterval time.Duration
	lastSweep     time.Time
	now           func() time.Time
	buckets       map[string]*tokenBucket
}

func newIPRateLimiter(rps float64, burst int, nowFn func() time.Time) *ipRateLimiter {
	if nowFn == nil {
		nowFn = time.Now
	}

	refillWindow := time.Duration(math.Ceil(float64(burst)/rps)*2) * time.Second
	idleTTL := max(defaultBucketIdleTTL, refillWindow)

	return &ipRateLimiter{
		rps:           rps,
		burst:         float64(burst),
		idleTTL:       idleTTL,
		sweepInterval: defaultSweepInterval,
		lastSweep:     nowFn(),
		now:           nowFn,
		buckets:       make(map[string]*tokenBucket),
	}
}

func (l *ipRateLimiter) allow(ip string) (bool, int) {
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastSweep) >= l.sweepInterval {
		l.evictStaleLocked(now)
	}

	bucket, exists := l.buckets[ip]
	if !exists {
		if len(l.buckets) >= maxRateLimitBuckets {
			l.evictStaleLocked(now)
			if len(l.buckets) >= maxRateLimitBuckets {
				l.evictOldestLocked()
			}
		}
		l.buckets[ip] = &tokenBucket{
			tokens:   l.burst - 1,
			lastSeen: now,
		}
		return true, 0
	}

	if elapsed := now.Sub(bucket.lastSeen).Seconds(); elapsed > 0 {
		bucket.tokens = min(l.burst, bucket.tokens+elapsed*l.rps)
		bucket.lastSeen = now
	}

	if bucket.tokens >= 1 {
		bucket.tokens--
		return true, 0
	}

	retryAfter := int(math.Ceil((1 - bucket.tokens) / l.rps))
	if retryAfter < 1 {
		retryAfter = 1
	}
	return false, retryAfter
}

func (l *ipRateLimiter) evictStaleLocked(now time.Time) {
	for ip, bucket := range l.buckets {
		if now.Sub(bucket.lastSeen) >= l.idleTTL {
			delete(l.buckets, ip)
		}
	}
	l.lastSweep = now
}

func (l *ipRateLimiter) evictOldestLocked() {
	var oldestIP string
	var oldestTime time.Time
	first := true
	for ip, bucket := range l.buckets {
		if first || bucket.lastSeen.Before(oldestTime) {
			oldestIP = ip
			oldestTime = bucket.lastSeen
			first = false
		}
	}
	if !first {
		delete(l.buckets, oldestIP)
	}
}

// LoginRateLimit enforces a per-client-IP token bucket rate limit with lazy
// bucket eviction (no background goroutine). When rps <= 0 or burst <= 0, it passes through.
func LoginRateLimit(rps float64, burst int) gin.HandlerFunc {
	if rps <= 0 || burst <= 0 {
		return func(c *gin.Context) {
			c.Next()
		}
	}

	limiter := newIPRateLimiter(rps, burst, time.Now)
	return func(c *gin.Context) {
		allowed, retryAfter := limiter.allow(c.ClientIP())
		if !allowed {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, httpx.ErrorResponse{
				Code:  "rate_limited",
				Error: "too many requests",
			})
			return
		}
		c.Next()
	}
}
