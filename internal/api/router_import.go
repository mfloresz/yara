package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbrouter "ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"translator-server/internal/epubimport"
	"translator-server/internal/store"
)

var chapterOrderRegex = regexp.MustCompile(`(\d+)`)

const previewCacheTTL = 30 * time.Minute

type previewCacheEntry struct {
	chapters  []sourceChapter
	createdAt time.Time
}

type importInfoCacheEntry struct {
	info      *sourceSnapshot
	createdAt time.Time
}

// normalizeImportURL returns a canonical key for a source URL so that the
// preview and the import requests (which may differ only in trailing slashes
// or query params) hit the same cache entry.
func normalizeImportURL(url string) string {
	u := strings.TrimSpace(url)
	u = strings.TrimSuffix(u, "/")
	return u
}

type sharedImportHandlers struct{}

var sharedImports = sharedImportHandlers{}

// importEpub: POST /novels:importEpub — multipart upload of an EPUB file.
func (sharedImportHandlers) importEpub(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		if err := e.Request.ParseMultipartForm(64 << 20); err != nil {
			return e.BadRequestError("invalid multipart", err)
		}
		file, header, err := e.Request.FormFile("file")
		if err != nil {
			return e.BadRequestError("file required", err)
		}
		defer file.Close()
		blob, err := io.ReadAll(file)
		if err != nil {
			return e.InternalServerError("failed to read file", err)
		}
		parsed, err := epubimport.Parse(blob, header.Filename)
		if err != nil {
			return e.BadRequestError("parse error", err)
		}
		sourceLang := strings.TrimSpace(e.Request.FormValue("sourceLanguage"))
		if sourceLang == "" {
			sourceLang = parsed.Language
		}
		targetLang := strings.TrimSpace(e.Request.FormValue("targetLanguage"))
		if sourceLang == "" || targetLang == "" {
			return e.BadRequestError("sourceLanguage and targetLanguage are required", nil)
		}
		chapters := make([]store.ImportedEpubChapter, len(parsed.Chapters))
		for i, ch := range parsed.Chapters {
			images := make([]store.ImportedNovelImage, len(ch.Images))
			for j, img := range ch.Images {
				images[j] = store.ImportedNovelImage{Alt: img.Alt, MimeType: img.MimeType, Blob: img.Blob}
			}
			chapters[i] = store.ImportedEpubChapter{Title: ch.Title, Content: ch.Content, Images: images}
		}
		mimeType := header.Header.Get("Content-Type")
		if mimeType == "" {
			mimeType = mime.TypeByExtension(".epub")
			if mimeType == "" {
				mimeType = "application/epub+zip"
			}
		}
		result, err := s.Store.ImportEpubNovel(&store.ImportEpubNovelInput{OwnerID: e.Auth.Id, FileName: header.Filename, FileBlob: blob, MimeType: mimeType, SourceTitle: parsed.Title, SourceAuthor: parsed.Author, SourceDescription: parsed.Description, SourceLanguage: sourceLang, TargetLanguage: targetLang, SourceSeries: parsed.Series, SourceNumber: parsed.Number, CoverBlob: parsed.CoverBlob, CoverMime: parsed.CoverMime, Chapters: chapters})
		if err != nil {
			return e.InternalServerError("failed to import epub", err)
		}
		body := map[string]any{"novel": s.novelResponse(&result.Novel), "epub": epubRecord(result.Epub), "chaptersImported": result.ChaptersImported}
		e.Response.Header().Set("Location", "/api/v1/novels/"+result.Novel.ID)
		return v1Respond(e, http.StatusCreated, body, nil, nil)
	}
}

func (sharedImportHandlers) importZip(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		if err := e.Request.ParseMultipartForm(256 << 20); err != nil {
			return e.BadRequestError("invalid multipart", err)
		}
		file, header, err := e.Request.FormFile("file")
		if err != nil {
			return e.BadRequestError("file required", err)
		}
		defer file.Close()
		blob, err := io.ReadAll(file)
		if err != nil {
			return e.InternalServerError("failed to read file", err)
		}
		reader, err := zip.NewReader(strings.NewReader(string(blob)), int64(len(blob)))
		if err != nil {
			return e.BadRequestError("invalid zip file", err)
		}
		rawEntries := make([]struct {
			name    string
			content []byte
		}, 0)
		// Image entries (jpg/png/gif/webp/svg anywhere in the archive) feed the
		// inline-image convention and run under their own budget, mirroring
		// epubimport's separate image limit; everything else keeps the 25MB
		// zip-bomb text guard. cover.* is the novel cover, not an inline
		// image, so it stays on the text path for the cover case below
		// (matched by basename because the root-folder prefix is only known
		// after this loop).
		type zipImage struct {
			name    string
			content []byte
		}
		var imageEntries []zipImage
		remainingText := epubimport.MaxDecompressedBytes
		remainingImages := epubimport.MaxImagesBytes
		for _, f := range reader.File {
			if f.FileInfo().IsDir() {
				continue
			}
			rc, openErr := f.Open()
			if openErr != nil {
				return e.InternalServerError("failed to read zip entry", openErr)
			}
			entryName := strings.TrimLeft(filepath.ToSlash(f.Name), "./")
			if imgMime := zipImageMime(entryName); imgMime != "" && !strings.HasPrefix(strings.ToLower(path.Base(entryName)), "cover.") {
				data, readErr := io.ReadAll(io.LimitReader(rc, epubimport.MaxImageBytes+1))
				rc.Close()
				if readErr != nil {
					return e.InternalServerError("failed to read zip entry", readErr)
				}
				if int64(len(data)) > epubimport.MaxImageBytes {
					return e.BadRequestError(fmt.Sprintf("image %s exceeds the %dMB per-image limit", entryName, epubimport.MaxImageBytes>>20), nil)
				}
				remainingImages -= int64(len(data))
				if remainingImages < 0 {
					return e.BadRequestError(fmt.Sprintf("zip images exceed the %dMB total limit", epubimport.MaxImagesBytes>>20), nil)
				}
				imageEntries = append(imageEntries, zipImage{name: entryName, content: data})
				continue
			}
			data, readErr := io.ReadAll(io.LimitReader(rc, remainingText+1))
			rc.Close()
			if readErr != nil {
				return e.InternalServerError("failed to read zip entry", readErr)
			}
			if int64(len(data)) > remainingText {
				return writeV1Error(e, http.StatusBadRequest, "validation_failed", "zip decompressed size exceeds 25MB limit")
			}
			remainingText -= int64(len(data))
			rawEntries = append(rawEntries, struct {
				name    string
				content []byte
			}{entryName, data})
		}
		prefix := detectZipRoot(rawEntries)
		var metadataJSON string
		var coverBlob []byte
		var coverMime string
		type zipFile struct {
			name    string
			content string
		}
		originals := map[string]zipFile{}
		translated := map[string]zipFile{}
		for _, e := range rawEntries {
			normalized := strings.TrimPrefix(e.name, prefix)
			slog.Debug("zip entry", "raw", e.name, "normalized", normalized)
			lower := strings.ToLower(normalized)
			switch {
			case lower == "metadata.json":
				metadataJSON = string(e.content)
			case strings.HasPrefix(lower, "cover."):
				coverBlob = e.content
				ext := strings.ToLower(filepath.Ext(normalized))
				switch ext {
				case ".jpg", ".jpeg":
					coverMime = "image/jpeg"
				case ".png":
					coverMime = "image/png"
				case ".gif":
					coverMime = "image/gif"
				case ".webp":
					coverMime = "image/webp"
				default:
					coverMime = "image/jpeg"
				}
			case strings.HasPrefix(lower, "originals/"):
				name := normalized[len("originals/"):]
				if name != "" {
					originals[name] = zipFile{name: name, content: string(e.content)}
				}
			case strings.HasPrefix(lower, "translated/"):
				name := normalized[len("translated/"):]
				// Empty files (0-byte placeholders) carry no translation: skip
				// them so we never invent a translated title from the filename.
				if name != "" && len(bytes.TrimSpace(e.content)) > 0 {
					translated[name] = zipFile{name: name, content: string(e.content)}
				}
			}
		}
		if metadataJSON == "" {
			return e.BadRequestError("metadata.json is required in the zip", nil)
		}
		if len(originals) == 0 {
			return e.BadRequestError("originals/ directory is required in the zip", nil)
		}
		type namedFile struct {
			name    string
			content string
			number  int
		}
		sorted := make([]namedFile, 0, len(originals))
		for name, f := range originals {
			sorted = append(sorted, namedFile{name: name, content: f.content, number: extractChapterOrder(name)})
		}
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].number < sorted[j].number
		})
		chapters := make([]store.ImportedZipChapter, 0, len(sorted))
		for idx, entry := range sorted {
			title := extractChapterTitle(entry.content, entry.name)
			origContent := contentAfterTitle(entry.content)
			transContent := ""
			transTitle := ""
			if t, ok := translated[entry.name]; ok && strings.TrimSpace(t.content) != "" {
				transContent = contentAfterTitle(t.content)
				transTitle = extractChapterTitle(t.content, entry.name)
			}
			chapters = append(chapters, store.ImportedZipChapter{
				Order:             idx + 1,
				Title:             title,
				TranslatedTitle:   transTitle,
				OriginalContent:   origContent,
				TranslatedContent: transContent,
			})
		}
		// Inline-image convention: chapter text may reference zip images via
		// [[IMG:file.jpg]] markers. The originals tree is canonical — each
		// distinct marker gets the token [[IMG-n]] in order of first
		// appearance — and the translated tree is rewritten with the same
		// mapping (markers unknown to the original are dropped).
		zipImages := map[string]zipImageContent{}
		for _, img := range imageEntries {
			base := path.Base(img.name)
			if _, exists := zipImages[base]; !exists {
				zipImages[base] = zipImageContent{mime: zipImageMime(img.name), content: img.content}
			}
		}
		for idx := range chapters {
			if err := applyZipImageMarkers(&chapters[idx], zipImages, sorted[idx].name); err != nil {
				return e.BadRequestError(err.Error(), nil)
			}
		}
		result, err := s.Store.ImportZipNovel(&store.ImportZipNovelInput{
			OwnerID:      e.Auth.Id,
			FileName:     header.Filename,
			FileBlob:     blob,
			MetadataJSON: metadataJSON,
			CoverBlob:    coverBlob,
			CoverMime:    coverMime,
			Chapters:     chapters,
		})
		if err != nil {
			return e.InternalServerError("failed to import zip novel", err)
		}
		body := map[string]any{"novel": s.novelResponse(&result.Novel), "chaptersImported": result.ChaptersImported}
		e.Response.Header().Set("Location", "/api/v1/novels/"+result.Novel.ID)
		return v1Respond(e, http.StatusCreated, body, nil, nil)
	}
}

