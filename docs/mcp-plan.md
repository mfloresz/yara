# Plan MCP para Yara

**Estado:** implementado (fases 0–6). Pendiente solo la corrida manual de evaluaciones con un LLM real contra una instancia de prueba (ver `docs/mcp.md`).
**Base de diseño:** conversación previa + revisión de la skill `mcp-builder` (`SKILL.md`, `reference/mcp_best_practices.md`, `reference/evaluation.md`).

## Objetivo y alcance

Que un agente externo (Zed, Claude Code, Cursor) trabaje sobre la biblioteca de Yara —consultar novelas y capítulos, ver jobs, crear jobs de traducción/refinamiento, editar glosario y metadatos— a través del protocolo MCP, sin credenciales de sesión web y sin exponer la superficie administrativa de `/api/v1/*`.

Incluye:

- Servidor MCP **embebido en el binario Go**, transporte **Streamable HTTP stateless** en `/mcp`.
- Autenticación con **token personal MCP** (nuevo, revocable, con scopes `read`/`write`), por usuario.
- Catálogo MCP construido reutilizando las tools del agente interno (`agentNovelTools` + `agentComicTools`), con nombres externos `yara_*`, anotaciones completas y paginación normalizada.
- Tres tools internas nuevas para el ciclo de vida de fallos de jobs (`get_job`, `get_failed_jobs`, `get_comic_jobs`), requisito previo del MCP: sin ellas no hay forma de ver jobs fallidos ni su detalle (ver «Estado actual»).
- CRUD de tokens en `/api/v1/mcp-tokens` + sección en Settings.
- `outputSchema`/`structuredContent` para las tools core (fase separable).
- Evaluaciones read-only contra un fixture sintético determinista.

Fuera de alcance (fase 2 o nunca):

- Resources (`yara://…`), prompts MCP, notificaciones de fin de job (requieren modo stateful/SSE), elicitation, sampling.
- OAuth 2.1 (sobredimensionado para self-hosted; la propia skill contempla API keys).
- Transporte stdio / binario sidecar (rompe el modelo de binario único y la compilación android/Termux).
- Hard-delete de tokens, scopes más finos que `read`/`write`, tokens de despliegue compartidos.

## Decisiones cerradas (baseline asumido)

| Decisión | Elección | Alternativa descartada y por qué |
|---|---|---|
| Ubicación | Embebido en `translator-server`, montado desde `registerRoutes` | Sidecar stdio: segundo binario por arquitectura, duplica auth |
| Transporte | Streamable HTTP **stateless** (JSON), endpoint único `/mcp` | SSE clásico (deprecado); stateful (sesiones pegajosas, innecesario en v1 porque los jobs son asíncronos) |
| SDK | Oficial de Go `github.com/modelcontextprotocol/go-sdk` | Hand-roll JSON-RPC (handshake, versionado y sesiones son superficie frágil); `mark3labs/mcp-go` (preferir el oficial) |
| Credencial | Token MCP nuevo en colección `mcp_tokens`, clonando el patrón de `worker_tokens` | Cookie de sesión (pensada para navegador, `SameSite=Strict`); reusar `worker_tokens` (semántica de extensión, revocación distinta) |
| Autorización | Scopes `read` (lectura) y `write` (lectura + escritura). Sin scope `write`, las tools de escritura ni aparecen en `tools/list` | Token único todopoderoso; OAuth (ver arriba) |
| Catálogo | Reutilizar `ai.AgentTool` del agente interno vía adaptador; excluir `query_library`, `ask_user`, `propose_cleanup` | Envolver `/api/v1` por HTTP (duplica mapeos, resuelve auth por llamada, pierde el lock de admisión compartido) |
| Naming externo | Prefijo `yara_` aplicado **solo en el adaptador** (`list_novels` → `yara_list_novels`) | Renombrar `ai.AgentTool.Name` (rompe chat interno y tests) |
| Jobs largos | `create_job` devuelve `jobId` al instante; el cliente consulta `get_active_jobs` con backoff | Tool bloqueante hasta fin de job (timeout del cliente, acoplamiento al worker) |
| Config | Sin flag nuevo: el endpoint siempre está montado; sin tokens creados, todo es 401 | Flag `-mcp-enabled` (superficie sin beneficio: la credencial es el interruptor) |

