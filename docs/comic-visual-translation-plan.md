# Plan: traducción visual de comics en Yara (port desde Tira)

Fecha: 2026-12-06
Estado: implementado (backend + frontend + docs + tests). Incluye glosario
por cómic (D3 invertida por decisión del usuario: `comics.glossary` +
`comics.ai_options` alimentan el prompt de bloques, clave en zh→es).
Fuentes: `/home/misael/Dev/tira` (fork comics-only, commits `79eaa42` backend +
`99481b3` frontend + plan propio `docs/manga-visual-translation-plan.md`) y el
procesador externo en `/home/misael/Dev/comic-backend` (FastAPI/ONNX, **no se
porta**: Yara solo lo consume por HTTP, igual que Tira).

## 1. Objetivo

Traducir capítulos de cómic ya descargados (N páginas-imagen) produciendo por
página: `blocks` OCR editables + imagen `cleaned` (inpaint) + imagen
`translated` (render con la traducción incrustada). El lector muestra
`translated || original`; un editor permite corregir la traducción de un
bloque y re-renderizar sin repetir detección/OCR/inpaint ni la llamada LLM.

Flujo por página (idéntico a Tira):

```
blob original (comic_pages.image)
  → POST {processor}/process  (detect+OCR+inpaint)   → blocks[] + cleaned_b64
  → ai.Provider.TranslateText({block_0..N → texto})   → translations (LLM ya cifrado en Yara)
  → POST {processor}/render   (cleaned + blocks)      → final_b64
  → guardar blocks_json + cleaned_image + translated_image en comic_pages
```

## 2. Gap analysis: qué existe en Yara vs qué tiene Tira

Yara ya tiene el árbol de comics completo **excepto traducción**: CRUD,
descarga/check por parsers, `comic_pages` con imagen original, lector,
progreso, ZIP import. Todo lo visual falta:

| Pieza | Yara hoy | Tira (a portar) |
|---|---|---|
| `comic_pages` | solo `image` (`store_comic_pages.go`, `ComicPage` en `settings.go:639`) | + `blocks_json`, `cleaned_image`, `translated_image`, `manga_status`, `manga_error`, `block_count`, `translated_at` |
| Status capítulo | `pending\|processing\|done\|failed\|partial` (`partial` = descarga parcial) | + `translated`; `partial` = traducción parcial |
| Job | `operation ∈ translate,refine,download,check,generate-glossary`; rama cómic en `runtime_worker.go:81` solo `download`/`check`, resto → error | `operation=manga-translate`, clase IA en scheduler |
| Scheduler | `buildJobRunPlan`: "Comic jobs never touch the AI config" (`runtime_scheduler.go:175`) | resuelve manga+IA, reserva keys `manga:<url>` y `ai:<provider>` |
| `LoadJobChapters` | solo novelas (`store_jobs.go:287`, `GetOwnedNovel`) | versión cómic (`GetOwnedComic`) |
| Creación job cómic | no existe `POST /comics/{id}/jobs` (solo `GET` list en `router_comic_chapters.go:433`); create genérico es `/novels/{novelId}/jobs` | `POST /comics/{comicId}/jobs` con `admitComicJob` |
| Settings procesador | — | colección `user_manga_settings` (token cifrado) + `comics.manga_options` |
| Cliente externo | — | `internal/mangatranslate/client.go` (`/process`, `/render`, `/health`, `/fonts`) |
| Worker traducción | — | `internal/api/runtime_manga.go` (`processMangaJob/Chapter/Page`, `translateMangaBlocks`) |
| API lectura/edición | `GET …/pages`, `GET …/pages/{id}/image` | + `cleaned`, `translated`, `GET …/manga`, `PUT …/translation`, `GET …/chapters/eligible?operation=manga-translate`, CRUD `/manga-settings` |
| Frontend | `ComicReaderPage` usa `page.url`; sin editor ni card de settings | `MangaEditorPage.vue`, `useMangaPages`, card en `SettingsPage`, reader `translatedUrl \|\| url`, acciones en detalle |
| Tests | `comics_integration_test.go` (descarga) | `manga_test.go` + `mangatranslate/client_test.go` |

**No entra en este plan** (ya existe en Yara o es de Tira y no aplica):
parsers de comics, `comicdownloader`, importación ZIP/URL, lector base,
glosario de novelas, EPUB, y el árbol unificado de Tira (`chapters` único):
Yara mantiene colecciones separadas (`comic_chapters`/`comic_pages`), así que
el port **adapta nombres**, no copia archivos literalmente.

