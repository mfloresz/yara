package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"translator-server/internal/parserhost"
	"translator-server/internal/store"
)

// chapterDownloadMaxRetries is how many extra attempts are made when a single
// chapter download fails transiently (e.g. a Cloudflare challenge that the
// browser worker could not solve on the first try). A single transient
// failure must not drop the chapter permanently from the novel.
const chapterDownloadMaxRetries = 3

// chapterDownloadRetryBaseDelay scales the backoff between retries: attempt n
// waits n * baseDelay before retrying.
const chapterDownloadRetryBaseDelay = 5 * time.Second

// jobQueueFullMessage is persisted as the job errorMessage and returned to the
// client when a job cannot be enqueued because the worker queue is saturated.
const jobQueueFullMessage = "Server is busy processing other jobs. Please wait a few minutes and try again."

// processJob resolves the run plan for jobID and executes it synchronously,
// without the scheduler (no keys reserved, no capacity taken). Tests use it
// to exercise a single job in isolation.
func (s *Server) processJob(jobID string) error {
	job, err := s.Store.GetJob(jobID)
	if err != nil {
		return fmt.Errorf("get job: %w", err)
	}
	plan, err := s.buildJobRunPlan(job)
	if err != nil {
		s.failJob(job.ID, err, "dispatch")
		return err
	}
	if err := s.runJob(plan); err != nil {
		s.failJob(job.ID, err, "")
		return err
	}
	return nil
}

// runJob executes one dispatched job with the configuration resolved at
// dispatch time (plan), so the reserved keys match the resources actually
// used. A job cancelled while waiting is never started; a cancellation that
// lands during startup is absorbed by the re-check below.
func (s *Server) runJob(plan *jobRunPlan) error {
	job, err := s.Store.GetJob(plan.jobID)
	if err != nil {
		return fmt.Errorf("get job: %w", err)
	}
	if job.Status == "cancelled" || job.Status == "done" || job.Status == "failed" {
		return nil
	}

	runCtx, cancel := context.WithCancel(context.Background())
	s.registerJobCancel(job.ID, cancel)
	defer func() {
		cancel()
		s.unregisterJobCancel(job.ID)
	}()

	// A cancellation request can land between the status check above and the
	// registration of the cancel func. Re-read the job after registering so a
	// job cancelled in that window is not processed: from now on cancelJob
	// always finds a registered func and cancels runCtx.
	job, err = s.Store.GetJob(job.ID)
	if err != nil {
		return fmt.Errorf("recheck job after cancel registration: %w", err)
	}
	if job.Status == "cancelled" || job.Status == "done" || job.Status == "failed" {
		return nil
	}

	if job.ComicID != "" {
		switch job.Operation {
		case "download":
			return s.processComicDownloadJob(runCtx, job)
		case "check":
			return s.processComicCheckJob(runCtx, job)
		case store.MangaJobOperation:
			return s.processComicMangaJob(runCtx, job, plan)
		default:
			return fmt.Errorf("comic job %s has unsupported operation %q", job.ID, job.Operation)
		}
	}
	switch job.Operation {
	case "download":
		return s.processDownloadJob(runCtx, job)
	case "check":
		return s.processCheckJob(runCtx, job)
	case "generate-glossary":
		return s.processGenerateGlossaryJob(runCtx, job, plan.novel, *plan.glossaryAI)
	default:
		return s.runTranslateRefineJob(runCtx, job, plan)
	}
}