Si alguna de estas decisiones no es la deseada, el plan cambia en el punto indicado; el resto se mantiene.

## Estado actual verificado

- **State:** PocketBase/SQLite vía `internal/store`. El `Server` (`internal/api/router.go:45`) posee colas/locks de jobs y el worker (`runtime_scheduler.go: enqueueJob`). MCP no debe guardar estado propio.
- **Feedback:** `slog` directo en todo el proyecto; `last_used_at` en tokens de worker. MCP debe auditar tool + usuario + token, nunca argumentos.
- **Coupling:** las tools del agente interno ya son `ai.AgentTool{Name, Description, InputSchema, Execute}` (`internal/ai/agent.go:19`), llaman directo a `Store` y comparten admisión con HTTP (`acquireNovelJobSlot` en `runtime_agent_tools.go`). El adaptador MCP es fino y prescindible: borrarlo no rompe nada.
- **Timing:** jobs asíncronos con un job activo por novela; `create_job` ya devuelve `jobId` sin bloquear.
- **Auth actual:** cookie HttpOnly `auth.token` + JWT (`loadAuthFromCookie`, `router_auth.go:57`); tokens de browser-worker con hash SHA-256, TTL 90 días fail-closed, revocación al cambiar contraseña (`store_worker_tokens.go`, `store_change_password.go:64`) y borrado al eliminar usuario (`store_admin_users.go:199`).
- **Catálogo actual:** 37 tools de novelas (`agentNovelTools`, `runtime_agent.go:164`) + 4 de cómics (`agentComicTools`, `runtime_agent_comic_tools.go:17`). Dos son terminales del chat interno (`ask_user`, `propose_cleanup` — esta última emite la tarjeta de aprobación en `router_agent.go`).
- **Ciclo de vida de fallos (commit `c4eba51`):** la REST expone `errorCode`/`errorPhase`/`failures[]` por job (`jobRecord`), la lista `attention` de fallidos en `GET /jobs/active` (`ListAttentionJobs`, excluye cancelados) y `DELETE /jobs/{id}`. El agente interno solo cubre parte: `get_active_jobs` (pending/running, sin `attention`), `get_novel_jobs` (por novela, con `failedOnly`, proyección overview truncada y sin `failures[]`) y `delete_job`. Faltan: detalle por id (`get_job`), fallidos cross-novel/comic (`get_failed_jobs`) y cualquier tool de jobs de cómics (`get_comic_jobs`; `agentComicTools` no tiene ninguna). Además, `ListOwnedJobOverviews` solo hace JOIN con novelas: los jobs de cómic salen sin título ni `comicId`.
- **Tests:** integración real contra PocketBase con `newAPITestEnv`/`registerUser`/`createNovel` (`router_integration_test.go:1848`); sin mocks de store. Frontend: `npm run build` es el typecheck.

## Catálogo MCP (42 tools)

Clasificación provisional por scope y anotaciones. **Primer paso de la fase 3: auditar el `Execute` de cada tool** y corregir esta tabla donde la realidad difiera (en especial `check_*`, `preview_chapter_cleanup` y `translate_novel_description`).

Criterio `openWorldHint`: `true` solo si el `Execute` toca red/servicios externos **síncronamente** (no el job asíncrono encolado).

### Lectura (scope `read`) — 24

`readOnly=true, destructive=false, idempotent=true, openWorld=false`, salvo indicación:

