package api

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"os"
	"testing"

	"translator-server/internal/ai"
	"translator-server/internal/store"
)

type mcpEvalFile struct {
	Pairs []struct {
		Question string `xml:"question"`
		Answer   string `xml:"answer"`
	} `xml:"qa_pair"`
}

// TestMcpEvaluationFixtureDerivable seeds the deterministic library the
// evaluation questions in testdata/mcp-eval/evaluation.xml were written
// against, then derives every expected answer by calling the agent tools
// directly. It proves the questions are answerable with read-only tools and
// that the answers are stable for this fixture; running them through a real
// LLM is a manual step documented in docs/mcp.md.
func TestMcpEvaluationFixtureDerivable(t *testing.T) {
	raw, err := os.ReadFile("testdata/mcp-eval/evaluation.xml")
	if err != nil {
		t.Fatalf("read evaluation file: %v", err)
	}
	var eval mcpEvalFile
	if err := xml.Unmarshal(raw, &eval); err != nil {
		t.Fatalf("parse evaluation file: %v", err)
	}
	if len(eval.Pairs) != 10 {
		t.Fatalf("evaluation file has %d qa pairs, want 10", len(eval.Pairs))
	}

	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-mcp-eval@example.com", "secret123", "Alice")

	createEvalNovel := func(title, author string) novelPayload {
		t.Helper()
		resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/novels", alice.Token, map[string]any{
			"sourceTitle": title, "sourceAuthor": author,
			"sourceLanguage": "en", "targetLanguage": "es",
		})
		assertStatus(t, resp, http.StatusCreated)
		var novel novelPayload
		decodeData(t, resp, &novel)
		return novel
	}
	createEvalChapter := func(novelID, title, body string, order int, status string) {
		t.Helper()
		resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/novels/"+novelID+"/chapters", alice.Token, map[string]any{
			"chapterOrder": order, "title": title, "originalContent": body,
		})
		assertStatus(t, resp, http.StatusCreated)
		var chapter chapterPayload
		decodeData(t, resp, &chapter)
		if status != "" {
			resp = doJSONRequest(t, env.handler, http.MethodPatch, "/api/v1/novels/"+novelID+"/chapters/"+chapter.ID+"/status", alice.Token, map[string]any{
				"status": status,
			})
			assertStatus(t, resp, http.StatusOK)
		}
	}

	alpha := createEvalNovel("Eval Alpha", "Eval Author")
	beta := createEvalNovel("Eval Beta", "Other Author")

	createEvalChapter(alpha.ID, "Chapter One", "alpha one", 1, "translated")
	createEvalChapter(alpha.ID, "Chapter Two", "this body contains needle-phrase", 2, "")
	createEvalChapter(alpha.ID, "Chapter Three", "alpha three", 3, "")

	createEvalChapter(beta.ID, "Beta One", "beta one", 1, "translated")
	createEvalChapter(beta.ID, "Beta Two", "beta two", 2, "translated")

	failedJob := seedJob(t, env, alice.User.ID, &store.Job{
		NovelID: alpha.ID, Status: "failed", Operation: "download",
		ErrorMessage: "boom", ErrorCode: "blocked_no_worker", ErrorPhase: "plan",
		TotalChapters: 3, FailedChapters: 1,
		FailuresJSON: `[{"chapterOrder":2,"title":"Chapter Two","error":"HTTP 500"}]`,
	})
	seedJob(t, env, alice.User.ID, &store.Job{
		NovelID: beta.ID, Status: "pending", Operation: "translate",
	})

	tool := func(name string) ai.AgentTool {
		return findAgentTool(t, env, alice.User.ID, "both", name)
	}
	run := func(name, args string) string {
		t.Helper()
		result, err := tool(name).Execute(context.Background(), json.RawMessage(args))
		if err != nil {
			t.Fatalf("tool %s: %v", name, err)
		}
		return result
	}

	type novelListEntry struct {
		ID     string `json:"id"`
		Title  string `json:"sourceTitle"`
		Author string `json:"author"`
	}
	var novels []novelListEntry
	if err := json.Unmarshal([]byte(run("list_novels", `{}`)), &novels); err != nil {
		t.Fatalf("decode list_novels: %v", err)
	}
	statsOf := func(novelID string) struct {
		Total      int `json:"totalChapters"`
		Translated int `json:"translatedChapters"`
	} {
		t.Helper()
		var stats struct {
			Total      int `json:"totalChapters"`
			Translated int `json:"translatedChapters"`
		}
		if err := json.Unmarshal([]byte(run("get_novel_stats", fmt.Sprintf(`{"id":%q}`, novelID))), &stats); err != nil {
			t.Fatalf("decode get_novel_stats: %v", err)
		}
		return stats
	}
	novelIDByTitle := func(title string) string {
		for _, n := range novels {
			if n.Title == title {
				return n.ID
			}
		}
		t.Fatalf("novel %q not in list_novels result %v", title, novels)
		return ""
	}

	derived := make([]string, len(eval.Pairs))
	derived[0] = fmt.Sprint(len(novels))

	// Most pending chapters.
	mostPendingTitle, mostPending := "", -1
	for _, n := range novels {
		stats := statsOf(n.ID)
		if pending := stats.Total - stats.Translated; pending > mostPending {
			mostPending, mostPendingTitle = pending, n.Title
		}
	}
	derived[1] = mostPendingTitle

	derived[2] = fmt.Sprint(statsOf(novelIDByTitle("Eval Beta")).Translated)

	for _, n := range novels {
		if n.Title == "Eval Alpha" {
			derived[3] = n.Author
		}
	}

	var searchResult struct {
		Novels []struct {
			NovelTitle string `json:"novelTitle"`
			HitCount   int    `json:"hitCount"`
		} `json:"novels"`
	}
	if err := json.Unmarshal([]byte(run("search_library", `{"query":"needle-phrase"}`)), &searchResult); err != nil {
		t.Fatalf("decode search_library: %v", err)
	}
	for _, hitNovel := range searchResult.Novels {
		if hitNovel.HitCount > 0 {
			derived[4] = hitNovel.NovelTitle
			break
		}
	}

	var failedList struct {
		Jobs []struct {
			ID        string `json:"id"`
			ErrorCode string `json:"errorCode"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal([]byte(run("get_failed_jobs", `{}`)), &failedList); err != nil {
		t.Fatalf("decode get_failed_jobs: %v", err)
	}
	if len(failedList.Jobs) > 0 {
		derived[5] = failedList.Jobs[0].ErrorCode
	}
	var jobDetail struct {
		FailuresTotal int `json:"failuresTotal"`
	}
	if err := json.Unmarshal([]byte(run("get_job", fmt.Sprintf(`{"jobId":%q}`, failedJob.ID))), &jobDetail); err != nil {
		t.Fatalf("decode get_job: %v", err)
	}
	derived[6] = fmt.Sprint(jobDetail.FailuresTotal)

	var activeList struct {
		Jobs []struct {
			NovelTitle string `json:"novelTitle"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal([]byte(run("get_active_jobs", `{}`)), &activeList); err != nil {
		t.Fatalf("decode get_active_jobs: %v", err)
	}
	if len(activeList.Jobs) > 0 {
		derived[7] = activeList.Jobs[0].NovelTitle
	}

	var chaptersResult struct {
		Chapters []struct {
			ChapterOrder int    `json:"chapterOrder"`
			Title        string `json:"title"`
		} `json:"chapters"`
	}
	if err := json.Unmarshal([]byte(run("get_novel_chapters", fmt.Sprintf(`{"id":%q}`, alpha.ID))), &chaptersResult); err != nil {
		t.Fatalf("decode get_novel_chapters: %v", err)
	}
	for _, ch := range chaptersResult.Chapters {
		if ch.ChapterOrder == 2 {
			derived[8] = ch.Title
		}
	}

	derived[9] = fmt.Sprint(statsOf(alpha.ID).Total)

	for i, pair := range eval.Pairs {
		if derived[i] != pair.Answer {
			t.Errorf("qa %d (%q): derived %q, want %q", i+1, pair.Question, derived[i], pair.Answer)
		}
	}
}
