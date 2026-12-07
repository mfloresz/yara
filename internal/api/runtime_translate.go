package api

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"translator-server/internal/ai"
	"translator-server/internal/epubimport"
	"translator-server/internal/store"
)

type jobContext struct {
	mu                sync.Mutex
	jobID             string
	runCtx            context.Context
	novel             *store.Novel
	chapters          []store.Chapter
	cfg               resolvedJobConfig
	provider          ai.Provider
	titleProvider     ai.Provider
	decision          ai.DecisionChecker
	glossaryText      string
	baseSystemPrompt  string
	titleSystemPrompt string
	statsDirty        bool
	pendingSegIndex   int
	pendingSegDone    int
	pendingSegTotal   int
	pendingSegActive  bool
	pendingSegChapter string
	pendingSegTitle   string
	dirty             bool
	completed         int
	failed            int
	lastError         string
	lastErr           error
	lastFlush         time.Time
}

// buildJobContext assembles the per-run job context from a pre-resolved
// config: the scheduler resolved cfg (and the novel) once at dispatch time so
// the reserved provider keys match the providers actually used here.
func (s *Server) buildJobContext(ctx context.Context, job *store.Job, novel *store.Novel, cfg resolvedJobConfig) (*jobContext, error) {
	chapters, _, err := s.Store.LoadJobChapters(job)
	if err != nil {
		return nil, fmt.Errorf("load job chapters: %w", err)
	}
	provider, err := s.newAIProvider(cfg.AI, ai.SessionForJob(job.ID))
	if err != nil {
		return nil, fmt.Errorf("new AI provider: %w", err)
	}
	var titleProvider ai.Provider
	if cfg.TitleAI != nil {
		tp, err := s.newAIProvider(*cfg.TitleAI, ai.SessionForJob(job.ID))
		if err != nil {
			slog.Warn("failed to create title provider, will fallback to content provider", "err", err)
		} else {
			titleProvider = tp
		}
	}
	var decision ai.DecisionChecker
	if cfg.CheckAI != nil {
		if strings.TrimSpace(cfg.CheckAI.APIKey) == "" {
			slog.Warn("decision check model configured without an OpenRouter API key, using content provider check", "model", cfg.CheckAI.Model)
		} else {
			decision = &ai.DecisionClient{
				APIKey:  cfg.CheckAI.APIKey,
				BaseURL: cfg.CheckAI.BaseURL,
				Timeout: time.Duration(cfg.CheckAI.TimeoutMs) * time.Millisecond,
			}
		}
	}
	glossaryText := formatGlossary(cfg.Glossary)
	baseValues := map[string]string{
		"{SOURCE_LANG}": novel.SourceLanguage,
		"{TARGET_LANG}": novel.TargetLanguage,
		"{GLOSSARY}":    glossaryText,
		"{TEXT}":        "",
	}
	baseSystemPrompt := strings.TrimSpace(fillPrompt(cfg.Prompts.Translation.SystemPrompt, baseValues))
	titleSystemPrompt := strings.TrimSpace(fillPrompt(cfg.Prompts.Title.SystemPrompt, baseValues))
	return &jobContext{
		jobID:             job.ID,
		runCtx:            ctx,
		novel:             novel,
		chapters:          chapters,
		cfg:               cfg,
		provider:          provider,
		titleProvider:     titleProvider,
		decision:          decision,
		glossaryText:      glossaryText,
		baseSystemPrompt:  baseSystemPrompt,
		titleSystemPrompt: titleSystemPrompt,
	}, nil
}

func (jc *jobContext) markDirty() {
	jc.mu.Lock()
	jc.dirty = true
	jc.mu.Unlock()
}

func (jc *jobContext) markStatsDirty() {
	jc.mu.Lock()
	jc.statsDirty = true
	jc.mu.Unlock()
}