func (s *Server) runTranslateRefineJob(runCtx context.Context, job *store.Job, plan *jobRunPlan) error {
	jobID := job.ID
	jc, err := s.buildJobContext(runCtx, job, plan.novel, *plan.cfg)
	if err != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{"status": "failed", "errorMessage": err.Error()}); ue != nil {
			slog.Error("update job status on build context failure", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("load job context: %w", err)
	}
	if len(jc.chapters) == 0 {
		err := fmt.Errorf("job %s has no chapters to process", jobID)
		if ue := s.Store.UpdateJob(jobID, map[string]interface{}{"status": "failed", "errorMessage": err.Error()}); ue != nil {
			slog.Error("update job status on empty chapters", "jobId", jobID, "error", ue)
		}
		return err
	}

	if err := s.Store.UpdateJob(jobID, map[string]interface{}{
		"status":                  "running",
		"operation":               job.Operation,
		"provider":                jc.cfg.AI.Provider,
		"model":                   effectiveModel(jc.cfg.AI),
		"errorMessage":            "",
		"totalChapters":           len(jc.chapters),
		"autoSegmentEnabled":      jc.cfg.Translation.AutoSegment,
		"autoSegmentActive":       false,
		"autoSegmentCount":        0,
		"autoSegmentChapterId":    "",
		"autoSegmentChapterTitle": "",
	}); err != nil {
		return fmt.Errorf("set job running: %w", err)
	}

	concurrency := store.NormalizeProviderConcurrency(jc.cfg.AI.Concurrency)
	isConcurrent := concurrency > 1 && len(jc.chapters) > 1
	var wasCancelled bool
	if isConcurrent {
		if concurrency > len(jc.chapters) {
			concurrency = len(jc.chapters)
		}
		if jc.cfg.IncludePrevTitle {
			slog.Warn("concurrent translation: disabling includePreviousTitleHints (requires sequential execution)", "jobId", jobID, "concurrency", concurrency)
			jc.mu.Lock()
			jc.cfg.IncludePrevTitle = false
			jc.cfg.Translation.IncludePreviousTitleHints = false
			jc.mu.Unlock()
		}
		slog.Info("starting concurrent translation", "jobId", jobID, "concurrency", concurrency, "totalChapters", len(jc.chapters), "operation", job.Operation)
		var cancelledMu sync.Mutex
		setCancelled := func() {
			cancelledMu.Lock()
			wasCancelled = true
			cancelledMu.Unlock()
		}
		g, gCtx := errgroup.WithContext(runCtx)
		g.SetLimit(concurrency)
		for idx := range jc.chapters {
			if runCtx.Err() != nil || gCtx.Err() != nil {
				setCancelled()
				break
			}
			idx := idx
			g.Go(func() error {
				if runCtx.Err() != nil || gCtx.Err() != nil {
					setCancelled()
					return nil
				}
				chapter := jc.chapters[idx]
				var chapterErr error
				switch job.Operation {
				case "refine":
					chapterErr = s.runRefineChapter(jc, idx, &chapter)
				default:
					_, chapterErr = s.runTranslateChapterDetailed(jc, idx, &chapter)
				}
				if runCtx.Err() != nil || gCtx.Err() != nil {
					setCancelled()
					if chapterErr != nil {
						_ = s.Store.UpdateChapterStatusFast(chapter.ID, "pending", "")
					}
					return nil
				}
				jc.recordChapterResult(chapterErr)
				if chapterErr != nil {
					if err := s.Store.UpdateChapterStatusFast(chapter.ID, "failed", chapterErr.Error()); err != nil {
						slog.Warn("update chapter status on failure", "chapterId", chapter.ID, "error", err)
					}
				}
				jc.flushProgress(s)
				return nil
			})
		}
		_ = g.Wait()
		if runCtx.Err() != nil {
			setCancelled()
		}
		cancelledMu.Lock()
		wasCancelled = wasCancelled || runCtx.Err() != nil
		cancelledMu.Unlock()
	} else {
		for idx := range jc.chapters {
			if runCtx.Err() != nil {
				wasCancelled = true
				break
			}
			chapter := jc.chapters[idx]
			jc.resetSegmentProgress()

			var chapterErr error
			switch job.Operation {
			case "refine":
				chapterErr = s.runRefineChapter(jc, idx, &chapter)
			default:
				segmentation := previewChapterSegmentation(jc.cfg, chapter)
				jc.recordSegProgress(0, 0, segmentation.SegmentCount, chapter.ID, chapter.Title, segmentation.Applied)
				jc.flushProgress(s)
				var segErr error
				_, segErr = s.runTranslateChapterDetailed(jc, idx, &chapter)
				chapterErr = segErr
			}

			if runCtx.Err() != nil {
				wasCancelled = true
			}

			jc.recordChapterResult(chapterErr)
			if chapterErr != nil {
				if wasCancelled {
					if err := s.Store.UpdateChapterStatusFast(chapter.ID, "pending", ""); err != nil {
						slog.Warn("reset chapter status on cancel", "chapterId", chapter.ID, "error", err)
					}
				} else {
					if err := s.Store.UpdateChapterStatusFast(chapter.ID, "failed", chapterErr.Error()); err != nil {
						slog.Warn("update chapter status on failure", "chapterId", chapter.ID, "error", err)
					}
				}
			}
			jc.resetSegmentProgress()
			jc.flushProgress(s)
		}
	}

	if err := s.Store.RecalculateNovelStats(jc.novel.ID); err != nil {
		slog.Error("recalculate novel stats at job end", "jobId", jobID, "error", err)
	}

	completed, failed, lastErrMsg, lastErr, _ := jc.snapshotProgress()
	finalStatus := "done"
	finalError := ""
	if wasCancelled {
		finalStatus = "cancelled"
	} else if failed > 0 {
		finalStatus = "failed"
		finalError = lastErrMsg
	}

	finalPatch := map[string]interface{}{
		"status":                    finalStatus,
		"completedChapters":         completed,
		"failedChapters":            failed,
		"errorMessage":              finalError,
		"autoSegmentActive":         false,
		"autoSegmentCurrentIndex":   0,
		"autoSegmentCompletedCount": 0,
		"autoSegmentChapterId":      "",
		"autoSegmentChapterTitle":   "",
	}
	if finalStatus == "failed" {
		if code := jobErrorCode(lastErr); code != "" {
			finalPatch["errorCode"] = code
		}
		finalPatch["errorPhase"] = job.Operation
	}
	return s.Store.UpdateJob(jobID, finalPatch)
}