// previewFromURL: POST /novels:previewFromUrl — fetch the chapter list without
// creating a novel.
func (sharedImportHandlers) previewFromURL(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			URL string `json:"url"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		if strings.TrimSpace(body.URL) == "" {
			return e.BadRequestError("url is required", nil)
		}
		info, err := s.fetchSourceSnapshot(e.Request.Context(), e.Auth.Id, body.URL)
		if err != nil {
			return writeV1Error(e, http.StatusBadRequest, "bad_request", parserErrorMessage(err))
		}
		// Cache the full list (with chapter URLs) so the subsequent import
		// request reuses it instead of re-scraping every chapter page.
		cacheKey := e.Auth.Id + ":" + normalizeImportURL(body.URL)
		s.importInfoCacheMu.Lock()
		s.importInfoCache[cacheKey] = importInfoCacheEntry{info: info, createdAt: time.Now()}
		s.importInfoCacheMu.Unlock()
		time.AfterFunc(previewCacheTTL, func() {
			s.importInfoCacheMu.Lock()
			defer s.importInfoCacheMu.Unlock()
			if entry, exists := s.importInfoCache[cacheKey]; exists {
				if time.Since(entry.createdAt) >= previewCacheTTL {
					delete(s.importInfoCache, cacheKey)
				}
			}
		})
		body2 := map[string]any{
			"title":         info.Title,
			"author":        info.Author,
			"description":   info.Description,
			"coverURL":      info.CoverURL,
			"totalChapters": len(info.Chapters),
			"sourceURL":     body.URL,
		}
		return v1Respond(e, http.StatusOK, body2, nil, nil)
	}
}

func (sharedImportHandlers) importFromURL(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			URL            string `json:"url"`
			SourceLanguage string `json:"sourceLanguage"`
			TargetLanguage string `json:"targetLanguage"`
			StartChapter   int    `json:"startChapter"`
			EndChapter     int    `json:"endChapter"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		if strings.TrimSpace(body.URL) == "" {
			return e.BadRequestError("url is required", nil)
		}
		sourceLang := strings.TrimSpace(body.SourceLanguage)
		if sourceLang == "" {
			sourceLang = "en"
		}
		targetLang := strings.TrimSpace(body.TargetLanguage)
		if targetLang == "" {
			targetLang = "es"
		}
		// Reuse the full chapter list cached by the preview request instead
		// of re-scraping every chapter page again.
		cacheKey := e.Auth.Id + ":" + normalizeImportURL(body.URL)
		s.importInfoCacheMu.RLock()
		cachedInfo, cached := s.importInfoCache[cacheKey]
		s.importInfoCacheMu.RUnlock()

		var info *sourceSnapshot
		var err error
		if cached {
			info = cachedInfo.info
			s.importInfoCacheMu.Lock()
			delete(s.importInfoCache, cacheKey)
			s.importInfoCacheMu.Unlock()
		} else {
			info, err = s.fetchSourceSnapshot(e.Request.Context(), e.Auth.Id, body.URL)
			if err != nil {
				return writeV1Error(e, http.StatusBadRequest, "bad_request", parserErrorMessage(err))
			}
		}
		startCh := body.StartChapter
		if startCh < 1 {
			startCh = 1
		}
		endCh := body.EndChapter
		if endCh < startCh || endCh > len(info.Chapters) {
			endCh = len(info.Chapters)
		}

		if startCh < 1 || startCh > len(info.Chapters) {
			return writeV1Error(e, http.StatusBadRequest, "validation_failed", "startChapter is out of range for this novel")
		}
		firstRef := info.Chapters[startCh-1]
		// The stored title comes from the chapter page first: TOC entries
		// sometimes prefix every chapter with the novel name, which would
		// store redundant text on every row.
		firstTitle, firstMarkdown, err := s.fetchChapterThroughScript(e.Request.Context(), e.Auth.Id, body.URL, firstRef.URL, firstRef.Title)
		if err != nil {
			return e.InternalServerError("failed to download first chapter", err)
		}
		result, err := s.Store.ImportUrlNovel(&store.ImportUrlNovelInput{
			OwnerID:           e.Auth.Id,
			URL:               body.URL,
			SourceLanguage:    sourceLang,
			TargetLanguage:    targetLang,
			SourceTitle:       info.Title,
			SourceAuthor:      info.Author,
			SourceDescription: info.Description,
			StartChapter:      startCh,
			EndChapter:        endCh,
		})
		if err != nil {
			return e.InternalServerError("failed to create novel", err)
		}
		chTitle := firstTitle
		if chTitle == "" {
			chTitle = firstRef.Title
		}
		if chTitle == "" {
			chTitle = fmt.Sprintf("Capítulo %d", startCh)
		}
		if _, err := s.Store.UpsertChapterWithoutStats(e.Auth.Id, result.Novel.ID, &store.Chapter{
			ChapterOrder:    startCh,
			Title:           chTitle,
			SourceKey:       firstRef.Key,
			OriginalContent: firstMarkdown,
			Status:          "pending",
		}); err != nil {
			return e.InternalServerError("failed to save chapter", err)
		}

		if info.CoverURL != "" {
			coverBlob, coverMime, coverErr := s.fetchCoverBlob(e.Request.Context(), e.Auth.Id, info.CoverURL)
			if coverErr != nil {
				slog.Warn("failed to download cover", "novel", result.Novel.ID, "error", coverErr)
			} else if err := s.Store.AttachCoverBlob(result.Novel.ID, coverBlob, coverMime); err != nil {
				slog.Warn("failed to attach cover", "novel", result.Novel.ID, "error", err)
			}
		}
		if err := s.Store.RecalculateNovelStats(result.Novel.ID); err != nil {
			slog.Warn("failed to recalculate novel stats", "novel", result.Novel.ID, "error", err)
		}
		remainingChapters := make([]store.DownloadChapterInfo, 0)
		for i := startCh; i < endCh; i++ {
			chURL := info.Chapters[i]
			chTitle := chURL.Title
			if chTitle == "" {
				chTitle = fmt.Sprintf("Capítulo %d", i+1)
			}
			remainingChapters = append(remainingChapters, store.DownloadChapterInfo{
				URL:       chURL.URL,
				Title:     chTitle,
				SourceKey: chURL.Key,
			})
		}
		var downloadJobID string
		if len(remainingChapters) > 0 {
			optionsJSON, _ := json.Marshal(map[string]any{
				"url":            body.URL,
				"chapters":       remainingChapters,
				"startOrder":     startCh + 1,
				"sourceLanguage": sourceLang,
				"targetLanguage": targetLang,
			})
			job := &store.Job{
				NovelID:       result.Novel.ID,
				Status:        "pending",
				Operation:     "download",
				ChapterIDs:    "[]",
				OptionsJSON:   string(optionsJSON),
				TotalChapters: len(remainingChapters),
			}
			if err := s.Store.CreateJob(e.Auth.Id, job); err != nil {
				slog.Error("failed to create download job", "novel", result.Novel.ID, "error", err)
			} else {
				if !s.enqueueJob(job.ID) {
					return e.Error(http.StatusServiceUnavailable, jobQueueFullMessage, nil)
				}
				downloadJobID = job.ID
			}
		}
		novel, err := s.Store.GetOwnedNovel(e.Auth.Id, result.Novel.ID)
		if err != nil {
			return e.InternalServerError("failed to reload novel", err)
		}
		resp := map[string]any{
			"novel":            s.novelResponse(novel),
			"chaptersImported": 1,
			"totalChapters":    len(info.Chapters),
		}
		if downloadJobID != "" {
			resp["downloadJob"] = map[string]any{
				"id":            downloadJobID,
				"totalChapters": len(remainingChapters),
			}
		}
		e.Response.Header().Set("Location", "/api/v1/novels/"+novel.ID)
		return v1Respond(e, http.StatusCreated, resp, nil, nil)
	}
}

