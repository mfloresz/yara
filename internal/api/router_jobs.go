package api

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbrouter "ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"translator-server/internal/store"
)

type sharedJobHandlers struct{}

var sharedJobs = sharedJobHandlers{}

// createJob: POST /novels/{novelId}/jobs. Async job creation — return 201 (the
// job is a resource) plus Location so clients can poll its status.
func (sharedJobHandlers) create(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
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
		// One active job per novel, regardless of operation: the admission
		// lock is held until the job is created and enqueued so two
		// concurrent requests cannot both pass the active-jobs check.
		unlock, slotErr := s.admitNovelJob(e, e.Request.PathValue("novelId"))
		if slotErr != nil {
			return slotErr
		}
		defer unlock()
		idsJSON, _ := json.Marshal(body.ChapterIDs)
		optionsJSON, _ := json.Marshal(body.Options)
		job := &store.Job{NovelID: e.Request.PathValue("novelId"), Status: "pending", Operation: defaultString(body.Operation, "translate"), Provider: provider, Model: model, ChapterIDs: string(idsJSON), OptionsJSON: string(optionsJSON), TotalChapters: len(body.ChapterIDs)}
		if err := s.Store.CreateJob(e.Auth.Id, job); err != nil {
			return notFoundOrForbidden(e, err)
		}
		if chapters, _, err := s.Store.LoadJobChapters(job); err != nil {
			slog.Error("load job chapters for processing mark", "jobId", job.ID, "error", err)
		} else {
			chapterIDs := make([]string, 0, len(chapters))
			for _, chapter := range chapters {
				chapterIDs = append(chapterIDs, chapter.ID)
			}
			if err := s.Store.UpdateChaptersStatusFast(chapterIDs, "processing", ""); err != nil {
				slog.Error("mark job chapters processing", "jobId", job.ID, "error", err)
			}
		}
		if !s.enqueueJob(job.ID) {
			if err := s.Store.ReconcileProcessingChaptersForJob(job.ID); err != nil {
				slog.Warn("reconcile chapters after queue rejection", "jobId", job.ID, "error", err)
			}
			return e.Error(http.StatusServiceUnavailable, jobQueueFullMessage, nil)
		}
		// 429 (queue full) is the spec-correct status for "resource created
		// but couldn't be queued". We return 503 to match existing behavior.
		e.Response.Header().Set("Location", "/api/v1/jobs/"+job.ID)
		e.Response.Header().Set("Retry-After", "30")
		return v1Respond(e, http.StatusCreated, jobRecord(*job), nil, nil)
	}
}

func (sharedJobHandlers) list(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		failedOnly := e.Request.URL.Query().Get("failedOnly") == "1"
		jobs, err := s.Store.ListJobs(e.Auth.Id, e.Request.PathValue("novelId"), failedOnly)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		out := make([]map[string]any, 0, len(jobs))
		for _, job := range jobs {
			out = append(out, jobRecord(job))
		}
		q := e.Request.URL.Query()
		page, perPage, _, _ := parsePagination(q)
		return v1RespondList(e, http.StatusOK, out, page, perPage, len(out), false, e.Request.URL.Path)
	}
}

// activeJobs: GET /jobs/active. Returns {data:{jobs, attention, hasActive},
// meta} so clients can read the connected workers and overall activity in
// one call. `jobs` holds pending/running work (hasActive mirrors it for the
// shell badge); `attention` holds failed jobs, which stay listed until the
// user or an agent deletes them — the drawer shows them as a failure signal
// linking to the novel detail, where the full error detail lives.
func (sharedJobHandlers) active(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		jobs, err := s.Store.ListActiveJobs(e.Auth.Id)
		if err != nil {
			return e.InternalServerError("failed to list active jobs", err)
		}
		out := make([]map[string]any, 0, len(jobs))
		for _, job := range jobs {
			out = append(out, jobRecord(job))
		}
		attentionJobs, err := s.Store.ListAttentionJobs(e.Auth.Id)
		if err != nil {
			return e.InternalServerError("failed to list failed jobs", err)
		}
		attention := make([]map[string]any, 0, len(attentionJobs))
		for _, job := range attentionJobs {
			attention = append(attention, jobRecord(job))
		}
		return v1Respond(e, http.StatusOK, map[string]any{
			"jobs":      out,
			"attention": attention,
			"hasActive": len(out) > 0,
		}, &v1Meta{Total: len(out), HasMore: false}, nil)
	}
}

func (sharedJobHandlers) get(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		job, err := s.Store.GetOwnedJob(e.Auth.Id, e.Request.PathValue("jobId"))
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		return v1Respond(e, http.StatusOK, jobRecord(*job), nil, nil)
	}
}

