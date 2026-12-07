package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"translator-server/internal/parserhost"
	"translator-server/internal/store"
)

// TestDeleteJobEndpoint pins the hard-delete contract: finished jobs delete
// with 204 and are gone, active jobs refuse with 409, and a foreign job id
// reads as missing.
func TestDeleteJobEndpoint(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-delete-job@example.com", "secret123", "Alice")
	bob := registerUser(t, env, "bob-delete-job@example.com", "secret123", "Bob")
	novel := createNovel(t, env.handler, alice.Token, "Borrado de jobs", "es", "en")

	failedJob := &store.Job{
		NovelID: novel.ID, Status: "failed", Operation: "download",
		ErrorMessage: "1 of 2 chapters failed to download", ErrorCode: "blocked", ErrorPhase: "download",
		FailuresJSON: `[{"chapterOrder":2,"title":"Chapter 2: Beta","error":"HTTP 500"}]`,
	}
	if err := env.store.CreateJob(alice.User.ID, failedJob); err != nil {
		t.Fatalf("create failed job: %v", err)
	}

	// A foreign user cannot delete it (the shared error mapper answers 403
	// for a job owned by someone else).
	resp := doJSONRequest(t, env.handler, http.MethodDelete, "/api/v1/jobs/"+failedJob.ID, bob.Token, nil)
	assertStatus(t, resp, http.StatusForbidden)

	resp = doJSONRequest(t, env.handler, http.MethodDelete, "/api/v1/jobs/"+failedJob.ID, alice.Token, nil)
	assertStatus(t, resp, http.StatusNoContent)

	resp = doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/jobs/"+failedJob.ID, alice.Token, nil)
	assertStatus(t, resp, http.StatusNotFound)

	// Active jobs must be cancelled before they can be deleted.
	activeJob := &store.Job{NovelID: novel.ID, Status: "pending", Operation: "translate", ChapterIDs: "[]"}
	if err := env.store.CreateJob(alice.User.ID, activeJob); err != nil {
		t.Fatalf("create active job: %v", err)
	}
	resp = doJSONRequest(t, env.handler, http.MethodDelete, "/api/v1/jobs/"+activeJob.ID, alice.Token, nil)
	assertStatus(t, resp, http.StatusConflict)
}

// TestActiveJobsAttentionListsFailedUntilDeleted pins the drawer contract:
// failed jobs stay in `attention` (with their error code/phase) until
// deleted, cancelled jobs never appear there, and hasActive only mirrors
// pending/running work.
func TestActiveJobsAttentionListsFailedUntilDeleted(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-attention@example.com", "secret123", "Alice")
	novel := createNovel(t, env.handler, alice.Token, "Atención", "es", "en")

	failedJob := &store.Job{
		NovelID: novel.ID, Status: "failed", Operation: "download",
		ErrorMessage: "boom", ErrorCode: "blocked_no_worker", ErrorPhase: "plan",
	}
	if err := env.store.CreateJob(alice.User.ID, failedJob); err != nil {
		t.Fatalf("create failed job: %v", err)
	}
	cancelledJob := &store.Job{
		NovelID: novel.ID, Status: "cancelled", Operation: "translate", ChapterIDs: "[]",
		FailedChapters: 2,
	}
	if err := env.store.CreateJob(alice.User.ID, cancelledJob); err != nil {
		t.Fatalf("create cancelled job: %v", err)
	}

	type attentionPayload struct {
		Jobs []struct {
			ID string `json:"id"`
		} `json:"jobs"`
		Attention []struct {
			ID         string `json:"id"`
			Status     string `json:"status"`
			ErrorCode  string `json:"errorCode"`
			ErrorPhase string `json:"errorPhase"`
		} `json:"attention"`
		HasActive bool `json:"hasActive"`
	}
	resp := doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/jobs/active", alice.Token, nil)
	assertStatus(t, resp, http.StatusOK)
	var payload attentionPayload
	decodeData(t, resp, &payload)
	if payload.HasActive {
		t.Fatal("hasActive must stay false when only finished jobs exist")
	}
	if len(payload.Jobs) != 0 {
		t.Fatalf("jobs: got %d, want 0 active", len(payload.Jobs))
	}
	if len(payload.Attention) != 1 || payload.Attention[0].ID != failedJob.ID {
		t.Fatalf("attention: got %+v, want only the failed job (cancelled excluded)", payload.Attention)
	}
	if payload.Attention[0].ErrorCode != "blocked_no_worker" || payload.Attention[0].ErrorPhase != "plan" {
		t.Fatalf("attention error fields: got %+v", payload.Attention[0])
	}

	resp = doJSONRequest(t, env.handler, http.MethodDelete, "/api/v1/jobs/"+failedJob.ID, alice.Token, nil)
	assertStatus(t, resp, http.StatusNoContent)
	resp = doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/jobs/active", alice.Token, nil)
	assertStatus(t, resp, http.StatusOK)
	decodeData(t, resp, &payload)
	if len(payload.Attention) != 0 {
		t.Fatalf("attention after delete: got %d, want 0", len(payload.Attention))
	}
}

