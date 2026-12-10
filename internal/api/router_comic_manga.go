package api

import (
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbrouter "ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"translator-server/internal/mangatranslate"
	"translator-server/internal/store"
)

func contentTypeForImageExt(ext string) string {
	if ct := mime.TypeByExtension("." + ext); ct != "" {
		return ct
	}
	switch ext {
	case "png":
		return "image/png"
	case "webp":
		return "image/webp"
	case "gif":
		return "image/gif"
	case "avif":
		return "image/avif"
	default:
		return "image/jpeg"
	}
}

func serveComicPageVariant(s *Server, e *core.RequestEvent, variant string) error {
	blob, ext, err := s.Store.ReadComicPageVariant(e.Auth.Id, e.Request.PathValue("id"), e.Request.PathValue("chapterId"), e.Request.PathValue("pageId"), variant)
	if err != nil {
		return notFoundOrForbidden(e, err)
	}
	contentType := contentTypeForImageExt(ext)
	e.Response.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	e.Response.Header().Set("Content-Type", contentType)
	e.Response.Header().Set("Content-Length", strconv.Itoa(len(blob)))
	return e.Blob(http.StatusOK, contentType, blob)
}

func serveComicPageThumbnail(s *Server, e *core.RequestEvent, variant string) error {
	blob, err := s.Store.ReadComicPageThumbnail(e.Auth.Id, e.Request.PathValue("id"), e.Request.PathValue("chapterId"), e.Request.PathValue("pageId"), variant)
	if err != nil {
		return notFoundOrForbidden(e, err)
	}
	e.Response.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	e.Response.Header().Set("Content-Type", "image/jpeg")
	e.Response.Header().Set("Content-Length", strconv.Itoa(len(blob)))
	return e.Blob(http.StatusOK, "image/jpeg", blob)
}

