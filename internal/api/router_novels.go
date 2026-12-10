package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbrouter "ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"translator-server/internal/ai"
	"translator-server/internal/store"
)

// sharedNovelHandlers exposes the novel resource operations as plain handler
// funcs so the canonical /api/v1/novels routes can register them. Each funcs
// takes the *Server and returns the core handler.
type sharedNovelHandlers struct{}

var sharedNovels = sharedNovelHandlers{}

// listNovels: GET /novels. Supports ?q, ?field (title|author|series|all,
// default all; scopes ?q matching), ?sort, ?order, ?limit, ?offset (and
// ?page&per_page on v1). Optional filters: ?tag (exact match,
// case/accent-insensitive), ?author and ?series (exact match,
// case-insensitive, across source/target), ?shared (all|own|shared),
// ?progress (all|translated|completed|ongoing). Invalid filter values fall
// back to "no filter". The ?select= param is accepted as an alias for ?fields=.
func (sharedNovelHandlers) list(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		q := e.Request.URL.Query()
		page, perPage, limit, offset := parsePagination(q)
		fieldsParam := firstQuery(q, "fields")
		if fieldsParam == "" {
			fieldsParam = firstQuery(q, "select")
		}
		searchQuery := firstQuery(q, "q")
		sortParam := firstQuery(q, "sort")
		orderParam := firstQuery(q, "order")
		opts := store.ListNovelOptions{
			Tag:         firstQuery(q, "tag"),
			Author:      firstQuery(q, "author"),
			Series:      firstQuery(q, "series"),
			Shared:      firstQuery(q, "shared"),
			Progress:    firstQuery(q, "progress"),
			SearchField: firstQuery(q, "field"),
		}

		var list []store.Novel
		var hasMore bool
		var err error

		if searchQuery != "" {
			list, hasMore, err = s.Store.SearchNovels(e.Auth.Id, searchQuery, limit, offset, sortParam, orderParam, opts)
		} else {
			list, hasMore, err = s.Store.ListNovels(e.Auth.Id, limit, offset, sortParam, orderParam, opts)
		}
		if err != nil {
			return e.InternalServerError("failed to list novels", err)
		}
		items := make([]map[string]any, 0, len(list))
		if fieldsParam != "" {
			fields := strings.Split(fieldsParam, ",")
			wantCanUpdate := false
			wantRequiresBrowser := false
			for _, f := range fields {
				field := strings.TrimSpace(f)
				if field == "canUpdate" {
					wantCanUpdate = true
				}
				if field == "requiresBrowser" {
					wantRequiresBrowser = true
				}
			}
			// One probe per distinct host per request (both flags at once):
			// libraries concentrate on few sites, so this collapses N rows
			// to a handful of resolutions on top of the probe cache.
			probes := make(map[string][2]bool)
			for i := range list {
				item := parseJSONFieldsSubset(&list[i], fields)
				if wantCanUpdate || wantRequiresBrowser {
					host, _ := probeCacheHost(list[i].URL)
					key := host
					if key == "" {
						key = list[i].URL
					}
					probe, ok := probes[key]
					if !ok {
						sup, req := s.parserProbeForURL(e.Auth.Id, list[i].URL)
						probe = [2]bool{sup, req}
						probes[key] = probe
					}
					if wantCanUpdate {
						item["canUpdate"] = probe[0]
					}
					if wantRequiresBrowser {
						item["requiresBrowser"] = probe[1]
					}
				}
				items = append(items, item)
			}
		} else {
			for i := range list {
				items = append(items, s.novelResponse(&list[i]))
			}
		}
		// v1 uses page/per_page; convert offset-based hasMore to page count.
		total := offset + len(items)
		if hasMore {
			total = offset + len(items) + 1
		}
		return v1RespondList(e, http.StatusOK, items, page, perPage, total, hasMore, e.Request.URL.Path)
	}
}

