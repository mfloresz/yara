package store

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

func (s *Store) CreateJob(userID string, job *Job) error {
	if (job.NovelID == "") == (job.ComicID == "") {
		return fmt.Errorf("job must target exactly one of novel or comic")
	}
	collection, err := s.App.FindCollectionByNameOrId(JobsCollection)
	if err != nil {
		return err
	}
	record := core.NewRecord(collection)
	record.Set("owner", userID)
	if job.ComicID != "" {
		if _, err := s.GetOwnedComic(userID, job.ComicID); err != nil {
			return err
		}
		record.Set("comic", job.ComicID)
	} else {
		if _, err := s.GetOwnedNovel(userID, job.NovelID); err != nil {
			return err
		}
		record.Set("novel", job.NovelID)
	}
	record.Set("status", defaultString(job.Status, "pending"))
	record.Set("operation", defaultString(job.Operation, "translate"))
	record.Set("provider", job.Provider)
	record.Set("model", job.Model)
	record.Set("chapter_ids", defaultString(job.ChapterIDs, "[]"))
	record.Set("options_json", defaultString(job.OptionsJSON, "{}"))
	record.Set("error_message", job.ErrorMessage)
	record.Set("error_code", job.ErrorCode)
	record.Set("error_phase", job.ErrorPhase)
	record.Set("failures_json", job.FailuresJSON)
	record.Set("total_chapters", job.TotalChapters)
	record.Set("completed_chapters", job.CompletedChapters)
	record.Set("failed_chapters", job.FailedChapters)
	record.Set("auto_segment_enabled", job.AutoSegmentEnabled)
	record.Set("auto_segment_active", job.AutoSegmentActive)
	record.Set("auto_segment_count", job.AutoSegmentCount)
	record.Set("auto_segment_current_index", job.AutoSegmentCurrentIndex)
	record.Set("auto_segment_completed_count", job.AutoSegmentCompletedCount)
	record.Set("auto_segment_chapter_id", job.AutoSegmentChapterID)
	record.Set("auto_segment_chapter_title", job.AutoSegmentChapterTitle)
	record.Set("new_chapters", job.NewChapters)
	if err := s.App.Save(record); err != nil {
		return err
	}
	stored := jobFromRecord(record)
	*job = stored
	return nil
}

func (s *Store) GetJob(jobID string) (*Job, error) {
	record, err := s.App.FindRecordById(JobsCollection, jobID)
	if err != nil {
		return nil, ErrNotFound
	}
	job := jobFromRecord(record)
	return &job, nil
}

func (s *Store) GetOwnedJob(userID, jobID string) (*Job, error) {
	record, err := s.App.FindRecordById(JobsCollection, jobID)
	if err != nil {
		return nil, ErrNotFound
	}
	if record.GetString("owner") != userID {
		return nil, ErrForbidden
	}
	job := jobFromRecord(record)
	return &job, nil
}

func (s *Store) ListRunnableJobs() ([]Job, error) {
	records, err := s.App.FindRecordsByFilter(JobsCollection, "status = 'pending' || status = 'running'", "created", 500, 0)
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(records))
	for _, record := range records {
		out = append(out, jobFromRecord(record))
	}
	return out, nil
}

func (s *Store) ListJobs(userID, novelID string, failedOnly bool) ([]Job, error) {
	if _, err := s.GetNovelAccessible(userID, novelID); err != nil {
		return nil, err
	}
	filter := "owner = {:owner} && novel = {:novel}"
	if failedOnly {
		// Cancelled jobs are a user decision, not errors: never surface them
		// in the failure history even if some chapters failed before the cancel.
		filter += " && (status = 'failed' || (failed_chapters > 0 && status != 'cancelled'))"
	}
	records, err := s.App.FindRecordsByFilter(JobsCollection, filter, "-created", 200, 0, dbx.Params{"owner": userID, "novel": novelID})
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(records))
	for _, record := range records {
		out = append(out, jobFromRecord(record))
	}
	return out, nil
}

func (s *Store) ListActiveJobs(userID string) ([]Job, error) {
	records, err := s.App.FindRecordsByFilter(JobsCollection, "owner = {:owner} && (status = 'pending' || status = 'running')", "-created", 200, 0, dbx.Params{"owner": userID})
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(records))
	for _, record := range records {
		out = append(out, jobFromRecord(record))
	}
	return s.resolveJobTitles(out), nil
}

