package api

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// scrapeTimeout bounds the read of the health board at a scrape.
const scrapeTimeout = 5 * time.Second

var (
	sourceAgeDesc = prometheus.NewDesc("trica_source_last_attempt_age_seconds",
		"Seconds since the last run a source reported to this inventory.", []string{"source"}, nil)
	sourceStaleAfterDesc = prometheus.NewDesc("trica_source_stale_after_seconds",
		"Silence after which the source is stale; absent for a source that declares no interval.", []string{"source"}, nil)
)

// sourceMetrics reads the health board at each scrape. The server exposes it
// for every source, a remote one included: the metrics of a collector that the
// server no longer hears from cannot be counted on to be scraped either.
type sourceMetrics struct {
	s   *Server
	log *slog.Logger
}

// SourceMetrics is the collector of the age of every source's last run. The
// values come from the database, so every replica exposes the same ones.
func (s *Server) SourceMetrics() prometheus.Collector { return sourceMetrics{s: s, log: s.log} }

// Describe implements prometheus.Collector.
func (m sourceMetrics) Describe(ch chan<- *prometheus.Desc) {
	ch <- sourceAgeDesc
	ch <- sourceStaleAfterDesc
}

// Collect implements prometheus.Collector. A board that cannot be read leaves
// the series out and does not fail the scrape of everything else.
func (m sourceMetrics) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()
	rows, err := m.s.sourceHealth(ctx)
	if err != nil {
		m.log.Warn("api: source metrics", "error", err)
		return
	}
	for _, h := range rows {
		ch <- prometheus.MustNewConstMetric(sourceAgeDesc, prometheus.GaugeValue, m.s.now().Sub(h.LastAttempt).Seconds(), h.Source)
		if h.StaleAfterSeconds > 0 {
			ch <- prometheus.MustNewConstMetric(sourceStaleAfterDesc, prometheus.GaugeValue, float64(h.StaleAfterSeconds), h.Source)
		}
	}
}