// importIntoExisting: POST /novels/{id}/import-url — append chapters fetched
// from an arbitrary supported URL to an existing novel, ordered after
// everything the novel already stores. The novel's own source URL is left
// untouched: the appended chapters are one-shot additions that update-from-url
// will not re-discover, and update checks keep diffing the canonical source.
func (sharedImportHandlers) importIntoExisting(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			URL string `json:"url"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		if strings.TrimSpace(body.URL) == "" {
			return e.BadRequestError("url is required", nil)
		}
		novelID := e.Request.PathValue("id")
		novel, err := s.Store.GetOwnedNovel(e.Auth.Id, novelID)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		info, err := s.fetchSourceSnapshot(e.Request.Context(), e.Auth.Id, body.URL)
		if err != nil {
			return writeV1Error(e, http.StatusBadRequest, "bad_request", parserErrorMessage(err))
		}
		existingOrders, err := s.Store.GetExistingChapterOrders(e.Auth.Id, novelID)
		if err != nil {
			return e.InternalServerError("failed to get existing chapter orders", err)
		}
		existingKeys, err := s.Store.GetExistingChapterKeys(e.Auth.Id, novelID)
		if err != nil {
			return e.InternalServerError("failed to get existing chapter keys", err)
		}
		// Keyed identity only: diffNovelSnapshot's legacy title/order heuristic
		// pairs a snapshot against the novel's own source listing, and this
		// snapshot may come from a different site entirely — a TOC-position
		// order of 1 would then be dropped as a false duplicate of the novel's
		// first chapter. Chapters already stored under the same key (re-import
		// of the same story, or a chapter page of the novel's own source) are
		// skipped; everything else is appended.
		newChapters := make([]sourceChapter, 0, len(info.Chapters))
		seen := make(map[string]bool, len(info.Chapters))
		for _, ch := range info.Chapters {
			key := ch.Key
			if key == "" {
				key = ch.URL
			}
			if key != "" && (existingKeys[key] || seen[key]) {
				continue
			}
			if key != "" {
				seen[key] = true
			}
			newChapters = append(newChapters, ch)
		}
		if len(newChapters) == 0 {
			resp := map[string]any{
				"pendingChapters": 0,
				"totalChapters":   len(info.Chapters),
				"message":         "No hay capítulos nuevos: esa URL ya está guardada en esta novela.",
			}
			return v1Respond(e, http.StatusOK, resp, nil, nil)
		}
		// Append at the end: the stored orders are the truth for position and
		// the imported story reads after everything the novel already has, so
		// the site's own numbering never collides with the novel's.
		maxOrder := 0
		for order := range existingOrders {
			if order > maxOrder {
				maxOrder = order
			}
		}
		downloadChapters := make([]store.DownloadChapterInfo, 0, len(newChapters))
		for _, ch := range newChapters {
			maxOrder++
			title := ch.Title
			if title == "" {
				title = fmt.Sprintf("Capítulo %d", maxOrder)
			}
			// Inside an existing novel the chapter must name its own story, or
			// every appended one-shot would read "Chapter 1: ..." and blend
			// into the rest. Prefix with the source title unless the TOC entry
			// already carries it (some sites prefix every chapter).
			if info.Title != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(title)), strings.ToLower(info.Title)) {
				title = info.Title + ": " + title
			}
			downloadChapters = append(downloadChapters, store.DownloadChapterInfo{
				URL:       ch.URL,
				Title:     title,
				Order:     maxOrder,
				SourceKey: ch.Key,
			})
		}
		// opts.URL is the imported page, not the novel's source: the download
		// job resolves the parser script and the inter-fetch throttle from it.
		// titlePrefix makes the worker keep the story name on the persisted
		// titles — the page title normally wins over the TOC title, and the
		// page never carries the target novel's context.
		optionsJSON, _ := json.Marshal(map[string]any{
			"url":            body.URL,
			"chapters":       downloadChapters,
			"startOrder":     downloadChapters[0].Order,
			"sourceLanguage": novel.SourceLanguage,
			"targetLanguage": novel.TargetLanguage,
			"titlePrefix":    info.Title,
		})
		unlock, slotErr := s.admitNovelJob(e, novelID)
		if slotErr != nil {
			return slotErr
		}
		defer unlock()
		job := &store.Job{
			NovelID:       novelID,
			Status:        "pending",
			Operation:     "download",
			ChapterIDs:    "[]",
			OptionsJSON:   string(optionsJSON),
			TotalChapters: len(downloadChapters),
		}
		if err := s.Store.CreateJob(e.Auth.Id, job); err != nil {
			return e.InternalServerError("failed to create download job", err)
		}
		if !s.enqueueJob(job.ID) {
			return e.Error(http.StatusServiceUnavailable, jobQueueFullMessage, nil)
		}
		resp := map[string]any{
			"pendingChapters": len(downloadChapters),
			"downloadJobId":   job.ID,
			"totalChapters":   len(info.Chapters),
			"message":         fmt.Sprintf("Descarga iniciada. %d capítulos se añadirán al final de la novela en segundo plano.", len(downloadChapters)),
		}
		return v1Respond(e, http.StatusAccepted, resp, nil, nil)
	}
}

// novelCheckSummary is the projection the assistant's check tool consumes; the
// HTTP handler adds the snapshot fields (description, coverURL) on top.
type novelCheckSummary struct {
	Title           string `json:"title"`
	Author          string `json:"author"`
	CurrentChapters int    `json:"currentChapters"`
	TotalChapters   int    `json:"totalChapters"`
	NewChapters     int    `json:"newChapters"`
	FirstNewChapter int    `json:"firstNewChapter"`
	LastNewChapter  int    `json:"lastNewChapter"`
}

// importStoreError marks a store failure inside the shared import cores and
// carries the exact message the HTTP handler must render, so the handler keeps
// its per-read error strings while the agent tools map the same failures to
// tool-error text without re-deriving the taxonomy.
type importStoreError struct {
	msg string
	err error
}

func (e *importStoreError) Error() string { return e.msg + ": " + e.err.Error() }
func (e *importStoreError) Unwrap() error { return e.err }

func newImportStoreError(msg string, err error) error {
	return &importStoreError{msg: msg, err: err}
}

// errImportQueueFull marks a full job queue inside the shared import cores;
// the HTTP surface renders it as 503 + jobQueueFullMessage, as before.
var errImportQueueFull = errors.New("job queue full")

// mapImportCoreError renders the shared import cores' error taxonomy for the
// HTTP surface, preserving each path's original status code and message.
func mapImportCoreError(e *core.RequestEvent, err error) error {
	var storeErr *importStoreError
	if errors.As(err, &storeErr) {
		switch storeErr.msg {
		case "failed to get existing chapter keys", "failed to plan source keys", "failed to backfill source keys":
			return writeV1Error(e, http.StatusInternalServerError, "internal_error", storeErr.msg, v1ErrorDetail{Message: storeErr.err.Error()})
		default:
			return e.InternalServerError(storeErr.msg, storeErr.err)
		}
	}
	if errors.Is(err, errImportQueueFull) {
		return e.Error(http.StatusServiceUnavailable, jobQueueFullMessage, nil)
	}
	if errors.Is(err, errNovelBusy) {
		return e.Error(http.StatusConflict, novelBusyMessage, nil)
	}
	if errors.Is(err, errComicBusy) {
		return e.Error(http.StatusConflict, comicBusyMessage, nil)
	}
	return writeV1Error(e, http.StatusBadRequest, "bad_request", parserErrorMessage(err))
}

// runNovelUpdateCheck fetches the novel's source TOC (priming the preview
// cache so a follow-up update reuses it), diffs it against the stored chapters
// and records the check result on the novel. Shared by
// POST /novels/{id}/check-preview and the agent's check_novel_updates tool.
// Caller must have verified ownership and a non-empty novel.URL.
func (s *Server) runNovelUpdateCheck(ctx context.Context, userID string, novel *store.Novel) (*novelCheckSummary, *sourceSnapshot, error) {
	snapshot, err := s.fetchSourceSnapshot(ctx, userID, novel.URL)
	if err != nil {
		return nil, nil, err
	}
	cacheKey := userID + ":" + novel.ID
	s.previewCacheMu.Lock()
	s.previewCache[cacheKey] = previewCacheEntry{
		chapters:  snapshot.Chapters,
		createdAt: time.Now(),
	}
	s.previewCacheMu.Unlock()
	time.AfterFunc(previewCacheTTL, func() {
		s.previewCacheMu.Lock()
		defer s.previewCacheMu.Unlock()
		if entry, exists := s.previewCache[cacheKey]; exists {
			if time.Since(entry.createdAt) >= previewCacheTTL {
				delete(s.previewCache, cacheKey)
			}
		}
	})
	existingOrders, err := s.Store.GetExistingChapterOrders(userID, novel.ID)
	if err != nil {
		return nil, nil, newImportStoreError("failed to get existing chapter orders", err)
	}
	existingTitles, err := s.Store.GetExistingChapterURLs(userID, novel.ID)
	if err != nil {
		return nil, nil, newImportStoreError("failed to check existing chapters", err)
	}
	existingKeys, err := s.Store.GetExistingChapterKeys(userID, novel.ID)
	if err != nil {
		return nil, nil, newImportStoreError("failed to get existing chapter keys", err)
	}
	// Read-only: the backfill plan is computed in memory and never
	// persisted here. Persisting happens in update-from-url, the flow
	// that actually enqueues downloads.
	keyPlan, forceLegacy, err := s.legacySourceKeyPlan(userID, novel.ID, snapshot.Chapters)
	if err != nil {
		return nil, nil, newImportStoreError("failed to plan source keys", err)
	}
	newChapters, _ := diffNovelSnapshot(snapshot, mergeSourceKeys(existingKeys, keyPlan), existingOrders, existingTitles, forceLegacy)
	newAvailable := len(newChapters)
	// The order preview mirrors what updateFromURL will claim, so multi-part
	// chapters sharing one site number (e.g. "... 23-1", "... 23-2") are
	// reported with distinct orders.
	seen := make(map[int]bool, len(existingOrders))
	for o := range existingOrders {
		seen[o] = true
	}
	firstNew := 0
	lastNew := 0
	for i, ch := range newChapters {
		pos := claimChapterOrder(seen, chapterOrderOf(ch), i+1)
		if firstNew == 0 || pos < firstNew {
			firstNew = pos
		}
		if pos > lastNew {
			lastNew = pos
		}
	}
	if err := s.Store.UpdateNovelCheckResult(novel.ID, time.Now().Format(time.RFC3339), newAvailable); err != nil {
		slog.Warn("update novel check result", "novel", novel.ID, "error", err)
	}
	return &novelCheckSummary{
		Title:           snapshot.Title,
		Author:          snapshot.Author,
		CurrentChapters: len(existingTitles),
		TotalChapters:   len(snapshot.Chapters),
		NewChapters:     newAvailable,
		FirstNewChapter: firstNew,
		LastNewChapter:  lastNew,
	}, snapshot, nil
}

// checkPreview: GET /novels/{id}/update-preview (legacy) becomes
// POST /novels/{id}:checkPreview on v1 because the original writes
// lastCheckedAt and must not be a safe verb.
func (sharedImportHandlers) checkPreview(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		novelID := e.Request.PathValue("id")
		novel, err := s.Store.GetOwnedNovel(e.Auth.Id, novelID)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		if strings.TrimSpace(novel.URL) == "" {
			return e.BadRequestError("novel has no source URL", nil)
		}
		summary, snapshot, err := s.runNovelUpdateCheck(e.Request.Context(), e.Auth.Id, novel)
		if err != nil {
			return mapImportCoreError(e, err)
		}
		body := map[string]any{
			"title":           summary.Title,
			"author":          summary.Author,
			"description":     snapshot.Description,
			"coverURL":        snapshot.CoverURL,
			"sourceURL":       novel.URL,
			"currentChapters": summary.CurrentChapters,
			"totalChapters":   summary.TotalChapters,
			"newChapters":     summary.NewChapters,
			"firstNewChapter": summary.FirstNewChapter,
			"lastNewChapter":  summary.LastNewChapter,
		}
		return v1Respond(e, http.StatusOK, body, nil, nil)
	}
}

// novelUpdateResult carries what both updateNovelFromSource callers need: the
// enqueued download job (if any) and the chapter counts. ChaptersQueued == 0
// means the novel is already up to date (no job was created).
type novelUpdateResult struct {
	JobID           string
	TotalChapters   int
	ChaptersQueued  int
	FirstNewChapter int
	LastNewChapter  int
}

// updateNovelFromSource diffs the novel's source TOC against the stored
// chapters and enqueues a download job for the new ones inside the requested
// order range (0 = unbounded). Shared by POST /novels/{id}/update-from-url and
// the agent's update_novel_from_url tool. Caller must have verified ownership
// and a non-empty novel.URL; range validation stays with the callers so each
// keeps its own status mapping.
func (s *Server) updateNovelFromSource(ctx context.Context, userID string, novel *store.Novel, startChapter, endChapter int) (*novelUpdateResult, error) {
	novelID := novel.ID
	// The job row is created before the (synchronous) plan so a plan failure
	// — TOC fetch, parser, backfill — is recorded on the job instead of
	// vanishing into the HTTP error. The slot lock is held until the job is
	// enqueued or settled (defer below); afterwards the pending/running row
	// itself blocks rival admissions via HasActiveJobsForNovel.
	unlock, err := s.acquireNovelJobSlot(novelID)
	if err != nil {
		return nil, err // errNovelBusy — both callers map it
	}
	defer unlock()
	planOptionsJSON, _ := json.Marshal(map[string]any{
		"url":          novel.URL,
		"startChapter": startChapter,
		"endChapter":   endChapter,
	})
	job := &store.Job{
		NovelID:       novelID,
		Status:        "pending",
		Operation:     "download",
		ChapterIDs:    "[]",
		OptionsJSON:   string(planOptionsJSON),
		TotalChapters: 0,
	}
	if err := s.Store.CreateJob(userID, job); err != nil {
		return nil, newImportStoreError("failed to create download job", err)
	}
	failPlan := func(err error) (*novelUpdateResult, error) {
		s.failJob(job.ID, err, "plan")
		return nil, err
	}
	cacheKey := userID + ":" + novelID
	s.previewCacheMu.RLock()
	cached, found := s.previewCache[cacheKey]
	s.previewCacheMu.RUnlock()

	var chapters []sourceChapter
	if found {
		chapters = cached.chapters
		s.previewCacheMu.Lock()
		delete(s.previewCache, cacheKey)
		s.previewCacheMu.Unlock()
	} else {
		snapshot, err := s.fetchSourceSnapshot(ctx, userID, novel.URL)
		if err != nil {
			return failPlan(err)
		}
		chapters = snapshot.Chapters
	}
	existingOrders, err := s.Store.GetExistingChapterOrders(userID, novelID)
	if err != nil {
		return failPlan(newImportStoreError("failed to get existing chapter orders", err))
	}
	existingTitles, err := s.Store.GetExistingChapterURLs(userID, novelID)
	if err != nil {
		return failPlan(newImportStoreError("failed to check existing chapters", err))
	}
	existingKeys, err := s.Store.GetExistingChapterKeys(userID, novelID)
	if err != nil {
		return failPlan(newImportStoreError("failed to get existing chapter keys", err))
	}
	forceLegacy, err := s.backfillLegacySourceKeys(userID, novelID, chapters, existingKeys)
	if err != nil {
		return failPlan(newImportStoreError("failed to backfill source keys", err))
	}
	// The new/missing diff is shared with checkPreview; this flow only
	// applies the requested order range on top of it.
	newChapters, _ := diffNovelSnapshot(&sourceSnapshot{Chapters: chapters}, existingKeys, existingOrders, existingTitles, forceLegacy)
	sourceToDownload := make([]int, 0)
	for i, ch := range newChapters {
		pos := chapterOrderOf(ch)
		if pos <= 0 {
			pos = i + 1
		}
		if startChapter > 0 && pos < startChapter {
			continue
		}
		if endChapter > 0 && pos > endChapter {
			continue
		}
		sourceToDownload = append(sourceToDownload, i)
	}
	result := &novelUpdateResult{TotalChapters: len(chapters)}
	if len(sourceToDownload) == 0 {
		// Nothing new: the placeholder job has served its purpose — remove it
		// so an up-to-date novel leaves no job noise behind.
		if err := s.Store.DeleteJob(userID, job.ID); err != nil {
			slog.Warn("delete placeholder update job", "jobId", job.ID, "error", err)
			// Fallback: settle it so it cannot sit pending forever.
			if ue := s.Store.UpdateJob(job.ID, map[string]any{"status": "done"}); ue != nil {
				slog.Error("settle placeholder update job after delete failure", "jobId", job.ID, "error", ue)
			}
		}
		return result, nil
	}
	downloadChapters := make([]store.DownloadChapterInfo, 0, len(sourceToDownload))
	// seen starts from what is stored so multi-part chapters sharing one
	// site number get distinct orders via claimChapterOrder.
	seen := make(map[int]bool, len(existingOrders)+len(sourceToDownload))
	for o := range existingOrders {
		seen[o] = true
	}
	for _, srcIdx := range sourceToDownload {
		ch := newChapters[srcIdx]
		chOrder := claimChapterOrder(seen, chapterOrderOf(ch), srcIdx+1)
		chTitle := ch.Title
		if chTitle == "" {
			chTitle = fmt.Sprintf("Capítulo %d", chOrder)
		}
		downloadChapters = append(downloadChapters, store.DownloadChapterInfo{
			URL:       ch.URL,
			Title:     chTitle,
			Order:     chOrder,
			SourceKey: ch.Key,
		})
	}
	result.FirstNewChapter = downloadChapters[0].Order
	result.LastNewChapter = downloadChapters[len(downloadChapters)-1].Order
	optionsJSON, _ := json.Marshal(map[string]any{
		"url":            novel.URL,
		"chapters":       downloadChapters,
		"startOrder":     result.FirstNewChapter,
		"sourceLanguage": novel.SourceLanguage,
		"targetLanguage": novel.TargetLanguage,
	})
	// Two simultaneous updates of the same novel are rejected (one job per
	// novel policy): the slot acquired above is held until the planned
	// options are attached and the job enqueued, so a racing request cannot
	// slip past the active-jobs check.
	if err := s.Store.UpdateJobForUser(userID, job.ID, map[string]any{
		"optionsJson":   string(optionsJSON),
		"totalChapters": len(downloadChapters),
	}); err != nil {
		return failPlan(newImportStoreError("failed to plan download job", err))
	}
	if !s.enqueueJob(job.ID) {
		return nil, errImportQueueFull
	}
	result.JobID = job.ID
	result.ChaptersQueued = len(downloadChapters)
	return result, nil
}

func (sharedImportHandlers) updateFromURL(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			StartChapter int `json:"startChapter"`
			EndChapter   int `json:"endChapter"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		if body.StartChapter > 0 && body.EndChapter > 0 && body.StartChapter > body.EndChapter {
			return e.BadRequestError("invalid chapter range", nil)
		}
		novelID := e.Request.PathValue("id")
		novel, err := s.Store.GetOwnedNovel(e.Auth.Id, novelID)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		if strings.TrimSpace(novel.URL) == "" {
			return e.BadRequestError("novel has no source URL", nil)
		}
		result, err := s.updateNovelFromSource(e.Request.Context(), e.Auth.Id, novel, body.StartChapter, body.EndChapter)
		if err != nil {
			return mapImportCoreError(e, err)
		}
		if result.ChaptersQueued == 0 {
			resp := map[string]any{"chaptersAdded": 0, "chapters": []map[string]any{}, "totalChapters": result.TotalChapters, "message": "No hay capítulos nuevos. La novela ya está al día."}
			return v1Respond(e, http.StatusOK, resp, nil, nil)
		}
		resp := map[string]any{
			"chaptersAdded":   0,
			"chapters":        []map[string]any{},
			"totalChapters":   result.TotalChapters,
			"pendingChapters": result.ChaptersQueued,
			"downloadJobId":   result.JobID,
			"message":         fmt.Sprintf("Descarga iniciada. %d capítulos se están descargando en segundo plano.", result.ChaptersQueued),
		}
		return v1Respond(e, http.StatusAccepted, resp, nil, nil)
	}
}