// TestFailedOnlyExcludesCancelledJobs pins that a user-cancelled job is not
// an error history entry, even when chapters failed before the cancel.
func TestFailedOnlyExcludesCancelledJobs(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-failedonly@example.com", "secret123", "Alice")
	novel := createNovel(t, env.handler, alice.Token, "Historial", "es", "en")

	cancelledJob := &store.Job{
		NovelID: novel.ID, Status: "cancelled", Operation: "translate", ChapterIDs: "[]",
		FailedChapters: 3,
	}
	if err := env.store.CreateJob(alice.User.ID, cancelledJob); err != nil {
		t.Fatalf("create cancelled job: %v", err)
	}
	failedJob := &store.Job{
		NovelID: novel.ID, Status: "failed", Operation: "translate", ChapterIDs: "[]",
		ErrorMessage: "provider down",
	}
	if err := env.store.CreateJob(alice.User.ID, failedJob); err != nil {
		t.Fatalf("create failed job: %v", err)
	}

	resp := doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/novels/"+novel.ID+"/jobs?failedOnly=1", alice.Token, nil)
	assertStatus(t, resp, http.StatusOK)
	var jobs []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	decodeData(t, resp, &jobs)
	if len(jobs) != 1 || jobs[0].ID != failedJob.ID {
		t.Fatalf("failedOnly jobs: got %+v, want only the failed job", jobs)
	}
}

// TestUpdateFromURLPlanFailureRecordsFailedJob pins that a failure during
// update-from-url's synchronous plan (TOC fetch) is recorded as a failed job
// with phase=plan instead of vanishing into the HTTP error — and that
// repeated failures accumulate as separate records.
func TestUpdateFromURLPlanFailureRecordsFailedJob(t *testing.T) {
	t.Setenv("PARSERS_AUTO_UPDATE", "0")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprint(w, "boom")
	}))
	t.Cleanup(mock.Close)

	env := newAPITestEnv(t)
	useRewritingClient(env, map[string]string{"novelfire.net": mock.URL})
	alice := registerUser(t, env, "alice-plan-fail@example.com", "secret123", "Alice")

	resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/novels", alice.Token, map[string]any{
		"sourceTitle":    "Mock Test Novel",
		"sourceLanguage": "en",
		"targetLanguage": "es",
		"url":            "https://novelfire.net/book/test-novel",
	})
	assertStatus(t, resp, http.StatusCreated)
	var novel struct {
		ID string `json:"id"`
	}
	decodeData(t, resp, &novel)

	for attempt := 0; attempt < 2; attempt++ {
		resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/novels/"+novel.ID+"/update-from-url", alice.Token, map[string]any{})
		assertStatus(t, resp, http.StatusBadRequest)
	}

	jobs, err := env.store.ListJobs(alice.User.ID, novel.ID, true)
	if err != nil {
		t.Fatalf("list failed jobs: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("failed jobs after two failed updates: got %d, want 2 (failures accumulate, none overwritten)", len(jobs))
	}
	for _, job := range jobs {
		if job.Status != "failed" {
			t.Fatalf("job status: got %q, want failed", job.Status)
		}
		if job.ErrorPhase != "plan" {
			t.Fatalf("job errorPhase: got %q, want plan", job.ErrorPhase)
		}
		if strings.TrimSpace(job.ErrorMessage) == "" {
			t.Fatal("job errorMessage must record why the plan failed")
		}
	}
}