// maxJobFailures bounds the per-chapter failure detail persisted on a job
// row (failures_json). The failedChapters counter always carries the exact
// total; the list is the first N examples with their error text.
// ponytail: fixed cap, no pagination — a job failing hundreds of chapters
// needs the first few reasons, not an exhaustive log; raise the cap if
// agents ever need the tail.
const maxJobFailures = 50

// jobFailure is one chapter-level failure inside a download job, persisted
// on the job row because a chapter that fails to download never gets a
// chapter row to hang its error from (unlike translate failures).
type jobFailure struct {
	ChapterOrder int    `json:"chapterOrder,omitempty"`
	Title        string `json:"title,omitempty"`
	URL          string `json:"url,omitempty"`
	Error        string `json:"error"`
}

type downloadJobOptions struct {
	URL            string                      `json:"url"`
	Chapters       []store.DownloadChapterInfo `json:"chapters"`
	StartOrder     int                         `json:"startOrder"`
	SourceLanguage string                      `json:"sourceLanguage"`
	TargetLanguage string                      `json:"targetLanguage"`
	ReDownload     bool                        `json:"reDownload"`
	// TitlePrefix marks into-imports (chapters appended to an existing
	// novel): the saved title must name the imported story, or every
	// one-shot would read "Chapter 1: ..." and blend into the anthology.
	TitlePrefix string `json:"titlePrefix"`
}

