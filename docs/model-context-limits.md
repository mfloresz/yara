# Límites de contexto por modelo

Rellena la columna `Max context` con el tamaño de ventana de cada modelo **en tokens** (input total que acepta el provider, no solo la salida). Cuando termines, pega el contenido de vuelta en el chat o dime qué cambiaste.

Formato: número entero en tokens. Ejemplos: `128000`, `200000`, `1000000`. Si un modelo tiene variantes de razonamiento con distinto límite, pon una fila por variante. Si no conoces el dato, deja `?`.

> Ojo: algunos providers cuentan caché/razonamiento dentro de la misma ventana; aquí solo necesitamos el máximo de contexto de entrada.

## venice — `venice`

| Modelo | Max context (tokens) |
|---|---|
| deepseek-v4-flash-0731 | 262144 |
| google-gemma-4-31b-it:disable_thinking=true | 200000 |
| aion-labs-aion-3-0-mini | 262000 |
| google-gemma-4-26b-a4b-it:disable_thinking=true | 200000 |

## openrouter — `openrouter`

| Modelo | Max context (tokens) |
|---|---|
| openai/gpt-6-luna (reasoning: none) | 262000 |
| openai/gpt-6-luna (reasoning: low) | 262000 |
| openai/gpt-6-luna (reasoning: medium) | 262000 |
| tencent/hy4-flash | 512000 |
| meta/muse-spark-1.3-contributor | 750000 |
| anthropic/claude-haiku-5.5 | 100000 |
| meta/muse-ember | 524288 |
| thinkingmachines/inkling-2-mini | 524288 |
| inclusionai/ling-3.2-air | 262000 |
| nvidia/nemotron-3.5-super-vl:free | 524288 |
| meta/muse-ember-1.1:free | 524288 |
| qwen/qwen4-35b-a3b | 524288 |

## opencode-go — `opencode-go`

| Modelo | Max context (tokens) |
|---|---|
| deepseek-v4.1-flash | 262144 |

## inferx — `inferx`

| Modelo | Max context (tokens) |
|---|---|
| glm-5.3-flash | 262144 |

## liquid — `liquid`

| Modelo | Max context (tokens) |
|---|---|
| lfm3-vl-2b | 131072 |

## unsloth — `unsloth`

| Modelo | Max context (tokens) |
|---|---|
| LiquidAI/LFM3-VL-2B-GGUF:Q8_0 | 131072 |

## chutes — `chutes`

| Modelo | Max context (tokens) |
|---|---|
| google/gemma-4-31B-turbo-TEE | 131072 |
| Qwen/Qwen3.8-27B-TEE | 262144 |
| OpenUncensored/Inkling-2-Mini-Uncensored-TEE | 262144 |
| thinkingmachines/Inkling-2-Mini-TEE | 262144 |
| Qwen/Qwen4-Max | 524288 |
| Qwen/Qwen4-35B-A3B-TEE | 524288 |
| google/gemma-4-26B-A4B-it-TEE | 262144 |

---

Fuente: `internal/ai/registry.go` (`knownProviders`). Si añades un modelo al registry, añade su fila aquí también.
