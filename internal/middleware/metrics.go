package middleware

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var httpDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
	Name: "docket_http_request_duration_seconds",
	Help: "HTTP request duration by method, route pattern, and status.",
	// Finer than prometheus.DefBuckets below 100 ms, where Docket's requests are:
	// a percentile is a guess within one bucket.
	Buckets: []float64{.001, .0025, .005, .0075, .01, .015, .02, .03, .04, .05, .075, .1, .15, .25, .5, 1, 2.5, 5, 10},
}, []string{"method", "path", "status"})

// Metrics records Prometheus HTTP metrics using the Chi route pattern as the
// path label (never the raw URL, which explodes cardinality with ticket IDs etc).
func Metrics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(rw, r)

		// Use a constant sentinel for unmatched routes (404s). Falling back to
		// the raw URL would let an unauthenticated caller mint an unbounded
		// number of label series by spraying distinct paths — the exact
		// cardinality explosion the route pattern is meant to avoid.
		path := "other"
		if rctx := chi.RouteContext(r.Context()); rctx != nil {
			if p := rctx.RoutePattern(); p != "" {
				path = p
			}
		}

		httpDuration.WithLabelValues(
			r.Method,
			path,
			strconv.Itoa(rw.Status()),
		).Observe(time.Since(start).Seconds())
	})
}
