package safe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"golang.org/x/time/rate"
)

// Client exposes Safe Transaction Service API client.
type Client interface {
	// GetQueuedTransactions returns queued transactions for a safe with nonce >= minNonce.
	GetQueuedTransactions(ctx context.Context, safeAddress string, minNonce int64) (*MultisigTransactionsResponse, error)
	// GetTransaction returns details for a specific transaction.
	GetTransaction(ctx context.Context, safeTxHash string) (*MultisigTransaction, error)
	// GetSafe returns details for a specific safe.
	GetSafe(ctx context.Context, safeAddress string) (*SafeResponse, error)
	// SetChain sets the chain name for the client.
	SetChain(chain string)
	// CheckInterval is how often a controller should poll the API by default.
	CheckInterval() time.Duration
}

// ErrQuotaExhausted is returned while the client has stopped calling the API
// because a 429 reported the quota used up (x-ratelimit-remaining: 0).
var ErrQuotaExhausted = errors.New("safe API quota exhausted")

const maxRateLimitRetries = 5

// requestTimeout bounds one Safe API request, so a hung connection cannot
// stall a controller's poll loop.
const requestTimeout = 30 * time.Second

type client struct {
	log           logrus.FieldLogger
	baseURL       string
	apiKey        string
	checkInterval time.Duration
	client        *http.Client
	metrics       *Metrics
	limiter       *rate.Limiter

	baseRate       rate.Limit    // Store original rate for restoration after 429
	rateMu         sync.Mutex    // Protect rate adjustments and backoff state
	rateLimitCh    chan struct{} // Non-nil when rate limited; closed when restored
	rateLimitCount int           // Consecutive rate limit pauses for exponential backoff

	quotaMu        sync.Mutex
	quotaExhausted bool      // set by a quota 429, cleared by any other response
	quotaUntil     time.Time // no requests are sent before this time

	now    func() time.Time
	jitter func(maxJitter time.Duration) time.Duration

	chain   string
	chainMu sync.Mutex
}

const defaultRateLimit = rate.Limit(5) // 5 req/s

// NewClient creates a new Safe Transaction Service API client.
func NewClient(
	ctx context.Context,
	log logrus.FieldLogger,
	monitor string,
	conf *Config,
) (*client, error) {
	return &client{
		log:           log.WithField("module", "safe"),
		baseURL:       conf.Endpoint,
		apiKey:        conf.APIKey,
		checkInterval: conf.CheckInterval,
		client:        &http.Client{Timeout: requestTimeout},
		metrics:       GetMetricsInstance("splitoor_safe", monitor),
		limiter:       rate.NewLimiter(defaultRateLimit, 1),
		baseRate:      defaultRateLimit,
		now:           time.Now,
		jitter:        randomJitter,
	}, nil
}

func randomJitter(maxJitter time.Duration) time.Duration {
	if maxJitter <= 0 {
		return 0
	}

	return rand.N(maxJitter) //nolint:gosec // spreads retries; not security sensitive
}

// SetChain sets the chain name for the client.
func (c *client) SetChain(chain string) {
	c.chainMu.Lock()
	defer c.chainMu.Unlock()

	c.chain = chain
}

// CheckInterval returns the configured Safe API poll interval.
func (c *client) CheckInterval() time.Duration {
	return c.checkInterval
}

// handleRateLimitResponse pauses the rate limiter and returns a channel that closes
// when the rate limiter is restored. If already rate limited, returns the existing
// channel so multiple goroutines coalesce on the same pause window. Consecutive
// rate limits apply exponential backoff to the delay and reduce the restore rate.
func (c *client) handleRateLimitResponse(resp *http.Response) <-chan struct{} {
	c.rateMu.Lock()
	defer c.rateMu.Unlock()

	// Already rate limited, return existing channel.
	if c.rateLimitCh != nil {
		return c.rateLimitCh
	}

	c.rateLimitCount++

	delay := 5 * time.Second

	if retryAfter := resp.Header.Get("Retry-After"); retryAfter != "" {
		if seconds, err := strconv.Atoi(retryAfter); err == nil {
			delay = time.Duration(seconds) * time.Second
		}
	}

	// Exponential backoff: double the delay for each consecutive rate limit, cap at 4x.
	if c.rateLimitCount > 1 {
		shift := min(c.rateLimitCount-1, 2)
		delay *= time.Duration(1 << shift)
	}

	// Reduce restore rate for consecutive rate limits: halve each time, cap at 1/4.
	shift := min(c.rateLimitCount-1, 2)
	restoreRate := c.baseRate / rate.Limit(int(1)<<shift)

	c.log.WithFields(logrus.Fields{
		"delay":       delay,
		"consecutive": c.rateLimitCount,
		"restore_rps": float64(restoreRate),
	}).Warn("rate limited by Safe API, pausing requests")

	c.limiter.SetLimit(0)

	restored := make(chan struct{})
	c.rateLimitCh = restored

	go func() {
		time.Sleep(delay)

		c.rateMu.Lock()
		c.limiter.SetLimit(restoreRate)
		c.rateLimitCh = nil
		c.rateMu.Unlock()

		c.log.WithField("rps", float64(restoreRate)).Info("rate limiter restored")

		close(restored)
	}()

	return restored
}