func (s *Server) processDownloadJob(ctx context.Context, job *store.Job) error {
	var opts downloadJobOptions
	if err := json.Unmarshal([]byte(job.OptionsJSON), &opts); err != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{"status": "failed", "errorMessage": fmt.Sprintf("invalid job options: %v", err)}); ue != nil {
			slog.Error("update job status on invalid options", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("parse download options: %w", err)
	}
	if opts.ReDownload {
		activeJobs, err := s.Store.ListActiveNovelJobs(job.NovelID)
		if err != nil {
			return fmt.Errorf("check active novel jobs: %w", err)
		}
		for _, activeJob := range activeJobs {
			if activeJob.ID == job.ID {
				continue
			}
			message := "No se puede re-descargar: ya hay otro trabajo en curso para esta novela. Espera a que termine e inténtalo de nuevo."
			if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{"status": "failed", "errorMessage": message}); ue != nil {
				slog.Error("update redownload job after active job conflict", "jobId", job.ID, "error", ue)
			}
			return fmt.Errorf("redownload blocked by active job %s", activeJob.ID)
		}
	}
	if len(opts.Chapters) == 0 {
		// Every creator guards against empty chapter lists, so an empty
		// download job means its plan never completed (e.g. an update job
		// orphaned by a crash between creation and planning). Fail it
		// instead of reporting a silent success.
		msg := "download job has no chapters (its plan never completed)"
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{"status": "failed", "errorMessage": msg, "errorPhase": "download"}); ue != nil {
			slog.Error("update job status on no chapters", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("%s", msg)
	}
	if err := s.Store.UpdateJob(job.ID, map[string]interface{}{
		"status":                  "running",
		"totalChapters":           len(opts.Chapters),
		"errorMessage":            "",
		"autoSegmentChapterTitle": "",
	}); err != nil {
		return fmt.Errorf("set job running: %w", err)
	}

	// Site data comes exclusively from the parser engine: resolve the script
	// for the novel's source URL once, so every chapter in the job is fetched
	// through the same (possibly browser-routed) path.
	scriptEntry, scriptErr := s.resolveScriptForExecution(ctx, job.OwnerID, opts.URL)
	if scriptErr != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{"status": "failed", "errorMessage": parserErrorMessage(scriptErr)}); ue != nil {
			slog.Error("update job status on unsupported URL", "jobId", job.ID, "error", ue)
		}
		return scriptErr
	}
	// One fetcher for the whole job so the inter-fetch throttle spans every
	// chapter instead of restarting per script reload. It is routed exactly
	// like routedScript routes a per-request engine: browser relay when the
	// script asks for it, Livewire operation for URLs matching the catalog
	// pattern.
	fetcher := newParserFetcher(s, job.OwnerID, scriptEntry.script.RequiresBrowser(), scriptEntry.script.LivewireCatalogPattern())
	cooldown := func(ctx context.Context) error { return fetcher.sleepBetweenFetches(ctx, opts.URL) }

	completed := 0
	failed := 0
	var failures []jobFailure
	var firstErr error
	recordFailure := func(order int, title, url string, err error) {
		failed++
		if firstErr == nil {
			firstErr = err
		}
		if len(failures) < maxJobFailures {
			failures = append(failures, jobFailure{ChapterOrder: order, Title: title, URL: url, Error: err.Error()})
		}
	}
	// Last line of defense for jobs enqueued before the multi-part planning
	// fix (or any planner that emits duplicate orders): seed claimed orders
	// from what is already stored so a repeated site number never hits the
	// (novel, chapter_order) unique index. Re-downloads update by ID and are
	// exempt. If the lookup fails, fall back to in-job dedup only.
	claimed := make(map[int]bool, len(opts.Chapters))
	if !opts.ReDownload {
		if existing, err := s.Store.GetExistingChapterOrders(job.OwnerID, job.NovelID); err != nil {
			slog.Warn("download job without existing-order snapshot", "jobId", job.ID, "error", err)
		} else {
			for o := range existing {
				claimed[o] = true
			}
		}
	}
	for idx, chInfo := range opts.Chapters {
		if err := ctx.Err(); err != nil {
			break
		}
		// Space consecutive chapters from the same site. This is where the
		// download throttle belongs: a chapter crawl is the aggressive request
		// pattern the 5-10s gap exists for, while a TOC's handful of catalog
		// fetches are not paced at all (see parserFetcher.Fetch).
		// The first chapter is never delayed, matching the throttle's rule
		// that a host's first request goes out immediately.
		if idx > 0 {
			if err := cooldown(ctx); err != nil {
				break
			}
		}
		// Report the in-flight chapter so the jobs drawer can show
		// "Descargando capítulo: <título>" while the fetch runs.
		if ue := s.Store.UpdateJobProgressFast(job.ID, map[string]interface{}{
			"autoSegmentChapterTitle": chInfo.Title,
		}); ue != nil {
			slog.Warn("update job current chapter", "jobId", job.ID, "error", ue)
		}

		pageTitle, markdown, downloadErr := s.downloadChapterWithRetry(ctx, scriptEntry, chInfo, job.ID, job.OwnerID)

		if downloadErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				break
			}
			recordFailure(chInfo.Order, chInfo.Title, chInfo.URL, downloadErr)
			slog.Error("failed to download chapter", "jobId", job.ID, "chapter", chInfo.Title, "error", downloadErr)
			if ue := s.Store.UpdateJobProgressFast(job.ID, map[string]interface{}{
				"completedChapters": completed,
				"failedChapters":    failed,
			}); ue != nil {
				slog.Warn("update job progress", "jobId", job.ID, "error", ue)
			}
			continue
		}
		if strings.TrimSpace(markdown) == "" {
			recordFailure(chInfo.Order, chInfo.Title, chInfo.URL, fmt.Errorf("empty download result"))
			slog.Warn("empty download result", "jobId", job.ID, "chapter", chInfo.Title)
			if ue := s.Store.UpdateJobProgressFast(job.ID, map[string]interface{}{
				"completedChapters": completed,
				"failedChapters":    failed,
			}); ue != nil {
				slog.Warn("update job progress", "jobId", job.ID, "error", ue)
			}
			continue
		}
		chOrder := chInfo.Order
		if chOrder <= 0 {
			chOrder = opts.StartOrder + idx
		}
		if !opts.ReDownload {
			if claimed[chOrder] {
				fixed := chOrder + 1
				for claimed[fixed] {
					fixed++
				}
				slog.Warn("download job duplicate order reassigned", "jobId", job.ID, "chapter", chInfo.Title, "from", chOrder, "to", fixed)
				chOrder = fixed
			}
			claimed[chOrder] = true
		}
		// The stored title comes from the chapter page first (TOC entries
		// sometimes prefix every chapter with the novel name); the planned
		// TOC title is only the fallback.
		chTitle := pageTitle
		if chTitle == "" {
			chTitle = chInfo.Title
		}
		if chTitle == "" {
			chTitle = fmt.Sprintf("Capítulo %d", chOrder)
		}
		// Into-imports tag the job with the story title: the page title alone
		// ("Chapter 5") cannot identify the story inside the target novel, so
		// the prefix rides on top of whichever title won. Chapters whose title
		// already carries it (some sites prefix every page) are left alone.
		if opts.TitlePrefix != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(chTitle)), strings.ToLower(opts.TitlePrefix)) {
			chTitle = opts.TitlePrefix + ": " + chTitle
		}
		if opts.ReDownload {
			// Re-download mode: update only the original content of an
			// existing chapter (matched by id). Title, status and any
			// existing translation/refinement are preserved because the
			// upsert only overwrites non-empty fields.
			if chInfo.ChapterID == "" {
				recordFailure(chOrder, chTitle, chInfo.URL, fmt.Errorf("re-download chapter without id"))
				slog.Error("re-download chapter without id", "jobId", job.ID, "chapter", chTitle)
			} else if _, err := s.Store.UpsertChapterWithoutStats(job.OwnerID, job.NovelID, &store.Chapter{
				ID:              chInfo.ChapterID,
				ChapterOrder:    chOrder,
				SourceKey:       chInfo.SourceKey,
				OriginalContent: markdown,
			}); err != nil {
				recordFailure(chOrder, chTitle, chInfo.URL, err)
				slog.Error("failed to save re-downloaded chapter", "jobId", job.ID, "chapter", chTitle, "error", err)
			} else {
				completed++
			}
		} else if _, err := s.Store.UpsertChapterWithoutStats(job.OwnerID, job.NovelID, &store.Chapter{
			ChapterOrder:    chOrder,
			Title:           chTitle,
			SourceKey:       chInfo.SourceKey,
			OriginalContent: markdown,
			Status:          "pending",
		}); err != nil {
			recordFailure(chOrder, chTitle, chInfo.URL, err)
			slog.Error("failed to save chapter", "jobId", job.ID, "chapter", chTitle, "error", err)
		} else {
			completed++
		}
		if ue := s.Store.UpdateJobProgressFast(job.ID, map[string]interface{}{
			"completedChapters": completed,
			"failedChapters":    failed,
		}); ue != nil {
			slog.Warn("update job progress", "jobId", job.ID, "error", ue)
		}
	}
	if err := s.Store.RecalculateNovelStats(job.NovelID); err != nil {
		slog.Error("failed to recalculate novel stats after download", "jobId", job.ID, "error", err)
	}
	if ctx.Err() != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{
			"completedChapters": completed,
			"failedChapters":    failed,
		}); ue != nil {
			slog.Warn("update job final counts on cancel", "jobId", job.ID, "error", ue)
		}
		return nil
	}
	status := "done"
	if failed > 0 {
		status = "failed"
	}
	// The chapters the last check flagged as new are now stored, so the
	// "pending updates" flag must go back to zero or the UI keeps offering a
	// download that would re-fetch nothing. Skipped for re-downloads (they
	// refresh existing chapters, they don't consume pending ones) and for
	// partial failures, where some flagged chapters never arrived.
	if status == "done" && !opts.ReDownload {
		if err := s.Store.ClearNovelPendingNewChapters(job.NovelID); err != nil {
			slog.Warn("clear pending new chapters after download", "jobId", job.ID, "novelId", job.NovelID, "error", err)
		}
	}
	patch := map[string]interface{}{
		"status":            status,
		"completedChapters": completed,
		"failedChapters":    failed,
	}
	if failed > 0 {
		patch["errorMessage"] = fmt.Sprintf("%d of %d chapters failed to download", failed, len(opts.Chapters))
		if code := jobErrorCode(firstErr); code != "" {
			patch["errorCode"] = code
		}
		patch["errorPhase"] = "download"
		if len(failures) > 0 {
			if failuresJSON, err := json.Marshal(failures); err == nil {
				patch["failuresJson"] = string(failuresJSON)
			}
		}
	}
	if err := s.Store.UpdateJob(job.ID, patch); err != nil {
		return err
	}

	// Cooldown before finishJob releases the origin keys. It is kept only when
	// another job is already queued for the same site: that is the one case
	// where it spaces two requests, and the queued job cannot start until this
	// one returns. With an empty queue the wait blocks nobody and only delays
	// this job's own completion.
	// ponytail: a job enqueued in the microseconds after this check starts with
	// no gap at all; the upgrade path is a per-origin lastFetchAt timestamp and
	// sleeping only the remaining time.
	if ctx.Err() == nil && s.hasPendingWebJobForOrigins(job) {
		if err := cooldown(ctx); err != nil {
			return err
		}
	}
	return nil
}

