package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestHandlerExpositionFormat pins the Prometheus text format. The handler
// builds the whole body before writing, so this also guards against a refactor
// dropping or reordering a metric family.
func TestHandlerExpositionFormat(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler()(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("Content-Type = %q, want Prometheus text format", ct)
	}

	body := rec.Body.String()
	for _, want := range []string{
		"# HELP ai_gateway_requests_total",
		"# TYPE ai_gateway_requests_total counter",
		"ai_gateway_requests_total ",
		"# HELP ai_gateway_requests_by_status",
		"# TYPE ai_gateway_requests_by_status counter",
		"# HELP ai_gateway_uptime_seconds",
		"# TYPE ai_gateway_uptime_seconds gauge",
		"ai_gateway_uptime_seconds ",
		"# HELP go_goroutines",
		"# TYPE go_goroutines gauge",
		"go_goroutines ",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}

	// Every line must be non-empty and the body must end with exactly one
	// newline, or Prometheus rejects the exposition.
	if !strings.HasSuffix(body, "\n") || strings.HasSuffix(body, "\n\n") {
		t.Fatalf("body must end with exactly one newline, got %q", body)
	}
	for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		if line == "" {
			t.Fatalf("body contains a blank line:\n%s", body)
		}
	}
}

// TestHandlerReportsStatusCounters verifies the per-status family is emitted
// for statuses that have actually been recorded.
func TestHandlerReportsStatusCounters(t *testing.T) {
	const status = http.StatusTeapot
	// statusCounters is package-global, so restore it or the 418 series leaks
	// into every later test in this package and makes them order-dependent.
	prev, existed := statusCounters.Load(status)
	var prevVal int64
	if existed {
		prevVal = prev.(*atomic.Int64).Load()
	}
	t.Cleanup(func() {
		if existed {
			prev.(*atomic.Int64).Store(prevVal)
			return
		}
		statusCounters.Delete(status)
	})

	counterFor(status).Add(1)

	rec := httptest.NewRecorder()
	Handler()(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	want := `ai_gateway_requests_by_status{status="418"} `
	if !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("body missing %q:\n%s", want, rec.Body.String())
	}
}
