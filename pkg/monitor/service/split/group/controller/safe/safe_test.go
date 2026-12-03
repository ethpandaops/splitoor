package safe

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ethpandaops/splitoor/pkg/monitor/notifier"
	"github.com/ethpandaops/splitoor/pkg/monitor/safe"
)

const (
	testSafeAddress     = "0x00000000000000000000000000000000000000aa"
	testSplitAddress    = "0x00000000000000000000000000000000000000bb"
	testRecoveryAddress = "0x00000000000000000000000000000000000000cc"
	testSplitsContract  = "0x00000000000000000000000000000000000000dd"
	testSigner1         = "0x0000000000000000000000000000000000000001"
	testSigner2         = "0x0000000000000000000000000000000000000002"
)

// fakeSafeClient serves a settable Safe state and counts the API calls made.
type fakeSafeClient struct {
	mu       sync.Mutex
	nonce    int64
	queue    []safe.MultisigTransaction
	details  map[string]*safe.MultisigTransaction
	err      error
	interval time.Duration

	safeCalls, listCalls int
	detailCalls          []string
}

func (f *fakeSafeClient) GetSafe(context.Context, string) (*safe.SafeResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.safeCalls++

	if f.err != nil {
		return nil, f.err
	}

	return &safe.SafeResponse{Nonce: f.nonce, Threshold: 2, Owners: []string{testSigner1, testSigner2}}, nil
}

func (f *fakeSafeClient) GetQueuedTransactions(_ context.Context, _ string, minNonce int64) (*safe.MultisigTransactionsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.listCalls++

	if f.err != nil {
		return nil, f.err
	}

	var results []safe.MultisigTransaction

	for _, tx := range f.queue {
		if tx.Nonce >= minNonce {
			results = append(results, tx)
		}
	}

	return &safe.MultisigTransactionsResponse{Count: len(results), Results: results}, nil
}

func (f *fakeSafeClient) GetTransaction(_ context.Context, hash string) (*safe.MultisigTransaction, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.detailCalls = append(f.detailCalls, hash)

	if f.err != nil {
		return nil, f.err
	}

	return f.details[hash], nil
}

func (f *fakeSafeClient) SetChain(string) {}

func (f *fakeSafeClient) CheckInterval() time.Duration { return f.interval }

func newTestSafe(t *testing.T, client safe.Client, conf *Config) (*Safe, error) {
	t.Helper()

	publisher, err := notifier.NewPublisher(context.Background(), logrus.New(), "test", notifier.Config{})
	require.NoError(t, err)

	if conf == nil {
		conf = &Config{Address: testSafeAddress, Threshold: 2, Signers: []string{testSigner1, testSigner2}}
	}

	return New(context.Background(), logrus.New(), "test", "group-"+t.Name(), conf,
		testSplitAddress, testRecoveryAddress, testSplitsContract, nil, client, publisher)
}

// recoveryTx builds a queued transaction and its details. A valid one is
// the updateSplit that moves the split into its recovery state.
func recoveryTx(c *Safe, hash string, nonce int64, confirmations int, valid bool) (safe.MultisigTransaction, *safe.MultisigTransaction) {
	accounts := make([]any, len(c.recoveryAccounts))
	for i, a := range c.recoveryAccounts {
		accounts[i] = a
	}

	allocations := make([]any, len(c.recoveryAllocations))
	for i, a := range c.recoveryAllocations {
		allocations[i] = strconv.FormatUint(uint64(a), 10)
	}

	fee := "0"
	if !valid {
		fee = "1"
	}

	listed := safe.MultisigTransaction{
		SafeTxHash:            hash,
		Nonce:                 nonce,
		To:                    testSplitsContract,
		Modified:              fmt.Sprintf("2026-12-01T00:00:%02dZ", confirmations),
		ConfirmationsRequired: 2,
		Confirmations:         make([]safe.Confirmation, confirmations),
	}

	details := listed
	details.DataDecoded = &safe.DataDecoded{
		Method: "updateSplit",
		Parameters: []safe.Parameter{
			{Name: "split", Value: testSplitAddress},
			{Name: "accounts", Value: accounts},
			{Name: "percentAllocations", Value: allocations},
			{Name: "distributorFee", Value: fee},
		},
	}

	return listed, &details
}