func (sharedNovelHandlers) create(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		var in struct {
			SourceLang         string `json:"sourceLanguage"`
			TargetLang         string `json:"targetLanguage"`
			SourceTitle        string `json:"sourceTitle"`
			SourceAuthor       string `json:"sourceAuthor"`
			SourceDescription  string `json:"sourceDescription"`
			SourceSeries       string `json:"sourceSeries"`
			SourceNumber       string `json:"sourceNumber"`
			TargetTitle        string `json:"targetTitle"`
			TargetAuthor       string `json:"targetAuthor"`
			TargetDescription  string `json:"targetDescription"`
			TargetSeries       string `json:"targetSeries"`
			TargetNumber       string `json:"targetNumber"`
			Glossary           any    `json:"glossary"`
			Prompts            any    `json:"prompts"`
			Notes              string `json:"notes"`
			AIOptions          any    `json:"aiOptions"`
			TranslationOptions any    `json:"translationOptions"`
			CleanupRules       any    `json:"cleanupRules"`
			URL                string `json:"url"`
			CustomCommands     string `json:"customCommands"`
			Tags               any    `json:"tags"`
		}
		if err := e.BindBody(&in); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		sourceTitle := strings.TrimSpace(in.SourceTitle)
		if sourceTitle == "" {
			return e.BadRequestError("sourceTitle is required", nil)
		}
		sourceAuthor := strings.TrimSpace(in.SourceAuthor)
		sourceDescription := strings.TrimSpace(in.SourceDescription)
		promptOverrides := store.ParseNovelPromptOverrides(in.Prompts)
		novel := &store.Novel{
			SourceLanguage:          in.SourceLang,
			TargetLanguage:          in.TargetLang,
			SourceTitle:             sourceTitle,
			SourceAuthor:            sourceAuthor,
			SourceDescription:       sourceDescription,
			SourceSeries:            in.SourceSeries,
			SourceNumber:            in.SourceNumber,
			TargetTitle:             in.TargetTitle,
			TargetAuthor:            in.TargetAuthor,
			TargetDescription:       in.TargetDescription,
			TargetSeries:            in.TargetSeries,
			TargetNumber:            in.TargetNumber,
			Glossary:                jsonString(in.Glossary, "[]"),
			TranslationSystemPrompt: promptOverrides.Translation.SystemPrompt,
			TranslationUserPrompt:   promptOverrides.Translation.UserPrompt,
			TitleSystemPrompt:       promptOverrides.Title.SystemPrompt,
			TitleUserPrompt:         promptOverrides.Title.UserPrompt,
			RefineSystemPrompt:      promptOverrides.Refine.SystemPrompt,
			RefineUserPrompt:        promptOverrides.Refine.UserPrompt,
			CheckSystemPrompt:       promptOverrides.Check.SystemPrompt,
			CheckUserPrompt:         promptOverrides.Check.UserPrompt,
			Notes:                   in.Notes,
			AIOptions:               jsonString(in.AIOptions, "{}"),
			TranslationOptions:      jsonString(in.TranslationOptions, "{}"),
			CleanupRules:            jsonString(in.CleanupRules, "[]"),
			URL:                     in.URL,
			CustomCommands:          in.CustomCommands,
			Status:                  "ongoing",
			Tags:                    jsonString(in.Tags, "[]"),
		}
		if err := s.Store.CreateNovel(e.Auth.Id, novel); err != nil {
			return e.InternalServerError("failed to create novel", err)
		}
		e.Response.Header().Set("Location", "/api/v1/novels/"+novel.ID)
		return v1Respond(e, http.StatusCreated, s.novelResponse(novel), nil, nil)
	}
}

func (sharedNovelHandlers) get(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		novel, err := s.Store.GetNovelAccessible(e.Auth.Id, e.Request.PathValue("id"))
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		s.Store.PopulateReadingStatus(novel, e.Auth.Id)
		q := e.Request.URL.Query()
		fieldsParam := firstQuery(q, "fields")
		if fieldsParam == "" {
			fieldsParam = firstQuery(q, "select")
		}
		if fieldsParam != "" {
			fields := strings.Split(fieldsParam, ",")
			item := parseJSONFieldsSubset(novel, fields)
			if containsField(fields, "canUpdate") {
				item["canUpdate"] = s.parserSupportsURL(e.Auth.Id, novel.URL)
			}
			if containsField(fields, "requiresBrowser") {
				item["requiresBrowser"] = s.parserURLRequiresBrowser(e.Auth.Id, novel.URL)
			}
			return v1Respond(e, http.StatusOK, item, nil, nil)
		}
		return v1Respond(e, http.StatusOK, s.novelResponse(novel), nil, nil)
	}
}