// resetRateLimitBackoff resets the consecutive rate limit counter and restores
// the base rate after a successful (non-429) response.
func (c *client) resetRateLimitBackoff() {
	c.rateMu.Lock()
	defer c.rateMu.Unlock()

	if c.rateLimitCount == 0 {
		return
	}

	c.rateLimitCount = 0
	c.limiter.SetLimit(c.baseRate)
}

// quotaPaused returns the time requests resume and true while requests are
// paused for an exhausted quota.
func (c *client) quotaPaused() (time.Time, bool) {
	c.quotaMu.Lock()
	defer c.quotaMu.Unlock()

	if c.now().Before(c.quotaUntil) {
		return c.quotaUntil, true
	}

	return time.Time{}, false
}

// pauseForQuota stops requests until the quota resets (see quotaBackoff) and
// returns when they resume. It logs only when the quota first runs out, so a
// probe that finds it still exhausted an hour later stays at debug level.
func (c *client) pauseForQuota(rl RateLimit, message string) time.Time {
	c.quotaMu.Lock()
	defer c.quotaMu.Unlock()

	now := c.now()
	c.quotaUntil = now.Add(quotaBackoff(rl) + c.jitter(maxQuotaJitter))

	fields := logrus.Fields{
		"resume_at": c.quotaUntil.UTC().Format(time.RFC3339),
		"limit":     rl.Limit,
		"plan":      rl.Plan,
	}

	if rl.HasReset {
		fields["reset_at"] = now.Add(rl.Reset).UTC().Format(time.RFC3339)
	}

	if message != "" {
		fields["message"] = message
	}

	if c.quotaExhausted {
		c.log.WithFields(fields).Debug("Safe API quota still exhausted, pausing requests")
	} else {
		c.log.WithFields(fields).Warn("Safe API quota exhausted, pausing requests until it resets")
	}

	c.quotaExhausted = true
	c.metrics.SetQuotaExhausted(true)

	return c.quotaUntil
}

// clearQuotaPause records that the API answered something other than 429,
// so the quota is available again.
func (c *client) clearQuotaPause() {
	c.quotaMu.Lock()
	defer c.quotaMu.Unlock()

	if !c.quotaExhausted {
		return
	}

	c.quotaExhausted = false
	c.quotaUntil = time.Time{}
	c.metrics.SetQuotaExhausted(false)
	c.log.Info("Safe API quota available again, resuming requests")
}

// getChain returns the current chain or an error if not set.
func (c *client) getChain() (string, error) {
	c.chainMu.Lock()
	defer c.chainMu.Unlock()

	if c.chain == "" {
		return "", errors.New("chain is not set")
	}

	return c.chain, nil
}

// request is one GET against the API. path is the route template used as a
// metric label; label is the safe address or tx hash it targets.
type request struct {
	chain string
	path  string
	label string
	url   string
}

