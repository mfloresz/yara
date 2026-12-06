package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"translator-server/internal/ai"
	"translator-server/internal/mangatranslate"
	"translator-server/internal/store"
)

func mangaSourceLangName(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "ja", "ja-jp", "japanese":
		return "Japanese"
	case "ko", "korean":
		return "Korean"
	case "zh", "zh-cn", "zh-tw", "chinese", "ch":
		return "Chinese"
	case "en", "en-us", "en-gb", "english":
		return "English"
	case "fr", "french":
		return "French"
	case "es", "es-mx", "spanish":
		return "Spanish"
	case "it", "italian":
		return "Italian"
	case "de", "german":
		return "German"
	case "nl", "dutch":
		return "Dutch"
	case "ru", "russian":
		return "Russian"
	default:
		if strings.TrimSpace(code) == "" {
			return "Japanese"
		}
		return strings.TrimSpace(code)
	}
}

func mangaTargetLangName(code string) string {
	if strings.TrimSpace(code) == "" {
		return "Spanish"
	}
	return mangaSourceLangName(code)
}

type resolvedMangaConfig struct {
	Settings store.MangaVisualSettings
	Token    string
	OcrLang  string
	HdLimit  int
	ImgFmt   string
	Render   mangatranslate.RenderOpts
}

// resolveMangaConfig merges the user's global visual-processor settings with
// the per-comic overrides in comics.manga_options (global < comic). The
// server URL and token are always global.
func (s *Server) resolveMangaConfig(userID string, comic *store.Comic) (resolvedMangaConfig, error) {
	settings, err := s.Store.GetMangaSettings(userID)
	if err != nil {
		return resolvedMangaConfig{}, err
	}
	token, err := s.Store.GetMangaTokenPlaintext(userID)
	if err != nil {
		return resolvedMangaConfig{}, err
	}
	cfg := resolvedMangaConfig{Settings: settings, Token: token}
	ocr := settings.OcrLang
	if ocr == "" && comic != nil {
		ocr = store.OcrLangForSourceLanguage(comic.SourceLanguage)
	}
	cfg.OcrLang = store.NormalizeOcrLang(ocr)
	cfg.HdLimit = settings.HdLimit
	if cfg.HdLimit <= 0 {
		cfg.HdLimit = 1024
	}
	cfg.ImgFmt = store.NormalizeImgFmt(settings.ImgFmt)
	render := mangatranslate.RenderOpts{
		ImgFmt: cfg.ImgFmt, FontFamily: settings.FontFamily,
		FontSizeMax: settings.FontSizeMax, FontSizeMin: settings.FontSizeMin,
		Color: settings.FontColor, OutlineColor: settings.OutlineColor,
	}
	if settings.Outline != nil {
		render.Outline = *settings.Outline
	} else {
		render.Outline = true
	}
	if comic != nil && strings.TrimSpace(comic.MangaOptions) != "" && strings.TrimSpace(comic.MangaOptions) != "{}" {
		var opts store.ComicMangaOptions
		if err := json.Unmarshal([]byte(comic.MangaOptions), &opts); err == nil {
			if strings.TrimSpace(opts.OcrLang) != "" {
				cfg.OcrLang = store.NormalizeOcrLang(opts.OcrLang)
			}
			if opts.HdLimit != nil && *opts.HdLimit >= 0 {
				cfg.HdLimit = *opts.HdLimit
			}
			if strings.TrimSpace(opts.ImgFmt) != "" {
				cfg.ImgFmt = store.NormalizeImgFmt(opts.ImgFmt)
				render.ImgFmt = cfg.ImgFmt
			}
			if strings.TrimSpace(opts.FontFamily) != "" {
				render.FontFamily = opts.FontFamily
			}
			if opts.FontSizeMax != nil && *opts.FontSizeMax > 0 {
				render.FontSizeMax = *opts.FontSizeMax
			}
			if opts.FontSizeMin != nil && *opts.FontSizeMin > 0 {
				render.FontSizeMin = *opts.FontSizeMin
			}
			if strings.TrimSpace(opts.FontColor) != "" {
				render.Color = opts.FontColor
			}
			if strings.TrimSpace(opts.OutlineColor) != "" {
				render.OutlineColor = opts.OutlineColor
			}
			if opts.Outline != nil {
				render.Outline = *opts.Outline
			}
		}
	}
	cfg.Render = render
	return cfg, nil
}

