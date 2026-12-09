package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProvidersContainKnownEntries(t *testing.T) {
	ids := map[string]bool{}
	for _, p := range Providers() {
		if p.ID == "" {
			t.Fatalf("provider with empty id: %+v", p)
		}
		if p.BaseURL == "" {
			t.Fatalf("provider %q has empty base url", p.ID)
		}
		if len(p.Models) == 0 {
			t.Fatalf("provider %q has no models", p.ID)
		}
		if p.DefaultModel == "" {
			t.Fatalf("provider %q has empty default model", p.ID)
		}
		found := false
		for _, m := range p.Models {
			if m == p.DefaultModel {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("provider %q default model %q not in models list %v", p.DefaultModel, p.ID, p.Models)
		}
		if ids[p.ID] {
			t.Fatalf("duplicate provider id %q", p.ID)
		}
		ids[p.ID] = true
	}
	for _, want := range []string{"venice", "opencode-go", "openrouter", "inferx", "liquid", "unsloth", "chutes"} {
		if !ids[want] {
			t.Fatalf("missing known provider %q", want)
		}
	}
	if len(Providers()) != 7 {
		t.Fatalf("expected 7 providers, got %d", len(Providers()))
	}
}

func TestProviderModelsHaveContextWindows(t *testing.T) {
	for _, p := range Providers() {
		for _, m := range p.Models {
			if p.ContextWindow[m] <= 0 {
				t.Fatalf("provider %q model %q has no context window (see docs/model-context-limits.md)", p.ID, m)
			}
		}
		if p.ContextWindow[p.DefaultModel] <= 0 {
			t.Fatalf("provider %q default model %q has no context window", p.ID, p.DefaultModel)
		}
	}
}

func TestContextWindowFor(t *testing.T) {
	if got := ContextWindowFor("venice", "deepseek-v4-flash-0731"); got != 262144 {
		t.Fatalf("venice context = %d, want 262144", got)
	}
	if got := ContextWindowFor("openrouter", "tencent/hy4-flash"); got != 512000 {
		t.Fatalf("hy4-flash context = %d, want 512000", got)
	}
	if got := ContextWindowFor("does-not-exist", "x"); got != 0 {
		t.Fatalf("unknown provider context = %d, want 0", got)
	}
	if got := ContextWindowFor("venice", "does-not-exist"); got != 0 {
		t.Fatalf("unknown model context = %d, want 0", got)
	}
}

func TestProviderByIDOpenCodeGo(t *testing.T) {
	info, ok := ProviderByID("opencode-go")
	if !ok {
		t.Fatal("opencode-go provider not registered")
	}
	if info.BaseURL != "https://opencode.ai/zen/go/v1" {
		t.Fatalf("unexpected base url: %q", info.BaseURL)
	}
	if !info.OpenAICompat {
		t.Fatal("opencode-go should be OpenAI compatible")
	}
	if got, _ := info.GoAIOptions["strictJsonSchema"].(bool); !got {
		t.Fatal("opencode-go should enable strict JSON schema")
	}
	wantModels := map[string]bool{
		"deepseek-v4.1-flash": true,
	}
	if len(info.Models) != len(wantModels) {
		t.Fatalf("unexpected model list: %v", info.Models)
	}
	for _, m := range info.Models {
		if !wantModels[m] {
			t.Fatalf("unexpected model %q in opencode-go", m)
		}
	}
}

func TestOpenCodeGoLunaVariantWireFormat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}
		if body["model"] != "gpt-6-luna" {
			t.Fatalf("unexpected model: %v", body["model"])
		}
		reasoning, ok := body["reasoning"].(map[string]any)
		if !ok || reasoning["effort"] != "medium" {
			t.Fatalf("unexpected reasoning options: %v", body["reasoning"])
		}
		if _, ok := body["service_tier"]; ok {
			t.Fatal("service_tier must not be set for OpenCode Go")
		}
		respondChatCompletion(w, "ok")
	}))
	defer srv.Close()

	provider := &OpenAIProvider{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Model:   "openai/gpt-6-luna (reasoning: medium)",
	}
	if _, err := provider.TranslateText(context.Background(), TranslateTextInput{TextToTranslate: "hello"}); err != nil {
		t.Fatalf("TranslateText failed: %v", err)
	}
}