// jobProgressFlushInterval throttles job-row writes: the worker reports every
// segment/chapter result but the UI polls the jobs endpoints, so persisting
// more often than ~twice a second only rewrites the job row (chapter_ids
// included) for no visible effect. The final counts are written by UpdateJob
// at job end regardless, so a suppressed last flush is never lost.
const jobProgressFlushInterval = 500 * time.Millisecond

func (jc *jobContext) flushProgress(s *Server) {
	jc.mu.Lock()
	if !jc.dirty || time.Since(jc.lastFlush) < jobProgressFlushInterval {
		jc.mu.Unlock()
		return
	}
	patch := map[string]interface{}{
		"completedChapters":         jc.completed,
		"failedChapters":            jc.failed,
		"errorMessage":              jc.lastError,
		"autoSegmentActive":         jc.pendingSegActive,
		"autoSegmentCount":          jc.pendingSegTotal,
		"autoSegmentCurrentIndex":   jc.pendingSegIndex,
		"autoSegmentCompletedCount": jc.pendingSegDone,
		"autoSegmentChapterId":      jc.pendingSegChapter,
		"autoSegmentChapterTitle":   jc.pendingSegTitle,
	}
	jc.dirty = false
	jc.lastFlush = time.Now()
	jc.mu.Unlock()
	// Narrow UPDATE: never loads nor rewrites the full job row.
	if err := s.Store.UpdateJobProgressFast(jc.jobID, patch); err != nil {
		slog.Warn("flush job progress", "jobId", jc.jobID, "error", err)
	}
}

func (jc *jobContext) recordSegProgress(segIndex, segDone, segTotal int, chapterID, chapterTitle string, active bool) {
	jc.mu.Lock()
	jc.pendingSegIndex = segIndex
	jc.pendingSegDone = segDone
	jc.pendingSegTotal = segTotal
	jc.pendingSegChapter = chapterID
	jc.pendingSegTitle = chapterTitle
	jc.pendingSegActive = active
	jc.dirty = true
	jc.mu.Unlock()
}

func (jc *jobContext) recordChapterResult(err error) {
	jc.mu.Lock()
	if err != nil {
		jc.failed++
		jc.lastError = err.Error()
		jc.lastErr = err
	} else {
		jc.completed++
	}
	jc.dirty = true
	jc.mu.Unlock()
}

func (jc *jobContext) resetSegmentProgress() {
	jc.mu.Lock()
	jc.pendingSegActive = false
	jc.pendingSegIndex = 0
	jc.pendingSegDone = 0
	jc.pendingSegTotal = 0
	jc.dirty = true
	jc.mu.Unlock()
}

func (jc *jobContext) snapshotProgress() (completed, failed int, lastError string, lastErr error, statsDirty bool) {
	jc.mu.Lock()
	defer jc.mu.Unlock()
	return jc.completed, jc.failed, jc.lastError, jc.lastErr, jc.statsDirty
}

func previewChapterSegmentation(cfg resolvedJobConfig, chapter store.Chapter) chapterSegmentationStatus {
	if strings.TrimSpace(chapter.OriginalContent) == "" {
		return chapterSegmentationStatus{}
	}
	segments := buildSegments(chapter.OriginalContent, cfg.Translation)
	return chapterSegmentationStatus{Applied: len(segments) > 1, SegmentCount: len(segments)}
}

