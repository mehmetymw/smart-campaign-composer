package provider_test

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/domain"
	"smart-campaign-composer/internal/provider"
)

// TKP-4, GON-7: what one request adds to the metrics of its channel.
func TestMetrics(t *testing.T) {
	answer := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
	}
	type counts struct{ responses, retries, throttled float64 }
	cases := []struct {
		name    string
		answer  http.HandlerFunc // nil refuses the connection
		attempt int
		want    counts
	}{
		{"first attempt accepted", answer(200), 1, counts{responses: 1}},
		{"first attempt fails", answer(500), 1, counts{responses: 1}},
		{"second attempt accepted", answer(200), 2, counts{responses: 1, retries: 1}},
		{"last attempt fails", answer(503), 8, counts{responses: 1, retries: 1}},
		// 429 is no attempt.
		{"first attempt throttled", answer(429), 1, counts{responses: 1, throttled: 1}},
		{"second attempt throttled", answer(429), 2, counts{responses: 1, throttled: 1}},
		{"connection breaks", breakConnection, 1, counts{}},
		{"connection breaks again", breakConnection, 2, counts{retries: 1}},
		{"connection refused", nil, 1, counts{}},
		{"connection refused again", nil, 2, counts{retries: 1}},
	}
	for _, c := range cases {
		for _, channel := range domain.Channels() {
			t.Run(c.name+"/"+string(channel), func(t *testing.T) {
				server, _ := newServer(t, c.answer)
				if c.answer == nil {
					server.Close()
				}
				registry := prometheus.NewRegistry()
				client := provider.NewClient(server.URL, registry)
				want := map[string]float64{}
				for _, each := range domain.Channels() {
					for _, name := range []string{
						"campaign_provider_response_seconds", "campaign_send_retries_total", "campaign_provider_throttled_total",
					} {
						want[name+" "+string(each)] = 0
					}
				}
				if got := metricCounts(t, registry); !maps.Equal(got, want) {
					t.Errorf("before the first request: got %v, want %v", got, want)
				}

				d := delivery
				d.Attempt, d.Message.Channel = c.attempt, channel
				_, _ = client.Send(t.Context(), d)
				want["campaign_provider_response_seconds "+string(channel)] = c.want.responses
				want["campaign_send_retries_total "+string(channel)] = c.want.retries
				want["campaign_provider_throttled_total "+string(channel)] = c.want.throttled
				if got := metricCounts(t, registry); !maps.Equal(got, want) {
					t.Errorf("got %v, want %v", got, want)
				}
			})
		}
	}
}

func TestResponseTime(t *testing.T) {
	const delay = 50 * time.Millisecond
	server, _ := newServer(t, func(http.ResponseWriter, *http.Request) { time.Sleep(delay) })
	registry := prometheus.NewRegistry()
	started := time.Now()
	if _, err := provider.NewClient(server.URL, registry).Send(t.Context(), delivery); err != nil {
		t.Fatal(err)
	}
	took := time.Since(started).Seconds()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			sum += metric.GetHistogram().GetSampleSum()
		}
	}
	if sum < delay.Seconds() || sum > took {
		t.Errorf("got %v seconds, want between %v and %v", sum, delay.Seconds(), took)
	}
}

// metricCounts returns every counter and the number of values in every histogram, by name and channel.
func metricCounts(t *testing.T, registry *prometheus.Registry) map[string]float64 {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]float64{}
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			name := family.GetName()
			for _, label := range metric.GetLabel() {
				name += " " + label.GetValue()
			}
			counts[name] = metric.GetCounter().GetValue() + float64(metric.GetHistogram().GetSampleCount())
		}
	}
	return counts
}