## 3. Decisiones propuestas (baseline — confirmar antes de implementar)

Ancladas en lo que ya hizo Tira; se marcan porque Yara diverge en 3 puntos:

- **D1 · Nombre de la operación: `manga-translate`** (literal de Tira).
  Minimiza el diff del port. La UI lo etiqueta "Traducir". Alternativa
  `comic-translate` más coherente con el dominio Yara, pero obliga a tocar
  cada string portado. *Propuesta: `manga-translate`.*
- **D2 · Semántica de status de capítulo.** Yara ya usa `partial` para
  descarga parcial y `done` para descargado; Tira usa `translated`/`partial`
  para traducción. Baseline: añadir `translated` al select de
  `comic_chapters` (migración idempotente en `ensureComicChaptersCollection`,
  hoy esa rama no migra valores del select); `partial` pasa a significar
  "incompleto" (descarga o traducción — en ambos casos: hay páginas útiles
  pero no todas); `downloaded_count` debe contar `done|translated|partial`
  con páginas, **no** solo `done`, o traducir haría bajar el contador.
  *Confirmar esta semántica antes de tocar `RecalculateComicStats`.*
- **D3 · Glosario e IA por cómic: incluidos.** `comics` gana `glossary`
  (JSON, editable en la tab Traducción del diálogo del cómic) y
  `ai_options`; `resolveMangaAISettings` los usa (app < cómic < job) y el
  glosario se inyecta en el prompt de bloques. Confirmado por el usuario
  tras la propuesta inicial de diferirlo.
- **D4 · `server_url`/token solo globales** (por usuario, cifrado con el
  `Encryptor` existente). El código de Tira además acepta override
  `serverUrl` en `manga_options` por cómic — contradice su propio plan
  (§5.4: "server_url/token son siempre globales"). Baseline: global only;
  `manga_options` por cómic solo guarda overrides visuales y, honestamente,
  **Tira no tiene UI por-cómic** (solo el tipo en `domain/index.ts`), así que
  en Yara la tab por-cómic es fase 2 opcional.
- **D5 · Procesador externo preexistente.** Se asume `comic-backend`
  desplegado y alcanzable (túnel Colab/GPU) con `CT_TOKEN`. Yara no incluye
  inferencia ONNX local. Sin `serverUrl` configurada, el job falla con error
  accionable (no 400 en creación: el job se crea y falla en ejecución con
  `errorMessage` claro, patrón actual de jobs).

## 4. Modelo de datos

### 4.1 `comic_pages` (extender, sin colección nueva)

En `ensureComicPagesCollection` (`store_schema.go:1173`): rama existente →
`ensureField` por campo; rama nueva → mismos campos. Heredar reglas
`visible`/`ownerOnly` y `Protected:true` en ficheros (25MB, `comicPageMaxSize`).

| Campo | Tipo | Notas |
|---|---|---|
| `blocks_json` | Text | `[]mangatranslate.Block` serializado. Fuente de verdad editable. |
| `cleaned_image` | File, Protected | Salida de `/process`. Imprescindible para re-render barato. |
| `translated_image` | File, Protected | Salida de `/render`. Lo que ve el lector. |
| `manga_status` | Select `pending\|processing\|done\|failed` | Por página. |
| `manga_error` | Editor/Text | Último error de página. |
| `block_count` | Number | `len(blocks)` para listados sin parsear JSON. |
| `translated_at` | Text(30) | Auditoría mínima (RFC3339). |

`ComicPage` (`settings.go:639`) gana `CleanedURL`, `TranslatedURL`,
`BlocksJSON`, `MangaStatus`, `MangaError`, `BlockCount`, `HasBlocks`;
`comicPageFromRecord` construye URLs `/api/v1/comics/{id}/chapters/{ch}/pages/{p}/cleaned|translated`
(**ojo**: Yara usa `{id}` para el cómic en estas rutas, Tira usa `{comicId}` —
mantener la convención Yara).

### 4.2 `comic_chapters.status`

Añadir `translated` (D2). Derivación por página → capítulo en store
(`DeriveComicChapterMangaStatus`, espejo de Tira `store_manga.go:313`):
todas `done` → `translated`; alguna `done` → `partial`; ninguna al terminar
→ `failed`; cancelación con alguna `done` → `partial` (no perder avance).