// cancelJob: POST /jobs/{jobId}/cancel — maps to status=cancelled.
func (sharedJobHandlers) cancel(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		jobId := e.Request.PathValue("jobId")
		job, err := s.Store.GetOwnedJob(e.Auth.Id, jobId)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		if err := s.Store.UpdateJobForUser(e.Auth.Id, jobId, map[string]any{"status": "cancelled"}); err != nil {
			return notFoundOrForbidden(e, err)
		}
		s.cancelJob(jobId)
		// A job still waiting in the dispatch queue must leave it now, without
		// ever executing; the dispatcher is woken for the next candidates.
		s.onJobCancelled(jobId)
		if job.ComicID != "" && job.Operation == store.MangaJobOperation {
			if err := s.Store.ReconcileMangaChaptersForJob(jobId); err != nil {
				slog.Error("reconcile cancelled manga job chapters", "jobId", jobId, "error", err)
			}
			if err := s.Store.RecalculateComicStats(job.ComicID); err != nil {
				slog.Error("recalculate comic stats on cancel", "jobId", jobId, "error", err)
			}
		} else if job.ComicID != "" {
			if err := s.Store.ReconcileProcessingComicChaptersForJob(jobId); err != nil {
				slog.Error("reconcile cancelled comic job chapters", "jobId", jobId, "error", err)
			}
			if err := s.Store.RecalculateComicStats(job.ComicID); err != nil {
				slog.Error("recalculate comic stats on cancel", "jobId", jobId, "error", err)
			}
		} else {
			if err := s.Store.ReconcileProcessingChaptersForJob(jobId); err != nil {
				slog.Error("reconcile cancelled job chapters", "jobId", jobId, "error", err)
			}
			if err := s.Store.RecalculateNovelStats(job.NovelID); err != nil {
				slog.Error("recalculate novel stats on cancel", "jobId", jobId, "error", err)
			}
		}
		updated, err := s.Store.GetOwnedJob(e.Auth.Id, jobId)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		return v1Respond(e, http.StatusOK, jobRecord(*updated), nil, nil)
	}
}

// retryJob: POST /jobs/{jobId}/retry — re-queues a failed/cancelled job.
// Returns 409 if the job is already active.
func (sharedJobHandlers) retry(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		jobId := e.Request.PathValue("jobId")
		job, err := s.Store.GetOwnedJob(e.Auth.Id, jobId)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		if job.Status == "pending" || job.Status == "running" {
			return e.Error(http.StatusConflict, "job is already active and cannot be re-queued", nil)
		}
		if err := s.Store.UpdateJobForUser(e.Auth.Id, jobId, map[string]any{"status": "pending"}); err != nil {
			return notFoundOrForbidden(e, err)
		}
		if !s.enqueueJob(jobId) {
			return e.Error(http.StatusServiceUnavailable, jobQueueFullMessage, nil)
		}
		updated, err := s.Store.GetOwnedJob(e.Auth.Id, jobId)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		return v1Respond(e, http.StatusOK, jobRecord(*updated), nil, nil)
	}
}

// removeJob: DELETE /jobs/{jobId} — hard-deletes a finished job row. Failed
// jobs stay listed (drawer attention, novel history) until the user or an
// agent deletes them here; there is no soft-dismiss state. Active jobs must
// be cancelled first (409).
func (sharedJobHandlers) remove(s *Server) func(*core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		jobId := e.Request.PathValue("jobId")
		job, err := s.Store.GetOwnedJob(e.Auth.Id, jobId)
		if err != nil {
			return notFoundOrForbidden(e, err)
		}
		if job.Status == "pending" || job.Status == "running" {
			return e.Error(http.StatusConflict, "job is still active; cancel it before deleting", nil)
		}
		if err := s.Store.DeleteJob(e.Auth.Id, jobId); err != nil {
			return notFoundOrForbidden(e, err)
		}
		return e.NoContent(http.StatusNoContent)
	}
}

func registerV1JobRoutes(api *pbrouter.RouterGroup[*core.RequestEvent], s *Server) {
	api.POST("/novels/{novelId}/jobs", sharedJobs.create(s))
	api.GET("/novels/{novelId}/jobs", sharedJobs.list(s))
	api.GET("/jobs/active", sharedJobs.active(s))
	api.GET("/jobs/{jobId}", sharedJobs.get(s))
	api.DELETE("/jobs/{jobId}", sharedJobs.remove(s))
	api.POST("/jobs/{jobId}/cancel", sharedJobs.cancel(s))
	api.POST("/jobs/{jobId}/retry", sharedJobs.retry(s))
}