func registerV1ComicMangaRoutes(api *pbrouter.RouterGroup[*core.RequestEvent], s *Server) {
	api.GET("/manga-settings", func(e *core.RequestEvent) error {
		settings, err := s.Store.GetMangaSettings(e.Auth.Id)
		if err != nil {
			return e.InternalServerError("failed to load manga settings", err)
		}
		return v1Respond(e, http.StatusOK, comicMangaSettingsRecord(settings), nil, nil)
	})

	api.PUT("/manga-settings", func(e *core.RequestEvent) error {
		var body store.MangaVisualSettings
		if err := e.BindBody(&body); err != nil {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "invalid body")
		}
		updated, err := s.Store.UpdateMangaSettings(e.Auth.Id, body)
		if err != nil {
			return e.InternalServerError("failed to save manga settings", err)
		}
		return v1Respond(e, http.StatusOK, comicMangaSettingsRecord(updated), nil, nil)
	})

	api.PUT("/manga-settings/token", func(e *core.RequestEvent) error {
		var body struct {
			Token string `json:"token"`
		}
		if err := e.BindBody(&body); err != nil || strings.TrimSpace(body.Token) == "" {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "token is required")
		}
		if err := s.Store.SetMangaToken(e.Auth.Id, body.Token); err != nil {
			return e.InternalServerError("failed to save token", err)
		}
		settings, _ := s.Store.GetMangaSettings(e.Auth.Id)
		return v1Respond(e, http.StatusOK, comicMangaSettingsRecord(settings), nil, nil)
	})

	api.DELETE("/manga-settings/token", func(e *core.RequestEvent) error {
		if err := s.Store.DeleteMangaToken(e.Auth.Id); err != nil {
			return notFoundOrForbidden(e, err)
		}
		return e.NoContent(http.StatusNoContent)
	})

	api.POST("/manga-settings/test", func(e *core.RequestEvent) error {
		settings, err := s.Store.GetMangaSettings(e.Auth.Id)
		if err != nil {
			return e.InternalServerError("failed to load manga settings", err)
		}
		if strings.TrimSpace(settings.ServerURL) == "" {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "server URL not configured")
		}
		token, _ := s.Store.GetMangaTokenPlaintext(e.Auth.Id)
		client := mangatranslate.NewClient(settings.ServerURL, token)
		if s.MangaClientFactory != nil {
			client = s.MangaClientFactory(settings.ServerURL, token)
		}
		health, err := client.Health(e.Request.Context())
		if err != nil {
			return writeV1Error(e, http.StatusBadGateway, "processor_unreachable", err.Error())
		}
		fonts, ferr := client.Fonts(e.Request.Context())
		if ferr != nil {
			fonts = []string{}
		}
		return v1Respond(e, http.StatusOK, map[string]any{
			"ok": health.OK, "device": health.Device,
			"providers": health.Providers, "fonts": fonts, "fontsCount": len(fonts),
		}, nil, nil)
	})

	// POST /comics/{id}/jobs — generic comic job creation (manga-translate).
	// Download/check jobs keep their dedicated creation paths in
	// router_comics.go; this endpoint exists for visual translation.
	api.POST("/comics/{id}/jobs", func(e *core.RequestEvent) error {
		body := struct {
			ChapterIDs []string       `json:"chapterIds"`
			Operation  string         `json:"operation"`
			Options    map[string]any `json:"options"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		provider, _ := body.Options["provider"].(string)
		model, _ := body.Options["model"].(string)
		unlock, slotErr := s.admitComicJob(e, e.Request.PathValue("id"))
		if slotErr != nil {
			return slotErr
		}
		defer unlock()
		idsJSON, _ := json.Marshal(body.ChapterIDs)
		optionsJSON, _ := json.Marshal(body.Options)
		job := &store.Job{
			ComicID:       e.Request.PathValue("id"),
			Status:        "pending",
			Operation:     defaultString(body.Operation, store.MangaJobOperation),
			Provider:      provider,
			Model:         model,
			ChapterIDs:    string(idsJSON),
			OptionsJSON:   string(optionsJSON),
			TotalChapters: len(body.ChapterIDs),
		}
		if err := s.Store.CreateJob(e.Auth.Id, job); err != nil {
			return notFoundOrForbidden(e, err)
		}
		if chapters, _, err := s.Store.LoadComicJobChapters(job); err != nil {
			slog.Error("load comic job chapters for processing mark", "jobId", job.ID, "error", err)
		} else {
			chapterIDs := make([]string, 0, len(chapters))
			for _, chapter := range chapters {
				chapterIDs = append(chapterIDs, chapter.ID)
			}
			for _, chapterID := range chapterIDs {
				if err := s.Store.UpdateComicChapterStatusFast(chapterID, store.ComicChapterProcessing, ""); err != nil {
					slog.Warn("mark comic chapter processing", "chapter", chapterID, "error", err)
				}
			}
		}
		if !s.enqueueJob(job.ID) {
			if job.Operation == store.MangaJobOperation {
				if err := s.Store.ReconcileMangaChaptersForJob(job.ID); err != nil {
					slog.Warn("reconcile manga chapters after queue rejection", "jobId", job.ID, "error", err)
				}
			}
			return e.Error(http.StatusServiceUnavailable, jobQueueFullMessage, nil)
		}
		e.Response.Header().Set("Location", "/api/v1/jobs/"+job.ID)
		return v1Respond(e, http.StatusCreated, jobRecord(*job), nil, nil)
	})

	api.GET("/comics/{id}/chapters/{chapterId}/pages/{pageId}/manga", func(e *core.RequestEvent) error {
		comicID := e.Request.PathValue("id")
		chapterID := e.Request.PathValue("chapterId")
		pageID := e.Request.PathValue("pageId")
		pages, err := s.Store.ListComicChapterPagesAccessible(e.Auth.Id, comicID, chapterID)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		for _, p := range pages {
			if p.ID == pageID {
				return v1Respond(e, http.StatusOK, comicMangaPageRecord(p), nil, nil)
			}
		}
		return writeV1Error(e, http.StatusNotFound, "not_found", "page not found")
	})

	// PUT .../excluded — toggle a page's persistent exclusion from visual
	// translation (covers, credits, ads). Body {excluded: bool}.
	api.PUT("/comics/{id}/chapters/{chapterId}/pages/{pageId}/excluded", func(e *core.RequestEvent) error {
		comicID := e.Request.PathValue("id")
		chapterID := e.Request.PathValue("chapterId")
		pageID := e.Request.PathValue("pageId")
		var body struct {
			Excluded bool `json:"excluded"`
		}
		if err := e.BindBody(&body); err != nil {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "invalid body")
		}
		if _, err := s.Store.GetOwnedComic(e.Auth.Id, comicID); err != nil {
			return notFoundOrForbidden(e, err)
		}
		pages, err := s.Store.ListComicChapterPagesAccessible(e.Auth.Id, comicID, chapterID)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		found := false
		for _, p := range pages {
			if p.ID == pageID {
				found = true
				break
			}
		}
		if !found {
			return writeV1Error(e, http.StatusNotFound, "not_found", "page not found")
		}
		if err := s.Store.SetComicPageExcluded(pageID, body.Excluded); err != nil {
			return notFoundOrForbidden(e, err)
		}
		// Re-derive the chapter status: excluding the last pending page can
		// complete it; including one can reopen it.
		if err := s.Store.UpdateComicChapterMangaStatus(chapterID); err != nil {
			slog.Warn("derive chapter manga status after exclusion toggle", "chapter", chapterID, "error", err)
		}
		pages, err = s.Store.ListComicChapterPagesAccessible(e.Auth.Id, comicID, chapterID)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		for _, p := range pages {
			if p.ID == pageID {
				return v1Respond(e, http.StatusOK, comicPageRecord(p), nil, nil)
			}
		}
		return writeV1Error(e, http.StatusNotFound, "not_found", "page not found")
	})

	api.GET("/comics/{id}/chapters/{chapterId}/pages/{pageId}/thumb", func(e *core.RequestEvent) error {
		return serveComicPageThumbnail(s, e, "original")
	})

	api.GET("/comics/{id}/chapters/{chapterId}/pages/{pageId}/thumb-translated", func(e *core.RequestEvent) error {
		return serveComicPageThumbnail(s, e, "translated")
	})

	api.GET("/comics/{id}/chapters/{chapterId}/pages/{pageId}/cleaned", func(e *core.RequestEvent) error {
		return serveComicPageVariant(s, e, "cleaned")
	})

	api.GET("/comics/{id}/chapters/{chapterId}/pages/{pageId}/translated", func(e *core.RequestEvent) error {
		return serveComicPageVariant(s, e, "translated")
	})

	// PUT .../translation — manual block edit: re-render only, against the
	// stored cleaned image. Never re-runs /process or the LLM.
	api.PUT("/comics/{id}/chapters/{chapterId}/pages/{pageId}/translation", func(e *core.RequestEvent) error {
		comicID := e.Request.PathValue("id")
		chapterID := e.Request.PathValue("chapterId")
		pageID := e.Request.PathValue("pageId")
		var body struct {
			Blocks []mangatranslate.Block `json:"blocks"`
		}
		if err := e.BindBody(&body); err != nil {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "invalid body")
		}
		if len(body.Blocks) == 0 {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "blocks is required")
		}
		comic, err := s.Store.GetOwnedComic(e.Auth.Id, comicID)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		mcfg, err := s.resolveMangaConfig(e.Auth.Id, comic)
		if err != nil {
			return e.InternalServerError("failed to resolve manga config", err)
		}
		if strings.TrimSpace(mcfg.Settings.ServerURL) == "" {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "visual processor not configured")
		}
		cleanedBlob, _, err := s.Store.ReadComicPageVariant(e.Auth.Id, comicID, chapterID, pageID, "cleaned")
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		client := s.newMangaClient(mcfg)
		finalB64, err := client.Render(e.Request.Context(), base64.StdEncoding.EncodeToString(cleanedBlob), body.Blocks, mcfg.Render)
		if err != nil {
			return writeV1Error(e, http.StatusBadGateway, "render_failed", err.Error())
		}
		blocksJSON, _ := json.Marshal(body.Blocks)
		if err := s.Store.SaveMangaPageBlocks(pageID, string(blocksJSON)); err != nil {
			return notFoundOrForbidden(e, err)
		}
		raw := strings.TrimSpace(finalB64)
		if i := strings.Index(raw, ","); i >= 0 {
			raw = raw[i+1:]
		}
		blob, derr := base64.StdEncoding.DecodeString(raw)
		if derr != nil {
			return e.InternalServerError("decode render result", derr)
		}
		if err := s.Store.SaveMangaPageTranslatedImage(pageID, blob, "image/jpeg"); err != nil {
			return e.InternalServerError("save render result", err)
		}
		pages, err := s.Store.ListComicChapterPagesAccessible(e.Auth.Id, comicID, chapterID)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		for _, p := range pages {
			if p.ID == pageID {
				return v1Respond(e, http.StatusOK, comicMangaPageRecord(p), nil, nil)
			}
		}
		return writeV1Error(e, http.StatusNotFound, "not_found", "page not found")
	})
}