func TestSafe_PollCachesTransactionDetails(t *testing.T) {
	client := &fakeSafeClient{interval: 5 * time.Minute, details: map[string]*safe.MultisigTransaction{}}
	c, err := newTestSafe(t, client, nil)
	require.NoError(t, err)

	txA1, detailsA1 := recoveryTx(c, "0xa", 5, 1, true)
	txA2, detailsA2 := recoveryTx(c, "0xa", 5, 2, true)
	txB, detailsB := recoveryTx(c, "0xb", 6, 0, false)

	labels := c.metricLabels()

	steps := []struct {
		name        string
		nonce       int64
		queue       []safe.MultisigTransaction
		details     []*safe.MultisigTransaction
		wantFetched []string // detail requests made by this poll
		wantExists  float64
		wantQueue   float64
	}{
		{
			name:        "first poll fetches the queued transaction",
			nonce:       5,
			queue:       []safe.MultisigTransaction{txA1},
			details:     []*safe.MultisigTransaction{detailsA1},
			wantFetched: []string{"0xa"},
			wantExists:  1,
			wantQueue:   1,
		},
		{
			name:       "unchanged queue reuses the cached details",
			nonce:      5,
			queue:      []safe.MultisigTransaction{txA1},
			wantExists: 1,
			wantQueue:  1,
		},
		{
			name:        "a new confirmation refetches that transaction",
			nonce:       5,
			queue:       []safe.MultisigTransaction{txA2},
			details:     []*safe.MultisigTransaction{detailsA2},
			wantFetched: []string{"0xa"},
			wantExists:  1,
			wantQueue:   1,
		},
		{
			name:        "a newly queued transaction is fetched within one poll",
			nonce:       5,
			queue:       []safe.MultisigTransaction{txA2, txB},
			details:     []*safe.MultisigTransaction{detailsB},
			wantFetched: []string{"0xb"},
			wantExists:  1,
			wantQueue:   2,
		},
		{
			name:        "a nonce change refetches everything still queued",
			nonce:       6,
			queue:       []safe.MultisigTransaction{txA2, txB},
			wantFetched: []string{"0xb"},
			wantExists:  1, // 0xb is a recovery transaction, though invalid
			wantQueue:   1,
		},
		{
			name:       "an emptied queue fetches nothing",
			nonce:      7,
			queue:      nil,
			wantExists: 0,
			wantQueue:  0,
		},
	}

	for _, step := range steps {
		client.mu.Lock()
		client.nonce = step.nonce
		client.queue = step.queue
		client.detailCalls = nil

		for _, d := range step.details {
			client.details[d.SafeTxHash] = d
		}
		client.mu.Unlock()

		before := time.Now().Unix()

		c.pollSafe(context.Background())

		client.mu.Lock()
		assert.Equal(t, step.wantFetched, client.detailCalls, step.name)
		client.mu.Unlock()

		assert.InDelta(t, step.wantExists, testutil.ToFloat64(c.metrics.transactionRecoveryExists.WithLabelValues(labels...)), 0, step.name)
		assert.InDelta(t, step.wantQueue, testutil.ToFloat64(c.metrics.transactionQueueSize.WithLabelValues(labels...)), 0, step.name)
		assert.GreaterOrEqual(t, testutil.ToFloat64(c.metrics.safeLastSuccessTimestamp.WithLabelValues(labels...)), float64(before), step.name)
	}

	// Two calls per poll for the Safe and its queue, plus one detail fetch
	// per new or changed transaction.
	assert.Equal(t, len(steps), client.safeCalls)
	assert.Equal(t, len(steps), client.listCalls)
	assert.Empty(t, c.txCache)
}

func TestSafe_PollFailureKeepsLastGoodValues(t *testing.T) {
	client := &fakeSafeClient{interval: 5 * time.Minute, details: map[string]*safe.MultisigTransaction{}}
	c, err := newTestSafe(t, client, nil)
	require.NoError(t, err)

	tx, details := recoveryTx(c, "0xa", 5, 1, true)
	client.nonce = 5
	client.queue = []safe.MultisigTransaction{tx}
	client.details[tx.SafeTxHash] = details

	labels := c.metricLabels()

	c.pollSafe(context.Background())

	lastSuccess := testutil.ToFloat64(c.metrics.safeLastSuccessTimestamp.WithLabelValues(labels...))
	require.Positive(t, lastSuccess)
	require.InDelta(t, 1.0, testutil.ToFloat64(c.metrics.transactionRecoveryValid.WithLabelValues(labels...)), 0)

	// Overwrite the timestamp so a later success would be visible even
	// within the same second.
	c.metrics.UpdateSafeLastSuccessTimestamp(42, labels)

	for _, failure := range []error{
		fmt.Errorf("wrapped: %w", safe.ErrQuotaExhausted),
		assert.AnError,
	} {
		client.mu.Lock()
		client.err = failure
		client.mu.Unlock()

		c.pollSafe(context.Background())

		assert.InDelta(t, 42.0, testutil.ToFloat64(c.metrics.safeLastSuccessTimestamp.WithLabelValues(labels...)), 0)
		assert.InDelta(t, 1.0, testutil.ToFloat64(c.metrics.transactionRecoveryValid.WithLabelValues(labels...)), 0)
		assert.InDelta(t, 1.0, testutil.ToFloat64(c.metrics.transactionRecoveryExists.WithLabelValues(labels...)), 0)
		assert.InDelta(t, 1.0, testutil.ToFloat64(c.metrics.transactionQueueSize.WithLabelValues(labels...)), 0)
	}
}

func TestSafe_CheckInterval(t *testing.T) {
	tests := []struct {
		name     string
		override time.Duration
		want     time.Duration
		wantErr  bool
	}{
		{name: "inherits the global interval", want: 5 * time.Minute},
		{name: "controller override", override: 15 * time.Minute, want: 15 * time.Minute},
		{name: "override below the minimum", override: 12 * time.Second, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conf := &Config{
				Address:       testSafeAddress,
				Threshold:     2,
				Signers:       []string{testSigner1, testSigner2},
				CheckInterval: tt.override,
			}

			c, err := newTestSafe(t, &fakeSafeClient{interval: 5 * time.Minute}, conf)
			if tt.wantErr {
				require.ErrorContains(t, err, "below the minimum")

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, c.checkInterval)
		})
	}
}
