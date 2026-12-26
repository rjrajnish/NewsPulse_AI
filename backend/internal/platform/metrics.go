package platform

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics shared by both binaries. Each process only moves the ones it owns.
var (
	HTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "newspulse_http_request_seconds", Help: "HTTP latency by route.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2, 5, 10, 30},
	}, []string{"method", "route", "status"})
	StreamLag = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "newspulse_stream_lag", Help: "Messages in articles.new not yet acknowledged."})
	FeedFetches = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "newspulse_feed_fetches_total", Help: "Feed fetches by result."}, []string{"result"})
	ArticlesIndexed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "newspulse_articles_processed_total", Help: "Articles processed by result."}, []string{"result"})
	FirstToken = promauto.NewHistogram(prometheus.HistogramOpts{
		Name: "newspulse_first_token_seconds", Help: "Time from question to first answer token.",
		Buckets: []float64{.1, .25, .5, 1, 1.5, 2, 3, 5, 10}})
	Refusals = promauto.NewCounter(prometheus.CounterOpts{
		Name: "newspulse_refusals_total", Help: "Questions refused because evidence was weak."})
	LLMCost = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "newspulse_llm_cost_usd_total", Help: "LLM spend in USD."}, []string{"provider", "feature"})
	LLMCalls = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "newspulse_llm_calls_total", Help: "LLM calls by result."}, []string{"provider", "result"})
)