| Tool MCP | Origen interno | Notas |
|---|---|---|
| `yara_list_novels` | `list_novels` | Paginada (limit/offset) |
| `yara_list_tags` | `list_tags` | |
| `yara_list_authors` | `list_authors` | |
| `yara_list_series` | `list_series` | |
| `yara_get_novel` | `get_novel` | |
| `yara_get_novel_stats` | `get_novel_stats` | |
| `yara_get_novel_chapters` | `get_novel_chapters` | Paginada |
| `yara_get_chapter` | `get_chapter` | Paginada por líneas (`startLine`/`lineCount`) |
| `yara_search_chapters` | `search_chapters` | |
| `yara_search_library` | `search_library` | Paginada |
| `yara_get_active_jobs` | `get_active_jobs` | |
| `yara_get_novel_jobs` | `get_novel_jobs` | |
| `yara_get_failed_jobs` | `get_failed_jobs` (nueva) | Fallidos cross-novel/comic (`attention`), cancelados excluidos |
| `yara_get_job` | `get_job` (nueva) | Detalle por id: `errorCode`, `errorPhase`, `failures[]` paginado |
| `yara_get_glossary` | `get_glossary` | Paginada |
| `yara_preview_chapter_cleanup` | `preview_chapter_cleanup` | Dry-run: no escribe (verificar) |
| `yara_get_reading_progress` | `get_reading_progress` | |
| `yara_list_novel_epubs` | `list_novel_epubs` | Solo metadatos |
| `yara_check_novel_updates` | `check_novel_updates` | `openWorld=true` (fetch TOC al sitio) |
| `yara_list_comics` | `list_comics` | |
| `yara_get_comic` | `get_comic` | |
| `yara_get_comic_chapters` | `get_comic_chapters` | |
| `yara_get_comic_jobs` | `get_comic_jobs` (nueva) | Paridad con `get_novel_jobs`, con `failedOnly` |
| `yara_check_comic_updates` | `check_comic_updates` | `openWorld=true` |

### Escritura (scope `write`) — 18

`readOnly=false`; resto según tabla:

| Tool MCP | Origen interno | destructive | idempotent | openWorld | Notas |
|---|---|---|---|---|---|
| `yara_create_job` | `create_job` | ✅ sobrescribe traducción | ❌ | ❌ (solo encola) | Devuelve `jobId` |
| `yara_cancel_job` | `cancel_job` | ❌ | ✅ | ❌ | |
| `yara_retry_job` | `retry_job` | ✅ re-ejecuta la operación | ❌ | ❌ | |
| `yara_delete_job` | `delete_job` | ✅ borrado duro | ❌ | ❌ | Confirmación del cliente vía anotación |
| `yara_update_glossary` | `update_glossary` | ✅ upsert/remove de términos | ❌ | ❌ | |
| `yara_generate_glossary` | `generate_glossary` | ✅ escribe el glosario al terminar | ❌ | ❌ | Encola job |
| `yara_update_novel_from_url` | `update_novel_from_url` | ❌ | ❌ | ✅ | Diff de TOC + job de descarga |
| `yara_set_reading_progress` | `set_reading_progress` | ❌ | ✅ | ❌ | |
| `yara_build_epub` | `build_epub` | ❌ | ❌ (crea un archivo por llamada) | ❌ | |
| `yara_translate_novel_description` | `translate_novel_description` | ❌ | ❌ | ✅ | Sin cambio de estado, pero gasta créditos del proveedor: por eso es `write` |
| `yara_update_novel` | `update_novel` | ❌ | ✅ | ❌ | |
| `yara_update_chapter` | `update_chapter` | ✅ reemplaza campos enteros | ✅ | ❌ | |
| `yara_set_chapter_status` | `set_chapter_status` | ❌ | ✅ | ❌ | |
| `yara_set_chapter_excluded` | `set_chapter_excluded` | ❌ | ✅ | ❌ | |
| `yara_bulk_set_chapter_status` | `bulk_set_chapter_status` | ❌ | ✅ | ❌ | |
| `yara_bulk_set_chapter_excluded` | `bulk_set_chapter_excluded` | ❌ | ✅ | ❌ | |
| `yara_reindex_chapters` | `reindex_chapters` | ❌ | ✅ | ❌ | |
| `yara_move_chapter` | `move_chapter` | ❌ | ✅ | ❌ | |

### Excluidas

