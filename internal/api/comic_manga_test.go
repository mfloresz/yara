package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"translator-server/internal/ai"
	"translator-server/internal/mangatranslate"
	"translator-server/internal/store"
)

const tinyPNGb64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

type mockMangaAIProvider struct {
	lastSystemPrompt string
}

func (m *mockMangaAIProvider) TranslateTitle(ctx context.Context, in ai.TranslateTitleInput) (string, error) {
	return in.TitleOriginal, nil
}
func (m *mockMangaAIProvider) TranslateText(ctx context.Context, in ai.TranslateTextInput) (string, error) {
	m.lastSystemPrompt = in.SystemPrompt
	start := strings.Index(in.TextToTranslate, "{")
	if start < 0 {
		return `{"block_0":"TRAD"}`, nil
	}
	var dict map[string]string
	if err := json.Unmarshal([]byte(in.TextToTranslate[start:]), &dict); err != nil {
		return `{"block_0":"TRAD"}`, nil
	}
	out := map[string]string{}
	for k := range dict {
		out[k] = "TRAD-" + k
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}
func (m *mockMangaAIProvider) Refine(ctx context.Context, in ai.RefineInput) (ai.RefineOutput, error) {
	return ai.RefineOutput{}, nil
}
func (m *mockMangaAIProvider) Check(ctx context.Context, in ai.CheckInput) (ai.CheckOutput, error) {
	return ai.CheckOutput{Decision: "accept"}, nil
}
func (m *mockMangaAIProvider) GenerateGlossary(ctx context.Context, in ai.GenerateGlossaryInput) (ai.GenerateGlossaryOutput, error) {
	return ai.GenerateGlossaryOutput{}, nil
}

func mangaTestProcessor(t *testing.T, failSecondProcess bool) *httptest.Server {
	t.Helper()
	var processCalls int
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "device": "cpu", "providers": []string{}})
		case "/fonts":
			_ = json.NewEncoder(w).Encode(map[string]any{"fonts": []string{"ComicNeue-Bold"}})
		case "/process":
			processCalls++
			if failSecondProcess && processCalls == 2 {
				w.WriteHeader(500)
				_, _ = w.Write([]byte(`{"detail":"inpaint boom"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"blocks":        []mangatranslate.Block{{ID: 0, Xyxy: [4]int{1, 2, 10, 20}, Text: "hola"}},
				"cleaned_image": tinyPNGb64,
				"img_fmt":       "png",
			})
		case "/render":
			_ = json.NewEncoder(w).Encode(map[string]any{"final_image": tinyPNGb64, "img_fmt": "png"})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
}

func setupMangaComicWithPages(t *testing.T, env *apiTestEnv, alice authPayload, n int) (comicPayload, comicChapterPayload) {
	t.Helper()
	resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/comics", alice.Token, map[string]any{
		"sourceLanguage": "zh", "targetLanguage": "es", "sourceTitle": "Manga", "sourceAuthor": "Author",
	})
	assertStatus(t, resp, http.StatusCreated)
	var comic comicPayload
	decodeResponse(t, resp, &comic)

	resp = doJSONRequest(t, env.handler, http.MethodPost, fmt.Sprintf("/api/v1/comics/%s/chapters", comic.ID), alice.Token, map[string]any{"title": "Capítulo 1", "chapterOrder": 1})
	assertStatus(t, resp, http.StatusCreated)
	var ch comicChapterPayload
	decodeResponse(t, resp, &ch)

	png := tinyPNG(t)
	uploads := make([]store.ComicPageUpload, 0, n)
	for i := 1; i <= n; i++ {
		uploads = append(uploads, store.ComicPageUpload{Data: png, MimeType: "image/png", Order: i})
	}
	if err := env.store.ReplaceComicChapterPages(ch.ID, uploads); err != nil {
		t.Fatalf("replace pages: %v", err)
	}
	return comic, ch
}

func wireMangaMocks(env *apiTestEnv, srv *httptest.Server) *mockMangaAIProvider {
	mock := &mockMangaAIProvider{}
	env.server.NewAIProvider = func(s store.AISettings, _ string) (ai.Provider, error) {
		return mock, nil
	}
	env.server.MangaClientFactory = func(base, tok string) *mangatranslate.Client {
		return mangatranslate.NewClient(srv.URL, "")
	}
	return mock
}

func TestMangaSettingsCRUDAndTest(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-settings@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, false)
	defer srv.Close()
	wireMangaMocks(env, srv)

	putResp := doJSONRequest(t, env.handler, http.MethodPut, "/api/v1/manga-settings", alice.Token, map[string]any{
		"serverUrl": srv.URL, "ocrLang": "ch", "hdLimit": 1024, "imgFmt": "png",
	})
	assertStatus(t, putResp, http.StatusOK)
	var settings map[string]any
	decodeData(t, putResp, &settings)
	if settings["serverUrl"] != srv.URL {
		t.Fatalf("server url not saved: %v", settings)
	}

	tokResp := doJSONRequest(t, env.handler, http.MethodPut, "/api/v1/manga-settings/token", alice.Token, map[string]any{"token": "tok"})
	assertStatus(t, tokResp, http.StatusOK)
	var withTok map[string]any
	decodeData(t, tokResp, &withTok)
	if withTok["tokenConfigured"] != true {
		t.Fatalf("token not configured: %v", withTok)
	}
	if _, leaked := withTok["token"]; leaked {
		t.Fatalf("token leaked in settings response: %v", withTok)
	}

	testResp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/manga-settings/test", alice.Token, nil)
	assertStatus(t, testResp, http.StatusOK)
	var health map[string]any
	decodeData(t, testResp, &health)
	if health["ok"] != true {
		t.Fatalf("health not ok: %v", health)
	}
}

func TestMangaJobPartialAndRetrySkipsDone(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-job@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, true)
	defer srv.Close()
	wireMangaMocks(env, srv)

	if _, err := env.store.UpdateMangaSettings(alice.User.ID, store.MangaVisualSettings{ServerURL: srv.URL, OcrLang: "ch", HdLimit: 1024, ImgFmt: "png"}); err != nil {
		t.Fatalf("manga settings: %v", err)
	}

	comic, ch := setupMangaComicWithPages(t, env, alice, 3)
	job := &store.Job{ComicID: comic.ID, Status: "pending", Operation: store.MangaJobOperation, ChapterIDs: `["` + ch.ID + `"]`, TotalChapters: 1, OptionsJSON: "{}"}
	if err := env.store.CreateJob(alice.User.ID, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := env.server.processComicMangaJob(context.Background(), job, nil); err != nil {
		t.Fatalf("process manga job: %v", err)
	}
	updated, err := env.store.GetOwnedComicChapter(alice.User.ID, comic.ID, ch.ID)
	if err != nil {
		t.Fatalf("get chapter: %v", err)
	}
	if updated.Status != store.ComicChapterPartial {
		t.Fatalf("expected partial, got %q", updated.Status)
	}
	pages, err := env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	if err != nil {
		t.Fatalf("list pages: %v", err)
	}
	done, failed := 0, 0
	for _, p := range pages {
		switch p.MangaStatus {
		case store.ComicPageStatusDone:
			done++
		case store.ComicPageStatusFailed:
			failed++
		}
	}
	if done != 2 || failed != 1 {
		t.Fatalf("expected 2 done 1 failed, got %d done %d failed: %+v", done, failed, pages)
	}

	retry := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/jobs/"+job.ID+"/retry", alice.Token, nil)
	assertStatus(t, retry, http.StatusOK)
	stored, _ := env.store.GetJob(job.ID)
	stored.Status = "pending"
	_ = env.store.UpdateJob(stored.ID, map[string]any{"status": "pending"})
	if err := env.server.processComicMangaJob(context.Background(), stored, nil); err != nil {
		t.Fatalf("retry process: %v", err)
	}
	after, _ := env.store.GetOwnedComicChapter(alice.User.ID, comic.ID, ch.ID)
	if after.Status != store.ComicChapterTranslated {
		t.Fatalf("expected translated after retry, got %q", after.Status)
	}
}

func TestMangaPageRerender(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-rerender@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, false)
	defer srv.Close()
	wireMangaMocks(env, srv)

	if _, err := env.store.UpdateMangaSettings(alice.User.ID, store.MangaVisualSettings{ServerURL: srv.URL, OcrLang: "latin", HdLimit: 1024, ImgFmt: "png"}); err != nil {
		t.Fatalf("manga settings: %v", err)
	}
	comic, ch := setupMangaComicWithPages(t, env, alice, 1)
	job := &store.Job{ComicID: comic.ID, Status: "pending", Operation: store.MangaJobOperation, ChapterIDs: `["` + ch.ID + `"]`, TotalChapters: 1, OptionsJSON: "{}"}
	if err := env.store.CreateJob(alice.User.ID, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := env.server.processComicMangaJob(context.Background(), job, nil); err != nil {
		t.Fatalf("process: %v", err)
	}
	pages, _ := env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	if len(pages) != 1 {
		t.Fatalf("expected 1 page")
	}
	page := pages[0]
	getResp := doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/comics/"+comic.ID+"/chapters/"+ch.ID+"/pages/"+page.ID+"/manga", alice.Token, nil)
	assertStatus(t, getResp, http.StatusOK)
	var detail map[string]any
	decodeData(t, getResp, &detail)
	blocks, _ := detail["blocks"].([]any)
	if len(blocks) != 1 {
		t.Fatalf("expected 1 block: %v", detail)
	}
	putResp := doJSONRequest(t, env.handler, http.MethodPut, "/api/v1/comics/"+comic.ID+"/chapters/"+ch.ID+"/pages/"+page.ID+"/translation", alice.Token, map[string]any{
		"blocks": []any{map[string]any{"id": 0, "xyxy": []int{1, 2, 10, 20}, "text": "hola", "translation": "EDITADO"}},
	})
	assertStatus(t, putResp, http.StatusOK)
	var rerendered map[string]any
	decodeData(t, putResp, &rerendered)
	if rerendered["translatedUrl"] == "" {
		t.Fatalf("missing translatedUrl: %v", rerendered)
	}
}

func TestMangaGlossaryInPrompt(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-glossary@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, false)
	defer srv.Close()
	mock := wireMangaMocks(env, srv)

	if _, err := env.store.UpdateMangaSettings(alice.User.ID, store.MangaVisualSettings{ServerURL: srv.URL, OcrLang: "ch", HdLimit: 1024, ImgFmt: "png"}); err != nil {
		t.Fatalf("manga settings: %v", err)
	}
	comic, ch := setupMangaComicWithPages(t, env, alice, 1)

	// Per-comic glossary (zh→es): the block prompt must carry it verbatim.
	patch := doJSONRequest(t, env.handler, http.MethodPatch, "/api/v1/comics/"+comic.ID, alice.Token, map[string]any{
		"glossary": []any{map[string]any{"source": "林动", "target": "Lin Dong", "enabled": true}},
	})
	assertStatus(t, patch, http.StatusOK)

	job := &store.Job{ComicID: comic.ID, Status: "pending", Operation: store.MangaJobOperation, ChapterIDs: `["` + ch.ID + `"]`, TotalChapters: 1, OptionsJSON: "{}"}
	if err := env.store.CreateJob(alice.User.ID, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := env.server.processComicMangaJob(context.Background(), job, nil); err != nil {
		t.Fatalf("process: %v", err)
	}
	if !strings.Contains(mock.lastSystemPrompt, "Lin Dong") {
		t.Fatalf("glossary missing from block prompt: %q", mock.lastSystemPrompt)
	}
}

func TestMangaJobCreateEndpoint(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-create@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, false)
	defer srv.Close()
	wireMangaMocks(env, srv)

	if _, err := env.store.UpdateMangaSettings(alice.User.ID, store.MangaVisualSettings{ServerURL: srv.URL, OcrLang: "ch", HdLimit: 1024, ImgFmt: "png"}); err != nil {
		t.Fatalf("manga settings: %v", err)
	}
	comic, ch := setupMangaComicWithPages(t, env, alice, 1)

	// Eligible endpoint lists the downloaded chapter (before job creation
	// marks it processing).
	elig := doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/comics/"+comic.ID+"/chapters/eligible?operation=manga-translate", alice.Token, nil)
	assertStatus(t, elig, http.StatusOK)
	var eligible []map[string]any
	decodeData(t, elig, &eligible)
	if len(eligible) != 1 {
		t.Fatalf("expected 1 eligible chapter, got %v", eligible)
	}

	resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/comics/"+comic.ID+"/jobs", alice.Token, map[string]any{
		"chapterIds": []string{ch.ID},
		"operation":  store.MangaJobOperation,
	})
	assertStatus(t, resp, http.StatusCreated)
	if resp.Header().Get("Location") == "" {
		t.Fatalf("expected Location header on job create")
	}
	var job map[string]any
	decodeData(t, resp, &job)
	if job["operation"] != store.MangaJobOperation {
		t.Fatalf("unexpected job operation: %v", job)
	}
}

func TestComicPageThumbnails(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-thumbs@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, false)
	defer srv.Close()
	wireMangaMocks(env, srv)

	if _, err := env.store.UpdateMangaSettings(alice.User.ID, store.MangaVisualSettings{ServerURL: srv.URL, OcrLang: "ch", HdLimit: 1024, ImgFmt: "png"}); err != nil {
		t.Fatalf("manga settings: %v", err)
	}
	comic, ch := setupMangaComicWithPages(t, env, alice, 1)
	pages, _ := env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	page := pages[0]
	if page.ThumbnailURL == "" {
		t.Fatalf("expected thumbnailUrl on page record: %+v", page)
	}
	if page.TranslatedThumbnailURL != "" {
		t.Fatalf("translated thumbnail must be absent before translation: %+v", page)
	}

	thumb := doJSONRequest(t, env.handler, http.MethodGet, page.ThumbnailURL, alice.Token, nil)
	assertStatus(t, thumb, http.StatusOK)
	if ct := thumb.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected image/jpeg thumbnail, got %q", ct)
	}
	if thumb.Body.Len() == 0 {
		t.Fatalf("empty thumbnail body")
	}

	// The HTTP pages payload must carry thumbnailUrl too — the editor
	// renders from the shaper, not the store struct. Regression guard:
	// without it the filmstrip falls back to full-size page images.
	pagesResp := doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/comics/"+comic.ID+"/chapters/"+ch.ID+"/pages", alice.Token, nil)
	assertStatus(t, pagesResp, http.StatusOK)
	var httpPages []map[string]any
	decodeData(t, pagesResp, &httpPages)
	if len(httpPages) != 1 || httpPages[0]["thumbnailUrl"] == "" || httpPages[0]["thumbnailUrl"] == nil {
		t.Fatalf("pages payload missing thumbnailUrl: %v", httpPages)
	}

	// No translated variant yet.
	missing := doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/comics/"+comic.ID+"/chapters/"+ch.ID+"/pages/"+page.ID+"/thumb-translated", alice.Token, nil)
	assertStatus(t, missing, http.StatusNotFound)

	job := &store.Job{ComicID: comic.ID, Status: "pending", Operation: store.MangaJobOperation, ChapterIDs: `["` + ch.ID + `"]`, TotalChapters: 1, OptionsJSON: "{}"}
	if err := env.store.CreateJob(alice.User.ID, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := env.server.processComicMangaJob(context.Background(), job, nil); err != nil {
		t.Fatalf("process: %v", err)
	}
	pages, _ = env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	if pages[0].TranslatedThumbnailURL == "" {
		t.Fatalf("expected translatedThumbnailUrl after translation: %+v", pages[0])
	}
	translatedThumb := doJSONRequest(t, env.handler, http.MethodGet, pages[0].TranslatedThumbnailURL, alice.Token, nil)
	assertStatus(t, translatedThumb, http.StatusOK)
	if ct := translatedThumb.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected image/jpeg translated thumbnail, got %q", ct)
	}
}

func solidPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// Comic pages are tall and narrow: thumbnails must be width-driven (256px
// wide, height cropped at 384) or tall webtoon strips end up ~90px wide
// and blurry in the filmstrip.
func TestComicPageThumbnailDimensions(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-thumb-dims@example.com", "secret123", "Alice")

	resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/comics", alice.Token, map[string]any{
		"sourceLanguage": "zh", "targetLanguage": "es", "sourceTitle": "Tall", "sourceAuthor": "Author",
	})
	assertStatus(t, resp, http.StatusCreated)
	var comic comicPayload
	decodeResponse(t, resp, &comic)
	resp = doJSONRequest(t, env.handler, http.MethodPost, fmt.Sprintf("/api/v1/comics/%s/chapters", comic.ID), alice.Token, map[string]any{"title": "Capítulo 1", "chapterOrder": 1})
	assertStatus(t, resp, http.StatusCreated)
	var ch comicChapterPayload
	decodeResponse(t, resp, &ch)

	if err := env.store.ReplaceComicChapterPages(ch.ID, []store.ComicPageUpload{
		{Data: solidPNG(t, 800, 2400), MimeType: "image/png", Order: 1},
		{Data: solidPNG(t, 100, 150), MimeType: "image/png", Order: 2},
	}); err != nil {
		t.Fatalf("replace pages: %v", err)
	}
	pages, _ := env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	if len(pages) != 2 {
		t.Fatalf("expected 2 pages, got %d", len(pages))
	}

	thumb := doJSONRequest(t, env.handler, http.MethodGet, pages[0].ThumbnailURL, alice.Token, nil)
	assertStatus(t, thumb, http.StatusOK)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(thumb.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode thumb config: %v", err)
	}
	if cfg.Width != 256 || cfg.Height != 384 {
		t.Fatalf("tall page thumb = %dx%d, want 256x384", cfg.Width, cfg.Height)
	}

	// Never upscale: a small page keeps its native width.
	small := doJSONRequest(t, env.handler, http.MethodGet, pages[1].ThumbnailURL, alice.Token, nil)
	assertStatus(t, small, http.StatusOK)
	cfg, _, err = image.DecodeConfig(bytes.NewReader(small.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode small thumb config: %v", err)
	}
	if cfg.Width != 100 {
		t.Fatalf("small page thumb width = %d, want 100 (no upscale)", cfg.Width)
	}
}

func TestMangaExcludePageSkipsInJob(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-exclude@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, false)
	defer srv.Close()
	wireMangaMocks(env, srv)

	if _, err := env.store.UpdateMangaSettings(alice.User.ID, store.MangaVisualSettings{ServerURL: srv.URL, OcrLang: "ch", HdLimit: 1024, ImgFmt: "png"}); err != nil {
		t.Fatalf("manga settings: %v", err)
	}
	comic, ch := setupMangaComicWithPages(t, env, alice, 3)
	pages, _ := env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	excludedPage := pages[1]

	// Exclude via HTTP (the editor's toggle).
	resp := doJSONRequest(t, env.handler, http.MethodPut, "/api/v1/comics/"+comic.ID+"/chapters/"+ch.ID+"/pages/"+excludedPage.ID+"/excluded", alice.Token, map[string]any{"excluded": true})
	assertStatus(t, resp, http.StatusOK)
	var updated map[string]any
	decodeData(t, resp, &updated)
	if updated["excluded"] != true {
		t.Fatalf("expected excluded=true in response: %v", updated)
	}

	job := &store.Job{ComicID: comic.ID, Status: "pending", Operation: store.MangaJobOperation, ChapterIDs: `["` + ch.ID + `"]`, TotalChapters: 1, OptionsJSON: "{}"}
	if err := env.store.CreateJob(alice.User.ID, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := env.server.processComicMangaJob(context.Background(), job, nil); err != nil {
		t.Fatalf("process: %v", err)
	}
	pages, _ = env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	for i, p := range pages {
		if p.ID == excludedPage.ID {
			if !p.Excluded || p.MangaStatus == store.ComicPageStatusDone || p.TranslatedURL != "" {
				t.Fatalf("excluded page %d was processed: %+v", i, p)
			}
		} else if p.MangaStatus != store.ComicPageStatusDone {
			t.Fatalf("page %d expected done, got %+v", i, p)
		}
	}
	// Excluded pages don't block the chapter's translated derivation.
	chapter, _ := env.store.GetOwnedComicChapter(alice.User.ID, comic.ID, ch.ID)
	if chapter.Status != store.ComicChapterTranslated {
		t.Fatalf("expected translated (excluded ignored), got %q", chapter.Status)
	}
}

func TestMangaTranslateSinglePage(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-single@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, false)
	defer srv.Close()
	wireMangaMocks(env, srv)

	if _, err := env.store.UpdateMangaSettings(alice.User.ID, store.MangaVisualSettings{ServerURL: srv.URL, OcrLang: "ch", HdLimit: 1024, ImgFmt: "png"}); err != nil {
		t.Fatalf("manga settings: %v", err)
	}
	comic, ch := setupMangaComicWithPages(t, env, alice, 3)
	pages, _ := env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	target := pages[1]

	opts := fmt.Sprintf(`{"pageIds":["%s"]}`, target.ID)
	job := &store.Job{ComicID: comic.ID, Status: "pending", Operation: store.MangaJobOperation, ChapterIDs: `["` + ch.ID + `"]`, TotalChapters: 1, OptionsJSON: opts}
	if err := env.store.CreateJob(alice.User.ID, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := env.server.processComicMangaJob(context.Background(), job, nil); err != nil {
		t.Fatalf("process: %v", err)
	}
	pages, _ = env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	for i, p := range pages {
		wantDone := p.ID == target.ID
		if wantDone && p.MangaStatus != store.ComicPageStatusDone {
			t.Fatalf("target page %d expected done, got %+v", i, p)
		}
		if !wantDone && p.MangaStatus == store.ComicPageStatusDone {
			t.Fatalf("page %d should not have been processed: %+v", i, p)
		}
	}
	chapter, _ := env.store.GetOwnedComicChapter(alice.User.ID, comic.ID, ch.ID)
	if chapter.Status != store.ComicChapterPartial {
		t.Fatalf("expected partial after single-page run, got %q", chapter.Status)
	}
}

// End-to-end: the editor's "translate this page" posts pageIds in options;
// the HTTP handler must persist them into options_json and the scheduler-
// dispatched worker must honor them (only the target page processed).
func TestMangaSinglePageViaHTTPJob(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-single-http@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, false)
	defer srv.Close()
	wireMangaMocks(env, srv)

	if _, err := env.store.UpdateMangaSettings(alice.User.ID, store.MangaVisualSettings{ServerURL: srv.URL, OcrLang: "ch", HdLimit: 1024, ImgFmt: "png"}); err != nil {
		t.Fatalf("manga settings: %v", err)
	}
	comic, ch := setupMangaComicWithPages(t, env, alice, 3)
	pages, _ := env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	target := pages[1]

	resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/comics/"+comic.ID+"/jobs", alice.Token, map[string]any{
		"chapterIds": []string{ch.ID},
		"operation":  store.MangaJobOperation,
		"options":    map[string]any{"pageIds": []string{target.ID}},
	})
	assertStatus(t, resp, http.StatusCreated)
	var created map[string]any
	decodeData(t, resp, &created)
	jobID, _ := created["id"].(string)
	if jobID == "" {
		t.Fatalf("missing job id: %v", created)
	}
	stored, err := env.store.GetJob(jobID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if !strings.Contains(stored.OptionsJSON, target.ID) {
		t.Fatalf("pageIds not persisted in options_json: %s", stored.OptionsJSON)
	}

	// The scheduler dispatches asynchronously in the test env; wait for the
	// target page to finish, then assert the others were left alone.
	deadline := time.Now().Add(15 * time.Second)
	for {
		pages, _ = env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
		if pages[1].MangaStatus == store.ComicPageStatusDone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for target page: %+v", pages)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Give any (buggy) extra processing a chance to show up.
	time.Sleep(500 * time.Millisecond)
	pages, _ = env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	for i, p := range pages {
		wantDone := p.ID == target.ID
		if wantDone && p.MangaStatus != store.ComicPageStatusDone {
			t.Fatalf("target page %d expected done, got %+v", i, p)
		}
		if !wantDone && p.MangaStatus == store.ComicPageStatusDone {
			t.Fatalf("page %d should not have been processed: %+v", i, p)
		}
	}
}

func TestMangaExplicitPageClearsExclusion(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-manga-explicit@example.com", "secret123", "Alice")
	srv := mangaTestProcessor(t, false)
	defer srv.Close()
	wireMangaMocks(env, srv)

	if _, err := env.store.UpdateMangaSettings(alice.User.ID, store.MangaVisualSettings{ServerURL: srv.URL, OcrLang: "ch", HdLimit: 1024, ImgFmt: "png"}); err != nil {
		t.Fatalf("manga settings: %v", err)
	}
	comic, ch := setupMangaComicWithPages(t, env, alice, 1)
	pages, _ := env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	page := pages[0]
	if err := env.store.SetComicPageExcluded(page.ID, true); err != nil {
		t.Fatalf("exclude page: %v", err)
	}

	opts := fmt.Sprintf(`{"pageIds":["%s"]}`, page.ID)
	job := &store.Job{ComicID: comic.ID, Status: "pending", Operation: store.MangaJobOperation, ChapterIDs: `["` + ch.ID + `"]`, TotalChapters: 1, OptionsJSON: opts}
	if err := env.store.CreateJob(alice.User.ID, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := env.server.processComicMangaJob(context.Background(), job, nil); err != nil {
		t.Fatalf("process: %v", err)
	}
	pages, _ = env.store.ListComicChapterPagesAccessible(alice.User.ID, comic.ID, ch.ID)
	if pages[0].Excluded || pages[0].MangaStatus != store.ComicPageStatusDone {
		t.Fatalf("explicit run should clear exclusion and translate: %+v", pages[0])
	}
}