func (sharedImportHandlers) redownloadFromURL(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			StartChapter int  `json:"startChapter"`
			EndChapter   int  `json:"endChapter"`
			Confirm      bool `json:"confirm"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		if body.StartChapter > 0 && body.EndChapter > 0 && body.StartChapter > body.EndChapter {
			return e.BadRequestError("invalid chapter range", nil)
		}
		novelID := e.Request.PathValue("id")
		novel, err := s.Store.GetOwnedNovel(e.Auth.Id, novelID)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		if strings.TrimSpace(novel.URL) == "" {
			return e.BadRequestError("novel has no source URL", nil)
		}
		existing, err := s.Store.ListChaptersAccessible(e.Auth.Id, novelID)
		if err != nil {
			return e.InternalServerError("failed to load chapters", err)
		}
		byOrder := make(map[int]store.Chapter, len(existing))
		byTitle := make(map[string]store.Chapter, len(existing))
		for _, ch := range existing {
			byOrder[ch.ChapterOrder] = ch
			if ch.Title != "" {
				byTitle[ch.Title] = ch
			}
		}

		// The first request (confirm=false) is a preview: it fetches the source
		// chapter list and, when original titles no longer line up with the
		// stored ones, asks the user to confirm before a job is created. The
		// confirmed request (confirm=true) reuses the cached list.
		cacheKey := e.Auth.Id + ":" + novelID + ":redownload"
		var chapters []sourceChapter
		loadFresh := func() error {
			snapshot, err := s.fetchSourceSnapshot(e.Request.Context(), e.Auth.Id, novel.URL)
			if err != nil {
				return writeV1Error(e, http.StatusBadRequest, "bad_request", parserErrorMessage(err))
			}
			chapters = snapshot.Chapters
			return nil
		}
		if !body.Confirm {
			if err := loadFresh(); err != nil {
				return err
			}
		} else {
			s.previewCacheMu.RLock()
			cached, ok := s.previewCache[cacheKey]
			s.previewCacheMu.RUnlock()
			if ok {
				chapters = cached.chapters
				s.previewCacheMu.Lock()
				delete(s.previewCache, cacheKey)
				s.previewCacheMu.Unlock()
			} else if err := loadFresh(); err != nil {
				return err
			}
		}

		plan := planRedownload(chapters, byOrder, byTitle, body.StartChapter, body.EndChapter)
		if len(plan.chapters) == 0 {
			resp := map[string]any{
				"pendingChapters": 0,
				"message":         "No se encontraron capítulos para re-descargar. Verifica que la novela tenga capítulos o que el rango sea válido.",
			}
			return v1Respond(e, http.StatusOK, resp, nil, nil)
		}
		if !body.Confirm && len(plan.mismatches) > 0 {
			// Cache the fresh list so the confirmed request does not re-scrape.
			s.previewCacheMu.Lock()
			s.previewCache[cacheKey] = previewCacheEntry{chapters: chapters, createdAt: time.Now()}
			s.previewCacheMu.Unlock()
			time.AfterFunc(previewCacheTTL, func() {
				s.previewCacheMu.Lock()
				defer s.previewCacheMu.Unlock()
				if entry, exists := s.previewCache[cacheKey]; exists {
					if time.Since(entry.createdAt) >= previewCacheTTL {
						delete(s.previewCache, cacheKey)
					}
				}
			})
			resp := map[string]any{
				"pendingChapters":   len(plan.chapters),
				"titleMismatches":   len(plan.mismatches),
				"needsConfirmation": true,
				"chapters":          plan.mismatches,
			}
			return v1Respond(e, http.StatusOK, resp, nil, nil)
		}

		// Serialize check + create + enqueue per novel so two concurrent
		// redownload requests cannot both pass the active-jobs check.
		unlockNovel := s.lockNovel(novelID)
		defer unlockNovel()

		activeJobs, err := s.Store.ListActiveNovelJobs(novelID)
		if err != nil {
			return e.InternalServerError("failed to check active jobs", err)
		}
		if len(activeJobs) > 0 {
			return e.Error(http.StatusConflict,
				"No se puede re-descargar: ya hay otro trabajo en curso para esta novela. Espera a que termine e inténtalo de nuevo.", nil)
		}

		optionsJSON, _ := json.Marshal(map[string]any{
			"url":            novel.URL,
			"chapters":       plan.chapters,
			"startOrder":     plan.chapters[0].Order,
			"sourceLanguage": novel.SourceLanguage,
			"targetLanguage": novel.TargetLanguage,
			"reDownload":     true,
		})
		job := &store.Job{
			NovelID:       novelID,
			Status:        "pending",
			Operation:     "download",
			ChapterIDs:    "[]",
			OptionsJSON:   string(optionsJSON),
			TotalChapters: len(plan.chapters),
		}
		if err := s.Store.CreateJob(e.Auth.Id, job); err != nil {
			return e.InternalServerError("failed to create download job", err)
		}
		if !s.enqueueJob(job.ID) {
			return e.Error(http.StatusServiceUnavailable, jobQueueFullMessage, nil)
		}
		resp := map[string]any{
			"pendingChapters": len(plan.chapters),
			"downloadJobId":   job.ID,
			"message":         fmt.Sprintf("Re-descarga iniciada. %d capítulos se actualizarán en segundo plano conservando sus traducciones.", len(plan.chapters)),
		}
		return v1Respond(e, http.StatusAccepted, resp, nil, nil)
	}
}

func (sharedImportHandlers) checkBatchUpdates(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		novels, err := s.Store.ListOwnedNovelsWithURL(e.Auth.Id)
		if err != nil {
			return e.InternalServerError("failed to list novels", err)
		}
		if len(novels) == 0 {
			resp := store.BatchCheckResponse{
				Results: []store.BatchCheckNovelResult{},
				Checked: 0, WithUpdates: 0, Errors: 0,
			}
			return v1Respond(e, http.StatusOK, resp, nil, nil)
		}
		supported := make([]store.Novel, 0, len(novels))
		for _, n := range novels {
			if s.parserSupportsURL(e.Auth.Id, n.URL) {
				supported = append(supported, n)
			}
		}
		if len(supported) == 0 {
			resp := store.BatchCheckResponse{
				Results: []store.BatchCheckNovelResult{},
				Checked: 0, WithUpdates: 0, Errors: 0,
			}
			return v1Respond(e, http.StatusOK, resp, nil, nil)
		}
		results := make([]store.BatchCheckNovelResult, 0, len(supported))
		checked := 0
		withUpdates := 0
		errCount := 0
		for i, novel := range supported {
			if i > 0 {
				// Space out requests across novels; the throttle bounds
				// (DOWNLOAD_MIN_DELAY_MS/MAX) are what the server uses
				// everywhere for site traffic.
				if err := s.sleepBetweenSourceFetches(e.Request.Context(), novel.URL); err != nil {
					break
				}
			}
			snapshot, err := s.fetchSourceSnapshot(e.Request.Context(), e.Auth.Id, novel.URL)
			if err != nil {
				errCount++
				results = append(results, store.BatchCheckNovelResult{
					NovelID: novel.ID, SourceTitle: novel.SourceTitle,
					Error: parserErrorMessage(err),
				})
				continue
			}
			existingOrders, err := s.Store.GetExistingChapterOrders(e.Auth.Id, novel.ID)
			if err != nil {
				errCount++
				results = append(results, store.BatchCheckNovelResult{
					NovelID: novel.ID, SourceTitle: novel.SourceTitle,
					Error: err.Error(),
				})
				continue
			}
			existingTitles, err := s.Store.GetExistingChapterURLs(e.Auth.Id, novel.ID)
			if err != nil {
				errCount++
				results = append(results, store.BatchCheckNovelResult{
					NovelID: novel.ID, SourceTitle: novel.SourceTitle,
					Error: err.Error(),
				})
				continue
			}
			existingKeys, err := s.Store.GetExistingChapterKeys(e.Auth.Id, novel.ID)
			if err != nil {
				errCount++
				results = append(results, store.BatchCheckNovelResult{
					NovelID: novel.ID, SourceTitle: novel.SourceTitle,
					Error: err.Error(),
				})
				continue
			}
			// Read-only like check-preview: plan the key migration in memory,
			// never persist it. Keys are persisted by the update flow that
			// enqueues downloads.
			keyPlan, forceLegacy, err := s.legacySourceKeyPlan(e.Auth.Id, novel.ID, snapshot.Chapters)
			if err != nil {
				errCount++
				results = append(results, store.BatchCheckNovelResult{
					NovelID: novel.ID, SourceTitle: novel.SourceTitle,
					Error: err.Error(),
				})
				continue
			}
			newCandidates, _ := diffNovelSnapshot(snapshot, mergeSourceKeys(existingKeys, keyPlan), existingOrders, existingTitles, forceLegacy)
			newCh := make([]store.DownloadChapterInfo, 0)
			newAvailable := 0
			firstNew := 0
			lastNew := 0
			startOrder := 0
			seen := make(map[int]bool, len(existingOrders)+len(newCandidates))
			for o := range existingOrders {
				seen[o] = true
			}
			for srcIdx, ch := range newCandidates {
				chNum := chapterOrderOf(ch)
				chOrder := claimChapterOrder(seen, chNum, srcIdx+1)
				newAvailable++
				if startOrder == 0 {
					startOrder = chOrder
				}
				if firstNew == 0 || chOrder < firstNew {
					firstNew = chOrder
				}
				if chOrder > lastNew {
					lastNew = chOrder
				}
				chTitle := ch.Title
				if chTitle == "" {
					chTitle = fmt.Sprintf("Capítulo %d", chOrder)
				}
				newCh = append(newCh, store.DownloadChapterInfo{
					URL:       ch.URL,
					Title:     chTitle,
					Order:     chOrder,
					SourceKey: ch.Key,
				})
			}
			checked++
			if err := s.Store.UpdateNovelCheckResult(novel.ID, time.Now().Format(time.RFC3339), newAvailable); err != nil {
				slog.Warn("update novel check result", "novel", novel.ID, "error", err)
			}
			if newAvailable > 0 {
				withUpdates++
			}
			if newAvailable == 0 {
				continue
			}
			results = append(results, store.BatchCheckNovelResult{
				NovelID:         novel.ID,
				SourceTitle:     novel.SourceTitle,
				SourceAuthor:    novel.SourceAuthor,
				CoverURL:        snapshot.CoverURL,
				NewChapters:     newAvailable,
				FirstNewChapter: firstNew,
				LastNewChapter:  lastNew,
				StartOrder:      startOrder,
				CurrentChapters: len(existingTitles),
				TotalChapters:   len(snapshot.Chapters),
				NewChapterInfo:  newCh,
			})
		}
		resp := store.BatchCheckResponse{
			Results: results, Checked: checked,
			WithUpdates: withUpdates, Errors: errCount,
		}
		return v1Respond(e, http.StatusOK, resp, nil, nil)
	}
}

func (sharedImportHandlers) batchUpdate(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			Selections []store.BatchUpdateSelection `json:"selections"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		if len(body.Selections) == 0 {
			return e.BadRequestError("selections required", nil)
		}
		for _, sel := range body.Selections {
			if sel.StartChapter > 0 && sel.EndChapter > 0 && sel.StartChapter > sel.EndChapter {
				return e.BadRequestError("invalid chapter range", nil)
			}
		}
		jobs := make([]store.BatchUpdateJobResult, 0, len(body.Selections))
		totalPending := 0
		for _, sel := range body.Selections {
			novel, err := s.Store.GetOwnedNovel(e.Auth.Id, sel.NovelID)
			if err != nil {
				continue
			}
			chaptersToDownload := sel.NewChapterInfo
			if sel.StartChapter > 0 || sel.EndChapter > 0 {
				filtered := make([]store.DownloadChapterInfo, 0)
				for _, ch := range sel.NewChapterInfo {
					order := ch.Order
					if order <= 0 {
						order = extractChapterOrder(ch.Title)
					}
					if order <= 0 {
						order = sel.StartOrder + len(filtered)
					}
					if sel.StartChapter > 0 && order < sel.StartChapter {
						continue
					}
					if sel.EndChapter > 0 && order > sel.EndChapter {
						continue
					}
					filtered = append(filtered, ch)
				}
				chaptersToDownload = filtered
			}
			if len(chaptersToDownload) == 0 {
				continue
			}
			firstOrder := chaptersToDownload[0].Order
			if firstOrder <= 0 {
				firstOrder = extractChapterOrder(chaptersToDownload[0].Title)
			}
			if firstOrder <= 0 {
				firstOrder = sel.StartOrder
			}
			optionsJSON, _ := json.Marshal(map[string]any{
				"url":            novel.URL,
				"chapters":       chaptersToDownload,
				"startOrder":     firstOrder,
				"sourceLanguage": novel.SourceLanguage,
				"targetLanguage": novel.TargetLanguage,
			})
			// One job per novel: skip novels that already have active work.
			unlock, slotErr := s.acquireNovelJobSlot(sel.NovelID)
			if slotErr != nil {
				continue
			}
			job := &store.Job{
				NovelID:       sel.NovelID,
				Status:        "pending",
				Operation:     "download",
				ChapterIDs:    "[]",
				OptionsJSON:   string(optionsJSON),
				TotalChapters: len(chaptersToDownload),
			}
			if err := s.Store.CreateJob(e.Auth.Id, job); err != nil {
				unlock()
				continue
			}
			enqueueFailed := !s.enqueueJob(job.ID)
			unlock()
			jobs = append(jobs, store.BatchUpdateJobResult{
				NovelID:         sel.NovelID,
				JobID:           job.ID,
				PendingChapters: len(chaptersToDownload),
				EnqueueFailed:   enqueueFailed,
			})
			if !enqueueFailed {
				totalPending += len(chaptersToDownload)
			}
		}
		resp := store.BatchUpdateResponse{
			Jobs: jobs, TotalPending: totalPending,
		}
		return v1Respond(e, http.StatusAccepted, resp, nil, nil)
	}
}