| Tool interna | Motivo |
|---|---|
| `query_library` | SQL arbitrario (SELECT acotado a vistas, pero SQL al fin). Aceptable en el chat propio; inaceptable con un token que puede salir de la máquina. Además, varias descripciones lo citan: el adaptador debe sanear esas referencias (ver fase 3) |
| `ask_user` | Terminal del chat interno; no hay UI MCP que la pinte |
| `propose_cleanup` | Terminal: su semántica es la tarjeta de aprobación de `router_agent.go`. `preview_chapter_cleanup` ya cubre el dry-run |

Nunca expuestas, aunque existan en REST: providers/claves API, settings, backup, gestión de usuarios, tokens de worker, prompts globales.

## Implementación por fases

Cada fase es un commit independiente y deja el árbol compilando y con tests verdes. Orden obligatorio: 0 → 1 → 2 → 3 → 4 → 6; la 5 es separable.

### Fase 0 — Spike del SDK de Go (sin tocar producción)

Objetivo: confirmar la API real del SDK oficial y el punto de montaje antes de escribir código sobre supuestos.

1. `go get github.com/modelcontextprotocol/go-sdk` (fijar versión; verificar que compila con `CGO_ENABLED=0` y `GOOS=android GOARCH=arm64`).
2. Confirmar en la API del SDK: construcción del servidor, registro de tool con `InputSchema` crudo y anotaciones, `outputSchema`/`structuredContent`, handler Streamable HTTP **stateless**, y validación de `Origin`.
3. Spike desechable (test o programa temporal fuera del árbol): servidor mínimo con una tool dummy; handshake `initialize` → `tools/list` → `tools/call` vía `httptest` **a través de `api.Router(server)`** (delegando `handler.ServeHTTP(e.Response, e.Request)` desde un handler de PocketBase).
4. **Punto de decisión:** si la delegación vía PocketBase rompe el streaming o los headers, montar `/mcp` envolviendo el mux en `cmd/server/main.go` (antes de `api.Router`), reaplicando allí `globalLimiter` y headers de seguridad. Registrar la decisión en esta nota.

Verificar: el spike responde al handshake completo en ambos montajes candidatos o se documenta por qué uno no sirve. No se commitea el spike.

### Fase 1 — Tokens MCP en el store

Archivos:

- `internal/store/store.go`: constante `McpTokensCollection = "mcp_tokens"`.
- `internal/store/store_schema.go`: `ensureMcpTokensCollection(users)` calcada de `ensureWorkerTokensCollection` (owner hidden + índices por hash y owner), con campos `owner`, `token_hash`, `label`, `scopes` (texto: `read`|`write`), `last_used_at`, `expires_at`, `revoked`. Llamarla desde `EnsureSchema()` junto a la de worker tokens. Sin migración manual: colección nueva, `ensureField` basta.
- `internal/store/store_mcp_tokens.go` (nuevo): `McpToken` struct + `CreateMcpToken(userID, label, scopes)`, `ValidateMcpToken(token)` (hash, no revocado, `expires_at` no cero y futuro —fail-closed—, dueño no bloqueado, actualiza `last_used_at` con `IgnoreUnchangedFields` igual que worker), `ListMcpTokens`, `RevokeMcpToken`, `DeleteMcpToken`. TTL 90 días, constante propia `mcpTokenTTL`.
- `internal/store/store_change_password.go`: revocar también los MCP tokens en la misma transacción (bloque gemelo al de worker tokens, paginado de 500 en 500).
- `internal/store/store_password_resets.go`: auditar dónde se llama `revokeAllWorkerTokens` y añadir el equivalente MCP (`revokeAllMcpTokens`) en los mismos sitios.
- `internal/store/store_admin_users.go`: añadir `McpTokensCollection` a `deleteUserOwnedRows`.

Tests (`internal/store/store_mcp_tokens_test.go`, espejo de `TestWorkerTokenExpires`):

- Token recién creado valida; revocado no; expirado no; sin `expires_at` no (fail-closed).
- Dueño bloqueado → inválido. Revocar token ajeno → `ErrForbidden`.
- Scopes hacen round-trip; scope inválido al crear → error.

Verificar: `rtk test go test ./internal/store/ -run McpToken` y `go vet ./internal/store/`.

