# AGENTS.md

## Design Context

This project uses the `impeccable` skill for frontend work. Before touching UI in `server/frontend`, read:

- `PRODUCT.md` — register (`product`), users, purpose, brand personality, anti-references, design principles.
- `DESIGN.md` — visual system: colors, typography, elevation, components, do's/don'ts (North Star: "The Quiet Shelf").
- `.impeccable/design.json` — machine-readable sidecar (tonal ramps, component snippets) extending DESIGN.md.

## What this is

`translator-server` — single Go binary that embeds PocketBase, ships a Vue frontend inside the binary, and exposes a JSON API for translating literary novels with configurable AI providers. Module path is `translator-server` (Go 1.27.5, PocketBase module `ganigeorgiev.com/pocketbase/pocketbase` v0.43.1).

Layout:

- `cmd/server/main.go` — entrypoint. Wires config → encryptor → PocketBase → `store.Store` → `api.Server` → `http.ListenAndServe`.
- `internal/api/` — HTTP layer. `router.go` mounts public + auth + worker-auth routes; `router_v1.go` mounts the canonical `/api/v1/*`; `v1_envelope.go` defines the v1 envelope/pagination/error helpers; per-domain files (`router_auth.go`, `router_novels.go`, `router_chapters.go`, `router_jobs.go`, `router_epubs.go`, `router_epub_export.go`, `router_import.go`, `router_settings.go`, `router_providers.go`, `router_prompts.go`, `router_glossary.go`, `router_reading_progress.go`, `router_comics.go` + `router_comic_chapters.go` (the `/api/v1/comics/*` tree: CRUD, chapters, pages+image serving, reading progress, URL/ZIP import, check/update/redownload), `runtime_comic.go` (comic download/check jobs), `runtime_agent_comic_tools.go` (chat tools for comics), `router_backup.go`, `router_proxy.go`, `router_worker_auth.go`, `router_responses.go`, `router_helpers.go`). Each `router_*.go` exposes a `registerV1<Thing>Routes` function wired from `registerV1Routes` in `router_v1.go`. `runtime_*.go` contains the in-process job worker and per-job translate/refine/config logic. **Legacy `/api/db/*`, `/api/user/*`, `/api/epubs/*`, `/api/backup/*`, `/api/browser-workers`, `/api/proxy/*`, `/api/defaults`, `/api/translation-jobs/*` were removed in the api-refactor; only `/api/v1/*` remains.**
- `internal/store/` — PocketBase-backed persistence, organized as parallel media trees: novels (`store_novels.go`, `store_chapters.go`, `novel_images`) and comics (`store_comics.go`, `store_comic_chapters.go`, `store_comic_pages.go`, `store_comic_progress.go`; collections `comics`, `comic_chapters`, `comic_pages`, `comic_reading_progress`), sharing `translation_jobs` (a job carries exactly one of `novel`/`comic`). `store.go` defines collection name constants; per-domain files (`store_novels.go`, `store_chapters.go`, `store_jobs.go`, `store_epubs.go`, `store_providers.go`, `store_settings.go`, `store_auth.go`, `store_helpers.go`, `store_mapping.go`, `store_schema.go`, `store_db_migrations.go`). All collections are created/seeded by `Store.EnsureSchema()`.
- `internal/comicdownloader/` — page-image downloader for comic chapters: Referer rotation (hint origin → image origin, or a parser `#tira-referer=` directive), magic-byte validation, 25MB cap, 4-attempt retry with backoff, and AES-CTR decryption via `#tira-enc=` URL-fragment directives for encrypted image CDNs. The api layer wraps it with a lazy browser-worker fallback (`internal/api/proxy_http_client.go`, `fetch_image` relay).
- `internal/ai/` — `Provider` interface plus a single `OpenAIProvider` implementation backed by `github.com/zendev-sh/goai`. The provider catalog lives in `registry.go` (currently: `venice`, `openrouter`, `opencode-go`, `inferx`, `liquid`, `unsloth`, `chutes` — mirrors the Pixeo assistant catalog's model lists).
- `internal/secure/encryption.go` — AES-GCM encryptor for provider API keys. Key comes from `APP_ENCRYPTION_KEY` (base64 or hex, must decode to 32 bytes) or is auto-generated to `<data-dir>/app.key`.
- `internal/epubimport/` — pure parser with no HTTP or store dependencies.
- `internal/parserhost/` — the embedded goja engine that runs site parsers for BOTH media trees: a script declares `media: 'novel'` (default) | `'comic'`; novel scripts return `chapter → {title, contentHtml}`, comic scripts `chapter → {title, pages[]}` (absolute image URLs, ≤500), validated per media. The engine is otherwise media-agnostic. `contract.go` holds the canonical script contract and the `ScriptError` taxonomy (the source of truth for both); `engine.go` compiles scripts (`LoadFile`/`LoadDir`), runs `probe`/`toc`/`chapter`/`chapterKey` in a throwaway VM per invocation, and applies the per-invocation limits (30s / 200 fetches / 5 MiB). `bindings.go` exposes `ctx.get/css/css1/resolveUrl/fail/log` to scripts. The engine never issues HTTP itself — it calls back into the `Fetcher` the host supplies.
- `parsers/` — the tracked site parsers, one CommonJS `.js` file per site (`parsers/<site>.js`), novels and comics together — comic scripts declare `media: 'comic'`. Site-specific scraping lives here, not in Go — the one exception is `internal/api/parser_cgfont.go`, the hybrid host-side helper for work goja cannot express (e.g. decoding chrysanthemumgarden's obfuscation fonts); see "Hybrid parsers" in `docs/parsers.md`. This directory is the development home; the **runtime** directory defaults to `<data-dir>/parsers` and is overridden with `-parsers-dir` / `PARSERS_DIR`. See `docs/parsers.md` for the contract. Loading is deliberately uncached — the directory is re-read per job — so editing a script takes effect on the next download or check with no restart.
- `frontend/` — Vue 3 + Vite + **Naive UI** SPA (the shell is a persistent sidebar + mobile bottom tabs; see `frontend/src/components/AppShell.vue`). Vite dev port is fixed at 5175 and proxies `/api` and `/ai` to the Go backend on `127.0.0.1:5176`.
- `frontend_embed.go` — `package translatorserver`, `//go:embed all:frontend/dist`. The Go import alias `translatorserver "translator-server"` (note: matches the module name, NOT the kebab-case path) is what makes the embed reachable from `internal/api`.
- `extensions/browser-worker-chrome/` — Chrome extension (Manifest V3) that proxies HTTP requests through a real browser to bypass Cloudflare. Requires user authentication via `/api/worker-auth/`.
- `extensions/browser-worker-firefox/` — Firefox extension (Manifest V3), same functionality as the Chrome version.
- `extensions/browser-worker-chrome-debug/` — Chrome extension (debug, no auth required). Uses a standalone debug proxy server (port 5177). For development/testing with Cloudflare-protected sites. Install as unpacked extension in Chrome developer mode.
- `extensions/browser-worker-firefox-debug/` — Firefox extension (debug, no auth required). Same functionality as the Chrome debug version.
- `cmd/debug-proxy/` — Standalone micro-server for debug browser worker. Listens on `:5177`, accepts WebSocket connections without auth, and exposes `POST /api/proxy/fetch` to relay requests through the connected extension. Used for parser development against Cloudflare-protected sites.
- `docs/` — historical planning notes (`pocketbase-multiuser-plan.md`, `go-backend-refactor-plan.md`) and API documentation (`docs/api/README.md` + `docs/api/openapi.yaml` for the canonical `/api/v1/*` surface). Treat the planning notes as context, not current truth.
- `test/` — gitignored fixtures (EPUBs, chapter text) used by some manual tests. Not used by `go test`.
- `data/` — runtime PocketBase SQLite + uploaded files. Gitignored.

## Build & run

All commands are run from the repo root unless noted.

- `make build` — builds the frontend (`bun install --frozen-lockfile && bun run build`) then compiles `bin/translator-server-linux-amd64-<VERSION>` (e.g. `bin/translator-server-linux-amd64-dev` with the default `VERSION=dev`) with `CGO_ENABLED=0` and `-trimpath -ldflags="-s -w"`. The build is CGO-disabled on purpose so it can be cross-compiled. **Run that versioned binary** (check `ls -l bin/` for the exact name) — a stale `bin/translator-server` from an older layout will silently run old code.
- `make android` — same, with `GOOS=android GOARCH=arm64`, output `bin/translator-server-android-arm64`. For Termux; pair with `--data-dir $HOME/data` and a high port (e.g. 5176).
- `make compress` — wraps the built binary with UPX (must be installed).
- `make dev` — prints the two-terminal instructions; does not start anything.
- Run the server: `./bin/translator-server` (defaults: `:5176`, `./data` next to binary) or `go run ./cmd/server --addr :5176 --data-dir ./data`.
- Dev loop — terminal 1 `cd frontend && bun run dev` (port 5175, proxies `/api` and `/ai` to `127.0.0.1:5176`); terminal 2 `go run ./cmd/server --addr :5176 --data-dir ./data`.
- If you change the frontend, re-run `make build` (or `bun run build` in `frontend/`) so `frontend/dist/` reflects your changes. `frontend_embed.go` embeds that directory; stale builds silently serve the old SPA.

## Debug proxy for Cloudflare-protected sites

When adding or debugging parsers for sites protected by Cloudflare, use the debug proxy workflow. This lets the agent fetch real HTML through the user's browser without needing auth tokens.

### When to use

- **Adding a new site** that is behind Cloudflare (detectable by "Just a moment", "Checking your browser", Turnstile challenges, etc.)
- **Debugging a parser** that fails with HTTP errors on Cloudflare-protected sites
- The user explicitly mentions a site is behind Cloudflare

### Workflow

1. **Start the debug proxy** (agent runs this):
   ```bash
   go run ./cmd/debug-proxy &
   ```
   Output shows: `Debug proxy listening on :5177`

2. **User opens Chrome or Firefox** with the `browser-worker-debug` extension installed (use `browser-worker-chrome-debug` for Chrome, `browser-worker-firefox-debug` for Firefox). The extension auto-connects to `ws://localhost:5177/ws/browser-worker-debug`. Verify connection:
   ```bash
   curl -s http://localhost:5177/api/workers
   ```

3. **Fetch pages** through the proxy:
   ```bash
   curl -s -X POST http://localhost:5177/api/proxy/fetch \
     -H "Content-Type: application/json" \
     -d '{"url": "https://example.com/novel/", "timeout": 120}'
   ```
   Returns: `{ "status": "ok", "data": { "html": "...", "title": "...", "url": "..." } }`

4. **If Cloudflare challenge appears**, the extension opens a background tab. The user solves the challenge once. Subsequent fetches to the same origin use cached cookies automatically.

5. **When done, kill the proxy** — see [Always clean up the debug proxy](#always-clean-up-the-debug-proxy) below. This is mandatory, not optional.

### Always clean up the debug proxy

The debug proxy is a **long-lived background process**. The agent must not leave it running once the task is finished — a leftover process holds port 5177, survives between sessions, and silently breaks the next task's startup (the new proxy fails to bind and the agent debugs the wrong failure).

- **Shutdown is part of the task, not an optional extra.** If you started the proxy, you own killing it. Do it in the same turn you finish the work — do not leave it for the user, and do not wait to be asked.
- Kill it even when the task ended early, failed, or was abandoned partway.
- Kill it before handing back any final summary. If it is still running when you report completion, the task is not complete.

```bash
pkill -9 -f "debug-prox[y]"
```

> **Gotcha — the bracket is required.** `pkill -9 -f debug-proxy` matches *its own shell*, because `-f` matches the full command line and the invoking shell's command line literally contains the string `debug-proxy`. The shell kills itself mid-command, the command aborts with a confusing non-zero exit, and the proxy is never verified dead. Writing the pattern as `debug-prox[y]` still matches the real process but not the literal string in the pkill invocation. Same trap applies to any self-matching `pkill`/`ps`/`grep` pattern used for cleanup.

Verify it is actually gone before reporting done — a process that is still holding the port is a ghost process:

```bash
pkill -9 -f "debug-prox[y]"; sleep 1
ps aux | grep "debug-prox[y]" || echo "none running: OK"
(ss -ltn 2>/dev/null || netstat -ltn 2>/dev/null) | grep 5177 || echo "port free: OK"
```

Both checks must print the `OK` line. Note that the `ps aux | grep` in the same command as the `pkill` will happily match itself, so keep the bracket trick there too.

The main server (`:5176`) and the Vite dev server (`:5175`) are the user's responsibility — leave those alone.

### Key details

- Debug proxy runs on port **5177** (separate from the main server on 5176)
- The debug extensions use separate storage (`yara_browser_worker_debug` for Chrome, `yara_browser_worker_firefox_debug` for Firefox) — no conflict with the production extensions or between browsers
- The proxy accepts connections without auth — it's a standalone dev tool
- After debugging, the user does `make build` and tests with the production extension (which requires auth)

### If no parser exists yet

1. Fetch the novel info page via proxy to get the HTML structure
2. Inspect the HTML to understand the site's layout (chapter list, pagination, etc.)
3. Write `parsers/<site>.js` following the contract in `docs/parsers.md`
4. Syntax-check it: `node --check parsers/<site>.js`
5. Validate it against the live site: `./bin/translator-server -check-parser parsers/<site>.js -check-url <novel-url>`
6. Copy it into the runtime parsers directory (`<data-dir>/parsers`, or use `-parsers-dir parsers/`)

### If a parser already exists but fails

1. Fetch the page via proxy to see what the real HTML looks like
2. Compare with what the parser expects
3. Fix the parser's selectors/regex in `parsers/<site>.js`
4. Test again with `-check-parser`

## Release preparation

The project follows Semantic Versioning (SemVer). Current development stage: **0.x**.

### Version bump policy

- **PATCH** — bug fixes, performance improvements, internal refactoring, dependency updates, documentation-only releases.
- **MINOR** — new user-facing features, new scrapers, new AI providers, new import/export capabilities, significant UI/UX improvements. Before 1.0.0, breaking changes may also be released as MINOR.
- **MAJOR** — breaking changes, incompatible project format, configuration format changes, public API incompatibilities. Not applicable until 1.0.0+.

When uncertain whether a release should be PATCH or MINOR, ask instead of assuming.

### Definition

"Prepare a release" means:
- determine the next version
- review commits since the previous release
- update `CHANGELOG.md` (prepend a `## [vX.Y.Z] - YYYY-MM-DD` entry and add the compare link at the bottom; this is what keeps the in-repo changelog from lagging behind the tags)
- commit the version bump (if the project has a version reference)
- create the release tag

It does **not** mean:
- pushing commits or tags
- creating the GitHub Release
- merging branches

Those actions require explicit user confirmation.

## Releases & tagging

- Tags must use the `v` prefix (e.g. `v0.1.0`, `v1.2.3`) to trigger the CI release workflow in `.github/workflows/build.yml`.
- The workflow pattern is `v*` — tags like `0.1.0` (without `v`) will **not** trigger the build/release pipeline.
- The workflow builds binaries for linux-amd64, linux-arm64, linux-armv7, android-arm64, and android-armv7, then creates a GitHub Release with all artifacts attached.
- The version number must already have been updated before creating the tag.
- Use annotated tags only: `git tag -a vX.Y.Z -m "Release vX.Y.Z"`. Never create lightweight tags.

### Release workflow (ask the agent)

When asked "create release vX.Y.Z", the agent should:

1. **Determine version** — Run `git tag -l 'v*' --sort=-v:refname | head -1` to find the current version. Use the version provided by the user (e.g. `v0.2.0`).
2. **Review changes** — Run `git log --oneline vPREV..HEAD` and `git diff --stat vPREV..HEAD` to understand what changed.
3. **Update `CHANGELOG.md`** — Prepend a `## [vX.Y.Z] - YYYY-MM-DD` entry (sections in order: ⚠️ Breaking changes, What's new, Fixes, Housekeeping; no empty sections) and add the `vPREV...vX.Y.Z` compare link at the bottom. The GitHub Release notes reuse this entry, so write it user-focused and in English.
4. **Stage & commit** — `git add -A` then `git commit -m "chore: prepare release vX.Y.Z"` (this commit carries the `CHANGELOG.md` update).
5. **Tag** — `git tag -a vX.Y.Z -m "Release vX.Y.Z"` (annotated tag only, never lightweight).
6. **Push** — `git push origin main --tags`.
7. **Generate changelog** — Reuse the `CHANGELOG.md` entry written in step 3 for the GitHub Release notes. See `## Changelog` below.
8. **Create GitHub Release** — `gh release create vX.Y.Z --title "vX.Y.Z" --notes "<changelog>"`. Pushing the `v*` tag alone is NOT sufficient — the agent must always create the GitHub Release via `gh` so the notes are published and visible.

## Changelog

Release notes should use the following sections when applicable, in this order:

- **⚠️ Breaking changes** (prefixed with ⚠️) — any migration steps or config changes required.
- **## What's new** — user-facing features and improvements.
- **## Fixes** — bug fixes.
- **## Housekeeping** — internal refactoring, dependency updates, docs removal, CI changes.

Do not create empty sections. Keep entries concise and user-focused. Group related changes into a single bullet when appropriate. Avoid implementation details unless they affect users.

Every item must correspond to an actual code change — do not invent release notes.

When generating the changelog, run `git log --oneline vPREV..HEAD` and `git diff vPREV..HEAD --stat` against the previous tag. Reference the previous tag URL at the bottom (e.g. `https://github.com/mfloresz/yara/releases/tag/vPREV`).

**The changelog must always be written in English**, even if the user gave instructions in another language. The GitHub Release is public and English is the project's canonical language for release notes.

## Tests & verification

- Backend: `go test ./...`. Integration tests live next to handlers (`internal/api/router_integration_test.go`, `import_url_test.go`, `runtime_config_test.go`, `refine_test.go`, `segmentation_test.go`, `cleaner_test.go`) and `internal/store/store_test.go`. They boot a real PocketBase against `t.TempDir()` via the shared `newAPITestEnv` helper — there is no in-memory mock.
- Frontend: `bun run build` (which runs `vue-tsc -b && vite build`) is the typecheck. There is no separate test script. Bun is the package manager (`bun.lock`, `bun install --frozen-lockfile`); Node must still be on PATH as the runtime for the `vue-tsc`/`vite` binaries (node shebang — they fail under the Bun runtime, e.g. `bun run --bun build` breaks `.vue` module resolution).
- Parser scripts under `parsers/` have no Go test counterpart. Exercise them with `./bin/translator-server -check-parser parsers/<site>.js -check-url <novel-url>`, which runs probe/toc/chapter and prints the snapshot as JSON. `internal/api` covers the engine wiring with testdata scripts in `internal/api/testdata/parsers/`.
- No linter is configured in the repo. `go vet ./...` is the minimum sanity check used by the planning docs.
- The planning docs (`docs/pocketbase-multiuser-plan.md`, `docs/go-backend-refactor-plan.md`) mention `rtk err go build ./cmd/server` / `rtk test go test ./...` as their validation steps — `rtk` is a third-party CLI wrapper for ripgrep-style output. Plain `go build ./cmd/server` and `go test ./...` work too.

## Operational gotchas

- PocketBase is in-process. There is no external PB process and no separate admin port. The HTTP server serves `/healthz`, `/ws/browser-worker` (unauthenticated WS), `/api/v1/*`, plus the SPA fallback. PocketBase's own native API (`/api/collections/*` — auth family **and** record CRUD — plus `/api/files/*`) is answered **404** wholesale: the auth family by `blockNativePocketBaseAuth` and the record/file surface by `blockNativeRecordAPI`, both hooks in `registerRoutes` (`internal/api/router.go`). Nothing in the SPA or the browser workers calls those paths — do not reintroduce reliance on them or on the per-collection rules; `/api/v1/*` is the only API surface, and since a superuser token is unobtainable over HTTP that is the real guard for PB's superuser-only management routes (`/api/settings`, `/api/backups`, `/api/logs`, `/api/crons`, collection management) — behind cloudflared the loopback `SuperuserIPs` whitelist is satisfied by every request and must not be relied on alone. The PB superuser dashboard path `/_/` is answered **404** by a router middleware and superuser API access is IP-restricted to loopback at startup (see `cmd/server/main.go`) — do not remove these guards; they are what makes internet exposure safe (see `docs/exposure.md`).
- Users have a `role` field (`admin` | `user`). The first registrant on a fresh install is promoted to admin (under `bootstrapMu`) **but must present the setup token** (`setupToken` body field, constant-time compared against `BootstrapSecret`): on a zero-user install `main.go` resolves it from `-bootstrap-secret`/`BOOTSTRAP_SECRET`, then `<data-dir>/setup.key`, else generates it, persists it (0600) and logs it once; the handler deletes the file when bootstrap completes. Afterwards registration requires an invitation, and the token branch is unreachable. Pre-existing installs bootstrap an admin with `./translator-server -promote-admin <email>`.
- Login failures are capped per account as well as per IP: `loginFailures` (`loginFailureLimiter` in `internal/api/ratelimit.go`) counts failed logins per normalized email (10 per 15 min → 429 + `Retry-After: 900`, reset on success), closing the multi-IP brute-force gap the IP-keyed limiters cannot see. `AuthenticateUser` also burns a dummy bcrypt comparison on unknown emails so both login failure paths cost the same (~no timing oracle for account enumeration).
- Registration is invitation-only: the `invitations` collection stores only the SHA-256 hash of the token (crypto/rand 32 bytes, 7-day expiry, single use; redemption is serialized under `invitationMu`). Admin routes live in `internal/api/router_admin.go` under `/api/v1/admin/*` guarded by `requireAdmin()`; public invitation endpoints in `internal/api/router_invitations.go`.
- Shared provider keys: `shared_provider_keys` collection + `internal/store/store_shared_providers.go`. Resolution order in `ResolveProviderAISettings`: user's own key > admin shared key (when the provider is marked `shared`) > none. The plaintext key never appears in any response.
- Prompt precedence: embedded default < admin global override (`prompt_overrides` collection) < user setting (`user_prompt_settings`) < per-novel prompt. `DELETE /api/v1/prompts/{key}` resets the user's override.
- Rate limiting: `internal/api/ratelimit.go` (in-memory token bucket, no deps). register/login 5/min/IP, invitation validate/accept 10/min/IP (429 + `Retry-After: 60`), plus a global backstop of 600 req/min/IP on **every** route (`globalLimiter`, bound in `registerRoutes`). The auth endpoints also cap bodies at 16 KB. Security headers (CSP, HSTS, etc.) are set in `registerRoutes` in `internal/api/router.go`.
- Every `/api/v1/*` response carries `X-API-Version: v1` (see `## API versioning & conventions`).
- The embedded `frontend/dist` is only used when `STATIC_DIR` env / `--static-dir` is empty. Set `STATIC_DIR` in dev only if you want the Go binary to serve files from disk instead of the embed; the normal Vite dev workflow does not need it.
- API keys for AI providers are stored encrypted with AES-GCM. The encryptor prefers `APP_ENCRYPTION_KEY` (base64 or hex, exactly 32 bytes decoded). If unset, it generates a random key at `<data-dir>/app.key` on first start. To rotate, set the env var; existing data encrypted with a previous key will be unreadable.
- API keys are write-only: the UI sends them to `PUT /api/v1/providers/{key}/key`; `GET /api/v1/providers` returns an `apiKeyConfigured` flag and never the secret. Tests assert on that flag, not the value.
- The server refuses to start if it detects a legacy novel schema. If you see `legacy novel schema/data detected; run ./translator-server --migrate-db before starting the server`, run the binary once with `--migrate-db`, then restart normally.
- `EnsureSchema()` no longer backfills chapter char counts or novel stats on boot. Those are kept current per-operation via `RecalculateNovelStats`, called after translate/refine/download jobs, chapter upsert/delete/bulk-delete, import, and copy (see `internal/store/store_chapters.go`, `internal/api/runtime_worker.go`). Don't reintroduce a boot-time full-table backfill; it made startup time scale with total library size instead of with what changed.
- `--data-dir` is resolved to an absolute path at startup. Pass an absolute path (or one relative to the binary's CWD) — the binary does not chdir.
- The job worker (`internal/api/runtime_worker.go`) is in-process with two buffered queues (`downloadQueue` cap 128, `translateQueue` cap 128) and one goroutine each. `AISettings.Concurrency` (per-provider, `1..10`, default `1`) **is wired** into translate/refine jobs via `errgroup.SetLimit`: `1` = secuencial (default, requiere opt-in), `>1` = jobs paralelos por capítulo (clamp a `min(concurrency, len(chapters))`). Cuando `includePreviousTitleHints=true` se desactiva automáticamente en modo concurrente (requiere orden secuencial) y se loggea `WARN`.
- The downloader supports throttling via `DOWNLOAD_MIN_DELAY_MS` / `DOWNLOAD_MAX_DELAY_MS` env vars (random delay between **chapter downloads** to the same site). The wait is applied by the download job's chapter loop and by batch-check's per-novel loop, tracked per URL host in the shared throttle (`internal/api/parser_fetcher.go`), so different sites never block each other; the first chapter of a job is not delayed. It is deliberately **not** applied inside `parserFetcher.Fetch`: a `toc`'s catalog pages are fetched back to back, because pacing them made every update check 15-20s slower and left a paginating catalog unable to finish inside the `toc` timeout. Every fetch still stamps the host's last-request time (`markFetched`) so a later wait measures its gap from a real request, not a zero value. Bounds are read once at boot into the shared throttle (never mutated per request — that was a data race). They are not exposed as flags.
- A `parser_timeout` (wall clock, fetch budget or body limit) is **not** treated as a possible stale parser: it skips the auto-update retry, which would spend a manifest refetch, a script download and a second full run to reach the same error (see `isParserTimeout` in `internal/api/parser_engine.go`).
- Parser auto-update: before a script executes (TOC fetch, chapter download, download job), the installed copy's sha256 is checked against the release manifest (`parsers/index.json`, served from this repo via GitHub raw) and a different version is downloaded, validated and atomically swapped in (see `internal/api/parser_update.go`). Updates are scoped per host: only the selected script is ever updated, and a runtime script failure retries once against the published version before reporting the error. When nothing claims the URL, only manifest scripts missing locally are downloaded once and selection retried, so a fresh install bootstraps its catalog from the manifest on first use. Read-only lookups (`canUpdate`, `requiresBrowser`) never download (and cache probe outcomes per host: 5 min positive / 1 min negative), `-check-parser` never auto-updates, and any failure (unreachable/unsigned manifest, digest mismatch, invalid script) logs a WARN and execution proceeds with the installed copy. The manifest fetch runs outside the cache lock with in-flight coalescing; a script failure with no update available invalidates the cache so the next attempt re-checks immediately. The manifest is ed25519-signed (`signature` field; key embedded as `defaultParsersManifestPubkey`, overridable via `PARSERS_MANIFEST_PUBKEY`); unsigned/badly signed manifests are refused like unreachable ones. Direct script fetches are SSRF-guarded to public IPs (bypass with `PARSERS_ALLOW_PRIVATE_NETS=1` for local dev/tests only). **Regenerate AND sign the manifest after editing any tracked parser:** `make parsers-manifest` (tools: `tools/gen-parser-manifest` + `tools/sign-parsers-manifest`, key in `.parsers-signing.key` / `PARSERS_SIGNING_KEY`). Hand-edited scripts in the runtime directory get overwritten by updates; set `PARSERS_AUTO_UPDATE=0` while editing them locally.

## Code conventions worth knowing

- HTTP handlers live in `internal/api` and follow one-file-per-resource. Add a new resource by creating `router_<thing>.go` with a `registerV1<Thing>Routes(api, s)` function wired from `registerV1Routes` in `router_v1.go`. Public (unauthenticated) routes go via `registerAuthRoutes` or `registerV1AuthRoutes`. See `## API versioning & conventions`.
- Store layer returns `store.ErrNotFound` / `store.ErrForbidden` for permission/missing cases. Map them in handlers with `notFoundOrForbidden(e, err)` (in `router_helpers.go`) — don't inline the switch.
- Response shaping is bespoke: handlers return `map[string]any` or call small `*Record(...)` helpers (e.g. `novelRecord`, `jobRecord`, `epubRecord`, `parseJSONFields`) instead of serializing structs directly. The frontend expects this exact shape. Tests in `router_integration_test.go` assert on field names, so changing them is a breaking change. All shapers live in `internal/api/router_responses.go`. v1 envelope wrapping helpers (`v1Respond`, `v1RespondList`, `writeV1Error`) live in `internal/api/v1_envelope.go`. Example pattern:

  ```go
  // router_responses.go — every entity has its own shaper
  func epubRecord(e store.Epub) map[string]any {
      return map[string]any{
          "id": e.ID, "novelId": e.NovelID, "fileKind": e.FileKind,
          "label": e.Label, "fileName": e.FileName, "url": e.URL,
          "createdAt": e.CreatedAt, "updatedAt": e.UpdatedAt,
      }
  }

  // handler — never serialize store structs directly
  v1.GET("/epubs/{id}", func(e *core.RequestEvent) error {
      epub, err := s.Store.GetEpubAccessible(e.Auth.Id, e.Request.PathValue("id"))
      if err != nil {
          return notFoundOrForbidden(e, err)
      }
      return e.JSON(http.StatusOK, epubRecord(epub))
  })
  ```

  Key rules: (a) store layer stores JSON as strings; shapers call `json.Unmarshal` to return parsed objects to the frontend (`parseJSONFields`). (b) v1 endpoints return `{data, meta, links}` (envelope). (c) composite responses combine multiple shapers in one map (e.g. `{"novel": parseJSONFields(...), "epub": epubRecord(...), "chaptersImported": n}`). (d) v1 handlers must always go through `v1Respond` / `v1RespondList` — never `e.JSON` on a `/api/v1/*` route.
- All PocketBase collections are defined in code (see `store_schema.go`) and seeded in `EnsureSchema`. There are no JSON migration files. If you add a field, add it to the relevant `ensure*Collection` and use `ensureField` for idempotent migration.
- The `translatorserver` import alias in `internal/api/router.go` and `static.go` is the **module-name alias** for the `translator-server` module — its only job is to expose the `FrontendFS` embed declared in `frontend_embed.go`. The package name on that file is `translatorserver` (single word), which is why the alias matches.
- Frontend uses `vue-router` and the `appServicesKey` provide/inject pattern (`frontend/src/app/services.ts`) for cross-page state. New composables live in `frontend/src/composables/`; new pages in `frontend/src/pages/`. The dev proxy in `frontend/vite.config.ts` proxies `/api` and `/ai` to the Go backend — both are required because some routes are mounted at the root level by PocketBase.
- Don't add `//nolint`, doc-comments explaining obvious code, or new top-level `cmd/...` binaries without checking with the user — the project ships a single binary and the planning docs flag god-object growth as the main risk.

## Database migrations

When a new feature breaks backward compatibility with existing data (schema changes, data backfills, field renames, etc.), use a **manual migration flag** instead of adding auto-migration logic to `EnsureSchema()`.

### When to create a migration flag

- New required fields that need default values for existing records
- Data transformations (e.g., splitting fields, restructuring JSON)
- Renaming/removing collections or fields
- Any change that would break the server if old data is present

### Implementation pattern

1. **Add flag** to `internal/config/config.go`:
   ```go
   MigrateX bool
   // ...
   flag.BoolVar(&cfg.MigrateX, "migrate-x", false, "description of what this migration does")
   ```

2. **Create migration function** in `internal/store/store_db_migrations.go`:
   ```go
   func (s *Store) RunXMigration() error {
       // migration logic
   }
   ```

3. **Handle flag in main.go** (after `EnsureSchema`, before server start):
   ```go
   if *migrateX {
       slog.Info("running X migration")
       if err := st.RunXMigration(); err != nil {
           slog.Error("X migration failed", "error", err)
           os.Exit(1)
       }
       slog.Info("X migration finished, exiting")
       os.Exit(0)
   }
   ```

4. **Document in changelog** under "⚠️ Breaking changes":
   ```
   - Run `./bin/translator-server --migrate-x` before starting the server
   ```

### User workflow

```bash
# Stop old server, start new version with migration flag
./bin/translator-server --migrate-x
# Output: "X migration finished, exiting"

# Start server normally
./bin/translator-server
```

This keeps migration code isolated, avoids boot-time overhead for non-migration runs, and gives users explicit control over when data transformations happen.

## Frontend is a pure consumer

All logic lives in the Go backend. The frontend (`frontend/`) is a thin Vue SPA that only renders state and fires HTTP requests — it does not run jobs, parse EPUBs, call AI providers, or own any business rules. Anything that feels like "real work" (translation, refinement, cleaning, scoring, scheduling, downloading) belongs in `internal/api` / `internal/store` / `internal/ai` / `internal/epubimport`, or in a `parsers/*.js` script when it is site-specific. When extending a feature, push the logic into a new backend handler/store method and have the frontend call it; do not duplicate the logic in TypeScript.

## API versioning & conventions

The HTTP API has one surface: **canonical `/api/v1/*`** (REST-shaped, envelope-wrapped, semantically correct status codes). Every `/api/v1/*` response carries `X-API-Version: v1`. There are no legacy aliases.

- New clients and server work go in the v1 surface. The small set of unauthenticated public routes (`/api/auth/*`, `/api/worker-auth/*`, `/healthz`, `/ws/browser-worker`) is mounted outside `/api/v1/` because they are the OAuth/login entry points and the WebSocket endpoint.
- Machine-readable spec: `docs/api/openapi.yaml` (OpenAPI 3.1). Human overview: `docs/api/README.md`.

### Envelope shapes

v1 always uses one of these shapes.

**Single resource** — wrapped in `{data: ...}`:

```json
{ "data": { "id": "...", "sourceTitle": "..." } }
```

**Collection** — wrapped in `{data, meta, links}`:

```json
{
  "data": [ { "id": "...", "title": "..." } ],
  "meta": { "total": 3, "page": 1, "per_page": 50, "limit": 50, "offset": 0, "has_more": true },
  "links": { "self": "/api/v1/novels?page=1&per_page=50", "next": "/api/v1/novels?page=2&per_page=50" }
}
```

**Error** — content type `application/problem+json`, body `{error: {code, message, details?}}`:

```json
{ "error": { "code": "validation_failed", "message": "sourceTitle is required" } }
```

v1 handlers use `v1Respond` / `v1RespondList` from `internal/api/v1_envelope.go` instead of `e.JSON` because PocketBase's `e.JSON` runs the `?fields=` picker against the top-level object, which would strip `data`/`meta`/`links` and emit `{}`. The custom helper writes directly to `e.Response`.

### Pagination

- **Canonical**: `?page=1&per_page=50`. Default `page=1`, `per_page=50`, max `per_page=200`.
- **Compat**: `?limit=50&offset=0` is accepted and produces the same result. When both forms are sent, the canonical form wins.
- **Reserved for future use**: `?cursor=...` is parsed but currently treated as a `limit` token (store layer still uses limit/offset under the hood).
- Responses expose `meta.total`, `meta.page`, `meta.per_page`, `meta.limit`, `meta.offset`, `meta.has_more`, `meta.next_page` and `links.self/next/prev/first/last`. List endpoints (e.g. `GET /api/v1/novels`, `GET /api/v1/novels/{id}/chapter-summaries`) populate all of these. Compound-action endpoints (e.g. `GET /api/v1/jobs/active`) only set `meta.total` / `meta.has_more` because the result is not page-shaped.

### Sparse fieldsets

- **Canonical**: `?fields=id,sourceTitle,status,chapterCount` — comma-separated list of allowed field names. Returns only those keys per item.
- **Compat**: `?select=...` is accepted as an alias for `?fields=`.
- **Heavy fields excluded by default** in sparse mode: `coverPath`, `glossary`, `tags`, `aiOptions`, `translationOptions`, `cleanupRules`, `sourceDescription`, `targetDescription`, `notes`. They are still returned by `GET /api/v1/novels/{id}` and `POST /api/v1/novels` (full record). Use `?fields=` on the list endpoint to skip them and shrink payloads when rendering the library grid.
- Example: `GET /api/v1/novels?fields=id,sourceTitle,status,chapterCount` (lightweight) vs. `GET /api/v1/novels/{id}` (full record).
- Two derived fields are computed on demand and are only emitted when explicitly requested: `canUpdate` (whether the URL is in the parser catalog) and `requiresBrowser` (whether the URL needs the browser-worker extension).

### Status codes

| Code | Meaning | Examples |
|---|---|---|
| 200 | OK | reads, updates |
| 201 | Created (+ `Location: <v1 resource URL>` header) | `POST /api/v1/novels`, `POST /api/v1/novels/{id}/chapters`, `POST /api/v1/novels/{id}/epubs`, `POST /api/v1/novels/{id}/clone`, `POST /api/v1/jobs` |
| 202 | Accepted — async work started, no final result | `POST /api/v1/novels/{id}/update-from-url`, `POST /api/v1/novels/{id}/redownload-from-url`, `POST /api/v1/novels/batch-translate`, `POST /api/v1/novels/batch-check`, `POST /api/v1/novels/{id}/glossary/generate` |
| 204 | No Content — delete succeeded | `DELETE /api/v1/novels/{id}`, `DELETE /api/v1/novels/{id}/chapters/{chapterId}`, `DELETE /api/v1/providers/{providerKey}/key`, `POST /api/v1/auth/logout` |
| 400 | Bad request (malformed body, missing required field) | `POST /api/v1/auth/login` with empty body |
| 401 | Unauthorized | missing/expired token |
| 403 | Forbidden | accessing another user's novel |
| 404 | Not found | unknown resource id |
| 409 | Conflict | `POST /api/v1/jobs/{jobId}/retry` when the job is already active |
| 422 | Validation failure | body fails domain validation (currently mapped to 400; treat 422 as the future target) |
| 429 | Rate limit (reserved) | (not used yet; legacy queue-full uses 503 — see below) |
| 500 | Internal error | store/parser failure |
| 503 | Service Unavailable | `downloadQueue` or `translateQueue` full — returns message `jobQueueFullMessage` and `Retry-After: 30`. Spec-correct status would be 429; legacy path also uses 503 for backward compat, v1 keeps parity for now. |

### Chapters: summaries vs full

- `GET /api/v1/novels/{id}/chapters` returns **summaries by default** (no `originalContent` / `translatedContent` / `refinedContent` — see `chapterSummaryRecord` in `router_responses.go`). The list is not paginated (returns all summaries in one envelope).
- `GET /api/v1/novels/{id}/chapters?includeContent=true` returns the **full** chapter record (with `originalContent`, etc.).
- `GET /api/v1/novels/{id}/chapter-summaries` is the lightweight paginated variant (`?page&per_page` returns a small `data` array with `meta.total` / `links.next`).
- `GET /api/v1/novels/{id}/chapters/eligible?operation=translate|refine` returns the summaries eligible for that operation.
- `GET /api/v1/novels/{id}/chapter-stats` returns aggregate character counts (see `chapterStatsRecord`).

### Frontend expectations

- `frontend/src/api/client.ts` is the single API client. All endpoints are under `/api/v1`. Keep response keys stable: tests in `router_integration_test.go` and `v1_envelope_test.go` lock the v1 shape.
- The agent chat is media-scoped: the request's `media` field (`novels` default | `comics` | `both`) selects the toolset the model sees (see `agentTools(userID, media)` in `runtime_agent.go`), keeping the system prompt lean; the ChatPage selector persists the choice.
- `frontend/src/app/services.ts` exposes `useAppServices()` (provide/inject) with `api`, `auth`, `defaults`, `providers`, etc. New composables in `frontend/src/composables/` and new pages in `frontend/src/pages/` are the only places allowed to call `api.*`.
- The dev proxy in `frontend/vite.config.ts` forwards `/api` and `/ai` to `127.0.0.1:5176` (Go backend). Both prefixes are required because some routes are mounted at the root level by PocketBase.

### Adding a new endpoint — checklist

1. Add a `registerV1<Resource>Routes` function (canonical, under `/api/v1`).
2. In the v1 handler, route through `v1Respond` / `v1RespondList`. For async creates, set `e.Response.Header().Set("Location", ...)` before responding with 201 (or 202 for fire-and-forget).
3. For deletes, return `e.NoContent(http.StatusNoContent)`.
4. For errors, return `writeV1Error(e, status, code, message, ...details)` so v1 responses use the `application/problem+json` content type.
5. Update `docs/api/openapi.yaml` and `docs/api/README.md` with the new path.

## Where to look first when changing X

- New HTTP route → `internal/api/router_v1.go` (wire-in via `registerV1Routes`) + a `router_*.go` file (handler). Public/unauthenticated routes go in `router.go` via `registerAuthRoutes` or `registerV1AuthRoutes`. Admin-only routes go in `internal/api/router_admin.go` and are wrapped by `requireAdmin()` (mounted in `router_v1.go` via `authed.Group("/admin").Bind(requireAdmin())`). See `## API versioning & conventions`.
- New persistence field → `internal/store/store_schema.go` (collection def) + relevant `store_*.go` (record mapping in `store_mapping.go` and persistence) + `internal/store/settings.go` (struct type if it's a domain object).
- New AI provider → `internal/ai/registry.go` (catalog entry; sets `GoAIOptions` like `useResponsesAPI` and `strictJsonSchema`) and verify `internal/ai/openai.go` honors those options.
- New site parser / scraper → `parsers/<site>.js` (tracked source) following the contract in `docs/parsers.md`. Validate with `-check-parser` against a live URL. No Go changes: `internal/api/parser_engine.go` loads the directory per job and selects by `probe`. Also update the extensions' `SUPPORTED_SITE_HOSTS` (four `extensions/browser-worker-*/shared/supported-sites.js` copies) — see the parser checklist.
- New parser binding (a new capability scripts need) → `internal/parserhost/contract.go` (the canonical contract, source of truth) + `internal/parserhost/bindings.go` (the `ctx.*` implementation). The host-side implementation lives in `internal/api/parser_fetcher.go`.
- Parser versioning / auto-update → `internal/api/parser_update.go` (manifest fetch, digest check, atomic swap). Regenerate the manifest with `make parsers-manifest` (`tools/gen-parser-manifest`).
- New job operation → extend the switch in `internal/api/runtime_worker.go` (`enqueueJob`) and add a `runtime_*.go` workflow file. Status transitions live in `store_jobs.go`; the worker respects `cancelled` / `done` / `failed` short-circuits.
- Schema/migration change → prefer `ensureField` over touching raw collection JSON; for breaking changes with existing data, use the manual migration flag pattern (see `## Database migrations`).
- Anything that touches the persisted collection names in `internal/store/store.go` (e.g. `NovelsCollection`) is a breaking change for existing `data/` directories.

## Configuration reference

All configuration is centralized in `internal/config/config.go` (`config.Load()`). Resolution order: **CLI flag > env var > hardcoded default**.

### CLI flags

| Flag | Type | Default | Purpose |
|---|---|---|---|
| `-addr` | `string` | `:5176` | Listen address (host:port). Falls back to `ADDR` env, then `:5176`. |
| `-port` | `string` | `:5176` | Listen port. Falls back to `PORT` env, then `:5176`. |
| `-data-dir` | `string` | `<binary-dir>/data` | PocketBase data directory. Falls back to `DATA_DIR` env. Resolved to absolute path. |
| `-static-dir` | `string` | `""` (use embed) | Dev-only: serve frontend from disk instead of embed. Falls back to `STATIC_DIR` env. Also sets PocketBase `DefaultDev: true`. |
| `-parsers-dir` | `string` | `<data-dir>/parsers` | Directory scanned for site parser scripts (`*.js`). Falls back to `PARSERS_DIR` env. Created on boot if missing and left empty. Re-read per job (no cache), so script edits take effect without a restart. |
| `-check-parser` | `string` | `""` | Path to a single parser script to exercise against `-check-url`. Runs before the server starts, touches no database, prints the snapshot as indented JSON and exits (0 ok / 1 fail). |
| `-migrate-db` | `bool` | `false` | Run legacy database migration and exit. |
| `-promote-admin` | `string` | `""` | Grant the admin role to the user with this email and exit. Bootstrap for pre-existing installs. |
| `-bootstrap-secret` | `string` | `""` (generated at `<data-dir>/setup.key`) | Setup token required by the first (admin) registration on a zero-user install. Falls back to `BOOTSTRAP_SECRET` env, then `<data-dir>/setup.key`, else a generated value is persisted there and logged once. The file is removed when the first account exists. |
| `-public-url` | `string` | `""` (derive from request Host) | Public origin (e.g. `https://novels.example.com`) used for absolute URLs shown to admins (invitation links). Falls back to `PUBLIC_URL` env. Set it in production: the request Host is client-controlled. |
| `-migrate-thumbnails` | `bool` | `false` | Generate thumbnails for existing covers and exit. |
| `-check-url` | `string` | `""` | Novel URL passed to the script's probe/toc/chapter in `-check-parser` mode. |
| `-version` | `bool` | `false` | Print version and exit. |

### Environment variables

| Env var | Type | Default | Purpose |
|---|---|---|---|
| `APP_ENCRYPTION_KEY` | `string` | auto-generated at `<data-dir>/app.key` | AES-GCM key for provider API keys. Must decode (base64/hex) to exactly 32 bytes. |
| `BOOTSTRAP_SECRET` | `string` | auto-generated at `<data-dir>/setup.key` | Setup token required by the first (admin) registration on a fresh install. Only used if `-bootstrap-secret` flag is empty. |
| `STATIC_DIR` | `string` | `""` (use embed) | Dev-only: path to frontend dist files on disk. |
| `PARSERS_DIR` | `string` | `<data-dir>/parsers` | Directory scanned for site parser scripts. Only used if `-parsers-dir` flag is empty. |
| `PARSERS_MANIFEST_URL` | `string` | `https://raw.githubusercontent.com/mfloresz/yara/main/parsers/index.json` | Release manifest fetched before running a parser script to auto-update installed copies. Override to point at a fork or self-hosted mirror serving the same signed layout. |
| `PARSERS_AUTO_UPDATE` | `bool` | on | Kill switch for the pre-execution parser update check (`0`/`false` disables it). Disabling also protects hand-edited runtime scripts from being overwritten. |
| `PARSERS_MANIFEST_PUBKEY` | `string` | embedded release key | Hex ed25519 public key the manifest signature is verified against. Set it when `PARSERS_MANIFEST_URL` serves a fork signed with a different key. |
| `PARSERS_ALLOW_PRIVATE_NETS` | `bool` | off | Disables the SSRF guard on direct site fetches. Local dev/tests only — never on an internet-exposed server. |
| `DOWNLOAD_MIN_DELAY_MS` | `int` | `5000` | Lower bound (ms) of random wait between chapter fetches. Unset/`<= 0` falls back to the 5000 default. |
| `DOWNLOAD_MAX_DELAY_MS` | `int` | `10000` | Upper bound (ms) of random wait between chapter fetches. Unset/`<= 0` falls back to the 10000 default. |
| `ADDR` | `string` | `:5176` | Listen address. Only used if `-addr` flag is empty. |
| `PORT` | `string` | `:5176` | Listen port. Only used if `-port` flag is empty. |
| `DATA_DIR` | `string` | `<binary-dir>/data` | PocketBase data directory. Only used if `-data-dir` flag is empty. |
| `PUBLIC_URL` | `string` | `""` (derive from request Host) | Public origin for absolute admin-facing URLs (invitation links). Only used if `-public-url` flag is empty. |
| `VITE_API_URL` | `string` | `""` (same-origin) | Frontend only: overrides API base URL for the Vue SPA. |

### Build-time variables

| Variable | Default | Purpose |
|---|---|---|
| `VERSION` | `dev` | Injected via `-ldflags -X main.Version=$(VERSION)`. Printed by `-version` flag. |

## Checklists for adding new components

### Adding a new parser/scraper

1. Create `parsers/<site>.js` — a CommonJS module following the contract in `docs/parsers.md` (`name`, `apiVersion`, `requiresBrowser`, `probe`, `toc`, `chapter`, optional `chapterKey`).
2. Implement `probe(url)` so it claims only this site's URLs, and return the chapters array **in the site's reading order** — the host uses each entry's position as its canonical chapter order.
3. Set `requiresBrowser: true` when the site is behind Cloudflare or needs JS rendering. The host then routes the script's fetches through the owner's browser worker; the flag also drives the `requiresBrowser` field on the novel.
4. Syntax-check: `node --check parsers/<site>.js`.
5. Validate against the live site: `./bin/translator-server -check-parser parsers/<site>.js -check-url <novel-url>`.
6. No Go registration and no rebuild — the parsers dir is re-read per job. For local testing either point the server at the repo dir (`-parsers-dir parsers/`) or copy the file into `<data-dir>/parsers`.
7. If behind Cloudflare, use the debug proxy workflow to fetch real HTML first (see `## Debug proxy for Cloudflare-protected sites`).
8. **Sync the extensions' supported-sites list.** When a parser is added **or removed**, update `SUPPORTED_SITE_HOSTS` in all four copies: `extensions/browser-worker-chrome/shared/supported-sites.js`, `browser-worker-firefox`, `browser-worker-chrome-debug` and `browser-worker-firefox-debug`. The extensions hardcode this list (bare domains; subdomains match automatically) to recognize which URLs they may relay, so a missing site silently loses the browser-worker fallback. This applies to every parser, not only `requiresBrowser: true` ones — the worker also serves as fallback on 403/challenge pages.
9. **Before committing any parser change (new or edited), regenerate the manifest: `make parsers-manifest`.** `parsers/index.json` carries the sha256 of every published script and the server auto-updates installed copies against it — a stale manifest makes running installs keep executing the old content. Always run it as the last step before commit; this applies to selector fixes and small edits too, not only new files.

### Adding a new API route

1. Create `internal/api/router_<resource>.go` with a `registerV1<Resource>Routes(...)` (canonical paths under `/api/v1/*`).
2. Wire the v1 function into `registerV1Routes` in `router_v1.go` (or `registerAuthRoutes` / `registerV1AuthRoutes` for public routes in `router.go`).
3. In the handler, call the store layer and use `notFoundOrForbidden(e, err)` for error mapping — never inline the switch.
4. Shape responses with helpers from `router_responses.go` (`*Record(...)` or `parseJSONFields`). Never serialize store structs directly. Wrap the result with `v1Respond` / `v1RespondList` (see `## API versioning & conventions`).
5. Write integration tests in `internal/api/router_integration_test.go` using the `newAPITestEnv` helper. Add at least one test per v1 route to lock the envelope shape, status code, and `Location` header (for creates).

### Adding a new AI provider

1. Add a catalog entry in `internal/ai/registry.go` (sets `GoAIOptions` like `useResponsesAPI`, `strictJsonSchema`).
2. Verify `internal/ai/openai.go` honors those options.
3. Store the API key encrypted via the existing encryptor — do not handle raw keys.

## Logging conventions

The project uses **`log/slog`** exclusively (Go stdlib). No third-party logging libraries.

### Rules

- **Always use `slog.<Level>` directly** — never `log.Print`, `log.Fatal`, `fmt.Print`, or `fmt.Fprintf(os.Stderr, ...)` for runtime logging.
- **Plain key-value pairs** — use `slog.Info("message", "key", value, "key2", value2)`. Never use `slog.String()`, `slog.Int()`, `slog.Group()`, or `slog.With()`.
- **Error key is always `"error"`** — pass the Go error as the value, not embedded in the message string.
- **Message describes the action**, not the error — e.g. `"failed to load config"` not `"config error"`.
- **Level conventions:**
  - `slog.Info` — lifecycle events, connections, dispatches, milestones.
  - `slog.Warn` — degraded situations: retries, fallbacks, partial failures, queue-full.
  - `slog.Error` — internal failures, status update failures, corrupt data.
  - `slog.Debug` — verbose internals (used sparingly).
- **No per-package loggers** — do not create `slog.With("component", "api")` or child loggers. All logging goes through `slog.Info/Warn/Error` directly.
- **No custom handlers** — the project relies on the default slog JSON handler. Do not add handlers or formatters.
- **Do not log in `internal/ai/`** — AI provider code returns errors; the caller in `internal/api/` decides whether to log.

