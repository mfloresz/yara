package ai

type ProviderInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	BaseURL      string   `json:"baseUrl"`
	Models       []string `json:"models"`
	DefaultModel string   `json:"defaultModel"`
	OpenAICompat bool     `json:"openaiCompat"`
	// ContextWindow holds the max input context in tokens per model, used
	// to report context usage as a percentage. Sourced from
	// docs/model-context-limits.md — keep both in sync.
	ContextWindow map[string]int `json:"contextWindow,omitempty"`
	GoAIOptions   map[string]any `json:"goaiOptions,omitempty"`
	// ModelOptions holds per-model overrides merged over GoAIOptions for
	// requests targeting that model. Recognized keys (eino): strictJsonSchema,
	// venice_parameters.
	ModelOptions map[string]map[string]any `json:"modelOptions,omitempty"`
}

// ContextWindowFor returns the max input context in tokens for a provider
// model, or 0 when the provider or model is unknown.
func ContextWindowFor(providerID, model string) int {
	info, ok := ProviderByID(providerID)
	if !ok {
		return 0
	}
	return info.ContextWindow[model]
}

// OptionsForModel merges GoAIOptions with any per-model overrides.
func (p ProviderInfo) OptionsForModel(model string) map[string]any {
	overrides, ok := p.ModelOptions[model]
	if !ok || len(overrides) == 0 {
		return p.GoAIOptions
	}
	out := make(map[string]any, len(p.GoAIOptions)+len(overrides))
	for k, v := range p.GoAIOptions {
		out[k] = v
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

var knownProviders = []ProviderInfo{
	{
		ID:           "venice",
		Name:         "Venice AI",
		BaseURL:      "https://api.venice.ai/api/v1",
		Models:       []string{"deepseek-v4-flash-0731", "google-gemma-4-31b-it:disable_thinking=true", "aion-labs-aion-3-0-mini", "google-gemma-4-26b-a4b-it:disable_thinking=true"},
		DefaultModel: "deepseek-v4-flash-0731",
		OpenAICompat: true,
		ContextWindow: map[string]int{
			"deepseek-v4-flash-0731":                          262144,
			"google-gemma-4-31b-it:disable_thinking=true":     200000,
			"aion-labs-aion-3-0-mini":                         262000,
			"google-gemma-4-26b-a4b-it:disable_thinking=true": 200000,
		},
		GoAIOptions: map[string]any{
			"strictJsonSchema": true,
			"venice_parameters": map[string]any{
				"include_venice_system_prompt": false,
			},
		},
	},

	{
		ID:      "openrouter",
		Name:    "OpenRouter",
		BaseURL: "https://openrouter.ai/api/v1",
		Models: []string{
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
		},
		DefaultModel: "openai/gpt-6-luna (reasoning: medium)",
		OpenAICompat: true,
		ContextWindow: map[string]int{
			"openai/gpt-6-luna (reasoning: none)":   262000,
			"openai/gpt-6-luna (reasoning: low)":    262000,
			"openai/gpt-6-luna (reasoning: medium)": 262000,
			"tencent/hy4-flash":                     512000,
			"meta/muse-spark-1.3-contributor":       750000,
			"anthropic/claude-haiku-5.5":            100000,
			"meta/muse-ember":                       524288,
			"thinkingmachines/inkling-2-mini":       524288,
			"inclusionai/ling-3.2-air":              262000,
			"nvidia/nemotron-3.5-super-vl:free":     524288,
			"meta/muse-ember-1.1:free":              524288,
			"qwen/qwen4-35b-a3b":                    524288,
		},
		GoAIOptions: map[string]any{
			"strictJsonSchema": true,
		},
	},

	{
		ID:      "opencode-go",
		Name:    "OpenCode Go",
		BaseURL: "https://opencode.ai/zen/go/v1",
		Models: []string{
			"deepseek-v4.1-flash",
		},
		DefaultModel: "deepseek-v4.1-flash",
		OpenAICompat: true,
		ContextWindow: map[string]int{
			"deepseek-v4.1-flash": 262144,
		},
		GoAIOptions: map[string]any{
			"strictJsonSchema": true,
		},
	},

	{
		ID:      "inferx",
		Name:    "InferX",
		BaseURL: "https://model.inferx.net/endpoints/v1",
		Models: []string{
			"glm-5.3-flash",
		},
		DefaultModel: "glm-5.3-flash",
		OpenAICompat: true,
		ContextWindow: map[string]int{
			"glm-5.3-flash": 262144,
		},
		GoAIOptions: map[string]any{
			"strictJsonSchema": true,
		},
	},

	{
		ID:           "liquid",
		Name:         "Liquid AI",
		BaseURL:      "https://api.liquid.ai/openai/v1",
		Models:       []string{"lfm3-vl-2b"},
		DefaultModel: "lfm3-vl-2b",
		OpenAICompat: true,
		ContextWindow: map[string]int{
			"lfm3-vl-2b": 131072,
		},
		GoAIOptions: map[string]any{
			"strictJsonSchema": true,
		},
	},

	{
		ID:           "unsloth",
		Name:         "Unsloth",
		BaseURL:      "https://museum-donna-ion-saturday.trycloudflare.com/v1",
		Models:       []string{"LiquidAI/LFM3-VL-2B-GGUF:Q8_0"},
		DefaultModel: "LiquidAI/LFM3-VL-2B-GGUF:Q8_0",
		OpenAICompat: true,
		ContextWindow: map[string]int{
			"LiquidAI/LFM3-VL-2B-GGUF:Q8_0": 131072,
		},
		GoAIOptions: map[string]any{
			"strictJsonSchema": true,
		},
	},

	{
		ID:      "chutes",
		Name:    "Chutes",
		BaseURL: "https://llm.chutes.ai/v1",
		Models: []string{
			"google/gemma-4-31B-turbo-TEE",
			"Qwen/Qwen3.8-27B-TEE",
			"OpenUncensored/Inkling-2-Mini-Uncensored-TEE",
			"thinkingmachines/Inkling-2-Mini-TEE",
			"Qwen/Qwen4-Max",
			"Qwen/Qwen4-35B-A3B-TEE",
			"google/gemma-4-26B-A4B-it-TEE",
		},
		DefaultModel: "google/gemma-4-31B-turbo-TEE",
		OpenAICompat: true,
		ContextWindow: map[string]int{
			"google/gemma-4-31B-turbo-TEE":                 131072,
			"Qwen/Qwen3.8-27B-TEE":                         262144,
			"OpenUncensored/Inkling-2-Mini-Uncensored-TEE": 262144,
			"thinkingmachines/Inkling-2-Mini-TEE":          262144,
			"Qwen/Qwen4-Max":                               524288,
			"Qwen/Qwen4-35B-A3B-TEE":                       524288,
			"google/gemma-4-26B-A4B-it-TEE":                262144,
		},
		GoAIOptions: map[string]any{
			"strictJsonSchema": true,
		},
	},
}

func Providers() []ProviderInfo {
	out := make([]ProviderInfo, len(knownProviders))
	copy(out, knownProviders)
	return out
}

func ProviderByID(id string) (ProviderInfo, bool) {
	for _, p := range knownProviders {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderInfo{}, false
}

func DefaultProvider() ProviderInfo {
	if len(knownProviders) == 0 {
		return ProviderInfo{}
	}
	return knownProviders[0]
}