### Fase 2 — CRUD HTTP de tokens (`/api/v1/mcp-tokens`)

Archivos:

- `internal/api/router_mcp_tokens.go` (nuevo): `registerV1McpTokenRoutes` cableada en el grupo `authed` de `router_v1.go`, siguiendo el patrón de un recurso v1:
  - `POST /mcp-tokens` → 201 + `Location: /api/v1/mcp-tokens/{id}`; el plaintext va **solo** en esta respuesta (campo `token`), una única vez. Body: `label` (máx. 250), `scopes` (`read` por defecto; `write` implica lectura).
  - `GET /mcp-tokens` → lista del usuario (incluye revocados, con su flag), vía `v1RespondList`.
  - `DELETE /mcp-tokens/{id}` → revocación suave (soft), 204. El borrado duro queda diferido.
  - Errores con `writeV1Error`; permisos con `notFoundOrForbidden`.
- `internal/api/router_responses.go`: `mcpTokenRecord()` — nunca `token_hash` ni plaintext.
- `docs/api/openapi.yaml` y `docs/api/README.md`: documentar el CRUD (el endpoint `/mcp` JSON-RPC no va en OpenAPI; va en `docs/mcp.md`, fase 6).

Tests (`internal/api/mcp_tokens_test.go`, con `newAPITestEnv`):

- Crear devuelve 201 + `Location` + plaintext una vez; la lista posterior no contiene ni plaintext ni hash.
- Scope inválido → 400. Borrar token ajeno → 403/404. Sin auth → 401.
- Token creado valida contra `ValidateMcpToken` (integración store↔API).

Verificar: `rtk test go test ./internal/api/ -run McpToken`.

### Fase 3 — Adaptador MCP y endpoint `/mcp` (núcleo)

#### Fase 3.0 — Tools internas de jobs fallidos (requisito previo)

Sin estas tools, el MCP no puede exponer fallidos ni detalle. Se implementan primero como tools del agente interno (benefician también al chat propio) y el adaptador las reutiliza sin cambios:

- `internal/api/runtime_agent_tools.go`:
  - `agentToolGetJob(userID)` → `get_job{jobId, failureOffset?, failureLimit?}`: `GetOwnedJob` + shaper nuevo `agentJobDetail` (campos de `agentJobOverview` sin truncar `errorMessage` + `errorCode`/`errorPhase` + `failures[]` parseado desde `failures_json` con paginación `offset`/`limit` —default 50, máx. 100— y `failuresTotal`/`failuresTruncated`, porque un job de descarga puede fallar en cientos de capítulos; + `updatedAt` y título de novela/cómic resuelto). Sin `chapterIds` ni `optionsJson` (pesados; las URLs por capítulo ya van en cada `failures[]`). Error ajeno/inexistente → `job not found` (no distinguir, como el resto de tools).
  - `agentToolGetFailedJobs(userID)` → `get_failed_jobs{limit}`: `ListAttentionJobs` proyectado con el mismo shaper overview (ampliado con `comicId`/`comicTitle`), devuelve `{jobs, total}`. Cancelados excluidos por construcción (filtro del store).
  - Cablear ambas en `agentNovelTools` junto a las demás de jobs.
- `internal/api/runtime_agent_comic_tools.go`: `agentToolGetComicJobs(userID)` → `get_comic_jobs{comicId, failedOnly, limit}` sobre `ListComicJobs` (ya verifica acceso), proyectando y recortando a `limit` (máx. 20, como el resto de overviews) en la tool. Cablearla en `agentComicTools`.
- `internal/store/store_jobs.go` + `internal/store/settings.go`: añadir `ComicID`/`ComicTitle` a `JobOverview` con `LEFT JOIN comics` en `ListOwnedJobOverviews` (hoy los jobs de cómic salen sin título y con `novelId` vacío en `get_active_jobs`) y exponerlos en `agentJobOverview`.
- `internal/api/runtime_agent.go`: mencionar `get_job`/`get_failed_jobs` en la línea de jobs del system prompt.
- Tests: `agent_tools_test.go` (catálogo incluye las tres; `get_job` devuelve `failures` y códigos de un job fallido sembrado, `get_failed_jobs` excluye cancelados y no ve jobs ajenos, `get_comic_jobs` con `failedOnly`) y, si aplica, ampliar `jobs_lifecycle_test.go`.