func (s *Server) newMangaClient(cfg resolvedMangaConfig) *mangatranslate.Client {
	if s.MangaClientFactory != nil {
		return s.MangaClientFactory(cfg.Settings.ServerURL, cfg.Token)
	}
	return mangatranslate.NewClient(cfg.Settings.ServerURL, cfg.Token)
}

func mangaBlocksToJSON(blocks []mangatranslate.Block) string {
	if len(blocks) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(blocks)
	return string(b)
}

func mangaBlocksFromJSON(raw string) []mangatranslate.Block {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "[]" {
		return nil
	}
	var blocks []mangatranslate.Block
	if err := json.Unmarshal([]byte(raw), &blocks); err != nil {
		return nil
	}
	return blocks
}

// resolveMangaAISettings resolves the LLM provider used to translate comic
// OCR blocks: app defaults, overridden by the comic's AI options, overridden
// by the job's own provider/model. It also parses the comic glossary, which
// is injected into the block-translation prompt — essential for zh→es where
// names, sects, cultivation terms and honorifics must stay consistent.
func (s *Server) resolveMangaAISettings(comic *store.Comic, job *store.Job) (store.AISettings, []glossaryEntry, error) {
	appSettings, err := s.Store.GetAppSettings(job.OwnerID)
	if err != nil {
		return store.AISettings{}, nil, fmt.Errorf("get app settings: %w", err)
	}
	providerKey := appSettings.AI.Provider
	modelOverride := appSettings.AI.Model
	timeoutOverride := 0
	var glossary []glossaryEntry
	if comic != nil && strings.TrimSpace(comic.Glossary) != "" {
		if err := json.Unmarshal([]byte(comic.Glossary), &glossary); err != nil {
			slog.Warn("invalid glossary JSON in comic", "comicId", comic.ID, "error", err)
		}
	}
	if comic != nil && strings.TrimSpace(comic.AIOptions) != "" {
		var aiOptions comicAIOptions
		if err := json.Unmarshal([]byte(comic.AIOptions), &aiOptions); err == nil {
			if strings.TrimSpace(aiOptions.Provider) != "" {
				providerKey = strings.TrimSpace(aiOptions.Provider)
			}
			if strings.TrimSpace(aiOptions.Model) != "" {
				modelOverride = strings.TrimSpace(aiOptions.Model)
			}
			timeoutOverride = aiOptions.TimeoutMs
		}
	}
	if strings.TrimSpace(job.Provider) != "" {
		providerKey = strings.TrimSpace(job.Provider)
	}
	if strings.TrimSpace(job.Model) != "" {
		modelOverride = strings.TrimSpace(job.Model)
	}
	settings, err := s.Store.ResolveProviderAISettings(job.OwnerID, providerKey)
	if err != nil {
		return store.AISettings{}, nil, fmt.Errorf("resolve provider AI settings: %w", err)
	}
	if strings.TrimSpace(modelOverride) != "" {
		settings.Model = strings.TrimSpace(modelOverride)
		settings.CustomModel = strings.TrimSpace(modelOverride)
	}
	if timeoutOverride > 0 {
		settings.TimeoutMs = timeoutOverride
	}
	if strings.TrimSpace(settings.Model) == "" {
		if info, ok := ai.ProviderByID(settings.Provider); ok {
			settings.Model = info.DefaultModel
		}
	}
	return settings, glossary, nil
}

func buildMangaTranslatePrompt(srcName, dstName, glossaryText, extraContext string, dict map[string]string) (string, string) {
	system := fmt.Sprintf("You are an expert translator who translates %s to %s. You translate OCR'd comic text. Return ONLY a JSON object mapping block_0..block_N to translated text. No explanations. If a block is already in %s or gibberish, return it as-is.", srcName, dstName, dstName)
	if g := strings.TrimSpace(glossaryText); g != "" && g != "(sin glosario)" {
		system += "\nGlossary (use these exact terms — source -> target; keep names, titles and honorifics consistent with it):\n" + g
	}
	payload, _ := json.MarshalIndent(dict, "", "  ")
	user := strings.TrimSpace(extraContext + "\nTranslate this:\n" + string(payload))
	return system, user
}