// downloadChapterWithRetry downloads a single chapter through the parser
// script, retrying transient failures (Cloudflare challenges, timeouts, empty
// responses) a few times with a small backoff before giving up. A single
// transient failure should not permanently drop a chapter from the novel.
//
// The script is reloaded per attempt so a Cloudflare challenge solved by the
// browser worker mid-retry is picked up by the fetcher's next fetch. The
// returned title prefers the chapter page over the planned TOC title (see
// fetchChapterThroughScript).
func (s *Server) downloadChapterWithRetry(ctx context.Context, entry parserScript, chInfo store.DownloadChapterInfo, jobID, ownerID string) (pageTitle, markdown string, err error) {
	var lastErr error
	for attempt := 0; attempt <= chapterDownloadMaxRetries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt) * chapterDownloadRetryBaseDelay
			slog.Warn("retrying chapter download after transient failure",
				"jobId", jobID, "chapter", chInfo.Title, "attempt", attempt+1,
				"maxAttempts", chapterDownloadMaxRetries+1, "backoff", backoff, "error", lastErr)
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", "", ctx.Err()
			case <-timer.C:
			}
		}

		script, loadErr := s.routedScript(ownerID, entry)
		if loadErr != nil {
			return "", "", loadErr
		}
		chapter, err := script.Chapter(ctx, chInfo.URL)
		if err != nil {
			var scriptErr *parserhost.ScriptError
			if errors.As(err, &scriptErr) {
				// A repeatable script failure may be a stale parser; drop
				// the manifest cache so the next resolve re-checks for a
				// published fix. No mid-job update here on purpose: every
				// chapter in the job runs through the same script version.
				s.invalidateParserUpdates()
			}
			lastErr = err
			continue
		}
		title := chapter.Title
		if title == "" {
			title = chInfo.Title
		}
		markdown, err := htmlToChapterMarkdown(chapter.ContentHTML, title)
		if err != nil {
			lastErr = err
			continue
		}
		return chapter.Title, markdown, nil
	}
	return "", "", lastErr
}