Verificar: `rtk test go test ./internal/api/ -run 'AgentTool|JobsLifecycle'`.

#### Adaptador MCP

Archivos:

- `internal/api/mcp_server.go` (nuevo):
  - Tabla de metadatos por tool interna: nombre MCP (`yara_*`), scope requerido, cuatro anotaciones. Es la tabla de la sección «Catálogo MCP» en código; la auditoría de `Execute` de cada tool se hace aquí y se corrige la tabla del plan si difiere.
  - `buildMcpServer(userID string, scopes []string) *mcp.Server`: itera `agentNovelTools(userID)` + `agentComicTools(userID)`; salta excluidas (`query_library`, `ask_user`, `propose_cleanup`) y las de escritura si el token es `read`; renombra con prefijo; registra con el `InputSchema` crudo existente.
  - **Saneamiento de descripciones:** varias descripciones citan nombres internos sin prefijo y a `query_library` (p. ej. `list_novels`, `get_active_jobs`, `create_job`). El adaptador aplica un `strings.Replacer` nombre→`yara_nombre` construido desde el catálogo, más reemplazos puntuales para eliminar las cláusulas de `query_library`. Test que lo garantiza (abajo).
  - Handler de tool: ejecuta `tool.Execute(ctx, args)`; éxito → contenido texto con el JSON resultante; error → resultado con `isError=true` y el mensaje de la tool (ya son mensajes accionables pensados para un modelo). Detalle interno solo a `slog`. Auditoría: `slog.Info("mcp tool call", "userId", …, "tokenId", …, "tool", …, "error", …)` — nunca argumentos ni resultados.
  - **Doble chequeo de scope:** además de filtrar en `tools/list`, el handler de `tools/call` re-verifica el scope de la tool invocada (un cliente puede llamar a una tool no anunciada).
  - **Paginación normalizada:** si el resultado de una tool de listado es un array JSON pelado, se envuelve como `{"items":[…],"count":n}`; los objetos (que ya traen `hasMore`/`nextStartLine`/etc.) pasan intactos. No se toca el interior de las tools.
- `internal/api/router_mcp.go` (nuevo):
  - `registerMcpRoutes(router, s)` llamada desde `registerRoutes` (o montaje alternativo de la fase 0): `POST`/`GET`/`DELETE /mcp` delegando en el handler del SDK.
  - Middleware de auth propio (no reutiliza `loadAuthFromCookie` ni acepta la cookie): parsea `Authorization: Bearer`, llama `ValidateMcpToken`, responde 401 si falta/es inválido, y deja `userID`/`tokenID`/`scopes` en el contexto. El handler del SDK construye el servidor por request (stateless: `buildMcpServer` es barato, son closures).
  - Rate limit: campo nuevo `mcpLimiter` en `Server` (`router.go`, inicializado en `New()` con `newRateLimiter(30, 60)`), clave = `userID` (no IP: el caller ya está autenticado). Exceso → 429 con `Retry-After`.
  - Validación de `Origin` según el transporte (anti DNS-rebinding), y modo stateless del SDK.
- `internal/api/router.go`: campo `mcpLimiter` + inicialización; llamada a `registerMcpRoutes` en `registerRoutes`.

Tests (`internal/api/mcp_server_test.go`, sobre `newAPITestEnv` + `httptest`):

- Handshake JSON-RPC completo (`initialize`, `notifications/initialized`, `tools/list`, `tools/call`) contra `env.handler`.
- `tools/list` con token `read`: contiene `yara_list_novels`, no contiene `yara_create_job`, ni `query_library`/`ask_user`/`propose_cleanup` en nombre **ni en ninguna descripción**.
- `tools/call yara_list_novels`: devuelve solo las novelas del dueño del token (sembrar dos usuarios).
- `tools/call` a una tool de escritura con token `read` → error (doble chequeo).
- Sin token / token revocado / token expirado → 401.
- Anotaciones: muestra de cada clase (lectura, escritura destructiva, `openWorld` en `yara_check_novel_updates`).
- Rate limit: ráfaga sobre el límite → 429.

