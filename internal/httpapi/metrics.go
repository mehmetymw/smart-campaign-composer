package httpapi

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

const queueTimeout = 5 * time.Second

var (
	queueMessages = prometheus.NewDesc("campaign_queue_messages",
		"Messages that have not reached their final status.", []string{"channel", "status"}, nil)
	queueOldestWaiting = prometheus.NewDesc("campaign_queue_oldest_waiting_seconds",
		"How long the first message in line could have been sent. Also grows while the channel is paused.",
		[]string{"channel"}, nil)
	finishedMessages = prometheus.NewDesc("campaign_messages_total",
		"Messages that have reached their final status.", []string{"channel", "status"}, nil)
)

// queueCollector reads the queue from the database each time the metrics are asked for. Only the
// API has it, because the workers would all report the same messages.
type queueCollector struct {
	campaigns *app.Campaigns
}

func (queueCollector) Describe(descriptions chan<- *prometheus.Desc) {
	descriptions <- queueMessages
	descriptions <- queueOldestWaiting
	descriptions <- finishedMessages
}

func (c queueCollector) Collect(metrics chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), queueTimeout)
	defer cancel()
	queue, err := c.campaigns.Queue(ctx)
	if err != nil {
		slog.Error("read queue", "error", err)
		metrics <- prometheus.NewInvalidMetric(queueMessages, err)
		return
	}
	for _, channel := range domain.Channels() {
		state, name := queue[channel], string(channel)
		for _, status := range []app.MessageStatus{app.Pending, app.Sending} {
			metrics <- prometheus.MustNewConstMetric(queueMessages, prometheus.GaugeValue,
				float64(state.Messages[status]), name, string(status))
		}
		for _, status := range []app.MessageStatus{app.Sent, app.SendFailed, app.Skipped, app.Uncertain} {
			metrics <- prometheus.MustNewConstMetric(finishedMessages, prometheus.CounterValue,
				float64(state.Messages[status]), name, string(status))
		}
		metrics <- prometheus.MustNewConstMetric(queueOldestWaiting, prometheus.GaugeValue,
			state.OldestWaiting.Seconds(), name)
	}
}