func (sharedImportHandlers) batchTranslatePreview(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		novels, err := s.Store.ListOwnedNovelsWithTranslationStats(e.Auth.Id)
		if err != nil {
			return e.InternalServerError("failed to list novels", err)
		}
		results := make([]store.BatchTranslateNovelResult, 0, len(novels))
		withPending := 0
		for _, novel := range novels {
			pendingChapters := novel.ChapterCount - novel.TranslatedCount
			if pendingChapters < 0 {
				pendingChapters = 0
			}
			hasOriginal := novel.OriginalCharCount > 0
			result := store.BatchTranslateNovelResult{
				NovelID:            novel.ID,
				SourceTitle:        novel.SourceTitle,
				SourceAuthor:       novel.SourceAuthor,
				CoverURL:           novel.CoverPath,
				PendingChapters:    pendingChapters,
				TotalChapters:      novel.ChapterCount,
				TranslatedCount:    novel.TranslatedCount,
				CompletedCount:     novel.CompletedCount,
				HasOriginalContent: hasOriginal,
			}
			if pendingChapters > 0 {
				withPending++
				results = append(results, result)
			}
		}
		resp := store.BatchTranslateResponse{
			Results:     results,
			TotalNovels: len(results),
			WithPending: withPending,
		}
		return v1Respond(e, http.StatusOK, resp, nil, nil)
	}
}