// TestOpenAIProviderAlwaysUsesChatCompletions pins the eino migration
// behavior: every OpenAI-compatible request goes to /chat/completions with a
// messages array, regardless of legacy provider options. The useResponsesAPI
// switch is gone, so a catalog endpoint that only speaks the OpenAI Responses
// API (e.g. muse-spark) will not work until that provider exposes
// /chat/completions; the catalog entry is kept so the provider stays
// selectable, and the limitation is called out in the API docs.
func TestOpenAIProviderAlwaysUsesChatCompletions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("expected chat completions endpoint, got %q", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}
		if body["model"] != "muse-spark-1.2-contributor" {
			t.Fatalf("unexpected model: %v", body["model"])
		}
		if _, ok := body["messages"]; !ok {
			t.Fatalf("chat completions request must carry a messages array, got: %v", body)
		}
		if _, ok := body["input"]; ok {
			t.Fatalf("chat completions request must not carry a responses input array: %v", body)
		}
		respondChatCompletion(w, "ok")
	}))
	defer srv.Close()

	provider := &OpenAIProvider{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Model:   "muse-spark-1.2-contributor",
		ProviderOptions: map[string]any{
			"useResponsesAPI": true,
		},
	}
	if _, err := provider.TranslateText(context.Background(), TranslateTextInput{TextToTranslate: "hello"}); err != nil {
		t.Fatalf("TranslateText failed: %v", err)
	}
}

func TestModelNameSuffixPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}
		model, _ := body["model"].(string)
		if model != "e2ee-gemma-4-26b-a4b-uncensored-p:disable_thinking=true" {
			t.Fatalf("model name suffix was stripped or modified:\n  want: e2ee-gemma-4-26b-a4b-uncensored-p:disable_thinking=true\n  got:  %q", model)
		}
		respondChatCompletion(w, "ok")
	}))
	defer srv.Close()

	provider := &OpenAIProvider{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Model:   "e2ee-gemma-4-26b-a4b-uncensored-p:disable_thinking=true",
	}
	if _, err := provider.TranslateText(context.Background(), TranslateTextInput{TextToTranslate: "hi"}); err != nil {
		t.Fatalf("TranslateText failed: %v", err)
	}
}

func TestProviderByIDOpenRouter(t *testing.T) {
	info, ok := ProviderByID("openrouter")
	if !ok {
		t.Fatal("openrouter provider not registered")
	}
	if info.BaseURL != "https://openrouter.ai/api/v1" {
		t.Fatalf("unexpected base url: %q", info.BaseURL)
	}
	wantModels := []string{
		"openai/gpt-6-luna (reasoning: none)",
		"openai/gpt-6-luna (reasoning: low)",
		"openai/gpt-6-luna (reasoning: medium)",
		"tencent/hy4-flash",
		"meta/muse-spark-1.3-contributor",
		"anthropic/claude-haiku-5.5",
		"meta/muse-ember",
		"thinkingmachines/inkling-2-mini",
		"inclusionai/ling-3.2-air",
		"nvidia/nemotron-3.5-super-vl:free",
		"meta/muse-ember-1.1:free",
		"qwen/qwen4-35b-a3b",
	}
	if len(info.Models) != len(wantModels) {
		t.Fatalf("unexpected model list: %v", info.Models)
	}
	for i, want := range wantModels {
		if info.Models[i] != want {
			t.Fatalf("model %d = %q, want %q", i, info.Models[i], want)
		}
	}
	if got, _ := info.GoAIOptions["strictJsonSchema"].(bool); !got {
		t.Fatal("openrouter should enable strict JSON schema")
	}
}

// TestProviderByIDCatalogProviders pins the providers copied from the Pixeo
// assistant catalog (inferx trimmed to its single model, plus liquid,
// unsloth and chutes) so the catalog cannot drift silently.
func TestProviderByIDCatalogProviders(t *testing.T) {
	want := map[string]struct {
		baseURL      string
		defaultModel string
		models       int
	}{
		"inferx":  {"https://model.inferx.net/endpoints/v1", "glm-5.3-flash", 1},
		"liquid":  {"https://api.liquid.ai/openai/v1", "lfm3-vl-2b", 1},
		"unsloth": {"https://museum-donna-ion-saturday.trycloudflare.com/v1", "LiquidAI/LFM3-VL-2B-GGUF:Q8_0", 1},
		"chutes":  {"https://llm.chutes.ai/v1", "google/gemma-4-31B-turbo-TEE", 7},
	}
	for id, w := range want {
		info, ok := ProviderByID(id)
		if !ok {
			t.Fatalf("provider %q not registered", id)
		}
		if info.BaseURL != w.baseURL {
			t.Errorf("provider %q base url = %q, want %q", id, info.BaseURL, w.baseURL)
		}
		if info.DefaultModel != w.defaultModel {
			t.Errorf("provider %q default model = %q, want %q", id, info.DefaultModel, w.defaultModel)
		}
		if len(info.Models) != w.models {
			t.Errorf("provider %q has %d models, want %d: %v", id, len(info.Models), w.models, info.Models)
		}
		if !info.OpenAICompat {
			t.Errorf("provider %q should be OpenAI compatible", id)
		}
	}
}

