package safe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reply is one canned Safe API response.
type reply struct {
	status  int
	headers map[string]string
	body    string
}

var (
	// quotaExhausted is the 429 the Safe API sends once the monthly quota is
	// used up, as seen in production.
	quotaExhausted = reply{
		status: http.StatusTooManyRequests,
		headers: map[string]string{
			"x-ratelimit-limit":     "50000",
			"x-ratelimit-plan":      "builder",
			"x-ratelimit-remaining": "0",
			"x-ratelimit-reset":     "600",
			"x-ratelimit-warning":   "100% of monthly quota used",
		},
		body: `{"error_msg":"The monthly quota of 50000 requests on the Builder plan is used. It resets on 03 Dec 2026 23:23 UTC."}`,
	}
	burstWithQuotaLeft = reply{
		status: http.StatusTooManyRequests,
		headers: map[string]string{
			"Retry-After":           "1",
			"x-ratelimit-limit":     "50000",
			"x-ratelimit-remaining": "100",
		},
	}
	burstNoHeaders = reply{
		status:  http.StatusTooManyRequests,
		headers: map[string]string{"Retry-After": "1"},
	}
	ok = reply{
		status: http.StatusOK,
		headers: map[string]string{
			"x-ratelimit-limit":     "50000",
			"x-ratelimit-remaining": "49999",
			"x-ratelimit-reset":     "2592000",
			"x-ratelimit-plan":      "builder",
		},
		body: `{"address":"0x123","nonce":"7","threshold":2}`,
	}
)

// scriptedServer answers with replies in order, repeating the last one, and
// counts the requests it receives.
type scriptedServer struct {
	*httptest.Server

	mu       sync.Mutex
	replies  []reply
	requests int
}

func newScriptedServer(t *testing.T, replies ...reply) *scriptedServer {
	t.Helper()

	s := &scriptedServer{replies: replies}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		r := s.replies[min(s.requests, len(s.replies)-1)]
		s.requests++
		s.mu.Unlock()

		for k, v := range r.headers {
			w.Header().Set(k, v)
		}

		w.WriteHeader(r.status)
		_, _ = w.Write([]byte(r.body))
	}))
	t.Cleanup(s.Close)

	return s
}

func (s *scriptedServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.requests
}

// fakeClock is a settable clock for the client's quota pause.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.now
}

func (f *fakeClock) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.now = f.now.Add(d)
}

const testJitter = 30 * time.Second

func newTestClient(t *testing.T, url string, log logrus.FieldLogger, clock *fakeClock) *client {
	t.Helper()

	c, err := NewClient(context.Background(), log, "test", &Config{Endpoint: url, APIKey: "key", CheckInterval: 5 * time.Minute})
	require.NoError(t, err)

	c.SetChain("eth")
	c.now = clock.Now
	c.jitter = func(time.Duration) time.Duration { return testJitter }

	return c
}

func TestClient_TooManyRequests(t *testing.T) {
	tests := []struct {
		name         string
		replies      []reply
		wantQuotaErr bool
		wantRequests int
		wantPaused   bool
	}{
		{
			name:         "quota exhausted is not retried and pauses requests",
			replies:      []reply{quotaExhausted, ok},
			wantQuotaErr: true,
			wantRequests: 1,
			wantPaused:   true,
		},
		{
			name:         "burst limit with quota left is retried",
			replies:      []reply{burstWithQuotaLeft, ok},
			wantRequests: 2,
		},
		{
			name:         "burst limit without quota headers is retried",
			replies:      []reply{burstNoHeaders, ok},
			wantRequests: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newScriptedServer(t, tt.replies...)
			clock := &fakeClock{now: time.Unix(1_800_000_000, 0)}
			c := newTestClient(t, srv.URL, logrus.New(), clock)

			got, err := c.GetSafe(context.Background(), "0x123")
			if tt.wantQuotaErr {
				require.ErrorIs(t, err, ErrQuotaExhausted)
			} else {
				require.NoError(t, err)
				assert.Equal(t, int64(7), got.Nonce)
			}

			assert.Equal(t, tt.wantRequests, srv.count())

			_, paused := c.quotaPaused()
			assert.Equal(t, tt.wantPaused, paused)
		})
	}
}

