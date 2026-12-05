package handlers

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/devstroop/ai-gateway/internal/admin"
	"github.com/devstroop/ai-gateway/internal/config"
	"github.com/devstroop/ai-gateway/internal/storage"
)

func TestChatProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"1","choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
	}))
	defer upstream.Close()

	db, err := storage.OpenWithOptions(":memory:", storage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	adminStore := admin.NewStore(db)
	provider := config.ProviderConfig{
		ID:            "default",
		Vendor:        "openai",
		APIType:       config.ApiTypeChatCompletions,
		Models:        []any{"*"},
		URL:           upstream.URL,
		Authorization: "Bearer test",
	}
	data, _ := provider.MarshalForStorage()
	if err := adminStore.CreateProvider(provider.ID, string(data)); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	h := NewChatHandler(cfg, nil, slog.Default(), adminStore)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini","messages":[]}`))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	b, _ := io.ReadAll(rr.Body)
	if !strings.Contains(string(b), "assistant") {
		t.Fatalf("body = %s", string(b))
	}
}