// ListAttentionJobs returns the failed jobs that stay visible until the user
// (or an agent) deletes them: the jobs drawer shows them as a failure signal
// linking to the novel/comic detail, where the full error detail lives.
// Cancelled jobs are excluded — cancelling is a user decision, not an error.
func (s *Store) ListAttentionJobs(userID string) ([]Job, error) {
	records, err := s.App.FindRecordsByFilter(JobsCollection, "owner = {:owner} && status = 'failed'", "-created", 200, 0, dbx.Params{"owner": userID})
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(records))
	for _, record := range records {
		out = append(out, jobFromRecord(record))
	}
	return s.resolveJobTitles(out), nil
}

// resolveJobTitles fills NovelTitle/ComicTitle from the target record so list
// projections (active drawer, attention list) can label a job without N+1
// queries in the handler.
func (s *Store) resolveJobTitles(jobs []Job) []Job {
	for i := range jobs {
		job := &jobs[i]
		if job.ComicID != "" {
			comic, _ := s.App.FindRecordById(ComicsCollection, job.ComicID)
			if comic != nil {
				job.ComicTitle = defaultString(comic.GetString("target_title"), comic.GetString("source_title"))
			}
		} else if job.NovelID != "" {
			novel, _ := s.App.FindRecordById(NovelsCollection, job.NovelID)
			if novel != nil {
				job.NovelTitle = defaultString(novel.GetString("target_title"), novel.GetString("source_title"))
			}
		}
	}
	return jobs
}

// DeleteJob hard-deletes one owned job row. Callers enforce the terminal-only
// policy (pending/running jobs must be cancelled first); the owner check here
// keeps a foreign id indistinguishable from a missing one.
func (s *Store) DeleteJob(userID, jobID string) error {
	record, err := s.App.FindRecordById(JobsCollection, jobID)
	if err != nil {
		return ErrNotFound
	}
	if record.GetString("owner") != userID {
		return ErrForbidden
	}
	return s.App.Delete(record)
}

// ListActiveTranslationJobs returns pending or running translate/refine jobs
// for a novel. Callers use it to refuse operations (e.g. a re-download) that
// would race an in-flight translation or refinement of the same chapters.
func (s *Store) ListActiveTranslationJobs(novelID string) ([]Job, error) {
	records, err := s.App.FindRecordsByFilter(JobsCollection,
		"novel = {:novel} && (status = 'pending' || status = 'running') && (operation = 'translate' || operation = 'refine')",
		"", 200, 0, dbx.Params{"novel": novelID})
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(records))
	for _, record := range records {
		out = append(out, jobFromRecord(record))
	}
	return out, nil
}

// ListActiveNovelJobs returns every pending or running job for a novel.
func (s *Store) ListActiveNovelJobs(novelID string) ([]Job, error) {
	records, err := s.App.FindRecordsByFilter(JobsCollection,
		"novel = {:novel} && (status = 'pending' || status = 'running')",
		"", 200, 0, dbx.Params{"novel": novelID})
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(records))
	for _, record := range records {
		out = append(out, jobFromRecord(record))
	}
	return out, nil
}

func (s *Store) HasActiveJobs(userID string) (bool, error) {
	records, err := s.App.FindRecordsByFilter(JobsCollection, "owner = {:owner} && (status = 'pending' || status = 'running')", "", 1, 0, dbx.Params{"owner": userID})
	if err != nil {
		return false, err
	}
	return len(records) > 0, nil
}