func TestOpenRouterReasoningVariantWireFormat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}
		if body["model"] != "openai/gpt-6-luna" {
			t.Fatalf("unexpected model: %v", body["model"])
		}
		reasoning, ok := body["reasoning"].(map[string]any)
		if !ok || reasoning["effort"] != "medium" {
			t.Fatalf("unexpected reasoning options: %v", body["reasoning"])
		}
		if tier, ok := body["service_tier"].(string); !ok || tier != "flex" {
			t.Fatalf("luna models should ride the flex tier, got: %v", body["service_tier"])
		}
		respondChatCompletion(w, "ok")
	}))
	defer srv.Close()

	provider := &OpenAIProvider{
		APIKey:     "test-key",
		BaseURL:    srv.URL,
		Model:      "openai/gpt-6-luna (reasoning: medium)",
		OpenRouter: true,
	}
	if _, err := provider.TranslateText(context.Background(), TranslateTextInput{TextToTranslate: "hello"}); err != nil {
		t.Fatalf("TranslateText failed: %v", err)
	}
}

func TestOpenRouterNonLunaModelOmitsServiceTier(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}
		if _, ok := body["service_tier"]; ok {
			t.Fatalf("service_tier must not be set for non-luna models: %v", body["service_tier"])
		}
		respondChatCompletion(w, "ok")
	}))
	defer srv.Close()

	provider := &OpenAIProvider{
		APIKey:     "test-key",
		BaseURL:    srv.URL,
		Model:      "deepseek/deepseek-v4-flash-0731",
		OpenRouter: true,
	}
	if _, err := provider.TranslateText(context.Background(), TranslateTextInput{TextToTranslate: "hello"}); err != nil {
		t.Fatalf("TranslateText failed: %v", err)
	}
}

func TestProviderByIDUnknown(t *testing.T) {
	if _, ok := ProviderByID("does-not-exist"); ok {
		t.Fatal("unknown provider should not be found")
	}
}

// TestOptionsForModelMerge pins the per-model override mechanism. It is the
// extension point for provider quirks that only apply to one model of a
// provider, and it is exercised by runtime_config.go when building a provider
// for the selected model. No catalog entry populates it today, so without this
// test the merge branch could rot silently.
func TestOptionsForModelMerge(t *testing.T) {
	info := ProviderInfo{
		GoAIOptions: map[string]any{
			"strictJsonSchema": true,
			"shared":           "base",
		},
		ModelOptions: map[string]map[string]any{
			"model-a": {"strictJsonSchema": false, "extra": 1},
		},
	}

	// A model with overrides: keys merge, and the override wins.
	got := info.OptionsForModel("model-a")
	if v, _ := got["strictJsonSchema"].(bool); v {
		t.Error("per-model override should disable strictJsonSchema")
	}
	if got["shared"] != "base" {
		t.Errorf("base option lost during merge: %v", got)
	}
	if got["extra"] != 1 {
		t.Errorf("per-model extra option missing: %v", got)
	}

	// A model without overrides: the base map is returned as-is.
	if got := info.OptionsForModel("model-b"); got["strictJsonSchema"] != true {
		t.Errorf("model without overrides should keep base options: %v", got)
	}
}

// TestOpenRouterAttributionHeaders pins the HTTP-Referer/X-Title pair that
// OpenRouter uses for app attribution. goai's OpenRouter provider injected
// them unconditionally and the eino migration dropped them, so they are now
// set explicitly for OpenRouter requests.
func TestOpenRouterAttributionHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		respondChatCompletion(w, "ok")
	}))
	defer srv.Close()

	provider := &OpenAIProvider{
		APIKey:     "test-key",
		BaseURL:    srv.URL,
		Model:      "deepseek/deepseek-v4-flash-0731",
		OpenRouter: true,
	}
	if _, err := provider.TranslateText(context.Background(), TranslateTextInput{TextToTranslate: "hello"}); err != nil {
		t.Fatalf("TranslateText failed: %v", err)
	}
	if got.Get("HTTP-Referer") != openRouterReferer {
		t.Errorf("HTTP-Referer = %q, want %q", got.Get("HTTP-Referer"), openRouterReferer)
	}
	if got.Get("X-Title") == "" {
		t.Error("X-Title attribution header is missing")
	}

	// Non-OpenRouter providers must not claim OpenRouter attribution.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		respondChatCompletion(w, "ok")
	}))
	defer other.Close()
	provider.BaseURL = other.URL
	provider.OpenRouter = false
	if _, err := provider.TranslateText(context.Background(), TranslateTextInput{TextToTranslate: "hello"}); err != nil {
		t.Fatalf("TranslateText failed: %v", err)
	}
	if got.Get("HTTP-Referer") != "" {
		t.Errorf("HTTP-Referer should only be set for OpenRouter, got %q", got.Get("HTTP-Referer"))
	}
}