func (sharedImportHandlers) batchTranslate(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			Selections []store.BatchTranslateSelection `json:"selections"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		if len(body.Selections) == 0 {
			return e.BadRequestError("selections required", nil)
		}
		jobs := make([]store.BatchTranslateJobResult, 0, len(body.Selections))
		totalPending := 0
		for _, sel := range body.Selections {
			novel, err := s.Store.GetOwnedNovel(e.Auth.Id, sel.NovelID)
			if err != nil {
				continue
			}
			var chapterIDs []string
			if len(sel.ChapterIDs) > 0 {
				chapterIDs = sel.ChapterIDs
			} else {
				pending, err := s.Store.GetOwnedNovelChapterIDsByStatus(e.Auth.Id, sel.NovelID)
				if err != nil || len(pending) == 0 {
					continue
				}
				chapterIDs = pending
			}
			idsJSON, _ := json.Marshal(chapterIDs)
			// One job per novel: skip novels that already have active work.
			unlock, slotErr := s.acquireNovelJobSlot(sel.NovelID)
			if slotErr != nil {
				continue
			}
			job := &store.Job{
				NovelID:       sel.NovelID,
				Status:        "pending",
				Operation:     "translate",
				ChapterIDs:    string(idsJSON),
				TotalChapters: len(chapterIDs),
			}
			if err := s.Store.CreateJob(e.Auth.Id, job); err != nil {
				unlock()
				continue
			}
			if chapters, _, err := s.Store.LoadJobChapters(job); err == nil {
				chIDs := make([]string, 0, len(chapters))
				for _, chapter := range chapters {
					chIDs = append(chIDs, chapter.ID)
				}
				if err := s.Store.UpdateChaptersStatusFast(chIDs, "processing", ""); err != nil {
					slog.Warn("mark chapters processing for batch translate", "novel", sel.NovelID, "jobId", job.ID, "error", err)
				}
			}
			enqueueFailed := !s.enqueueJob(job.ID)
			unlock()
			if enqueueFailed {
				if err := s.Store.ReconcileProcessingChaptersForJob(job.ID); err != nil {
					slog.Warn("reconcile chapters after batch queue rejection", "jobId", job.ID, "error", err)
				}
			}
			jobs = append(jobs, store.BatchTranslateJobResult{
				NovelID:         sel.NovelID,
				JobID:           job.ID,
				PendingChapters: len(chapterIDs),
				EnqueueFailed:   enqueueFailed,
			})
			if !enqueueFailed {
				totalPending += len(chapterIDs)
			}
			_ = novel
		}
		resp := store.BatchTranslateStartResponse{
			Jobs: jobs, TotalPending: totalPending,
		}
		return v1Respond(e, http.StatusAccepted, resp, nil, nil)
	}
}

func (sharedImportHandlers) batchCheck(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		body := struct {
			NovelIDs []string `json:"novelIds"`
		}{}
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("invalid body", err)
		}
		if len(body.NovelIDs) == 0 {
			return e.BadRequestError("novelIds required", nil)
		}
		type checkResult struct {
			NovelID string `json:"novelId"`
			JobID   string `json:"jobId"`
			Error   string `json:"error,omitempty"`
		}
		results := make([]checkResult, 0, len(body.NovelIDs))
		for _, novelID := range body.NovelIDs {
			novel, err := s.Store.GetOwnedNovel(e.Auth.Id, novelID)
			if err != nil {
				continue
			}
			if novel.URL == "" {
				continue
			}
			optionsJSON, _ := json.Marshal(map[string]any{"url": novel.URL})
			// One job per novel: skip novels that already have active work.
			unlock, slotErr := s.acquireNovelJobSlot(novelID)
			if slotErr != nil {
				continue
			}
			job := &store.Job{
				NovelID:     novelID,
				Status:      "pending",
				Operation:   "check",
				OptionsJSON: string(optionsJSON),
			}
			if err := s.Store.CreateJob(e.Auth.Id, job); err != nil {
				unlock()
				continue
			}
			result := checkResult{NovelID: novelID, JobID: job.ID}
			if !s.enqueueJob(job.ID) {
				result.Error = jobQueueFullMessage
			}
			unlock()
			results = append(results, result)
		}
		resp := map[string]any{"jobs": results}
		return v1Respond(e, http.StatusAccepted, resp, nil, nil)
	}
}

func registerV1ImportRoutes(api *pbrouter.RouterGroup[*core.RequestEvent], s *Server) {
	// Import verbs at /novels/{action} (and /novels/{id}/{action}) — kept
	// under the /novels resource for discoverability. PocketBase's router
	// inherits Go's net/http pattern syntax which only supports {name}
	// wildcards, not the AIP-style {resource}:{action} colon form.
	api.POST("/novels/import-epub", sharedImports.importEpub(s))
	api.POST("/novels/import-zip", sharedImports.importZip(s))
	api.POST("/novels/preview-from-url", sharedImports.previewFromURL(s))
	api.POST("/novels/import-from-url", sharedImports.importFromURL(s))
	// checkPreview is POST: it writes lastCheckedAt and is not idempotent
	// (calling it twice advances the timestamp).
	api.POST("/novels/{id}/check-preview", sharedImports.checkPreview(s))
	api.POST("/novels/{id}/update-from-url", sharedImports.updateFromURL(s))
	api.POST("/novels/{id}/redownload-from-url", sharedImports.redownloadFromURL(s))
	// Appends chapters from an arbitrary supported URL to an existing novel
	// (one-shots/extras), ordered after the stored ones; unlike
	// /novels/import-from-url it never creates a novel.
	api.POST("/novels/{id}/import-url", sharedImports.importIntoExisting(s))
	// Batch operations: a list of novels is the input, and the response is a
	// job list. Grouped under /novels/batch/* to make the relationship to
	// the novel collection explicit.
	api.POST("/novels/batch-check", sharedImports.checkBatchUpdates(s))
	api.POST("/novels/batch-update", sharedImports.batchUpdate(s))
	api.POST("/novels/batch-translate-preview", sharedImports.batchTranslatePreview(s))
	api.POST("/novels/batch-translate", sharedImports.batchTranslate(s))
	api.POST("/novels/batch-check-scheduled", sharedImports.batchCheck(s))
}

func detectZipRoot(entries []struct {
	name    string
	content []byte
}) string {
	if len(entries) == 0 {
		return ""
	}
	candidate := entries[0].name
	for {
		idx := strings.IndexByte(candidate, '/')
		if idx < 0 {
			return ""
		}
		prefix := candidate[:idx+1]
		allMatch := true
		for _, e := range entries {
			if !strings.HasPrefix(e.name, prefix) {
				allMatch = false
				break
			}
		}
		if allMatch {
			if hasFileAtRoot(strings.TrimSuffix(prefix, "/"), entries) {
				return prefix
			}
			candidate = entries[0].name[idx+1:]
			continue
		}
		return ""
	}
}

func hasFileAtRoot(dir string, entries []struct {
	name    string
	content []byte
}) bool {
	for _, e := range entries {
		rest := strings.TrimPrefix(e.name, dir+"/")
		if rest != "" && strings.IndexByte(rest, '/') < 0 {
			if base := strings.ToLower(filepath.Base(rest)); base == "metadata.json" || strings.HasPrefix(base, "originals") || strings.HasPrefix(base, "translated") {
				return true
			}
		}
	}
	return false
}

// zipImageMime maps a zip entry name to its image mime type, or "" when the
// entry is not one of the supported inline image formats.
func zipImageMime(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	default:
		return ""
	}
}

type zipImageContent struct {
	mime    string
	content []byte
}

// reZipImageMarker matches the [[IMG:file.jpg]] authoring markers of the
// import-zip image convention.
var reZipImageMarker = regexp.MustCompile(`\[\[IMG:([^\[\]\n]+)\]\]`)

// applyZipImageMarkers rewrites an imported zip chapter's image markers into
// [[IMG-n]] tokens. The originals content is canonical: each distinct marker
// (order of first appearance) gets the next token number and its blob is
// collected; the translated content is rewritten with the same mapping and
// markers unknown to the original are dropped. Referencing an image that is
// not in the zip is an authoring error and fails the import.
func applyZipImageMarkers(ch *store.ImportedZipChapter, images map[string]zipImageContent, chapterFile string) error {
	nums := map[string]int{}
	var imgs []store.ImportedNovelImage
	for _, m := range reZipImageMarker.FindAllStringSubmatch(ch.OriginalContent, -1) {
		name := strings.TrimSpace(m[1])
		if name == "" {
			continue
		}
		if _, ok := nums[name]; ok {
			continue
		}
		blob, ok := images[name]
		if !ok {
			return fmt.Errorf("chapter file %q references [[IMG:%s]] but images/%s is not present in the zip", chapterFile, name, name)
		}
		nums[name] = len(nums) + 1
		imgs = append(imgs, store.ImportedNovelImage{MimeType: blob.mime, FileName: name, Blob: blob.content})
	}
	for name, num := range nums {
		token := fmt.Sprintf("[[IMG-%d]]", num)
		ch.OriginalContent = strings.ReplaceAll(ch.OriginalContent, "[[IMG:"+name+"]]", token)
		if ch.TranslatedContent != "" {
			ch.TranslatedContent = strings.ReplaceAll(ch.TranslatedContent, "[[IMG:"+name+"]]", token)
		}
	}
	if ch.TranslatedContent != "" {
		ch.TranslatedContent = reZipImageMarker.ReplaceAllString(ch.TranslatedContent, "")
	}
	ch.Images = imgs
	return nil
}

func extractChapterOrder(filename string) int {
	matches := chapterOrderRegex.FindStringSubmatch(filename)
	if len(matches) >= 2 {
		if n, err := strconv.Atoi(matches[1]); err == nil {
			return n
		}
	}
	return 0
}

// chapterOrderOf returns the chapter number to use for a parsed chapter.
//
// The order the snapshot builder stamped from the TOC position wins: a parser
// list is in reading order, and that stays true even when the site's titles
// carry a different numbering of their own. The title fallback only applies to
// hand-built slices that never went through a snapshot, and is only a
// heuristic: multi-part titles such as "Some Arc (3)" yield the part number,
// which collides with low orders already stored.
func chapterOrderOf(ch sourceChapter) int {
	if ch.Order > 0 {
		return ch.Order
	}
	return extractChapterOrder(ch.Title)
}

// claimChapterOrder resolves the (novel, chapter_order) unique collision caused
// by multi-part source chapters (e.g. "ASFTB 23 ... 1" and "ASFTB 23 ... 2"
// both parse to 23 via the first-number regex). The first claimant keeps the
// site number; later duplicates get the positional fallback when free,
// otherwise max(seen)+1. The returned order is marked in seen, so callers must
// seed seen as a copy of GetExistingChapterOrders and reuse the same map for
// the whole batch. ponytail: O(n) scan for max on collision only; batches are
// small (tens of chapters) so no index structure needed.
func claimChapterOrder(seen map[int]bool, want, fallback int) int {
	if want > 0 && !seen[want] {
		seen[want] = true
		return want
	}
	if fallback > 0 && !seen[fallback] {
		seen[fallback] = true
		return fallback
	}
	next := fallback
	if next <= 0 {
		next = 1
	}
	for seen[next] {
		next++
	}
	seen[next] = true
	return next
}

func extractChapterTitle(content, filename string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(content), "\n")
	first = strings.TrimSpace(first)
	first = strings.TrimLeft(first, "# ")
	first = stripMarkdown(first)
	first = strings.TrimSpace(first)
	if first != "" {
		return first
	}
	return filename
}

func stripMarkdown(s string) string {
	s = strings.ReplaceAll(s, "***", "")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "*", "")
	s = strings.ReplaceAll(s, "~~", "")
	s = strings.ReplaceAll(s, "`", "")
	return s
}