### 4.3 Jobs

- `operation` select (`store_schema.go:684` y migración `:630`): añadir
  `manga-translate` a la lista idempotente de valores.
- Constante `store.MangaJobOperation = "manga-translate"` junto a las demás
  operaciones en `settings.go`.
- Progreso: reutilizar `completedChapters/failedChapters` a nivel capítulo
  (como Tira); no inventar contadores por página en `options_json` en v1.

### 4.4 Settings del procesador

Nueva colección `user_manga_settings` (owner-only, índice único por owner),
espejo de `user_provider_settings`:

```
owner, server_url(500), token_encrypted, token_configured, token_updated_at,
ocr_lang(16), hd_limit, img_fmt(16), font_family(200),
font_size_max, font_size_min, font_color(16), outline_color(16), outline(bool)
```

Tipos en `settings.go`: `MangaVisualSettings` (sin token en claro; solo
`TokenConfigured/TokenUpdatedAt`), `ComicMangaOptions` (override por cómic,
punteros para `hdLimit/fontSizeMax/fontSizeMin/outline` — copiar semántica de
Tira), `DefaultMangaVisualSettings()` (`ocrLang=latin, hdLimit=1024,
imgFmt=webp, fontSizeMax=120, fontSizeMin=10, fontColor=#000000,
outlineColor=#FFFFFF, outline=true`), `NormalizeOcrLang`
(`ch|en|korean|latin|eslav` → `latin`), `NormalizeImgFmt` (`jpeg|webp|png` →
`webp`), `OcrLangForSourceLanguage` (ja/zh→`ch`, ko→`korean`, ru→`eslav`,
en→`en`, resto→`latin`), `NormalizeMangaServerURL` (trim `/`, anteponer
`https://` si falta).

Campo nuevo en `comics`: `manga_options` (Text JSON, default `{}`) vía
`ensureField` en `migrateComicsCollection` + mapping en
`store_mapping.go` (`comicFromRecord`/`applyComicToRecord`) y campo
`MangaOptions` en `Comic`. Sin migración flag: es aditivo y retrocompatible
(verificar contra la política de `AGENTS.md` §Database migrations: no rompe
datos existentes).

## 5. Backend Go

### 5.1 `internal/mangatranslate/client.go` (nuevo, port literal)