// TestDownloadJobPartialFailureRecordsChapterFailures pins that a download
// job with one good and one empty chapter ends failed with a summary
// message, phase=download and the per-chapter failure detail persisted on
// the job (the failed chapter has no chapter row to hang the error from).
func TestDownloadJobPartialFailureRecordsChapterFailures(t *testing.T) {
	t.Setenv("PARSERS_AUTO_UPDATE", "0")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.Contains(r.URL.Path, "chapter-2") {
			_, _ = fmt.Fprint(w, `<html><head></head><body><span class="chapter-title">Chapter</span><div class="chapter-content"><p></p></div></body></html>`)
			return
		}
		if strings.Contains(r.URL.Path, "/chapter-") {
			_, _ = fmt.Fprint(w, `<html><head></head><body><span class="chapter-title">Chapter</span><div class="chapter-content"><p>Sunny morning text.</p></div></body></html>`)
			return
		}
		_, _ = fmt.Fprint(w, redownloadIndexHTML([]string{"Chapter 1: Alpha", "Chapter 2: Beta"}))
	}))
	t.Cleanup(mock.Close)

	env := newAPITestEnv(t)
	useRewritingClient(env, map[string]string{"novelfire.net": mock.URL})
	alice := registerUser(t, env, "alice-partial@example.com", "secret123", "Alice")

	resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/novels", alice.Token, map[string]any{
		"sourceTitle":    "Mock Test Novel",
		"sourceLanguage": "en",
		"targetLanguage": "es",
		"url":            "https://novelfire.net/book/test-novel",
	})
	assertStatus(t, resp, http.StatusCreated)
	var novel struct {
		ID string `json:"id"`
	}
	decodeData(t, resp, &novel)

	resp = doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/novels/"+novel.ID+"/update-from-url", alice.Token, map[string]any{})
	assertStatus(t, resp, http.StatusAccepted)
	var update struct {
		DownloadJobID string `json:"downloadJobId"`
	}
	decodeData(t, resp, &update)
	if update.DownloadJobID == "" {
		t.Fatalf("expected a download job id, got %s", resp.Body.String())
	}

	waitForCondition(t, 30*time.Second, "the download job to fail", func() bool {
		job, err := env.store.GetJob(update.DownloadJobID)
		return err == nil && job.Status == "failed"
	})

	job, err := env.store.GetJob(update.DownloadJobID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if job.CompletedChapters != 1 || job.FailedChapters != 1 {
		t.Fatalf("counters: got completed=%d failed=%d, want 1/1", job.CompletedChapters, job.FailedChapters)
	}
	if !strings.Contains(job.ErrorMessage, "1 of 2 chapters failed") {
		t.Fatalf("errorMessage: got %q", job.ErrorMessage)
	}
	if job.ErrorPhase != "download" {
		t.Fatalf("errorPhase: got %q, want download", job.ErrorPhase)
	}
	var failures []jobFailure
	if err := json.Unmarshal([]byte(job.FailuresJSON), &failures); err != nil {
		t.Fatalf("failures_json: %v (%q)", err, job.FailuresJSON)
	}
	if len(failures) != 1 {
		t.Fatalf("failures: got %+v, want exactly the empty chapter", failures)
	}
	if failures[0].ChapterOrder != 2 || !strings.Contains(failures[0].Title, "Beta") {
		t.Fatalf("failure entry: got %+v, want chapter 2 (Beta)", failures[0])
	}

	// The good chapter was stored; the failed one left no row behind.
	chapters, err := env.store.ListChaptersAccessible(alice.User.ID, novel.ID)
	if err != nil {
		t.Fatalf("list chapters: %v", err)
	}
	if len(chapters) != 1 {
		t.Fatalf("stored chapters: got %d, want 1", len(chapters))
	}

	// The HTTP job record exposes the same detail to the novel tab.
	resp = doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/jobs/"+update.DownloadJobID, alice.Token, nil)
	assertStatus(t, resp, http.StatusOK)
	var record struct {
		ErrorPhase string `json:"errorPhase"`
		Failures   []struct {
			ChapterOrder int    `json:"chapterOrder"`
			Title        string `json:"title"`
			Error        string `json:"error"`
		} `json:"failures"`
	}
	decodeData(t, resp, &record)
	if record.ErrorPhase != "download" || len(record.Failures) != 1 || record.Failures[0].ChapterOrder != 2 {
		t.Fatalf("job record: got %+v", record)
	}
}

// TestProcessJobCentralFailOnPlanError pins the safety net: a job whose run
// plan cannot even be built (here: a check job without a source URL) ends
// failed with phase=dispatch instead of staying pending forever.
func TestProcessJobCentralFailOnPlanError(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-central-fail@example.com", "secret123", "Alice")
	novel := createNovel(t, env.handler, alice.Token, "Fallo central", "es", "en")

	job := &store.Job{NovelID: novel.ID, Status: "pending", Operation: "check", ChapterIDs: "[]", OptionsJSON: "{}"}
	if err := env.store.CreateJob(alice.User.ID, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	if err := env.server.processJob(job.ID); err == nil {
		t.Fatal("processJob with an unplannable job must return an error")
	}
	stored, err := env.store.GetJob(job.ID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if stored.Status != "failed" {
		t.Fatalf("status: got %q, want failed", stored.Status)
	}
	if stored.ErrorPhase != "dispatch" {
		t.Fatalf("errorPhase: got %q, want dispatch", stored.ErrorPhase)
	}
	if !strings.Contains(stored.ErrorMessage, "no valid source URL") {
		t.Fatalf("errorMessage: got %q", stored.ErrorMessage)
	}
}

// TestJobErrorCodeMapping pins the machine-readable failure taxonomy: parser
// script codes pass through, the fetcher's Cloudflare situations map to
// blocked_* codes, and unknown errors stay unclassified.
func TestJobErrorCodeMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"script blocked", &parserhost.ScriptError{Code: parserhost.CodeBlocked, Message: "nope"}, "blocked"},
		{"script layout", &parserhost.ScriptError{Code: parserhost.CodeSiteLayoutChanged, Message: "drift"}, "site_layout_changed"},
		{"cloudflare hint", fmt.Errorf("fetching https://x.test: %s", cloudflareHint), "blocked_no_worker"},
		{"worker fetch", fmt.Errorf("browser worker fetch of https://x.test: %w", fmt.Errorf("no browser worker connected")), "blocked_worker_failed"},
		{"queue full", fmt.Errorf("%s", jobQueueFullMessage), "queue_full"},
		{"unknown", fmt.Errorf("something else broke"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jobErrorCode(tc.err); got != tc.want {
				t.Fatalf("jobErrorCode: got %q, want %q", got, tc.want)
			}
		})
	}
}