func (sharedNovelHandlers) patch(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		patch := map[string]any{}
		if err := e.BindBody(&patch); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		novel, err := s.Store.UpdateNovel(e.Auth.Id, e.Request.PathValue("id"), patch)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		return v1Respond(e, http.StatusOK, s.novelResponse(novel), nil, nil)
	}
}

func (sharedNovelHandlers) delete(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		if err := s.Store.DeleteNovel(e.Auth.Id, e.Request.PathValue("id")); err != nil {
			return notFoundOrForbidden(e, err)
		}
		return e.NoContent(http.StatusNoContent)
	}
}

func (sharedNovelHandlers) copyNovel(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		novel, err := s.Store.CopyNovel(e.Auth.Id, e.Request.PathValue("id"))
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		e.Response.Header().Set("Location", "/api/v1/novels/"+novel.ID)
		return v1Respond(e, http.StatusCreated, s.novelResponse(novel), nil, nil)
	}
}

func (sharedNovelHandlers) recalculateStats(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		novel, err := s.Store.GetOwnedNovel(e.Auth.Id, e.Request.PathValue("id"))
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		if err := s.Store.RecalculateNovelStats(novel.ID); err != nil {
			return e.InternalServerError("failed to recalculate stats", err)
		}
		reloaded, err := s.Store.GetOwnedNovel(e.Auth.Id, novel.ID)
		if err != nil {
			return e.InternalServerError("failed to reload novel", err)
		}
		return v1Respond(e, http.StatusOK, s.novelResponse(reloaded), nil, nil)
	}
}