// do sends one request, recording its metrics and quota headers. It fails
// with ErrQuotaExhausted, without sending anything, while requests are
// paused for the quota.
func (c *client) do(ctx context.Context, r request) (*http.Response, error) {
	if until, paused := c.quotaPaused(); paused {
		return nil, fmt.Errorf("%w: paused until %s", ErrQuotaExhausted, until.UTC().Format(time.RFC3339))
	}

	if err := c.limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limiter: %w", err)
	}

	start := time.Now()

	c.metrics.ObserveRequest(http.MethodGet, c.baseURL, r.path, r.chain, r.label)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.client.Do(req)
	if err != nil {
		c.metrics.ObserveResponse(http.MethodGet, c.baseURL, r.path, "error", r.chain, r.label, time.Since(start))

		return nil, fmt.Errorf("failed to execute request: %w", err)
	}

	c.metrics.ObserveResponse(http.MethodGet, c.baseURL, r.path, strconv.Itoa(resp.StatusCode), r.chain, r.label, time.Since(start))
	c.metrics.ObserveRateLimit(ParseRateLimit(resp.Header), c.now())

	return resp, nil
}

// get sends r and decodes a 200 response into out. A 429 that reports the
// quota exhausted pauses all requests until it resets and returns
// ErrQuotaExhausted. Any other 429 is a burst limit: it is retried after a
// short backoff, up to maxRateLimitRetries times.
func (c *client) get(ctx context.Context, r request, out any) error {
	for attempt := 0; ; attempt++ {
		resp, err := c.do(ctx, r)
		if err != nil {
			return err
		}

		if resp.StatusCode != http.StatusTooManyRequests {
			return c.decode(resp, out)
		}

		if rl := ParseRateLimit(resp.Header); rl.QuotaExhausted() {
			until := c.pauseForQuota(rl, readErrorMessage(resp.Body))
			resp.Body.Close()

			return fmt.Errorf("%w: paused until %s", ErrQuotaExhausted, until.UTC().Format(time.RFC3339))
		}

		if attempt >= maxRateLimitRetries {
			resp.Body.Close()

			return fmt.Errorf("rate limit retries exhausted after %d attempts", maxRateLimitRetries)
		}

		restored := c.handleRateLimitResponse(resp)
		resp.Body.Close()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-restored:
		}
	}
}

func (c *client) decode(resp *http.Response, out any) error {
	defer resp.Body.Close()

	c.clearQuotaPause()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	c.resetRateLimitBackoff()

	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}

	return nil
}

// readErrorMessage returns the error_msg of a Safe API error body, if any.
func readErrorMessage(body io.Reader) string {
	var payload struct {
		ErrorMsg string `json:"error_msg"` //nolint:tagliatelle // Safe API field name
	}

	if err := json.NewDecoder(io.LimitReader(body, 4096)).Decode(&payload); err != nil {
		return ""
	}

	return payload.ErrorMsg
}

func (c *client) GetQueuedTransactions(
	ctx context.Context,
	safeAddress string,
	minNonce int64,
) (*MultisigTransactionsResponse, error) {
	chain, err := c.getChain()
	if err != nil {
		return nil, err
	}

	var result MultisigTransactionsResponse

	if err = c.get(ctx, request{
		chain: chain,
		path:  "/tx-service/:chain/api/v2/safes/:safe_address/multisig-transactions/",
		label: safeAddress,
		url: fmt.Sprintf(
			"%s/tx-service/%s/api/v2/safes/%s/multisig-transactions/?executed=false&nonce__gte=%d",
			c.baseURL, chain, safeAddress, minNonce,
		),
	}, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

func (c *client) GetTransaction(
	ctx context.Context,
	safeTxHash string,
) (*MultisigTransaction, error) {
	chain, err := c.getChain()
	if err != nil {
		return nil, err
	}

	var result MultisigTransaction

	if err = c.get(ctx, request{
		chain: chain,
		path:  "/tx-service/:chain/api/v2/multisig-transactions/:safe_tx_hash/",
		label: safeTxHash,
		url:   fmt.Sprintf("%s/tx-service/%s/api/v2/multisig-transactions/%s/", c.baseURL, chain, safeTxHash),
	}, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

func (c *client) GetSafe(ctx context.Context, safeAddress string) (*SafeResponse, error) {
	chain, err := c.getChain()
	if err != nil {
		return nil, err
	}

	var result SafeResponse

	if err = c.get(ctx, request{
		chain: chain,
		path:  "/tx-service/:chain/api/v1/safes/:safe_address/",
		label: safeAddress,
		url:   fmt.Sprintf("%s/tx-service/%s/api/v1/safes/%s/", c.baseURL, chain, safeAddress),
	}, &result); err != nil {
		return nil, err
	}

	return &result, nil
}