func parseMangaTranslationJSON(raw string, n int) (map[string]string, error) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("model returned no JSON object")
	}
	var obj map[string]string
	if err := json.Unmarshal([]byte(raw[start:end+1]), &obj); err != nil {
		return nil, fmt.Errorf("parse translation JSON: %w", err)
	}
	return obj, nil
}

func (s *Server) translateMangaBlocks(ctx context.Context, provider ai.Provider, comic *store.Comic, glossaryText string, blocks []mangatranslate.Block) ([]mangatranslate.Block, error) {
	srcName := mangaSourceLangName(comic.SourceLanguage)
	dstName := mangaTargetLangName(comic.TargetLanguage)
	dict := make(map[string]string, len(blocks))
	for i, b := range blocks {
		dict[fmt.Sprintf("block_%d", i)] = b.Text
	}
	system, user := buildMangaTranslatePrompt(srcName, dstName, glossaryText, "", dict)
	maxRetries := 2
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		out, err := provider.TranslateText(ctx, ai.TranslateTextInput{
			SystemPrompt:    system,
			TextToTranslate: user,
			SourceLanguage:  comic.SourceLanguage,
			TargetLanguage:  comic.TargetLanguage,
			Options:         map[string]string{},
		})
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
		} else {
			parsed, perr := parseMangaTranslationJSON(out, len(blocks))
			if perr != nil {
				lastErr = perr
			} else {
				missing := false
				for i := range blocks {
					k := fmt.Sprintf("block_%d", i)
					v, ok := parsed[k]
					if !ok || strings.TrimSpace(v) == "" {
						missing = true
						break
					}
					blocks[i].Translation = strings.TrimSpace(v)
				}
				if !missing {
					return blocks, nil
				}
				lastErr = fmt.Errorf("model returned incomplete block translations")
			}
		}
		if attempt < maxRetries {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 500 * time.Millisecond):
			}
		}
	}
	return nil, lastErr
}

