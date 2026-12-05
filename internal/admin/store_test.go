package admin

import (
	"testing"

	"github.com/devstroop/ai-gateway/internal/config"
	"github.com/devstroop/ai-gateway/internal/storage"
)

func TestStoreProviderRoundTripPreservesAuthorization(t *testing.T) {
	db, err := storage.OpenWithOptions(":memory:", storage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	s := NewStore(db)

	p := config.ProviderConfig{
		ID:            "p1",
		Vendor:        "openai",
		APIType:       config.ApiTypeChatCompletions,
		Models:        []any{"m1", config.ModelConfig{ID: "m2", URL: "http://example.com/m2", Authorization: "Bearer model-secret"}},
		URL:           "http://example.com/v1",
		Authorization: "Bearer secret",
		Proxy:         "http://proxy.example.com",
	}
	data, err := p.MarshalForStorage()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateProvider(p.ID, string(data)); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProvidersAsConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("providers = %d", len(got))
	}
	if got[0].Authorization != "Bearer secret" {
		t.Fatalf("provider auth = %q", got[0].Authorization)
	}
	if got[0].URL != "http://example.com/v1" {
		t.Fatalf("provider url = %q", got[0].URL)
	}
	// model entry round-trip
	if len(got[0].Models) < 2 {
		t.Fatalf("models = %d", len(got[0].Models))
	}
	mc := config.ToModelConfig(got[0].Models[1])
	if mc.Authorization != "Bearer model-secret" {
		t.Fatalf("model auth = %q", mc.Authorization)
	}
	if mc.URL != "http://example.com/m2" {
		t.Fatalf("model url = %q", mc.URL)
	}
}

func TestStoreProviderUpdateAndDelete(t *testing.T) {
	db, err := storage.OpenWithOptions(":memory:", storage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	s := NewStore(db)

	p := config.ProviderConfig{
		ID:            "p1",
		APIType:       config.ApiTypeChatCompletions,
		Models:        []any{"m1"},
		URL:           "http://example.com/v1",
		Authorization: "Bearer secret",
	}
	data, _ := p.MarshalForStorage()
	if err := s.CreateProvider(p.ID, string(data)); err != nil {
		t.Fatal(err)
	}

	// Update authorization and URL.
	p.Authorization = "Bearer updated"
	p.URL = "http://example.com/v2"
	data, _ = p.MarshalForStorage()
	if err := s.UpdateProvider(p.ID, string(data)); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetProvidersAsConfig()
	if len(got) != 1 || got[0].Authorization != "Bearer updated" || got[0].URL != "http://example.com/v2" {
		t.Fatalf("after update: %+v", got)
	}

	if err := s.DeleteProvider(p.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetProvidersAsConfig()
	if len(got) != 0 {
		t.Fatalf("after delete: %d providers", len(got))
	}
}