func TestClient_QuotaPauseAndResume(t *testing.T) {
	srv := newScriptedServer(t, quotaExhausted, quotaExhausted, ok)
	clock := &fakeClock{now: time.Unix(1_800_000_000, 0)}
	log, hook := logtest.NewNullLogger()
	log.SetLevel(logrus.DebugLevel)
	c := newTestClient(t, srv.URL, log, clock)
	ctx := context.Background()

	warnings := func() int {
		n := 0

		for _, e := range hook.AllEntries() {
			if e.Level == logrus.WarnLevel {
				n++
			}
		}

		return n
	}

	// The quota runs out: one request, then a pause until the reset (600s)
	// plus jitter, logged once.
	_, err := c.GetSafe(ctx, "0x123")
	require.ErrorIs(t, err, ErrQuotaExhausted)
	assert.Equal(t, 1, srv.count())
	assert.Equal(t, 1, warnings())
	assert.InDelta(t, 1.0, testutil.ToFloat64(c.metrics.quotaExhausted), 0)
	assert.InDelta(t, 0.0, testutil.ToFloat64(c.metrics.rateLimitRemaining), 0)
	assert.InDelta(t, 50000.0, testutil.ToFloat64(c.metrics.rateLimitLimit), 0)
	assert.InDelta(t, float64(clock.Now().Add(600*time.Second).Unix()), testutil.ToFloat64(c.metrics.rateLimitResetTimestamp), 0)
	assert.InDelta(t, 1.0, testutil.ToFloat64(c.metrics.rateLimitInfo.WithLabelValues("builder")), 0)

	// Every call during the pause fails without reaching the API.
	for _, d := range []time.Duration{0, 5 * time.Minute, 5*time.Minute + 29*time.Second} {
		clock.Advance(d)

		_, err = c.GetQueuedTransactions(ctx, "0x123", 0)
		require.ErrorIs(t, err, ErrQuotaExhausted)
		assert.Equal(t, 1, srv.count())
	}

	// After the pause one probe goes out. Still exhausted: pause again,
	// without another warning.
	clock.Advance(2 * time.Second)

	_, err = c.GetTransaction(ctx, "0xabc")
	require.ErrorIs(t, err, ErrQuotaExhausted)
	assert.Equal(t, 2, srv.count())
	assert.Equal(t, 1, warnings())

	// The next probe succeeds and requests resume.
	clock.Advance(600*time.Second + testJitter + time.Second)

	got, err := c.GetSafe(ctx, "0x123")
	require.NoError(t, err)
	assert.Equal(t, int64(7), got.Nonce)
	assert.Equal(t, 3, srv.count())
	assert.InDelta(t, 0.0, testutil.ToFloat64(c.metrics.quotaExhausted), 0)
	assert.InDelta(t, 49999.0, testutil.ToFloat64(c.metrics.rateLimitRemaining), 0)

	_, paused := c.quotaPaused()
	assert.False(t, paused)
}

func TestClient_QuotaPauseLogsResetMessage(t *testing.T) {
	srv := newScriptedServer(t, quotaExhausted)
	log, hook := logtest.NewNullLogger()
	c := newTestClient(t, srv.URL, log, &fakeClock{now: time.Unix(1_800_000_000, 0)})

	_, err := c.GetSafe(context.Background(), "0x123")
	require.ErrorIs(t, err, ErrQuotaExhausted)

	entry := hook.LastEntry()
	require.NotNil(t, entry)
	assert.Equal(t, logrus.WarnLevel, entry.Level)
	assert.Contains(t, entry.Data["message"], "resets on 03 Dec 2026 23:23 UTC")
	assert.Equal(t, "builder", entry.Data["plan"])
	assert.Equal(t, time.Unix(1_800_000_600, 0).UTC().Format(time.RFC3339), entry.Data["reset_at"])
	assert.Equal(t, time.Unix(1_800_000_630, 0).UTC().Format(time.RFC3339), entry.Data["resume_at"])
	assert.Equal(t, int64(50000), entry.Data["limit"])
}
