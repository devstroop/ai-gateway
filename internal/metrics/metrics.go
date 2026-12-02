package metrics

import (
	"fmt"
	"net/http"
	"runtime"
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
		fmt.Fprintf(w, "# HELP ai_gateway_requests_total Total number of HTTP requests.\n")
		fmt.Fprintf(w, "# TYPE ai_gateway_requests_total counter\n")
		fmt.Fprintf(w, "ai_gateway_requests_total %d\n", requestsTotal.Load())
		fmt.Fprintf(w, "# HELP ai_gateway_requests_by_status Total HTTP requests by status code.\n")
		fmt.Fprintf(w, "# TYPE ai_gateway_requests_by_status counter\n")
		statusCounters.Range(func(key, value any) bool {
			status := key.(int)
			c := value.(*atomic.Int64)
			fmt.Fprintf(w, "ai_gateway_requests_by_status{status=\"%d\"} %d\n", status, c.Load())
			return true
		})
		fmt.Fprintf(w, "# HELP ai_gateway_uptime_seconds Uptime in seconds.\n")
		fmt.Fprintf(w, "# TYPE ai_gateway_uptime_seconds gauge\n")
		fmt.Fprintf(w, "ai_gateway_uptime_seconds %f\n", time.Since(startTime).Seconds())
		fmt.Fprintf(w, "# HELP go_goroutines Number of goroutines.\n")
		fmt.Fprintf(w, "# TYPE go_goroutines gauge\n")
		fmt.Fprintf(w, "go_goroutines %d\n", runtime.NumGoroutine())
	}
}