// UpdateJobProgressFast persists job progress counters with a narrow UPDATE:
// it neither loads nor rewrites the full job row (chapter_ids/options_json can
// reach many KB and the worker flushes progress once per chapter). Updates are
// skipped for cancelled jobs, mirroring UpdateJob's allowlist: after a
// cancellation only the final bookkeeping (UpdateJob with status=cancelled)
// may touch these fields again.
func (s *Store) UpdateJobProgressFast(jobID string, patch map[string]any) error {
	columnByField := map[string]string{
		"completedChapters":         "completed_chapters",
		"failedChapters":            "failed_chapters",
		"errorMessage":              "error_message",
		"autoSegmentActive":         "auto_segment_active",
		"autoSegmentCount":          "auto_segment_count",
		"autoSegmentCurrentIndex":   "auto_segment_current_index",
		"autoSegmentCompletedCount": "auto_segment_completed_count",
		"autoSegmentChapterId":      "auto_segment_chapter_id",
		"autoSegmentChapterTitle":   "auto_segment_chapter_title",
	}
	sets := make([]string, 0, len(columnByField))
	params := dbx.Params{"id": jobID}
	i := 0
	for field, column := range columnByField {
		value, ok := patch[field]
		if !ok {
			continue
		}
		name := fmt.Sprintf("v%d", i)
		i++
		sets = append(sets, column+" = {:"+name+"}")
		params[name] = value
	}
	if len(sets) == 0 {
		return nil
	}
	_, err := s.App.DB().NewQuery(
		"UPDATE " + JobsCollection + " SET " + strings.Join(sets, ", ") +
			" WHERE id = {:id} AND status != 'cancelled'",
	).Bind(params).Execute()
	return err
}

func (s *Store) UpdateJob(jobID string, patch map[string]any) error {
	if _, err := s.App.FindRecordById(JobsCollection, jobID); err != nil {
		return ErrNotFound
	}
	// After a cancellation only final bookkeeping (completedChapters /
	// failedChapters) or the cancellation itself may land; every other field
	// must not overwrite it. The guard lives in the UPDATE's WHERE clause, not
	// in a loaded record: a write that read the row before a concurrent
	// cancellation (e.g. the worker failing the job the user just cancelled)
	// would otherwise resurrect its status on save.
	benignAfterCancel := true
	set := newNarrowSet()
	columns := 0
	for key, value := range patch {
		switch key {
		case "status", "operation", "provider", "model", "errorMessage", "errorCode", "errorPhase", "failuresJson", "optionsJson",
			"autoSegmentEnabled", "autoSegmentActive", "autoSegmentChapterId", "autoSegmentChapterTitle",
			"completedChapters", "failedChapters", "totalChapters",
			"autoSegmentCount", "autoSegmentCurrentIndex", "autoSegmentCompletedCount":
			if key != "status" && key != "completedChapters" && key != "failedChapters" {
				benignAfterCancel = false
			}
			set.add(camelToSnake(key), value)
			columns++
		}
	}
	if columns == 0 {
		return nil
	}
	if nextStatus, ok := patch["status"].(string); ok && nextStatus == "cancelled" {
		benignAfterCancel = true
	}
	set.add("updated", types.NowDateTime().String())
	set.bind("id", jobID)
	where := "id = {:id}"
	if !benignAfterCancel {
		where += " AND status != 'cancelled'"
	}
	rows, err := set.exec(s, JobsCollection, where)
	if err != nil {
		return err
	}
	if rows == 0 && !benignAfterCancel {
		// Cancelled while this write was in flight.
		return nil
	}
	return nil
}

func (s *Store) UpdateJobForUser(userID, jobID string, patch map[string]any) error {
	record, err := s.App.FindRecordById(JobsCollection, jobID)
	if err != nil {
		return ErrNotFound
	}
	if record.GetString("owner") != userID {
		return ErrForbidden
	}
	for key, value := range patch {
		switch key {
		case "status", "operation", "provider", "model", "errorMessage", "errorCode", "errorPhase", "failuresJson", "optionsJson",
			"autoSegmentEnabled", "autoSegmentActive", "autoSegmentChapterId", "autoSegmentChapterTitle":
			record.Set(camelToSnake(key), value)
		case "completedChapters", "failedChapters", "totalChapters", "autoSegmentCount", "autoSegmentCurrentIndex", "autoSegmentCompletedCount":
			record.Set(camelToSnake(key), value)
		}
	}
	return s.App.Save(record)
}