type checkJobOptions struct {
	URL string `json:"url"`
}

func (s *Server) processCheckJob(ctx context.Context, job *store.Job) error {
	var opts checkJobOptions
	if err := json.Unmarshal([]byte(job.OptionsJSON), &opts); err != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{"status": "failed", "errorMessage": fmt.Sprintf("invalid job options: %v", err)}); ue != nil {
			slog.Error("update job status on invalid options", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("parse check options: %w", err)
	}
	if opts.URL == "" {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{"status": "failed", "errorMessage": "no source URL"}); ue != nil {
			slog.Error("update job status on missing URL", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("check job %s has no URL", job.ID)
	}

	if err := s.Store.UpdateJob(job.ID, map[string]interface{}{
		"status":       "running",
		"errorMessage": "",
	}); err != nil {
		return fmt.Errorf("set job running: %w", err)
	}

	snapshot, err := s.fetchSourceSnapshot(ctx, job.OwnerID, opts.URL)
	if err != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{
			"status":       "failed",
			"errorMessage": parserErrorMessage(err),
		}); ue != nil {
			slog.Error("update job status on fetch failure", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("fetch novel info: %w", err)
	}

	existingOrders, err := s.Store.GetExistingChapterOrders(job.OwnerID, job.NovelID)
	if err != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{
			"status":       "failed",
			"errorMessage": err.Error(),
		}); ue != nil {
			slog.Error("update job status on existing orders failure", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("get existing orders: %w", err)
	}
	existingTitles, err := s.Store.GetExistingChapterURLs(job.OwnerID, job.NovelID)
	if err != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{
			"status":       "failed",
			"errorMessage": err.Error(),
		}); ue != nil {
			slog.Error("update job status on existing titles failure", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("get existing titles: %w", err)
	}
	existingKeys, err := s.Store.GetExistingChapterKeys(job.OwnerID, job.NovelID)
	if err != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{
			"status":       "failed",
			"errorMessage": err.Error(),
		}); ue != nil {
			slog.Error("update job status on existing keys failure", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("get existing chapter keys: %w", err)
	}

	// Read-only, like check-preview: plan the key migration in memory so a
	// mid-migration novel whose plan fails diffs by the legacy heuristic
	// instead of reporting every legacy row as new. The plan is also merged
	// into the stored keys, because a novel with only some rows keyed would
	// otherwise run the keyed diff against an incomplete set and report its
	// whole legacy remainder as new — the count this job writes for the
	// library grid.
	keyPlan, forceLegacy, err := s.legacySourceKeyPlan(job.OwnerID, job.NovelID, snapshot.Chapters)
	if err != nil {
		if ue := s.Store.UpdateJob(job.ID, map[string]interface{}{
			"status":       "failed",
			"errorMessage": err.Error(),
		}); ue != nil {
			slog.Error("update job status on source key plan failure", "jobId", job.ID, "error", ue)
		}
		return fmt.Errorf("plan source keys: %w", err)
	}

	newChapters, _ := diffNovelSnapshot(snapshot, mergeSourceKeys(existingKeys, keyPlan), existingOrders, existingTitles, forceLegacy)
	newAvailable := len(newChapters)

	cacheKey := job.OwnerID + ":" + job.NovelID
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

	checkedAt := time.Now().Format(time.RFC3339)
	if err := s.Store.UpdateNovelCheckResult(job.NovelID, checkedAt, newAvailable); err != nil {
		slog.Warn("update novel check result", "jobId", job.ID, "novelId", job.NovelID, "error", err)
	}

	return s.Store.UpdateJob(job.ID, map[string]interface{}{
		"status":      "done",
		"newChapters": newAvailable,
	})
}
