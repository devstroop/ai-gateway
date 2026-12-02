package metrics

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type statusRecorder struct {
	http.ResponseWriter
	status    int
	committed bool
}

func (s *statusRecorder) WriteHeader(code int) {
	// Only forward the first WriteHeader; repeated calls would emit
	// superfluous WriteHeader warnings and could skew the recorded status.
	if s.committed {
		return
	}
	s.committed = true
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.committed {
		s.committed = true
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Flush preserves streaming responses (e.g. SSE) through the recorder.
// It is only exposed via flushRecorder when the underlying writer supports it.
func (s *statusRecorder) flush() {
	if !s.committed {
		s.committed = true
		s.status = http.StatusOK
	}
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap allows http.ResponseController to reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}

// flushRecorder adds http.Flusher only when the wrapped writer implements it,
// so handlers probing for streaming support via type assertion are not misled.
type flushRecorder struct {
	*statusRecorder
}

func (s *flushRecorder) Flush() {
	s.flush()
}

// newStatusRecorder wraps w, exposing http.Flusher only if w supports it.
func newStatusRecorder(w http.ResponseWriter) (*statusRecorder, http.ResponseWriter) {
	rec := &statusRecorder{ResponseWriter: w}
	if _, ok := w.(http.Flusher); ok {
		return rec, &flushRecorder{statusRecorder: rec}
	}
	return rec, rec
}

var (
	startTime      = time.Now()
	requestsTotal  atomic.Int64
	statusCounters sync.Map
)

func counterFor(status int) *atomic.Int64 {
	if v, ok := statusCounters.Load(status); ok {
		return v.(*atomic.Int64)
	}
	c := &atomic.Int64{}
	actual, _ := statusCounters.LoadOrStore(status, c)
	return actual.(*atomic.Int64)
}

func Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rec, wrapped := newStatusRecorder(w)
			next.ServeHTTP(wrapped, r)
			if !rec.committed {
				rec.committed = true
				rec.status = http.StatusOK
			}
			requestsTotal.Add(1)
			counterFor(rec.status).Add(1)
		})
	}
}

func Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		// Build the whole exposition before writing so a failure while
		// assembling it cannot leave the client with a truncated body. The
		// single write can still be partially flushed by the transport, so this
		// narrows the window rather than eliminating it.
		lines := []string{
			"# HELP ai_gateway_requests_total Total number of HTTP requests.",
			"# TYPE ai_gateway_requests_total counter",
			fmt.Sprintf("ai_gateway_requests_total %d", requestsTotal.Load()),
			"# HELP ai_gateway_requests_by_status Total HTTP requests by status code.",
			"# TYPE ai_gateway_requests_by_status counter",
		}
		statusCounters.Range(func(key, value any) bool {
			status := key.(int)
			c := value.(*atomic.Int64)
			lines = append(lines, fmt.Sprintf("ai_gateway_requests_by_status{status=\"%d\"} %d", status, c.Load()))
			return true
		})
		lines = append(lines,
			"# HELP ai_gateway_uptime_seconds Uptime in seconds.",
			"# TYPE ai_gateway_uptime_seconds gauge",
			fmt.Sprintf("ai_gateway_uptime_seconds %f", time.Since(startTime).Seconds()),
			"# HELP go_goroutines Number of goroutines.",
			"# TYPE go_goroutines gauge",
			fmt.Sprintf("go_goroutines %d", runtime.NumGoroutine()),
		)
		// A write error usually means the scraper went away, but it can also
		// indicate a server-side problem (a panicking or reused connection), so
		// it is logged at Debug rather than dropped silently. It is not a Warn:
		// a scraper disconnecting mid-scrape is routine.
		if _, err := io.WriteString(w, strings.Join(lines, "\n")+"\n"); err != nil {
			slog.Default().Debug("metrics: write exposition failed", "error", err)
		}
	}
}
