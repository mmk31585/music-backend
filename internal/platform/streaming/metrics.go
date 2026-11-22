package streaming

import (
	"sync"

	"github.com/prometheus/client_golang/prometheus"
)

// Metrics tracks streaming-related Prometheus metrics.
var Metrics = &streamMetrics{
	inFlight: prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "muse_streaming_in_flight_streams",
		Help: "Number of media streams currently in flight",
	}),
	bytesSent: prometheus.NewCounter(prometheus.CounterOpts{
		Name: "muse_streaming_bytes_sent_total",
		Help: "Total bytes sent to media stream clients",
	}),
	status200: prometheus.NewCounter(prometheus.CounterOpts{
		Name: "muse_streaming_responses_200_total",
		Help: "Total media stream responses with status 200",
	}),
	status206: prometheus.NewCounter(prometheus.CounterOpts{
		Name: "muse_streaming_responses_206_total",
		Help: "Total media stream responses with status 206 (partial content)",
	}),
}

type streamMetrics struct {
	inFlight  prometheus.Gauge
	bytesSent prometheus.Counter
	status200 prometheus.Counter
	status206 prometheus.Counter
}

// Limiter caps the number of concurrent proxy-mode streams.
type Limiter struct {
	sem chan struct{}
	mu  sync.Mutex
	n   int
}

// NewLimiter creates a concurrency limiter allowing maxConcurrent streams.
func NewLimiter(maxConcurrent int) *Limiter {
	if maxConcurrent <= 0 {
		maxConcurrent = 100
	}
	return &Limiter{sem: make(chan struct{}, maxConcurrent)}
}

// Acquire blocks until a stream slot is available.
func (l *Limiter) Acquire() {
	l.sem <- struct{}{}
	Metrics.inFlight.Inc()
}

// Release frees a stream slot.
func (l *Limiter) Release() {
	<-l.sem
	Metrics.inFlight.Dec()
}

func init() {
	prometheus.MustRegister(Metrics.inFlight)
	prometheus.MustRegister(Metrics.bytesSent)
	prometheus.MustRegister(Metrics.status200)
	prometheus.MustRegister(Metrics.status206)
}