func (s *Store) LoadJobChapters(job *Job) ([]Chapter, *Novel, error) {
	novel, err := s.GetOwnedNovel(job.OwnerID, job.NovelID)
	if err != nil {
		return nil, nil, err
	}
	// ListChaptersAccessible already filters excluded chapters, so jobs never
	// pick up logically deleted chapters — neither via "all chapters" nor via
	// an explicit ID list.
	chapters, err := s.ListChaptersAccessible(job.OwnerID, job.NovelID)
	if err != nil {
		return nil, nil, err
	}
	selected := chapters
	if strings.TrimSpace(job.ChapterIDs) != "" && job.ChapterIDs != "[]" {
		var ids []string
		if err := json.Unmarshal([]byte(job.ChapterIDs), &ids); err != nil {
			return nil, nil, fmt.Errorf("parse job chapter ids: %w", err)
		}
		allowed := map[string]bool{}
		for _, id := range ids {
			allowed[id] = true
		}
		selected = make([]Chapter, 0, len(ids))
		for _, chapter := range chapters {
			if allowed[chapter.ID] {
				selected = append(selected, chapter)
			}
		}
	}
	// Jobs process chapters in user-controlled position order (falling back to
	// source order for records that predate the position migration).
	sort.Slice(selected, func(i, j int) bool {
		if selected[i].Position != selected[j].Position {
			return selected[i].Position < selected[j].Position
		}
		return selected[i].ChapterOrder < selected[j].ChapterOrder
	})
	return selected, novel, nil
}

// HasActiveJobsForNovel reports whether the novel has any pending or running
// job. Exclusion and reorder are rejected while such jobs exist so in-flight
// chapter sets are never silently mutated.
func (s *Store) HasActiveJobsForNovel(novelID string) (bool, error) {
	records, err := s.App.FindRecordsByFilter(JobsCollection, "novel = {:novel} && (status = 'pending' || status = 'running')", "", 1, 0, dbx.Params{"novel": novelID})
	if err != nil {
		return false, err
	}
	return len(records) > 0, nil
}

// ListOwnedJobOverviews is the projected job listing the library assistant's
// tools consume: one JOIN resolves the novel title (no N+1) and the heavy
// columns (chapter_ids, options_json) are never read — a translate job's
// chapter list alone can reach many KB and the overview is persisted into the
// agent session trail. activeOnly keeps pending/running jobs; failedOnly adds
// the "status failed or has failed chapters" filter of the HTTP list.
func (s *Store) ListOwnedJobOverviews(userID, novelID string, activeOnly, failedOnly bool, limit int) ([]JobOverview, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 20 {
		limit = 20
	}
	where := "j.owner = {:owner}"
	params := dbx.Params{"owner": userID}
	if novelID != "" {
		where += " AND j.novel = {:novel}"
		params["novel"] = novelID
	}
	if activeOnly {
		where += " AND j.status IN ('pending', 'running')"
	}
	if failedOnly {
		where += " AND (j.status = 'failed' OR (j.failed_chapters > 0 AND j.status != 'cancelled'))"
	}
	rows := []struct {
		ID                string `db:"id"`
		Novel             string `db:"novel"`
		Comic             string `db:"comic"`
		Operation         string `db:"operation"`
		Status            string `db:"status"`
		Provider          string `db:"provider"`
		Model             string `db:"model"`
		TotalChapters     int    `db:"total_chapters"`
		CompletedChapters int    `db:"completed_chapters"`
		FailedChapters    int    `db:"failed_chapters"`
		ErrorMessage      string `db:"error_message"`
		ErrorCode         string `db:"error_code"`
		ErrorPhase        string `db:"error_phase"`
		Created           string `db:"created"`
		Updated           string `db:"updated"`
		NovelTitle        string `db:"novel_title"`
		ComicTitle        string `db:"comic_title"`
	}{}
	err := s.App.DB().NewQuery(
		"SELECT j.id, j.novel, j.comic, j.operation, j.status, j.provider, j.model, j.total_chapters, j.completed_chapters, j.failed_chapters, j.error_message, j.error_code, j.error_phase, j.created, j.updated," +
			" COALESCE(COALESCE(NULLIF(n.target_title, ''), n.source_title), '') AS novel_title," +
			" COALESCE(COALESCE(NULLIF(c.target_title, ''), c.source_title), '') AS comic_title" +
			" FROM " + JobsCollection + " j LEFT JOIN " + NovelsCollection + " n ON n.id = j.novel LEFT JOIN " + ComicsCollection + " c ON c.id = j.comic" +
			" WHERE " + where + " ORDER BY j.created DESC LIMIT {:limit}",
	).Bind(params).Bind(dbx.Params{"limit": limit}).All(&rows)
	if err != nil {
		return nil, err
	}
	out := make([]JobOverview, 0, len(rows))
	for _, row := range rows {
		out = append(out, JobOverview{
			ID:                row.ID,
			NovelID:           row.Novel,
			NovelTitle:        row.NovelTitle,
			ComicID:           row.Comic,
			ComicTitle:        row.ComicTitle,
			Operation:         row.Operation,
			Status:            row.Status,
			Provider:          row.Provider,
			Model:             row.Model,
			TotalChapters:     row.TotalChapters,
			CompletedChapters: row.CompletedChapters,
			FailedChapters:    row.FailedChapters,
			ErrorMessage:      row.ErrorMessage,
			ErrorCode:         row.ErrorCode,
			ErrorPhase:        row.ErrorPhase,
			CreatedAt:         asDateTimeString(row.Created),
			UpdatedAt:         asDateTimeString(row.Updated),
		})
	}
	return out, nil
}

