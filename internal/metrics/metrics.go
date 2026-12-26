package metrics

import (
	"log/slog"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// observer
var (
	JobsDiscoveredTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "observer_jobs_discovered_total",
		Help: "New postings added to the description queue.",
	})
)

// job-delegator
var (
	ResumesGeneratedTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "job_delegator_resumes_generated_total",
		Help: "Resume generation attempts by outcome.",
	}, []string{"status"})
	ResumeGenerationDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "job_delegator_resume_generation_duration_seconds",
		Help:    "Time spent generating and archiving a resume per attempt.",
		Buckets: []float64{0.1, 0.5, 1, 2, 5, 10, 15, 30, 60, 120, 300},
	})
	ResumeQueueDepth = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "job_delegator_queue_depth",
		Help: "Ready resume jobs waiting for a worker at the last poll.",
	})
	OldestResumeJobAge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "job_delegator_oldest_queued_job_age_seconds",
		Help: "Age of the oldest waiting resume job at the last poll.",
	})
	JobDetailsActiveWorkers = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "job_delegator_job_details_active_workers",
		Help: "Workers extracting shared job details.",
	})
	ResumeActiveWorkers = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "job_delegator_active_workers",
		Help: "Workers processing resume jobs.",
	})
	JobRetriesTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "job_delegator_job_retries_total",
		Help: "Resume jobs scheduled for retry.",
	})
	DeadLetterJobsTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "job_delegator_dead_letter_jobs_total",
		Help: "Resume jobs committed to the dead letter queue.",
	})
	DelegatorLLMTokensTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "job_delegator_llm_tokens_total",
		Help: "DeepSeek tokens by type. Input excludes cached tokens.",
	}, []string{"type"})
	DelegatorLLMCostUSDTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "job_delegator_llm_cost_usd_total",
		Help: "Estimated DeepSeek cost in USD.",
	})
)

// telegram
var (
	ResumesDeliveredTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "telegram_resumes_delivered_total",
		Help: "Resume documents successfully sent via Telegram.",
	})
	SignupQueueDepth = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "telegram_signup_queue_depth",
		Help: "Ready signups waiting for a worker at the last poll.",
	})
	OldestSignupJobAge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "telegram_signup_oldest_queued_job_age_seconds",
		Help: "Age of the oldest waiting signup at the last poll.",
	})
	SignupActiveWorkers = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "telegram_signup_active_workers",
		Help: "Workers processing signups.",
	})
	AlertActiveWorkers = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "telegram_alert_active_workers",
		Help: "Workers sending resume alerts.",
	})
	TelegramLLMTokensTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "telegram_llm_tokens_total",
		Help: "DeepSeek tokens by type. Input excludes cached tokens.",
	}, []string{"type"})
	TelegramLLMCostUSDTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "telegram_llm_cost_usd_total",
		Help: "Estimated DeepSeek cost in USD.",
	})
)

// job-description-fetcher
var (
	ScraperDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "job_description_fetcher_scraper_duration_seconds",
		Help:    "Time spent fetching a page per attempt.",
		Buckets: []float64{0.1, 0.5, 1, 2, 5, 10, 15, 30, 60, 120, 300},
	})
	ScraperActiveWorkers = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "job_description_fetcher_active_workers",
		Help: "Workers fetching and saving job descriptions.",
	})
)

// Expose zeroes on the first scrape, before any requests or failures.
func init() {
	ResumesGeneratedTotal.WithLabelValues("success")
	ResumesGeneratedTotal.WithLabelValues("failure")
	for _, kind := range []string{"input", "cached", "output"} {
		DelegatorLLMTokensTotal.WithLabelValues(kind)
		TelegramLLMTokensTotal.WithLabelValues(kind)
	}
}

// Each service registers only the metrics it owns.
func StartMetricsServer(addr string, collectors ...prometheus.Collector) {
	prometheus.MustRegister(collectors...)
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())

	go func() {
		slog.Info("metrics server listening", "addr", addr)
		if err := http.ListenAndServe(addr, mux); err != nil {
			slog.Error("metrics server stopped", "error", err)
		}
	}()
}
