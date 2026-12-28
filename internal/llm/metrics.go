package llm

import (
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// The kinds of calls, as they appear in the log and in the metrics.
const (
	callRule    = "rule"
	callContent = "content"
	// callLanguage is only for the eval, so the metrics of the API do not have it.
	callLanguage = "language"
)

type metrics struct {
	duration *prometheus.HistogramVec
	errors   *prometheus.CounterVec
	tokens   *prometheus.CounterVec
}

func newMetrics(registerer prometheus.Registerer) metrics {
	factory := promauto.With(registerer)
	m := metrics{
		duration: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "campaign_llm_call_seconds",
			Help:    "Time of a call to the LLM, including the repeats of the SDK.",
			Buckets: []float64{1, 2, 5, 10, 20, 30, 60, 120, 180},
		}, []string{"call"}),
		errors: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "campaign_llm_errors_total",
			Help: "Calls to the LLM without a complete answer: failed, refused, cut off or empty.",
		}, []string{"call"}),
		tokens: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "campaign_llm_tokens_total",
			Help: "Tokens the LLM has read (input) and written (output).",
		}, []string{"call", "type"}),
	}
	// Without this a metric is missing until it is first used.
	for _, call := range []string{callRule, callContent} {
		m.duration.WithLabelValues(call)
		m.errors.WithLabelValues(call)
		m.tokens.WithLabelValues(call, "input")
		m.tokens.WithLabelValues(call, "output")
	}
	return m
}

// record gets no message or an incomplete one if there was an error.
func (m metrics) record(call string, duration time.Duration, message *anthropic.Message, err error) {
	m.duration.WithLabelValues(call).Observe(duration.Seconds())
	if message != nil {
		m.tokens.WithLabelValues(call, "input").Add(float64(message.Usage.InputTokens))
		m.tokens.WithLabelValues(call, "output").Add(float64(message.Usage.OutputTokens))
	}
	if err != nil || message.StopReason != anthropic.StopReasonEndTurn || strings.TrimSpace(answerText(message)) == "" {
		m.errors.WithLabelValues(call).Inc()
	}
}