func contentAfterTitle(content string) string {
	_, rest, found := strings.Cut(strings.TrimSpace(content), "\n")
	if !found || rest == "" {
		return strings.TrimSpace(content)
	}
	return strings.TrimSpace(rest)
}

type redownloadMismatch struct {
	Order       int    `json:"order"`
	SourceTitle string `json:"sourceTitle"`
	StoredTitle string `json:"storedTitle"`
}

type redownloadPlan struct {
	chapters   []store.DownloadChapterInfo
	mismatches []redownloadMismatch
}

// planRedownload matches a fresh chapter list from the source site against the
// stored chapters (by order, falling back to title) and flags chapters whose
// source title no longer matches the stored one — a sign the source renumbered
// or replaced its chapters. Stored titles are the original ones: translated
// titles live in a separate field and re-downloads never touch them, so a
// mismatch here means the pairing of original content to chapters may have
// shifted.
func planRedownload(chapters []sourceChapter, byOrder map[int]store.Chapter, byTitle map[string]store.Chapter, startChapter, endChapter int) redownloadPlan {
	plan := redownloadPlan{chapters: make([]store.DownloadChapterInfo, 0)}
	scheduled := make(map[string]bool, len(chapters))
	for i, ch := range chapters {
		chNum := chapterOrderOf(ch)
		if chNum <= 0 {
			chNum = i + 1
		}
		if startChapter > 0 && chNum < startChapter {
			continue
		}
		if endChapter > 0 && chNum > endChapter {
			continue
		}
		existingCh, ok := byOrder[chNum]
		if !ok && ch.Title != "" {
			existingCh, ok = byTitle[ch.Title]
		}
		if !ok {
			// Not downloaded yet — new chapters are handled by update-from-url.
			continue
		}
		if scheduled[existingCh.ID] {
			// Another source entry (e.g. the second part sharing this site
			// number) already targets this record. Scheduling it again
			// would overwrite the first part's content with the second's.
			// The missing part is recovered via update-from-url instead.
			continue
		}
		scheduled[existingCh.ID] = true
		chTitle := ch.Title
		if chTitle == "" {
			chTitle = existingCh.Title
		}
		if chTitle == "" {
			chTitle = fmt.Sprintf("Capítulo %d", chNum)
		}
		plan.chapters = append(plan.chapters, store.DownloadChapterInfo{
			URL:       ch.URL,
			Title:     chTitle,
			Order:     chNum,
			ChapterID: existingCh.ID,
			SourceKey: ch.Key,
		})
		if ch.Title != "" && existingCh.Title != "" &&
			!strings.EqualFold(strings.TrimSpace(ch.Title), strings.TrimSpace(existingCh.Title)) {
			plan.mismatches = append(plan.mismatches, redownloadMismatch{
				Order:       chNum,
				SourceTitle: ch.Title,
				StoredTitle: existingCh.Title,
			})
		}
	}
	return plan
}
