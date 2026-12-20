package observability

import (
	"fmt"
	"io"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PoolStats is a snapshot of the database connection pool.
type PoolStats struct {
	Acquired int32
	Idle     int32
	Total    int32
	Max      int32
}

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type requestKey struct {
	method string
	route  string
	status int
}

type histogram struct {
	counts []uint64
	sum    float64
	count  uint64
}

// Registry is a small, dependency-free Prometheus text registry.
type Registry struct {
	start   time.Time
	version string
	commit  string

	mu       sync.Mutex
	requests map[requestKey]uint64
	duration map[string]*histogram
}

// NewRegistry creates a metrics registry. version and commit appear in
// flowguard_build_info.
func NewRegistry(version, commit string) *Registry {
	return &Registry{
		start:    time.Now(),
		version:  version,
		commit:   commit,
		requests: make(map[requestKey]uint64),
		duration: make(map[string]*histogram),
	}
}

// Observe records one completed request.
func (r *Registry) Observe(method, route string, status int, d time.Duration) {
	if route == "" {
		route = "unmatched"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests[requestKey{method: method, route: route, status: status}]++

	h := r.duration[route]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(durationBuckets))}
		r.duration[route] = h
	}
	seconds := d.Seconds()
	for i, b := range durationBuckets {
		if seconds <= b {
			h.counts[i]++
		}
	}
	h.sum += seconds
	h.count++
}

// WritePrometheus writes the registry in Prometheus text exposition format.
func (r *Registry) WritePrometheus(w io.Writer, pool PoolStats) {
	r.mu.Lock()
	requests := make(map[requestKey]uint64, len(r.requests))
	for k, v := range r.requests {
		requests[k] = v
	}
	durations := make(map[string]*histogram, len(r.duration))
	for k, v := range r.duration {
		counts := make([]uint64, len(v.counts))
		copy(counts, v.counts)
		durations[k] = &histogram{counts: counts, sum: v.sum, count: v.count}
	}
	r.mu.Unlock()

	var b strings.Builder
	printf := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format, args...) }

	printf("# HELP flowguard_build_info Build information.\n")
	printf("# TYPE flowguard_build_info gauge\n")
	printf("flowguard_build_info{version=\"%s\",commit=\"%s\",go_version=\"%s\"} 1\n", escapeLabel(r.version), escapeLabel(r.commit), escapeLabel(runtime.Version()))

	printf("# HELP flowguard_uptime_seconds Process uptime in seconds.\n")
	printf("# TYPE flowguard_uptime_seconds gauge\n")
	printf("flowguard_uptime_seconds %.3f\n", time.Since(r.start).Seconds())

	printf("# HELP flowguard_http_requests_total Total HTTP requests by method, route and status.\n")
	printf("# TYPE flowguard_http_requests_total counter\n")
	keys := make([]requestKey, 0, len(requests))
	for k := range requests {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.route != b.route {
			return a.route < b.route
		}
		if a.method != b.method {
			return a.method < b.method
		}
		return a.status < b.status
	})
	for _, k := range keys {
		printf("flowguard_http_requests_total{method=\"%s\",route=\"%s\",status=\"%s\"} %d\n",
			escapeLabel(k.method), escapeLabel(k.route), escapeLabel(strconv.Itoa(k.status)), requests[k])
	}

	printf("# HELP flowguard_http_request_duration_seconds HTTP request latency.\n")
	printf("# TYPE flowguard_http_request_duration_seconds histogram\n")
	routes := make([]string, 0, len(durations))
	for route := range durations {
		routes = append(routes, route)
	}
	sort.Strings(routes)
	for _, route := range routes {
		h := durations[route]
		for i, b := range durationBuckets {
			printf("flowguard_http_request_duration_seconds_bucket{route=\"%s\",le=\"%s\"} %d\n",
				escapeLabel(route), strconv.FormatFloat(b, 'g', -1, 64), h.counts[i])
		}
		printf("flowguard_http_request_duration_seconds_bucket{route=\"%s\",le=\"+Inf\"} %d\n", escapeLabel(route), h.count)
		printf("flowguard_http_request_duration_seconds_sum{route=\"%s\"} %g\n", escapeLabel(route), h.sum)
		printf("flowguard_http_request_duration_seconds_count{route=\"%s\"} %d\n", escapeLabel(route), h.count)
	}

	printf("# HELP flowguard_db_pool_conns Database pool connections by state.\n")
	printf("# TYPE flowguard_db_pool_conns gauge\n")
	printf("flowguard_db_pool_conns{state=\"acquired\"} %d\n", pool.Acquired)
	printf("flowguard_db_pool_conns{state=\"idle\"} %d\n", pool.Idle)
	printf("flowguard_db_pool_conns{state=\"total\"} %d\n", pool.Total)
	printf("flowguard_db_pool_conns{state=\"max\"} %d\n", pool.Max)
	_, _ = io.WriteString(w, b.String())
}

func escapeLabel(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}
