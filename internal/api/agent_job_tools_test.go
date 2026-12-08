package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"translator-server/internal/ai"
	"translator-server/internal/store"
)

func findAgentTool(t *testing.T, env *apiTestEnv, userID, media, name string) ai.AgentTool {
	t.Helper()
	for _, tool := range env.server.agentTools(userID, media) {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("agent tool %q not found in media %q catalog", name, media)
	return ai.AgentTool{}
}

func executeAgentTool(t *testing.T, tool ai.AgentTool, args string) map[string]any {
	t.Helper()
	result, err := tool.Execute(context.Background(), json.RawMessage(args))
	if err != nil {
		t.Fatalf("tool %s failed: %v", tool.Name, err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(result), &out); err != nil {
		t.Fatalf("tool %s result is not JSON: %v\n%s", tool.Name, err, result)
	}
	return out
}

func seedJob(t *testing.T, env *apiTestEnv, userID string, job *store.Job) *store.Job {
	t.Helper()
	if job.ChapterIDs == "" {
		job.ChapterIDs = "[]"
	}
	if job.OptionsJSON == "" {
		job.OptionsJSON = "{}"
	}
	if err := env.server.Store.CreateJob(userID, job); err != nil {
		t.Fatalf("seed job: %v", err)
	}
	return job
}

// TestAgentJobFailureTools covers the failure-lifecycle tools added with the
// job error detail surface: get_job (full detail + paged failures),
// get_failed_jobs (cross-novel/comic attention list) and get_comic_jobs.
func TestAgentJobFailureTools(t *testing.T) {
	setup := newAgentToolsTestSetup(t, "Novela de fallos")
	env, alice, bob := setup.env, setup.alice, setup.bob

	failed := seedJob(t, env, alice.User.ID, &store.Job{
		NovelID: setup.aliceNovel.ID, Status: "failed", Operation: "download",
		ErrorMessage: "2 of 3 chapters failed", ErrorCode: "blocked_no_worker", ErrorPhase: "plan",
		TotalChapters: 3, FailedChapters: 2,
		FailuresJSON: `[{"chapterOrder":2,"title":"Chapter 2","error":"HTTP 500"},{"chapterOrder":3,"title":"Chapter 3","error":"empty content"}]`,
	})
	cancelled := seedJob(t, env, alice.User.ID, &store.Job{
		NovelID: setup.aliceNovel.ID, Status: "cancelled", Operation: "translate",
		FailedChapters: 1,
	})
	bobFailed := seedJob(t, env, bob.User.ID, &store.Job{
		NovelID: setup.bobNovel.ID, Status: "failed", Operation: "translate",
		ErrorCode: "provider_error", ErrorPhase: "run",
	})

	comic := createComicFor(t, env, alice.Token, "Comic de fallos")
	comicFailed := seedJob(t, env, alice.User.ID, &store.Job{
		ComicID: comic.ID, Status: "failed", Operation: "download",
		ErrorMessage: "no pages", ErrorCode: "blocked", ErrorPhase: "download",
		FailuresJSON: `[{"chapterOrder":1,"title":"Cap 1","error":"HTTP 403"}]`,
	})
	seedJob(t, env, alice.User.ID, &store.Job{
		ComicID: comic.ID, Status: "done", Operation: "check",
	})

	// get_job: full detail with error codes and paged failures.
	getJob := findAgentTool(t, env, alice.User.ID, "novels", "get_job")
	detail := executeAgentTool(t, getJob, fmt.Sprintf(`{"jobId":%q}`, failed.ID))
	if detail["errorCode"] != "blocked_no_worker" || detail["errorPhase"] != "plan" {
		t.Fatalf("get_job error fields: got code=%v phase=%v", detail["errorCode"], detail["errorPhase"])
	}
	if detail["novelTitle"] != "Novela de fallos" {
		t.Fatalf("get_job novelTitle = %v, want seeded title", detail["novelTitle"])
	}
	failures, _ := detail["failures"].([]any)
	if len(failures) != 2 || detail["failuresTotal"] != float64(2) || detail["failuresTruncated"] != false {
		t.Fatalf("get_job failures: got %v total=%v truncated=%v", failures, detail["failuresTotal"], detail["failuresTruncated"])
	}

	page := executeAgentTool(t, getJob, fmt.Sprintf(`{"jobId":%q,"failureLimit":1}`, failed.ID))
	if pageFailures, _ := page["failures"].([]any); len(pageFailures) != 1 || page["failuresTruncated"] != true {
		t.Fatalf("get_job first page: got %v truncated=%v", pageFailures, page["failuresTruncated"])
	}
	page2 := executeAgentTool(t, getJob, fmt.Sprintf(`{"jobId":%q,"failureOffset":1,"failureLimit":1}`, failed.ID))
	if page2Failures, _ := page2["failures"].([]any); len(page2Failures) != 1 {
		t.Fatalf("get_job second page: got %v", page2Failures)
	} else if first, _ := page2Failures[0].(map[string]any); first["chapterOrder"] != float64(3) {
		t.Fatalf("get_job second page first failure = %v, want chapterOrder 3", first)
	}

	// get_job must not leak another user's job.
	bobGetJob := findAgentTool(t, env, bob.User.ID, "novels", "get_job")
	if _, err := bobGetJob.Execute(context.Background(), json.RawMessage(fmt.Sprintf(`{"jobId":%q}`, failed.ID))); err == nil || !strings.Contains(err.Error(), "job not found") {
		t.Fatalf("foreign get_job: got err=%v, want 'job not found'", err)
	}

	// get_failed_jobs: cross-novel/comic attention list, no cancelled, no foreign.
	getFailed := findAgentTool(t, env, alice.User.ID, "both", "get_failed_jobs")
	list := executeAgentTool(t, getFailed, `{}`)
	jobs, _ := list["jobs"].([]any)
	ids := map[string]map[string]any{}
	for _, raw := range jobs {
		entry, _ := raw.(map[string]any)
		ids[entry["id"].(string)] = entry
	}
	if _, ok := ids[failed.ID]; !ok {
		t.Fatalf("get_failed_jobs missing novel failed job: %v", ids)
	}
	if _, ok := ids[cancelled.ID]; ok {
		t.Fatal("get_failed_jobs must exclude cancelled jobs")
	}
	if _, ok := ids[bobFailed.ID]; ok {
		t.Fatal("get_failed_jobs must not leak another user's jobs")
	}
	comicEntry, ok := ids[comicFailed.ID]
	if !ok {
		t.Fatalf("get_failed_jobs missing comic failed job: %v", ids)
	}
	if comicEntry["comicId"] != comic.ID || comicEntry["comicTitle"] != "Comic de fallos" {
		t.Fatalf("comic entry = %v, want comicId/comicTitle resolved", comicEntry)
	}

	// get_comic_jobs: per-comic list with failedOnly.
	getComicJobs := findAgentTool(t, env, alice.User.ID, "comics", "get_comic_jobs")
	comicList := executeAgentTool(t, getComicJobs, fmt.Sprintf(`{"comicId":%q,"failedOnly":true}`, comic.ID))
	comicJobs, _ := comicList["jobs"].([]any)
	if len(comicJobs) != 1 {
		t.Fatalf("get_comic_jobs failedOnly: got %d jobs, want 1: %v", len(comicJobs), comicJobs)
	}
	allComicJobs := executeAgentTool(t, getComicJobs, fmt.Sprintf(`{"comicId":%q}`, comic.ID))
	if all, _ := allComicJobs["jobs"].([]any); len(all) != 2 {
		t.Fatalf("get_comic_jobs all: got %d jobs, want 2", len(all))
	}
}