Verificar: `rtk test go test ./internal/api/ -run Mcp` + prueba manual con MCP Inspector contra un servidor local (fase 6).

### Fase 4 — Frontend: sección MCP en Settings

Previo obligatorio (reglas del proyecto): leer `PRODUCT.md`, `DESIGN.md` y `.impeccable/design.json` antes de tocar UI.

Archivos:

- `frontend/src/api/client.ts`: tipo `McpToken` (junto a `WorkerToken`) y `mcpTokens: { list, create, delete }` junto a `workerTokens`, contra `/api/v1/mcp-tokens`.
- `frontend/src/pages/SettingsPage.vue`: nueva `SettingsSection id="settings-mcp"` tras la de worker tokens, reutilizando estilos `token-list`/`token-row` existentes:
  - Formulario de creación: `label` + selector de scope (`read`/`write`) con texto explicativo de cada uno.
  - Lista: label, scopes, `lastUsedAt`, `expiresAt`, estado revocado; botón de revocar.
  - Al crear: mostrar el plaintext **una sola vez** (modal o bloque con botón copiar y aviso «no se volverá a mostrar»), más el snippet de configuración para Zed con `window.location.origin + "/mcp"` y header `Authorization: Bearer …`.

Verificar: `cd frontend && npm run build` (typecheck `vue-tsc` incluido). Sin test unitario de frontend (no existe infraestructura; el build es la verificación, igual que en el resto del proyecto).

### Fase 5 — `outputSchema` + `structuredContent` (separable, tras el MVP)

Archivos: solo `internal/api/mcp_server.go`.

- Para las tools core (`yara_list_novels`, `yara_get_novel`, `yara_get_chapter`, `yara_get_active_jobs`, `yara_get_failed_jobs`, `yara_get_job`, `yara_create_job`, `yara_get_novel_jobs`): declarar `outputSchema` acorde al JSON que hoy devuelve cada `Execute` (auditar los returns reales antes de escribir el schema) y devolver además `structuredContent` parseado desde ese JSON. El contenido texto se mantiene idéntico (fallback para clientes sin soporte).
- El resto de tools sigue solo-texto.

Verificar: tests de la fase 3 ampliados (las core traen `structuredContent`; las demás, no) + MCP Inspector mostrando el schema.

### Fase 6 — Docs, evaluaciones y verificación completa

Archivos:

- `docs/mcp.md` (nuevo): transporte y endpoint, cómo crear un token, scopes, tabla de tools con anotaciones, límites (rate limit, paginación, truncado de capítulos), consideraciones de seguridad, y ejemplos de configuración para Zed y Claude Desktop (URL remota + header Bearer).
- `internal/api/testdata/mcp-eval/evaluation.xml`: 10 preguntas read-only, multi-hop, con respuesta única estable, sobre un fixture **sintético y determinista** sembrado por el propio test (autores/novelas/capítulos conocidos, conteos de pendientes calculables). Nada de datos reales del usuario.
- En `mcp_server_test.go`: test que siembra el fixture y verifica que cada respuesta de la evaluación es *derivable* llamando a las tools (sin LLM en CI: determinista y sin coste). La corrida con un LLM real (Inspector/Zed contra una instancia local con el fixture importado) es manual y se documenta en `docs/mcp.md`.
- `CHANGELOG.md`: **no** tocar ahora; la entrada se escribe al preparar el release, según la política del proyecto.

Verificación completa (en este orden):

1. `rtk test go test ./...`
2. `rtk err go vet ./...`
3. `cd frontend && npm run build`
4. `make build` (binario linux con frontend embebido) y arranque rápido: crear token desde la UI, conectar MCP Inspector a `http://127.0.0.1:5176/mcp`, `tools/list` + una llamada de lectura y una de escritura.
5. Cross-compile android: `GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -o /tmp/yara-mcp-check ./cmd/server`.

