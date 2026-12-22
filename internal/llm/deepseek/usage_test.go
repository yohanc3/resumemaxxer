package deepseek

import (
	"math"
	"testing"
	"time"

	"github.com/openai/openai-go/v3/responses"
	"github.com/prometheus/client_golang/prometheus"
)

func TestRecordUsage(t *testing.T) {
	tokens := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "tokens_total"}, []string{"type"})
	cost := prometheus.NewCounter(prometheus.CounterOpts{Name: "cost_total"})
	registry := prometheus.NewRegistry()
	registry.MustRegister(tokens, cost)

	resp := &responses.Response{}
	resp.CreatedAt = float64(time.Date(2026, 12, 21, 2, 0, 0, 0, time.UTC).Unix())
	resp.Usage.InputTokens = 1000
	resp.Usage.InputTokensDetails.CachedTokens = 800
	resp.Usage.OutputTokens = 100
	recordUsage(resp, tokens, cost)

	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"input": 200, "cached": 800, "output": 100, "cost_total": 0.0001848}
	for _, family := range families {
		for _, metric := range family.Metric {
			key := family.GetName()
			if key == "tokens_total" {
				key = metric.Label[0].GetValue()
			}
			if got := metric.Counter.GetValue(); math.Abs(got-want[key]) > 1e-12 {
				t.Errorf("%s got %g, want %g", key, got, want[key])
			}
			delete(want, key)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing metrics %v", want)
	}
}