Cliente stdlib puro. `Block{ID, Xyxy [4]int, BubbleXyxy *[4]int, TextClass,
Angle, Direction, Text, Translation, FontColor}`, `RenderOpts` con
`normalized()` (defaults webp/120/10/#000/#FFF). Métodos:

- `Process(ctx, imgB64, sourceLang, ocrLang, hdLimit, imgFmt) ([]Block, cleanedB64, error)` → `POST /process`
- `Render(ctx, cleanedB64, blocks, opts) (finalB64, error)` → `POST /render`
- `Health(ctx)` → `GET /health`; `Fonts(ctx)` → `GET /fonts`

Detalles a conservar: timeout 95s (túnel Cloudflare ~100s), dialer IPv4-first
(muchos hosts self-hosted sin ruta IPv6), `Authorization: Bearer` solo si hay
token, errores `{"detail": "..."}` truncados a 500 chars, body cap 200MiB.
Campo inyectable en `Server`: `MangaClientFactory func(serverURL, token string) *mangatranslate.Client`
(junto a `ComicDownloaderFactory` en `router.go:78`) para tests.

### 5.2 Store: `internal/store/store_comic_manga.go` (nuevo)

Adaptación de `store_manga.go` de Tira a nombres Yara:

- `GetMangaSettings / UpdateMangaSettings / SetMangaToken / DeleteMangaToken / GetMangaTokenPlaintext` (token cifrado con `s.Encryptor`, nunca sale en claro).
- `SaveMangaPageResult(pageID, blocksJSON, cleanedB64, finalB64)` — decodifica b64 (acepta dataURL), detecta MIME por magic bytes, guarda ficheros `manga-{pageID}-{cleaned|translated}.{ext}`, `manga_status=done`, limpia error, `translated_at`.
- `SaveMangaPageBlocks`, `SetMangaPageStatus`, `SaveMangaPageTranslatedImage` (re-render).
- `ReadComicPageVariant(userID, comicID, chapterID, pageID, "cleaned"|"translated")` — espejo de `ReadComicPageBlob` con ownership vía `GetComicAccessible`.
- `DeriveComicChapterMangaStatus` / `UpdateComicChapterMangaStatus` (+ `RecalculateComicStats` con la semántica D2).
- `ListMangaEligibleComicChapterSummariesAccessible(userID, comicID)` — capítulos no `processing`, no excluidos, `page_count>0`.
- `ReconcileMangaChaptersForJob(jobID)` — espejo de `ReconcileProcessingChaptersForJob` pero derivando de páginas: `processing → translated|partial|pending`. Lo usan create (queue-full), cancel y retry.

Constantes de status de página en `settings.go` junto a `ComicChapter*`:
`ComicPageStatusPending/Processing/Done/Failed` (nombres Yara; valores
`pending|processing|done|failed`).

### 5.3 Worker: `internal/api/runtime_comic_manga.go` (nuevo)

Adaptación de `runtime_manga.go` de Tira, con dos diferencias deliberadas:

1. **Resolución única en el scheduler** (patrón Yara): `buildJobRunPlan`
   resuelve `resolvedMangaConfig` + `AISettings` y los guarda en el plan;
   `processComicMangaJob(ctx, job, plan)` los consume. Tira re-resuelve
   dentro del job — en Yara eso duplicaría la resolución del plan y podría
   divergir si cambian settings entre encolado y ejecución.
2. **Carga de capítulos propia**: nuevo
   `Store.LoadComicJobChapters(job) ([]ComicChapter, *Comic, error)` en
   `store_jobs.go` (espejo del de novelas: `GetOwnedComic` + summaries +
   filtro por `ChapterIDs` + orden `position,chapterOrder`). No tocar el
   `LoadJobChapters` de novelas.

Piezas:

- `resolveMangaConfig(userID, comic)` — global < `comic.MangaOptions`
  (sin `serverUrl` por cómic, D4); `ocrLang` cae a
  `OcrLangForSourceLanguage(comic.SourceLanguage)` si el global está vacío.
- `resolveMangaAISettings(comic, job)` en `runtime_config.go` — orden:
  app settings → job.Provider/Model → `ResolveProviderAISettings` →
  modelo default del registry. El glosario del cómic se inyecta en el prompt (D3). Reutiliza
  `s.newAIProvider` existente (Yara ya tiene `NewAIProvider` inyectable).
- `mangaSourceLangName/mangaTargetLangName` — mapa código→nombre largo para
  el procesador y el prompt (`ja→Japanese`, default target `Spanish`).
- `translateMangaBlocks` — dict `{block_i: text}` → `TranslateText` con
  system prompt fijo ("Return ONLY a JSON object mapping block_0..block_N…"
  + glosario si lo hubiera) → parse primer `{…}`, validar todos los bloques
  no vacíos, 2 reintentos con backoff 500ms/1s. Sin prompts configurables en
  v1 (los de traducción de texto no aplican a bloques).
- `processComicMangaJob` — por capítulo: marca progreso
  (`autoSegmentChapterTitle` como título actual, igual que Tira), acumula
  completed/failed. `force` desde `job.OptionsJSON["force"]`.
- `processComicMangaChapter` — secuencial por página (el túnel no tolera
  ráfagas; nada de paralelismo en v1). Skip idempotente:
  `!force && manga_status==done && translated_image!="" && HasBlocks`.
  Fallo de página no aborta el capítulo: `failed` + seguir. Al final deriva
  status de capítulo. Cancelación: página en curso vuelve a `pending`.
- `processComicMangaPage` — `ReadComicPageBlob` → b64 → `Process` (fallback
  `hd_limit 1024→768` ante error 524) → si 0 bloques, guardar
  cleaned como translated con `blocks=[]` → `translateMangaBlocks` →
  `Render` → `SaveMangaPageResult`. Respetar `ctx.Err()` entre pasos.

### 5.4 Scheduler y worker dispatch

- `classifyJobOperation`: añadir `store.MangaJobOperation` a `aiClass`.
- `jobRunPlan`: añadir `comic *store.Comic`, `manga *resolvedMangaConfig`,
  `mangaAI *store.AISettings`.
- `buildJobRunPlan` rama cómic: si `operation==manga-translate`, cargar
  `GetOwnedComic`, resolver manga+IA, keys `comic:{id}` + `manga:{serverURL}`
  (si hay URL) + `ai:{provider}`. El resto de jobs de cómic queda como hoy.
- `runtime_worker.go` rama `job.ComicID != ""`: añadir
  `case store.MangaJobOperation: return s.processComicMangaJob(runCtx, job, plan)`.
  Ojo: hoy esa rama recibe `plan` — verificar firma al implementar.

### 5.5 API: `internal/api/router_comic_manga.go` (nuevo) + wiring

Registrar `registerV1ComicMangaRoutes` desde `registerV1ComicRoutes`
(`router_comics.go:909`) o desde `router_v1.go` — seguir el patrón de
`registerV1ComicChapterRoutes`. Shapers en `router_responses.go`:
`comicMangaSettingsRecord`, `comicPageRecord` (extender el actual de
`comicPageRecords` con `cleanedUrl, translatedUrl, hasBlocks, blockCount,
mangaStatus, mangaError`), `comicMangaPageRecord` (detalle con `blocks`
parseados). Todo vía `v1Respond/v1RespondList/writeV1Error`, errores de
store con `notFoundOrForbidden`.

| Método | Ruta | Notas |
|---|---|---|
| `GET` | `/api/v1/manga-settings` | Record sin token (solo `tokenConfigured`). |
| `PUT` | `/api/v1/manga-settings` | Normaliza URL/ocr/imgFmt en store. |
| `PUT` | `/api/v1/manga-settings/token` | `{token}` → cifrado. 400 si vacío. |
| `DELETE` | `/api/v1/manga-settings/token` | 204. |
| `POST` | `/api/v1/manga-settings/test` | Backend llama `/health`+`/fonts` (token nunca sale al browser). 502 `processor_unreachable` si falla. Devuelve `{ok, device, providers, fonts, fontsCount}`. |
| `POST` | `/api/v1/comics/{id}/jobs` | **Nuevo create genérico de cómic** (hoy no existe): `{chapterIds, operation, options{provider,model,force}}`. `admitComicJob` (ya existe `acquireComicJobSlot`), 201+`Location`, marca capítulos `processing` vía `UpdateComicChapterStatusFast`, queue-full → `ReconcileMangaChaptersForJob` + 503. Default operation: `manga-translate`. |
| `GET` | `/api/v1/comics/{id}/chapters/{chapterId}/pages/{pageId}/manga` | Detalle: `{originalUrl, cleanedUrl, translatedUrl, blocks, blockCount, mangaStatus, mangaError}`. |
| `GET` | `…/pages/{pageId}/cleaned` · `…/translated` | Binario vía `e.Blob` + `contentTypeForImageExt` (mover helper de Tira `router_pages.go` a `router_helpers.go` si no existe en Yara). |
| `PUT` | `…/pages/{pageId}/translation` | `{blocks}` → valida ownership → `Render` sobre cleaned guardada → guarda blocks + translated. **No** llama `/process` ni LLM. 502 `render_failed`. |
| `GET` | `/api/v1/comics/{id}/chapters/eligible?operation=manga-translate` | En `router_comic_chapters.go`; devuelve summaries elegibles (D2: incluye `done` de descarga, excluye `processing`). |

Adaptar handlers compartidos de jobs (`router_jobs.go`): en `create` de
novela no tocar; en `cancel`/`retry`, si `job.ComicID != ""` y
`operation==manga-translate`, reconciliar con `ReconcileMangaChaptersForJob`
+ `RecalculateComicStats` en vez de `ReconcileProcessingChaptersForJob` +
`RecalculateNovelStats`. Retry no necesita cambio extra: la idempotencia por
página hace que solo se reprocesen `pending/failed`.

### 5.6 Docs API

`docs/api/openapi.yaml` + `docs/api/README.md`: nuevas rutas de la tabla
anterior (paths con `{id}` como el resto de comics en Yara).

## 6. Frontend

Siguiendo el patrón Yara (`frontend/` es consumidor puro; tipos en
`domain/index.ts`, cliente único en `api/client.ts`):

1. **Tipos** (`domain/index.ts`): extender `ComicPage` con
   `cleanedUrl?, translatedUrl?, hasBlocks?, blockCount?, mangaStatus?,
   mangaError?`; nuevos `ComicMangaBlock`, `ComicMangaPageDetail`,
   `MangaVisualSettings`, `MangaTestResult`, `ComicMangaOptions`.
   `ComicChapterStatus` gana `translated` (y `partial` ya existe).
2. **Cliente** (`api/client.ts`): `api.mangaSettings {get, update,
   saveToken, deleteToken, test}`; `api.comics.manga.get/updateTranslation`;
   `api.comics.createJob(comicId, chapterIds, {operation, force?})` →
   `POST /comics/{id}/jobs`. Labels de job: `manga-translate` →
   "Traducir cómic" en `ComicDetailPage`/`OperationsPage`.
3. **Settings global** (`pages/SettingsPage.vue`): nueva card
   `id="settings-manga"` "Procesador visual (manga)" tras "Proveedor de IA":
   URL (mono), token write-only (guardar/eliminar, patrón `ProviderKeyField`),
   botón "Probar conexión" con estado `ok · device · N fuentes`, selects
   OCR/formato, `hdLimit`, fuente y tamaños, colores, switch outline.
   El guardado general de la página incluye el `PUT manga-settings`.
4. **Reader** (`pages/ComicReaderPage.vue:58`): `src = page.translatedUrl || page.url`.
5. **Detalle** (`pages/ComicDetailPage.vue`): acción "Traducir" sobre
   capítulos elegibles (crea job `manga-translate`) y entrada "Editar" por
   capítulo con páginas → ruta del editor. Sin rediseño: botones en las
   acciones de fila existentes.
6. **Editor** (nuevo `pages/ComicMangaEditorPage.vue` + composable
   `composables/useComicMangaPages.ts`, ruta
   `/comics/:comicId/chapters/:chapterId/manga` nombre `comic-manga-editor`
   en `router/index.ts`): port de `MangaEditorPage.vue` de Tira adaptado a
   `AppShell` de Yara (Tira usa `AppLayout` propio). Stage único conmutables
   Original/Limpia/Traducida + overlay SVG de cajas `xyxy` + inspector de
   bloques (OCR readonly, `translation` editable, borrar bloque) + filmstrip
   con punto de estado. Edición solo desktop (≥1024px, `matchMedia`); móvil
   solo lectura. Acciones: "Traducir N pendientes", "Reintentar fallidas",
   "Guardar + re-render" (PUT translation). Polling 5s mientras haya páginas
   `processing` (tope 5 min), como Tira.
7. **Por-cómic (fase 2, opcional)**: tab "Manga" en
   `features/comics/ComicSettingsDialog.vue` con switch "seguir global" y
   overrides visuales guardados en `comics.manga_options`. Tira no lo tiene
   en UI; no bloquear v1 por esto.

Diseño: respetar `DESIGN.md` ("The Quiet Shelf") — el arte manda, chrome
mínimo, color solo semántico (done=success, failed=danger, processing=warn),
targets ≥44px. El editor de Tira ya sigue esa línea; portar estilos, no
inventar otros.

## 7. Fases de implementación (orden y verificación)

1. **Persistencia** — campos §4.1/4.2/4.3/4.4 + `ComicPage` extendido +
   `SaveMangaPageResult` y derivados de status. Sin UI.
   → verify: `go test ./internal/store/...` + migración idempotente en
   install existente (arrancar con `data/` actual no debe fallar).
2. **Cliente externo** — `internal/mangatranslate` + `MangaClientFactory`.
   → verify: `go test ./internal/mangatranslate/...` (mock httptest).
3. **Settings API** — colección + CRUD + test endpoint + card en Settings.
   → verify: test de integración CRUD/token/test; `npm run build`.
4. **Worker + scheduler** — `LoadComicJobChapters`, `runtime_comic_manga.go`,
   plan/clasificación, dispatch, `POST /comics/{id}/jobs`, cancel/retry.
   → verify: `comic_manga_test.go` (abajo) en verde.
5. **API lectura/edición** — `cleaned/translated/manga/translation/eligible`
   + shapers + openapi.
   → verify: tests de integración por ruta (envelope, status, Location).
6. **Frontend mínimo** — tipos/cliente, reader fallback, acciones en
   detalle, editor completo.
   → verify: `npm run build` (vue-tsc) sin errores.
7. **Endurecer** — fallback 524 ya incluido en fase 4; logs `slog` sin
   payloads (nunca loguear b64 ni texto OCR completo), `go vet ./...`.

## 8. Testing

- `internal/mangatranslate/client_test.go` (port literal): mock
  `/process`+`/render`, asserts de payload, header `Bearer`, parse de
  `detail` en 500, URL vacía → error.
- `internal/api/comic_manga_test.go` (adaptación de `manga_test.go` de Tira
  a helpers Yara: `createComic`/`createChapter` de
  `comics_integration_test.go`, `ComicPageUpload`,
  `ReplaceComicChapterPages`, `MangaClientFactory` + `NewAIProvider` mock):
  - settings CRUD + token + test contra procesador mock;
  - job con fallo inyectado en página 2 de 3 → capítulo `partial`,
    2 done/1 failed; retry → `translated` sin reprocesar las done
    (contar llamadas al mock);
  - `PUT translation` solo llama a `/render` (contador), devuelve
    `translatedUrl`;
  - sin `serverUrl` → job `failed` con mensaje accionable;
  - cancelación a mitad → reconciliación a `partial`.
- Store: `ensureField` idempotente + derivado de status + `downloaded_count`
  no baja al traducir (D2).
- Frontend: sin `npm test`; `npm run build` es el typecheck.
- Manual (con procesador real): capítulo de 5–10 págs., `hd_limit`
  1024/768, `webp`, editar 1 bloque y re-render; verificar lector muestra
  traducida y fallback a original en páginas sin traducir.

## 9. Riesgos y límites conocidos

- **Túnel ~100s**: timeout cliente 95s, una request por página, secuencial.
  Ante 524 reintentar con `hd_limit=768`. `webp` recomendado (~mitad de peso).
- **Overhead base64** (+33%) y cap de respuesta 200MiB en el cliente: páginas
  de 25MB caben, pero el procesador es el cuello de botella real.
- **Re-descarga invalida traducción**: `ReplaceComicChapterPages` borra las
  filas (y con ellas cleaned/translated/blocks). Si el capítulo estaba
  `translated`, su status queda mintiendo. *Propuesta*: al reemplazar
  páginas, si el status era `translated|partial`, bajarlo a `done`.
  (Tira no lo hace; decidir en implementación.)
- `/render` omite `translation` <2 chars; sin RTL ni vertical CJK (heredado
  del procesador). Borrar bloque en el editor = falso positivo fuera del
  inpaint (el cleaned ya se generó con él; solo se puede re-renderizar sin
  ese texto, no re-inpintar).
- **Seguridad**: token del procesador cifrado (mismo `Encryptor` que
  providers), nunca en respuestas ni logs. `server_url` es URL de salida
  controlada por el usuario — mismo nivel de confianza que `BaseURL` de
  providers; no SSRF-guard adicional en v1 (decisión consciente, documentar).
- **Concurrencia**: jobs de cómic ya se serializan por `comic:{id}` en el
  scheduler; el nuevo key `manga:{url}` serializa además por procesador
  entre cómics distintos del mismo usuario.

## 10. Fuera de alcance (explícito)

- ONNX/inferencia local en Yara; cambios en `comic-backend`.
- Refine de bloques, segmentación de texto, prompts configurables de manga.
- EPUB/export visual, cache offline de traducidas en el lector.
- Generación automática de glosario para comics (el glosario manual sí está incluido).
- Tools de agente para traducir comics (el chat ya es media-scoped en Yara;
  añadir tool `translate_comic` sería fase posterior sobre esta base).

## 11. Verification gate (antes de escribir código)

- [x] State: `comic_pages` (3 imágenes + blocks) es la verdad por página;
      capítulo deriva status; settings por usuario cifrados.
- [x] Feedback: `manga_error` por página, `errorMessage` de job, logs slog
      por capítulo/página sin PII, progreso en job.
- [x] Blast radius: aditivo (campos nuevos, operación nueva, rutas nuevas);
      único punto delicado: semántica de `partial`/`downloaded_count` (D2) y
      handlers compartidos de jobs (cancel/retry).
- [x] Timing: secuencial por página, idempotencia por `manga_status`,
      reconciliación en cancel/queue-full/retry.
- [x] Patrones: envelope v1, shapers, `notFoundOrForbidden`, scheduler con
      plan resuelto una vez, frontend consumidor puro.
- [x] Confirmar D1–D5 con el usuario antes de la fase 1 (D3 invertida:
      glosario incluido).
