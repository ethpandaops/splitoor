package safe

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Rate limit headers sent by the Safe API on every response.
const (
	headerRateLimitLimit     = "X-Ratelimit-Limit"
	headerRateLimitRemaining = "X-Ratelimit-Remaining"
	headerRateLimitReset     = "X-Ratelimit-Reset"
	headerRateLimitPlan      = "X-Ratelimit-Plan"
)

// RateLimit is the quota state reported by the Safe API's x-ratelimit-*
// headers. The Has* fields say whether the matching header was present and
// parsed.
type RateLimit struct {
	Limit        int64
	Remaining    int64
	Reset        time.Duration // time until the quota resets
	Plan         string
	HasLimit     bool
	HasRemaining bool
	HasReset     bool
}

// ParseRateLimit reads the x-ratelimit-* headers. Missing or malformed
// headers leave their Has* field false.
func ParseRateLimit(h http.Header) RateLimit {
	var rl RateLimit

	rl.Limit, rl.HasLimit = parseNonNegativeInt(h.Get(headerRateLimitLimit))
	rl.Remaining, rl.HasRemaining = parseNonNegativeInt(h.Get(headerRateLimitRemaining))

	if seconds, ok := parseNonNegativeInt(h.Get(headerRateLimitReset)); ok {
		rl.Reset = time.Duration(seconds) * time.Second
		rl.HasReset = true
	}

	rl.Plan = strings.TrimSpace(h.Get(headerRateLimitPlan))

	return rl
}

// QuotaExhausted reports whether the response says no requests remain in
// the current quota window.
func (r RateLimit) QuotaExhausted() bool {
	return r.HasRemaining && r.Remaining == 0
}

func parseNonNegativeInt(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}

	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}

	return n, true
}

// Bounds on how long the client stops calling the API once the monthly quota
// is exhausted.
const (
	// minQuotaBackoff keeps a reset of 0 or a few seconds from turning into a
	// tight retry loop.
	minQuotaBackoff = time.Minute
	// maxQuotaBackoff caps the pause so a quota restored early (a plan
	// upgrade, a new key) or a wrong reset header is noticed within the hour.
	// While exhausted that costs at most 24 rejected requests a day.
	maxQuotaBackoff = time.Hour
	// maxQuotaJitter spreads the probes of several replicas sharing a key.
	maxQuotaJitter = time.Minute
)

// quotaBackoff returns how long to stop calling the API after a 429 that
// reports an exhausted quota, before jitter: the time until the reset,
// clamped to [minQuotaBackoff, maxQuotaBackoff]. Without a reset header it
// waits the maximum.
func quotaBackoff(rl RateLimit) time.Duration {
	if !rl.HasReset {
		return maxQuotaBackoff
	}

	return min(max(rl.Reset, minQuotaBackoff), maxQuotaBackoff)
}
