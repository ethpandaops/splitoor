package safe

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestParseRateLimit(t *testing.T) {
	tests := []struct {
		name          string
		headers       map[string]string
		want          RateLimit
		wantExhausted bool
	}{
		{
			name:    "no headers",
			headers: map[string]string{},
			want:    RateLimit{},
		},
		{
			name: "monthly quota exhausted (production 429)",
			headers: map[string]string{
				"x-ratelimit-limit":     "50000",
				"x-ratelimit-plan":      "builder",
				"x-ratelimit-remaining": "0",
				"x-ratelimit-reset":     "2592000",
				"x-ratelimit-warning":   "100% of monthly quota used",
			},
			want: RateLimit{
				Limit: 50000, HasLimit: true,
				Remaining: 0, HasRemaining: true,
				Reset: 30 * 24 * time.Hour, HasReset: true,
				Plan: "builder",
			},
			wantExhausted: true,
		},
		{
			name: "quota available",
			headers: map[string]string{
				"X-RateLimit-Limit":     "50000",
				"X-RateLimit-Remaining": "29284",
				"X-RateLimit-Reset":     "86400",
			},
			want: RateLimit{
				Limit: 50000, HasLimit: true,
				Remaining: 29284, HasRemaining: true,
				Reset: 24 * time.Hour, HasReset: true,
			},
		},
		{
			name: "whitespace is trimmed",
			headers: map[string]string{
				"x-ratelimit-remaining": " 0 ",
				"x-ratelimit-plan":      " builder ",
			},
			want:          RateLimit{HasRemaining: true, Plan: "builder"},
			wantExhausted: true,
		},
		{
			name: "malformed values are ignored",
			headers: map[string]string{
				"x-ratelimit-limit":     "lots",
				"x-ratelimit-remaining": "-1",
				"x-ratelimit-reset":     "1.5",
			},
			want: RateLimit{},
		},
		{
			name:    "reset alone does not mean exhausted",
			headers: map[string]string{"x-ratelimit-reset": "60"},
			want:    RateLimit{Reset: time.Minute, HasReset: true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			for k, v := range tt.headers {
				h.Set(k, v)
			}

			got := ParseRateLimit(h)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantExhausted, got.QuotaExhausted())
		})
	}
}

func TestQuotaBackoff(t *testing.T) {
	tests := []struct {
		name string
		rl   RateLimit
		want time.Duration
	}{
		{name: "no reset header waits the cap", rl: RateLimit{}, want: maxQuotaBackoff},
		{name: "reset beyond the cap is capped", rl: RateLimit{Reset: 27 * 24 * time.Hour, HasReset: true}, want: maxQuotaBackoff},
		{name: "reset within the cap is used", rl: RateLimit{Reset: 10 * time.Minute, HasReset: true}, want: 10 * time.Minute},
		{name: "imminent reset waits the floor", rl: RateLimit{Reset: 3 * time.Second, HasReset: true}, want: minQuotaBackoff},
		{name: "zero reset waits the floor", rl: RateLimit{HasReset: true}, want: minQuotaBackoff},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, quotaBackoff(tt.rl))
		})
	}
}