## Seguridad — checklist de cierre

- [ ] Plaintext del token: solo en la respuesta de creación; nunca en listados, logs ni errores.
- [ ] Hash en reposo (SHA-256), comparación por hash en `ValidateMcpToken`; TTL 90 días fail-closed.
- [ ] Scope verificado en `tools/list` **y** en `tools/call`.
- [ ] Usuario bloqueado → token inválido. Cambio de contraseña y reset → tokens revocados. Usuario eliminado → tokens borrados.
- [ ] Sin cookie en `/mcp`; sin tools administrativas en el catálogo.
- [ ] Rate limit por usuario en `/mcp`; `globalLimiter` sigue aplicando vía router.
- [ ] `Origin` validado por el transporte; endpoint apto para exposición tras cloudflared igual que el resto de `/api/v1`.
- [ ] Errores al cliente: mensajes accionables de las tools; detalle interno solo a `slog` (sin argumentos ni contenido de capítulos).

## Riesgos y mitigaciones

| Riesgo | Mitigación en el plan |
|---|---|
| La API del SDK de Go difiere de lo asumido (stateless, anotaciones, `structuredContent`) | Fase 0 con spike y punto de decisión antes de escribir producción |
| El montaje vía PocketBase (`e.Response`) interfiere con el handler del SDK | Decisión explícita en fase 0 con fallback a envolver el mux en `main.go` |
| Descripciones internas citan `query_library`/nombres sin prefijo y confunden al agente externo | Saneamiento en el adaptador + test que lo prohíbe |
| Una tool clasificada `read` escribe en realidad (o al revés) | Auditoría de cada `Execute` en fase 3 antes de fijar anotaciones/scopes |
| `failures[]` de un job con cientos de capítulos fallidos inunda el contexto | `get_job` pagina los fallos (`offset`/`limit` + `failuresTotal`) |
| Un token `write` filtrado es una credencial potente | Scopes, TTL, revocación, rate limit, auditoría sin contenido; anotaciones para que el cliente pida confirmación en destructivas |
| Coste de proveedores vía `translate_novel_description`/`create_job` con token robado | Ambas son scope `write`; rate limit por usuario |
| Deuda: 39 tools con schemas de salida sin tipar | Fase 5 separable; el MVP texto-JSON es el mismo formato que ya consume el agente interno |

## Commits sugeridos

1. `chore: add modelcontextprotocol/go-sdk dependency` (fase 0, solo si el spike se queda)
2. `feat(store): add MCP personal access tokens`
3. `feat(api): add /api/v1/mcp-tokens CRUD`
4. `feat(api): add internal job tools (get_job, get_failed_jobs, get_comic_jobs)` (fase 3.0)
5. `feat(api): add MCP Streamable HTTP endpoint at /mcp`
6. `feat(frontend): add MCP tokens section to Settings`
7. `feat(mcp): add outputSchema/structuredContent to core tools` (fase 5)
8. `docs: document MCP endpoint, tokens and evaluations` (fase 6)

## Criterio de aceptación

- [ ] Un agente externo se conecta a `/mcp` con un token `read`, lista herramientas y responde preguntas sobre la biblioteca del dueño del token (y solo la suya).
- [ ] Con un token `write`, puede crear/cancelar un job y leer su progreso; con `read`, esas tools no existen para él.
- [ ] Puede listar los jobs fallidos (`yara_get_failed_jobs`, sin cancelados) y ver el detalle de uno (`yara_get_job`: `errorCode`, `errorPhase`, `failures[]`), también para cómics (`yara_get_comic_jobs`).
- [ ] Revocar el token (UI o API) corta el acceso de inmediato; cambiar la contraseña también.
- [ ] El chat interno de Yara sigue funcionando igual (las tools internas no cambian de nombre ni de comportamiento).
- [ ] `go test ./...`, `go vet ./...`, `npm run build` y `make build` en verde; binario android compila.
- [ ] Las 10 evaluaciones del fixture son derivables con las tools read-only.
