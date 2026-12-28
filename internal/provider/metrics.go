package provider

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

// metrics are those of this process only. Each worker has its own.
type metrics struct {
	responseTime *prometheus.HistogramVec
	retries      *prometheus.CounterVec
	throttled    *prometheus.CounterVec
}

func newMetrics(registerer prometheus.Registerer) metrics {
	factory := promauto.With(registerer)
	labels := []string{"channel"}
	m := metrics{
		responseTime: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "campaign_provider_response_seconds",
			Help:    "Time until the message provider answered. Requests without an answer are not included.",
			Buckets: []float64{0.05, 0.1, 0.2, 0.3, 0.5, 1, 2, 5, 10},
		}, labels),
		retries: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "campaign_send_retries_total",
			Help: "Attempts to send a message after its first one. A request answered with 429 is not an attempt.",
		}, labels),
		throttled: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "campaign_provider_throttled_total",
			Help: "Requests that the message provider answered with 429.",
		}, labels),
	}
	// Without this a metric is missing until it is first used.
	for _, channel := range domain.Channels() {
		m.responseTime.WithLabelValues(string(channel))
		m.retries.WithLabelValues(string(channel))
		m.throttled.WithLabelValues(string(channel))
	}
	return m
}

func (m metrics) count(d app.Delivery, answer app.Answer) {
	channel := string(d.Message.Channel)
	switch {
	case answer.Outcome == app.OutcomeThrottled:
		m.throttled.WithLabelValues(channel).Inc()
	case d.Attempt > 1:
		m.retries.WithLabelValues(channel).Inc()
	}
}