// processComicMangaJob runs a manga-translate job. Config comes from the
// scheduler plan when available (resolved once at dispatch); tests may call
// it with a nil plan and let it resolve here.
func (s *Server) processComicMangaJob(ctx context.Context, job *store.Job, plan *jobRunPlan) error {
	chapters, comic, err := s.Store.LoadComicJobChapters(job)
	if err != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]any{"status": "failed", "errorMessage": err.Error()}); ue != nil {
			slog.Error("update manga job status on load failure", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("load job chapters: %w", err)
	}
	if len(chapters) == 0 {
		if ue := s.Store.UpdateJob(job.ID, map[string]any{"status": "failed", "errorMessage": "job has no chapters"}); ue != nil {
			slog.Error("update manga job status on empty chapters", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("job %s has no chapters", job.ID)
	}
	var mcfg resolvedMangaConfig
	var jcfg store.AISettings
	var glossary []glossaryEntry
	if plan != nil && plan.manga != nil && plan.mangaAI != nil {
		mcfg = *plan.manga
		jcfg = *plan.mangaAI
		// Glossary is re-read from the comic snapshot in the plan; the AI
		// settings were already resolved against it at dispatch time.
		if comic != nil && strings.TrimSpace(comic.Glossary) != "" {
			_ = json.Unmarshal([]byte(comic.Glossary), &glossary)
		}
	} else {
		mcfg, err = s.resolveMangaConfig(job.OwnerID, comic)
		if err != nil {
			if ue := s.Store.UpdateJob(job.ID, map[string]any{"status": "failed", "errorMessage": err.Error()}); ue != nil {
				slog.Error("update manga job status on config failure", "jobId", job.ID, "error", ue)
			}
			return err
		}
		jcfg, glossary, err = s.resolveMangaAISettings(comic, job)
		if err != nil {
			if ue := s.Store.UpdateJob(job.ID, map[string]any{"status": "failed", "errorMessage": err.Error()}); ue != nil {
				slog.Error("update manga job status on AI config failure", "jobId", job.ID, "error", ue)
			}
			return err
		}
	}
	if strings.TrimSpace(mcfg.Settings.ServerURL) == "" {
		msg := "visual processor not configured: set the server URL in settings"
		_ = s.Store.UpdateJob(job.ID, map[string]any{"status": "failed", "errorMessage": msg})
		return fmt.Errorf("%s", msg)
	}
	provider, err := s.newAIProvider(jcfg, ai.SessionForJob(job.ID))
	if err != nil {
		msg := err.Error()
		if strings.TrimSpace(jcfg.APIKey) == "" {
			msg = fmt.Sprintf("AI API key not configured for provider %q. Set it in Ajustes > Proveedor de IA (the visual processor token is optional and unrelated)", jcfg.Provider)
		}
		if ue := s.Store.UpdateJob(job.ID, map[string]any{"status": "failed", "errorMessage": msg}); ue != nil {
			slog.Error("update manga job status on provider failure", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("%s", msg)
	}
	glossaryText := formatGlossary(glossary)
	client := s.newMangaClient(mcfg)
	var force bool
	var pageIDs map[string]bool
	if strings.TrimSpace(job.OptionsJSON) != "" {
		var opts map[string]any
		if jerr := json.Unmarshal([]byte(job.OptionsJSON), &opts); jerr == nil {
			if f, ok := opts["force"].(bool); ok {
				force = f
			}
			// Optional per-page run: only these pages are processed (the
			// editor's "translate this page" action). Absent = whole chapter.
			if raw, ok := opts["pageIds"].([]any); ok && len(raw) > 0 {
				pageIDs = make(map[string]bool, len(raw))
				for _, v := range raw {
					if id, ok := v.(string); ok && strings.TrimSpace(id) != "" {
						pageIDs[id] = true
					}
				}
				if len(pageIDs) == 0 {
					pageIDs = nil
				}
			}
		}
	}

	if err := s.Store.UpdateJob(job.ID, map[string]any{
		"status": "running", "operation": store.MangaJobOperation,
		"provider": jcfg.Provider, "model": effectiveModel(jcfg),
		"errorMessage": "", "totalChapters": len(chapters),
	}); err != nil {
		return fmt.Errorf("set job running: %w", err)
	}

	completed, failed := 0, 0
	var lastErr string
	for _, ch := range chapters {
		if err := ctx.Err(); err != nil {
			break
		}
		if uerr := s.Store.UpdateJobProgressFast(job.ID, map[string]any{"autoSegmentChapterTitle": ch.Title}); uerr != nil {
			slog.Warn("update manga job current chapter", "jobId", job.ID, "error", uerr)
		}
		cerr := s.processComicMangaChapter(ctx, client, provider, comic, glossaryText, mcfg, job.OwnerID, ch.ID, force, pageIDs)
		if ctx.Err() != nil {
			_ = s.Store.UpdateComicChapterStatusFast(ch.ID, store.ComicChapterPending, "")
			break
		}
		if cerr != nil {
			failed++
			lastErr = cerr.Error()
			slog.Error("manga chapter failed", "jobId", job.ID, "chapter", ch.ID, "error", cerr)
		} else {
			completed++
		}
		if uerr := s.Store.UpdateJobProgressFast(job.ID, map[string]any{"completedChapters": completed, "failedChapters": failed}); uerr != nil {
			slog.Warn("update manga job progress", "jobId", job.ID, "error", uerr)
		}
	}
	if err := s.Store.RecalculateComicStats(comic.ID); err != nil {
		slog.Error("recalculate comic stats at manga job end", "jobId", job.ID, "error", err)
	}
	if ctx.Err() != nil {
		return s.Store.UpdateJob(job.ID, map[string]any{"completedChapters": completed, "failedChapters": failed})
	}
	status := "done"
	if failed > 0 {
		status = "failed"
	}
	return s.Store.UpdateJob(job.ID, map[string]any{
		"status": status, "completedChapters": completed, "failedChapters": failed, "errorMessage": lastErr,
	})
}

func (s *Server) processComicMangaChapter(ctx context.Context, client *mangatranslate.Client, provider ai.Provider, comic *store.Comic, glossaryText string, mcfg resolvedMangaConfig, userID, chapterID string, force bool, pageIDs map[string]bool) error {
	pages, err := s.Store.ListComicChapterPagesAccessible(userID, comic.ID, chapterID)
	if err != nil {
		return err
	}
	if len(pages) == 0 {
		return fmt.Errorf("chapter has no pages")
	}
	anyDone := false
	anyFailed := false
	for _, p := range pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		explicit := pageIDs != nil && pageIDs[p.ID]
		if pageIDs != nil && !explicit {
			continue
		}
		if p.Excluded && !explicit {
			continue
		}
		if p.Excluded && explicit {
			// An explicit per-page run overrides a previous exclusion.
			if err := s.Store.SetComicPageExcluded(p.ID, false); err != nil {
				slog.Warn("clear page exclusion on explicit translate", "page", p.ID, "error", err)
			} else {
				p.Excluded = false
			}
		}
		if !force && p.MangaStatus == store.ComicPageStatusDone && strings.TrimSpace(p.TranslatedURL) != "" && p.HasBlocks {
			anyDone = true
			continue
		}
		if err := s.Store.SetMangaPageStatus(p.ID, store.ComicPageStatusProcessing, ""); err != nil {
			return err
		}
		if perr := s.processComicMangaPage(ctx, client, provider, comic, glossaryText, mcfg, userID, comic.ID, chapterID, p.ID); perr != nil {
			if ctx.Err() != nil {
				_ = s.Store.SetMangaPageStatus(p.ID, store.ComicPageStatusPending, "")
				return ctx.Err()
			}
			anyFailed = true
			_ = s.Store.SetMangaPageStatus(p.ID, store.ComicPageStatusFailed, perr.Error())
			slog.Warn("manga page failed, continuing with next", "page", p.ID, "error", perr)
			continue
		}
		anyDone = true
	}
	status := store.ComicChapterTranslated
	switch {
	case anyDone && anyFailed:
		status = store.ComicChapterPartial
	case anyDone:
		status = store.ComicChapterTranslated
	case anyFailed:
		status = store.ComicChapterFailed
		if ctx.Err() != nil {
			status = store.ComicChapterPending
		}
	default:
		// Nothing processed (every page excluded or filtered out): leave
		// the derived status to UpdateComicChapterMangaStatus below.
		status = store.ComicChapterDone
	}
	if err := s.Store.UpdateComicChapterStatusFast(chapterID, status, ""); err != nil {
		return err
	}
	if err := s.Store.UpdateComicChapterMangaStatus(chapterID); err != nil {
		slog.Warn("derive chapter manga status", "chapter", chapterID, "error", err)
	}
	if status == store.ComicChapterFailed {
		return fmt.Errorf("all pages failed")
	}
	return nil
}

func (s *Server) processComicMangaPage(ctx context.Context, client *mangatranslate.Client, provider ai.Provider, comic *store.Comic, glossaryText string, mcfg resolvedMangaConfig, userID, comicID, chapterID, pageID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	blob, _, err := s.Store.ReadComicPageBlob(userID, comicID, chapterID, pageID)
	if err != nil {
		return err
	}
	imgB64 := base64.StdEncoding.EncodeToString(blob)
	blocks, cleaned, err := client.Process(ctx, imgB64, mangaSourceLangName(comic.SourceLanguage), mcfg.OcrLang, mcfg.HdLimit, mcfg.ImgFmt)
	if err != nil {
		if strings.Contains(err.Error(), "524") && mcfg.HdLimit > 768 {
			slog.Warn("manga process 524, retrying with hd_limit 768", "page", pageID)
			blocks, cleaned, err = client.Process(ctx, imgB64, mangaSourceLangName(comic.SourceLanguage), mcfg.OcrLang, 768, mcfg.ImgFmt)
		}
		if err != nil {
			return err
		}
	}
	if len(blocks) == 0 {
		if err := s.Store.SaveMangaPageResult(pageID, "[]", cleaned, cleaned); err != nil {
			return err
		}
		return nil
	}
	translated, err := s.translateMangaBlocks(ctx, provider, comic, glossaryText, blocks)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("translate blocks: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	final, err := client.Render(ctx, cleaned, translated, mcfg.Render)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("render: %w", err)
	}
	if err := s.Store.SaveMangaPageResult(pageID, mangaBlocksToJSON(translated), cleaned, final); err != nil {
		return err
	}
	return nil
}
