package safe

import (
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

type Metrics struct {
	requests        *prometheus.CounterVec
	responses       *prometheus.CounterVec
	requestDuration *prometheus.HistogramVec

	rateLimitRemaining      prometheus.Gauge
	rateLimitLimit          prometheus.Gauge
	rateLimitResetTimestamp prometheus.Gauge
	rateLimitInfo           *prometheus.GaugeVec
	quotaExhausted          prometheus.Gauge

	planMu sync.Mutex
	plan   string
}

var (
	metricsInstance *Metrics
	once            sync.Once
)

func GetMetricsInstance(namespace, monitorName string) *Metrics {
	once.Do(func() {
		constLabels := prometheus.Labels{"monitor": monitorName}

		metricsInstance = &Metrics{
			requests: prometheus.NewCounterVec(prometheus.CounterOpts{
				Namespace:   namespace,
				Name:        "request_count",
				Help:        "Number of requests",
				ConstLabels: constLabels,
			}, []string{"method", "endpoint", "path", "chain_id", "safe_address"}),
			responses: prometheus.NewCounterVec(prometheus.CounterOpts{
				Namespace:   namespace,
				Name:        "response_count",
				Help:        "Number of responses",
				ConstLabels: constLabels,
			}, []string{"method", "endpoint", "path", "code", "chain_id", "safe_address"}),
			requestDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
				Namespace:   namespace,
				Name:        "request_duration_seconds",
				Help:        "Request duration (in seconds.)",
				Buckets:     []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
				ConstLabels: constLabels,
			}, []string{"method", "endpoint", "path", "code", "chain_id", "safe_address"}),
			rateLimitRemaining: prometheus.NewGauge(prometheus.GaugeOpts{
				Namespace:   namespace,
				Name:        "ratelimit_remaining",
				Help:        "Requests left in the Safe API quota, from the last x-ratelimit-remaining header.",
				ConstLabels: constLabels,
			}),
			rateLimitLimit: prometheus.NewGauge(prometheus.GaugeOpts{
				Namespace:   namespace,
				Name:        "ratelimit_limit",
				Help:        "Size of the Safe API quota, from the last x-ratelimit-limit header.",
				ConstLabels: constLabels,
			}),
			rateLimitResetTimestamp: prometheus.NewGauge(prometheus.GaugeOpts{
				Namespace:   namespace,
				Name:        "ratelimit_reset_timestamp_seconds",
				Help:        "Unix time the Safe API quota resets, from the last x-ratelimit-reset header.",
				ConstLabels: constLabels,
			}),
			rateLimitInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
				Namespace:   namespace,
				Name:        "ratelimit_info",
				Help:        "Always 1. The plan label is the last x-ratelimit-plan header.",
				ConstLabels: constLabels,
			}, []string{"plan"}),
			quotaExhausted: prometheus.NewGauge(prometheus.GaugeOpts{
				Namespace:   namespace,
				Name:        "quota_exhausted",
				Help:        "1 while requests are paused because the Safe API quota is used up, else 0.",
				ConstLabels: constLabels,
			}),
		}

		prometheus.MustRegister(
			metricsInstance.requests,
			metricsInstance.responses,
			metricsInstance.requestDuration,
			metricsInstance.rateLimitRemaining,
			metricsInstance.rateLimitLimit,
			metricsInstance.rateLimitResetTimestamp,
			metricsInstance.rateLimitInfo,
			metricsInstance.quotaExhausted,
		)
	})

	return metricsInstance
}

func (m *Metrics) ObserveRequest(method, endpoint, path, chainID, safeAddress string) {
	m.requests.WithLabelValues(method, endpoint, path, chainID, safeAddress).Inc()
}

func (m *Metrics) ObserveResponse(method, endpoint, path, code, chainID, safeAddress string, duration time.Duration) {
	m.responses.WithLabelValues(method, endpoint, path, code, chainID, safeAddress).Inc()
	m.requestDuration.WithLabelValues(method, endpoint, path, code, chainID, safeAddress).Observe(duration.Seconds())
}

// ObserveRateLimit records a response's quota headers. A header that was
// absent leaves its gauge at the last value.
func (m *Metrics) ObserveRateLimit(rl RateLimit, now time.Time) {
	if rl.HasRemaining {
		m.rateLimitRemaining.Set(float64(rl.Remaining))
	}

	if rl.HasLimit {
		m.rateLimitLimit.Set(float64(rl.Limit))
	}

	if rl.HasReset {
		m.rateLimitResetTimestamp.Set(float64(now.Add(rl.Reset).Unix()))
	}

	if rl.Plan == "" {
		return
	}

	m.planMu.Lock()
	defer m.planMu.Unlock()

	if rl.Plan != m.plan {
		// Drop the previous plan's series so only the current one reads 1.
		m.rateLimitInfo.Reset()
		m.rateLimitInfo.WithLabelValues(rl.Plan).Set(1)
		m.plan = rl.Plan
	}
}

// SetQuotaExhausted records whether requests are paused for the quota.
func (m *Metrics) SetQuotaExhausted(exhausted bool) {
	if exhausted {
		m.quotaExhausted.Set(1)

		return
	}

	m.quotaExhausted.Set(0)
}