func (s *Server) runTranslateChapterDetailed(jc *jobContext, idx int, chapter *store.Chapter) (chapterSegmentationStatus, error) {
	if strings.TrimSpace(chapter.OriginalContent) == "" {
		return chapterSegmentationStatus{}, fmt.Errorf("chapter %s has no original content", chapter.ID)
	}
	segments := buildSegments(chapter.OriginalContent, jc.cfg.Translation)
	segmentation := chapterSegmentationStatus{Applied: len(segments) > 1, SegmentCount: len(segments)}
	partials := make([]string, 0, len(segments))
	translatedTitle := strings.TrimSpace(chapter.TranslatedTitle)
	ctx := jc.runCtx
	if translatedTitle == "" {
		var err error
		translatedTitle, err = s.translateChapterTitle(ctx, jc, idx, chapter)
		if err != nil {
			return segmentation, fmt.Errorf("translate title: %w", err)
		}
		chapter.TranslatedTitle = translatedTitle
	}
	for _, seg := range segments {
		if err := ctx.Err(); err != nil {
			return segmentation, fmt.Errorf("translate context cancelled: %w", err)
		}
		jc.recordSegProgress(seg.Index+1, len(partials), len(segments), chapter.ID, chapter.Title, segmentation.Applied)
		translatedText, err := s.translateSegmentText(ctx, jc, seg)
		if err != nil {
			return segmentation, fmt.Errorf("translate segment: %w", err)
		}
		partials = append(partials, strings.TrimSpace(translatedText))
	}
	chapter.TranslatedTitle = translatedTitle
	chapter.TranslatedContent = joinSegments(segments, partials)
	chapter.Status = "translated"
	chapter.ErrorMessage = ""
	if err := s.Store.SaveChapterTranslationFast(chapter.ID, chapter.TranslatedTitle, chapter.TranslatedContent, "", "translated"); err != nil {
		return segmentation, fmt.Errorf("save chapter translation: %w", err)
	}
	jc.markStatsDirty()
	return segmentation, nil
}

func (s *Server) translateChapterTitle(ctx context.Context, jc *jobContext, idx int, chapter *store.Chapter) (string, error) {
	previousOriginal := ""
	previousTranslated := ""
	if jc.cfg.IncludePrevTitle && idx > 0 {
		previousOriginal = jc.chapters[idx-1].Title
		previousTranslated = jc.chapters[idx-1].TranslatedTitle
	}
	maxRetries := jc.cfg.Translation.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	titleProvider := jc.titleProvider
	fallbackProvider := jc.provider
	titleModel := ""
	if jc.cfg.TitleAI != nil {
		titleModel = effectiveModel(*jc.cfg.TitleAI)
	}
	contentModel := effectiveModel(jc.cfg.AI)
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		activeProvider := titleProvider
		activeModel := titleModel
		if activeProvider == nil {
			activeProvider = fallbackProvider
			activeModel = contentModel
		}
		translatedTitle, err := jc.callTranslateTitle(ctx, activeProvider, activeModel, chapter, previousOriginal, previousTranslated)
		if err != nil {
			if titleProvider != nil && activeProvider == titleProvider {
				slog.Warn("title provider failed, falling back to content provider", "err", err, "chapter", chapter.ID)
				activeProvider = fallbackProvider
				activeModel = contentModel
				translatedTitle, err = jc.callTranslateTitle(ctx, activeProvider, activeModel, chapter, previousOriginal, previousTranslated)
			}
			if err != nil {
				lastErr = err
				if attempt < maxRetries {
					if err := sleepWithContext(ctx, time.Duration(attempt+1)*500*time.Millisecond); err != nil {
						return "", err
					}
				}
				continue
			}
		}
		if err := validateTranslatedTitle(translatedTitle); err != nil {
			if titleProvider != nil && activeProvider == titleProvider {
				slog.Warn("title provider returned invalid title, falling back to content provider", "err", err, "chapter", chapter.ID)
				activeProvider = fallbackProvider
				activeModel = contentModel
				translatedTitle, err = jc.callTranslateTitle(ctx, activeProvider, activeModel, chapter, previousOriginal, previousTranslated)
				if err != nil {
					lastErr = err
					if attempt < maxRetries {
						if err := sleepWithContext(ctx, time.Duration(attempt+1)*500*time.Millisecond); err != nil {
							return "", err
						}
					}
					continue
				}
				if err := validateTranslatedTitle(translatedTitle); err != nil {
					lastErr = err
					if attempt < maxRetries {
						if err := sleepWithContext(ctx, time.Duration(attempt+1)*500*time.Millisecond); err != nil {
							return "", err
						}
					}
					continue
				}
				return strings.TrimSpace(translatedTitle), nil
			}
			lastErr = err
			if attempt < maxRetries {
				if err := sleepWithContext(ctx, time.Duration(attempt+1)*500*time.Millisecond); err != nil {
					return "", err
				}
			}
			continue
		}
		return strings.TrimSpace(translatedTitle), nil
	}
	return "", lastErr
}