// ListComicJobs lists the jobs of one comic the caller can read.
func (s *Store) ListComicJobs(userID, comicID string, failedOnly bool) ([]Job, error) {
	if _, err := s.GetComicAccessible(userID, comicID); err != nil {
		return nil, err
	}
	filter := "owner = {:owner} && comic = {:comic}"
	if failedOnly {
		filter += " && (status = 'failed' || (failed_chapters > 0 && status != 'cancelled'))"
	}
	records, err := s.App.FindRecordsByFilter(JobsCollection, filter, "-created", 200, 0, dbx.Params{"owner": userID, "comic": comicID})
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(records))
	for _, record := range records {
		out = append(out, jobFromRecord(record))
	}
	return out, nil
}

// ListActiveComicJobs returns every pending or running job for a comic.
func (s *Store) ListActiveComicJobs(comicID string) ([]Job, error) {
	records, err := s.App.FindRecordsByFilter(JobsCollection,
		"comic = {:comic} && (status = 'pending' || status = 'running')",
		"", 200, 0, dbx.Params{"comic": comicID})
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(records))
	for _, record := range records {
		out = append(out, jobFromRecord(record))
	}
	return out, nil
}

// HasActiveJobsForComic reports whether the comic has any pending or running
// job. Exclusion and reorder are rejected while such jobs exist so in-flight
// chapter sets are never silently mutated.
func (s *Store) HasActiveJobsForComic(comicID string) (bool, error) {
	records, err := s.App.FindRecordsByFilter(JobsCollection, "comic = {:comic} && (status = 'pending' || status = 'running')", "", 1, 0, dbx.Params{"comic": comicID})
	if err != nil {
		return false, err
	}
	return len(records) > 0, nil
}

// LoadComicJobChapters resolves the chapters a comic job should process: the
// comic's visible chapters, optionally filtered by the job's chapter id list,
// in reading order (position, then source order).
func (s *Store) LoadComicJobChapters(job *Job) ([]ComicChapter, *Comic, error) {
	comic, err := s.GetOwnedComic(job.OwnerID, job.ComicID)
	if err != nil {
		return nil, nil, err
	}
	chapters, err := s.ListComicChapters(job.OwnerID, job.ComicID)
	if err != nil {
		return nil, nil, err
	}
	selected := chapters
	if strings.TrimSpace(job.ChapterIDs) != "" && job.ChapterIDs != "[]" {
		var ids []string
		if err := json.Unmarshal([]byte(job.ChapterIDs), &ids); err != nil {
			return nil, nil, fmt.Errorf("parse job chapter ids: %w", err)
		}
		allowed := map[string]bool{}
		for _, id := range ids {
			allowed[id] = true
		}
		selected = make([]ComicChapter, 0, len(ids))
		for _, chapter := range chapters {
			if allowed[chapter.ID] {
				selected = append(selected, chapter)
			}
		}
	}
	sort.Slice(selected, func(i, j int) bool {
		if selected[i].Position != selected[j].Position {
			return selected[i].Position < selected[j].Position
		}
		return selected[i].ChapterOrder < selected[j].ChapterOrder
	})
	return selected, comic, nil
}