func (sharedNovelHandlers) setVisibility(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			IsPublic bool `json:"isPublic"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		novel, err := s.Store.SetNovelVisibility(e.Auth.Id, e.Request.PathValue("id"), body.IsPublic)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		return v1Respond(e, http.StatusOK, s.novelResponse(novel), nil, nil)
	}
}

func (sharedNovelHandlers) cover(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		if err := e.Request.ParseMultipartForm(32 << 20); err != nil {
			return e.BadRequestError("failed to parse form", err)
		}
		file, header, err := e.Request.FormFile("cover")
		if err != nil {
			return e.BadRequestError("cover file required", err)
		}
		defer file.Close()
		blob, err := io.ReadAll(file)
		if err != nil {
			return e.InternalServerError("failed to read file", err)
		}
		mimeType := header.Header.Get("Content-Type")
		if mimeType == "" {
			mimeType = "image/jpeg"
		}
		novel, err := s.Store.UpdateNovelCover(e.Auth.Id, e.Request.PathValue("id"), blob, mimeType)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		return v1Respond(e, http.StatusOK, s.novelResponse(novel), nil, nil)
	}
}

// coverImage serves the stored cover/thumbnail file. cover and thumbnail are
// Protected file fields, so PocketBase's native /api/files route requires a
// file token; this cookie-authenticated handler is the replacement the
// frontend's coverPath points at. Novels without a stored cover get
// coverPath === "" and the frontend shows its bundled default; the handler
// still serves the bundled default (assets/no_cover.jpg) for those per-novel
// URLs as a compat fallback so old clients never see a dead image.
func (sharedNovelHandlers) coverImage(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		novelID := e.Request.PathValue("id")
		record, fileName, err := s.Store.GetNovelCoverFile(e.Auth.Id, novelID)
		if err != nil {
			if err == store.ErrForbidden {
				return notFoundOrForbidden(e, err)
			}
			// ErrNotFound means either the novel is not visible or it has no
			// stored cover. Only serve the default when the novel itself is
			// accessible — otherwise preserve the 404/403 mapping.
			if _, aErr := s.Store.GetNovelAccessible(e.Auth.Id, novelID); aErr != nil {
				return notFoundOrForbidden(e, aErr)
			}
			return serveDefaultCover(e)
		}
		fsys, err := e.App.NewFilesystem()
		if err != nil {
			return e.InternalServerError("filesystem init failure", err)
		}
		defer fsys.Close()
		// coverPath embeds the PocketBase-generated file name as ?v=, which
		// changes on every cover swap, so URL changes carry the invalidation:
		// cache long instead of revalidating on every dashboard render.
		e.Response.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		return fsys.Serve(e.Response, e.Request, record.BaseFilesPath()+"/"+fileName, fileName)
	}
}

func (sharedNovelHandlers) full(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		novel, err := s.Store.GetNovelAccessible(e.Auth.Id, e.Request.PathValue("id"))
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		s.Store.PopulateReadingStatus(novel, e.Auth.Id)
		chapters, err := s.Store.ListChaptersAccessible(e.Auth.Id, e.Request.PathValue("id"))
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		return v1Respond(e, http.StatusOK, map[string]any{
			"novel":    s.novelResponse(novel),
			"chapters": chapterRecords(chapters),
		}, nil, nil)
	}
}

func (sharedNovelHandlers) tagSuggestions(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		limit, _ := strconv.Atoi(e.Request.URL.Query().Get("limit"))
		query := e.Request.URL.Query().Get("q")
		tags, err := s.Store.ListNovelTagSuggestions(e.Auth.Id, query, limit)
		if err != nil {
			return e.InternalServerError("failed to list tag suggestions", err)
		}
		return v1RespondList(e, http.StatusOK, tags, 1, len(tags), len(tags), false, e.Request.URL.Path)
	}
}

func (sharedNovelHandlers) seriesSuggestions(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		limit, _ := strconv.Atoi(e.Request.URL.Query().Get("limit"))
		query := e.Request.URL.Query().Get("q")
		series, err := s.Store.ListNovelSeriesSuggestions(e.Auth.Id, query, limit)
		if err != nil {
			return e.InternalServerError("failed to list series suggestions", err)
		}
		return v1RespondList(e, http.StatusOK, series, 1, len(series), len(series), false, e.Request.URL.Path)
	}
}

func (sharedNovelHandlers) authorSuggestions(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		limit, _ := strconv.Atoi(e.Request.URL.Query().Get("limit"))
		query := e.Request.URL.Query().Get("q")
		authors, err := s.Store.ListNovelAuthorSuggestions(e.Auth.Id, query, limit)
		if err != nil {
			return e.InternalServerError("failed to list author suggestions", err)
		}
		return v1RespondList(e, http.StatusOK, authors, 1, len(authors), len(authors), false, e.Request.URL.Path)
	}
}

// maxDescriptionChars mirrors the frontend maxlength on the description
// fields. Longer input is rejected instead of being silently truncated so the
// model never sees a different text than what the user pasted.
const maxDescriptionChars = 6000

// translateDescription: POST /novels/{id}/translate-description
// Body { sourceText }, response { translatedText }. Synchronous one-shot
// translation of the novel synopsis using the novel's resolved AI settings
// (novel AI options → user global settings) and the effective translation
// prompt + glossary. Nothing is persisted: the caller fills its draft and
// saves through PATCH /novels/{id}, so a translation is only a preview until
// the user hits save.
// Error taxonomy shared by translateNovelDescriptionCore's two callers so the
// HTTP handler keeps its exact status codes while the agent tool maps the same
// cases to tool-error text.
var (
	errDescAIUnconfigured = errors.New("no usable AI provider configured")
	errDescAIFailed       = errors.New("AI request failed")
	errDescAIEmpty        = errors.New("AI returned an empty translation")
)

// translateNovelDescriptionCore translates a synopsis with the novel's
// resolved AI settings and effective translation prompt and returns the text
// without persisting anything — a translation is only a preview until the
// caller saves it (PATCH /novels/{id} or the agent's update_novel). Shared by
// POST /novels/{id}/translate-description and the agent's
// translate_novel_description tool. Caller owns the sourceText validation
// (non-empty, within maxDescriptionChars).
func (s *Server) translateNovelDescriptionCore(ctx context.Context, userID string, novel *store.Novel, sourceText string) (string, error) {
	cfg, err := s.resolveNovelConfig(userID, novel, "", "")
	if err != nil {
		slog.Error("resolve novel config for description translation", "novelId", novel.ID, "error", err)
		return "", err
	}
	provider, err := s.newAIProvider(cfg.AI, ai.SessionForJob(novel.ID))
	if err != nil {
		slog.Warn("description translation without usable AI provider", "novelId", novel.ID, "error", err)
		return "", errDescAIUnconfigured
	}

	systemPrompt := strings.TrimSpace(fillPrompt(cfg.Prompts.Translation.SystemPrompt, map[string]string{
		"{SOURCE_LANG}": novel.SourceLanguage,
		"{TARGET_LANG}": novel.TargetLanguage,
		"{GLOSSARY}":    formatGlossary(cfg.Glossary),
		"{TEXT}":        "",
	}))
	// The translation prompt is written for chapter content; tell the model
	// this request is a synopsis so it does not invent chapter structure.
	systemPrompt += "\n\nThis request is the novel's description (synopsis), not chapter content: translate it faithfully and return only the translated description."

	timeout := time.Duration(cfg.AI.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	translated, err := provider.TranslateText(ctx, ai.TranslateTextInput{
		SystemPrompt:    systemPrompt,
		TextToTranslate: sourceText,
		SourceLanguage:  novel.SourceLanguage,
		TargetLanguage:  novel.TargetLanguage,
	})
	if err != nil {
		// Log the provider error server-side only: upstream errors can carry
		// credentials (e.g. keys embedded in request URLs) that must never be
		// echoed back, especially when the key belongs to a shared admin key.
		slog.Error("description translation failed", "novelId", novel.ID, "error", err)
		return "", errDescAIFailed
	}
	translated = strings.TrimSpace(translated)
	if translated == "" {
		return "", errDescAIEmpty
	}
	return translated, nil
}

func (sharedNovelHandlers) translateDescription(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		novel, err := s.Store.GetOwnedNovel(e.Auth.Id, e.Request.PathValue("id"))
		if err != nil {
			return notFoundOrForbidden(e, err)
		}

		var body struct {
			SourceText string `json:"sourceText"`
		}
		if err := e.BindBody(&body); err != nil {
			return writeV1Error(e, http.StatusBadRequest, "bad_request", "invalid body")
		}
		sourceText := strings.TrimSpace(body.SourceText)
		if sourceText == "" {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "sourceText is required")
		}
		if len([]rune(sourceText)) > maxDescriptionChars {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "sourceText exceeds the maximum length")
		}

		translated, err := s.translateNovelDescriptionCore(e.Request.Context(), e.Auth.Id, novel, sourceText)
		if err != nil {
			switch {
			case errors.Is(err, errDescAIUnconfigured):
				return writeV1Error(e, http.StatusBadGateway, "ai_not_configured", "no AI provider is configured for this project")
			case errors.Is(err, errDescAIFailed), errors.Is(err, errDescAIEmpty):
				return writeV1Error(e, http.StatusBadGateway, "ai_request_failed", "the AI provider could not translate the description")
			}
			return writeV1Error(e, http.StatusInternalServerError, "config_error", "failed to resolve AI settings")
		}
		return v1Respond(e, http.StatusOK, map[string]any{"translatedText": translated}, nil, nil)
	}
}

func containsField(fields []string, target string) bool {
	for _, f := range fields {
		if strings.TrimSpace(f) == target {
			return true
		}
	}
	return false
}

// opsHostOf mirrors the frontend hostOf: lowercased host without www.
func opsHostOf(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Host), "www.")
}

func opsSameLanguage(n *store.Novel) bool {
	a := strings.ToLower(strings.TrimSpace(n.SourceLanguage))
	b := strings.ToLower(strings.TrimSpace(n.TargetLanguage))
	return a != "" && a == b
}

func opsHasNewChapters(n *store.Novel) bool {
	if n.LastCheckedAt == "" || n.LastCheckNewChapters <= 0 {
		return false
	}
	checkedAt, err := time.Parse(time.RFC3339Nano, n.LastCheckedAt)
	if err != nil {
		// PocketBase dates may carry fractional seconds / no zone suffix
		// variants; fall back to the layout used by the stored values.
		checkedAt, err = time.Parse("2006-01-02 15:04:05.000Z", n.LastCheckedAt)
		if err != nil {
			return false
		}
	}
	return time.Since(checkedAt) <= 15*time.Minute
}

func opsHasPending(n *store.Novel) bool {
	return !opsSameLanguage(n) && n.ChapterCount-n.TranslatedCount > 0
}

// operations: GET /novels/operations — server-side filter/search/counts/
// pagination for the Operations page over the caller's OWN novels.
// Params: page, per_page, q (title/author), filter
// (all|actualizable|updates|pending|completed|active), host, sort
// (title|pending), order (asc|desc). meta carries total (filtered),
// counts/hosts (over the full own set, unfiltered by q), ids (filtered
// set) and eligible id sets (q-scoped) for bulk-action eligibility.
func (sharedNovelHandlers) operations(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		q := e.Request.URL.Query()
		page, perPage, _, _ := parsePagination(q)
		search := strings.ToLower(strings.TrimSpace(firstQuery(q, "q")))
		filter := firstQuery(q, "filter")
		hostFilter := strings.ToLower(strings.TrimSpace(firstQuery(q, "host")))

		all, err := s.Store.ListOwnNovelsForOps(e.Auth.Id)
		if err != nil {
			return e.InternalServerError("failed to list novels for operations", err)
		}
		activeJobs, err := s.Store.ListActiveJobs(e.Auth.Id)
		if err != nil {
			return e.InternalServerError("failed to list active jobs", err)
		}
		activeNovelIDs := make(map[string]bool)
		for _, job := range activeJobs {
			switch job.Operation {
			case "check", "download", "translate", "refine":
				if job.NovelID != "" {
					activeNovelIDs[job.NovelID] = true
				}
			}
		}

		// One probe per distinct host for the whole request.
		type probe struct{ canUpdate, requiresBrowser bool }
		probes := make(map[string]probe)
		probeFor := func(n *store.Novel) probe {
			host, _ := probeCacheHost(n.URL)
			key := host
			if key == "" {
				key = n.URL
			}
			if p, ok := probes[key]; ok {
				return p
			}
			sup, req := s.parserProbeForURL(e.Auth.Id, n.URL)
			p := probe{sup, req}
			probes[key] = p
			return p
		}
		isActualizable := func(n *store.Novel) bool {
			return probeFor(n).canUpdate && n.Status != "completed"
		}

		counts := &v1OpsCounts{All: len(all)}
		hostCounts := make(map[string]int)
		for i := range all {
			n := &all[i]
			if isActualizable(n) {
				counts.Actualizable++
				if h := opsHostOf(n.URL); h != "" {
					hostCounts[h]++
				}
			}
			if opsHasNewChapters(n) {
				counts.Updates++
			}
			if opsHasPending(n) {
				counts.Pending++
			}
			if activeNovelIDs[n.ID] {
				counts.Active++
			}
			if n.Status == "completed" {
				counts.Completed++
			}
		}
		hosts := make([]v1OpsHost, 0, len(hostCounts))
		for h, c := range hostCounts {
			hosts = append(hosts, v1OpsHost{Host: h, Count: c})
		}
		sort.Slice(hosts, func(i, j int) bool {
			if hosts[i].Count != hosts[j].Count {
				return hosts[i].Count > hosts[j].Count
			}
			return hosts[i].Host < hosts[j].Host
		})

		eligible := &v1OpsEligible{Actualizable: []string{}, Updates: []string{}, Pending: []string{}}
		filtered := make([]store.Novel, 0, len(all))
		for i := range all {
			n := &all[i]
			if search != "" && !strings.Contains(strings.ToLower(n.SourceTitle), search) && !strings.Contains(strings.ToLower(n.SourceAuthor), search) {
				continue
			}
			if isActualizable(n) {
				eligible.Actualizable = append(eligible.Actualizable, n.ID)
			}
			if opsHasNewChapters(n) {
				eligible.Updates = append(eligible.Updates, n.ID)
			}
			if opsHasPending(n) {
				eligible.Pending = append(eligible.Pending, n.ID)
			}
			match := true
			switch filter {
			case "actualizable":
				match = isActualizable(n) && (hostFilter == "" || opsHostOf(n.URL) == hostFilter)
			case "updates":
				match = opsHasNewChapters(n)
			case "pending":
				match = opsHasPending(n)
			case "completed":
				match = n.Status == "completed"
			case "active":
				match = activeNovelIDs[n.ID]
			}
			if match {
				filtered = append(filtered, *n)
			}
		}

		switch firstQuery(q, "sort") {
		case "title":
			desc := firstQuery(q, "order") == "desc"
			sort.SliceStable(filtered, func(i, j int) bool {
				c := strings.Compare(filtered[i].SourceTitle, filtered[j].SourceTitle)
				if desc {
					return c > 0
				}
				return c < 0
			})
		case "pending":
			desc := firstQuery(q, "order") != "desc"
			pending := func(n *store.Novel) int {
				if opsSameLanguage(n) {
					return 0
				}
				if d := n.ChapterCount - n.TranslatedCount; d > 0 {
					return d
				}
				return 0
			}
			sort.SliceStable(filtered, func(i, j int) bool {
				pi, pj := pending(&filtered[i]), pending(&filtered[j])
				if desc {
					return pi > pj
				}
				return pi < pj
			})
		}

		total := len(filtered)
		ids := make([]string, 0, total)
		for i := range filtered {
			ids = append(ids, filtered[i].ID)
		}
		start := (page - 1) * perPage
		if start > total {
			start = total
		}
		end := start + perPage
		if end > total {
			end = total
		}
		fields := []string{"id", "sourceTitle", "sourceAuthor", "coverPath", "status", "chapterCount", "translatedCount", "sourceLanguage", "targetLanguage", "url", "lastCheckedAt", "lastCheckNewChapters"}
		items := make([]map[string]any, 0, end-start)
		for i := start; i < end; i++ {
			item := parseJSONFieldsSubset(&filtered[i], fields)
			p := probeFor(&filtered[i])
			item["canUpdate"] = p.canUpdate
			item["requiresBrowser"] = p.requiresBrowser
			items = append(items, item)
		}
		hasMore := end < total
		meta := &v1Meta{
			Total: total, Page: page, PerPage: perPage, Limit: perPage,
			Offset: (page - 1) * perPage, HasMore: hasMore,
			Counts: counts, Hosts: hosts, IDs: ids, Eligible: eligible,
		}
		if hasMore {
			next := page + 1
			meta.NextPage = &next
		}
		links := &v1Links{Self: e.Request.URL.Path}
		if hasMore {
			links.Next = addQueryParam(e.Request.URL.Path, "page", strconv.Itoa(page+1))
		}
		if page > 1 {
			links.Prev = addQueryParam(e.Request.URL.Path, "page", strconv.Itoa(page-1))
		}
		return v1Respond(e, http.StatusOK, items, meta, links)
	}
}

func registerV1NovelRoutes(api *pbrouter.RouterGroup[*core.RequestEvent], s *Server) {
	api.GET("/novels", sharedNovels.list(s))
	api.POST("/novels", sharedNovels.create(s))
	api.GET("/novels/tags/suggestions", sharedNovels.tagSuggestions(s))
	api.GET("/novels/series/suggestions", sharedNovels.seriesSuggestions(s))
	api.GET("/novels/authors/suggestions", sharedNovels.authorSuggestions(s))
	api.GET("/novels/operations", sharedNovels.operations(s))
	api.GET("/novels/{id}", sharedNovels.get(s))
	api.POST("/novels/{id}/recalculate-stats", sharedNovels.recalculateStats(s))
	api.POST("/novels/{id}/translate-description", sharedNovels.translateDescription(s))
	api.PATCH("/novels/{id}", sharedNovels.patch(s))
	api.POST("/novels/{id}/cover", sharedNovels.cover(s))
	api.GET("/novels/{id}/cover", sharedNovels.coverImage(s))
	api.DELETE("/novels/{id}", sharedNovels.delete(s))
	api.POST("/novels/{id}/clone", sharedNovels.copyNovel(s))
	api.PATCH("/novels/{id}/visibility", sharedNovels.setVisibility(s))
	api.GET("/novels/{id}/full", sharedNovels.full(s))
}