func (jc *jobContext) callTranslateTitle(ctx context.Context, provider ai.Provider, model string, chapter *store.Chapter, previousOriginal, previousTranslated string) (string, error) {
	return provider.TranslateTitle(ctx, ai.TranslateTitleInput{
		SystemPrompt:       jc.titleSystemPrompt,
		TitleOriginal:      chapter.Title,
		PreviousTitleOrig:  previousOriginal,
		PreviousTitleTrans: previousTranslated,
		SourceLanguage:     jc.novel.SourceLanguage,
		TargetLanguage:     jc.novel.TargetLanguage,
		Options: map[string]string{
			"provider": jc.cfg.AI.Provider,
			"model":    model,
		},
	})
}

func (s *Server) translateSegmentText(ctx context.Context, jc *jobContext, segment chapterSegment) (string, error) {
	maxRetries := jc.cfg.Translation.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		translatedText, err := jc.provider.TranslateText(ctx, ai.TranslateTextInput{
			SystemPrompt:    jc.baseSystemPrompt,
			TextToTranslate: strings.TrimSpace(segment.Text),
			SourceLanguage:  jc.novel.SourceLanguage,
			TargetLanguage:  jc.novel.TargetLanguage,
			Options: map[string]string{
				"provider": jc.cfg.AI.Provider,
				"model":    effectiveModel(jc.cfg.AI),
			},
		})
		if err != nil {
			lastErr = err
			if attempt < maxRetries {
				if err := sleepWithContext(ctx, time.Duration(attempt+1)*500*time.Millisecond); err != nil {
					return "", err
				}
			}
			continue
		}
		if err := validateTranslatedText(translatedText); err != nil {
			lastErr = err
			if attempt < maxRetries {
				if err := sleepWithContext(ctx, time.Duration(attempt+1)*500*time.Millisecond); err != nil {
					return "", err
				}
			}
			continue
		}
		if err := validateSegmentTokens(segment.Text, translatedText); err != nil {
			lastErr = err
			if attempt < maxRetries {
				if err := sleepWithContext(ctx, time.Duration(attempt+1)*500*time.Millisecond); err != nil {
					return "", err
				}
			}
			continue
		}
		return strings.TrimSpace(translatedText), nil
	}
	return "", lastErr
}

func validateTranslatedTitle(translatedTitle string) error {
	if strings.TrimSpace(translatedTitle) == "" {
		return fmt.Errorf("model returned empty translated title")
	}
	return nil
}

func validateTranslatedText(translatedText string) error {
	if strings.TrimSpace(translatedText) == "" {
		return fmt.Errorf("model returned empty translated text")
	}
	return nil
}

// validateSegmentTokens fails a segment whose [[IMG-n]] image markers did not
// survive translation verbatim (missing, duplicated, mutated, reordered or
// renumbered). The retry loop treats it like any other validation failure;
// prompts carry a matching preservation rule, this is the enforcement.
func validateSegmentTokens(original, translated string) error {
	want := imageTokenSequence(original)
	got := imageTokenSequence(translated)
	if len(want) == len(got) {
		same := true
		for i := range want {
			if want[i] != got[i] {
				same = false
				break
			}
		}
		if same {
			return nil
		}
	}
	return fmt.Errorf("image markers were altered by the model: want %v, got %v", want, got)
}

func imageTokenSequence(text string) []string {
	return epubimport.ImageTokenRe.FindAllString(text, -1)
}

func joinSegments(segments []chapterSegment, partials []string) string {
	parts := make([]string, 0, len(partials))
	for i := range segments {
		if i < len(partials) && strings.TrimSpace(partials[i]) != "" {
			parts = append(parts, strings.TrimSpace(partials[i]))
		}
	}
	return strings.Join(parts, "\n\n")
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
