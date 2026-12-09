package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"translator-server/internal/store"
)

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func mcpPost(t *testing.T, env *apiTestEnv, token string, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal MCP payload: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	return rec
}

func mcpCall(t *testing.T, env *apiTestEnv, token string, id int, method string, params map[string]any) mcpRPCResponse {
	t.Helper()
	resp := mcpPost(t, env, token, map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	})
	if resp.Code != http.StatusOK {
		t.Fatalf("MCP %s: got status %d: %s", method, resp.Code, resp.Body.String())
	}
	var out mcpRPCResponse
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatalf("MCP %s: decode response: %v\n%s", method, err, resp.Body.String())
	}
	return out
}

func mcpInitialize(t *testing.T, env *apiTestEnv, token string) {
	t.Helper()
	out := mcpCall(t, env, token, 1, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "yara-test", "version": "0"},
	})
	if out.Error != nil {
		t.Fatalf("initialize error: %+v", out.Error)
	}
	var result struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(out.Result, &result); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	if result.ServerInfo.Name != "yara" {
		t.Fatalf("serverInfo.name = %q, want yara", result.ServerInfo.Name)
	}
	// Stateless transport: the initialized notification is accepted (202).
	resp := mcpPost(t, env, token, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if resp.Code != http.StatusAccepted && resp.Code != http.StatusOK {
		t.Fatalf("notifications/initialized: got %d: %s", resp.Code, resp.Body.String())
	}
}

type mcpToolListEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Annotations *struct {
		ReadOnlyHint    bool  `json:"readOnlyHint"`
		DestructiveHint *bool `json:"destructiveHint"`
		IdempotentHint  bool  `json:"idempotentHint"`
		OpenWorldHint   *bool `json:"openWorldHint"`
	} `json:"annotations"`
}

func mcpToolsList(t *testing.T, env *apiTestEnv, token string) (map[string]mcpToolListEntry, string) {
	t.Helper()
	out := mcpCall(t, env, token, 2, "tools/list", map[string]any{})
	if out.Error != nil {
		t.Fatalf("tools/list error: %+v", out.Error)
	}
	var result struct {
		Tools []mcpToolListEntry `json:"tools"`
	}
	if err := json.Unmarshal(out.Result, &result); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	byName := map[string]mcpToolListEntry{}
	for _, tool := range result.Tools {
		byName[tool.Name] = tool
	}
	return byName, string(out.Result)
}

func mcpCreateToken(t *testing.T, env *apiTestEnv, authToken, scopes string) string {
	t.Helper()
	resp := doJSONRequest(t, env.handler, http.MethodPost, "/api/v1/mcp-tokens", authToken, map[string]any{
		"label": "test", "scopes": scopes,
	})
	assertStatus(t, resp, http.StatusCreated)
	var created struct {
		Token string `json:"token"`
	}
	decodeData(t, resp, &created)
	return created.Token
}

func TestMcpEndpointAuthAndCatalog(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-mcp-ep@example.com", "secret123", "Alice")
	writeToken := mcpCreateToken(t, env, alice.Token, "write")
	readToken := mcpCreateToken(t, env, alice.Token, "read")

	// Missing and invalid bearer tokens are rejected before the protocol.
	resp := mcpPost(t, env, "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}})
	assertStatus(t, resp, http.StatusUnauthorized)
	resp = mcpPost(t, env, "not-a-token", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}})
	assertStatus(t, resp, http.StatusUnauthorized)

	mcpInitialize(t, env, writeToken)

	tools, raw := mcpToolsList(t, env, writeToken)
	for _, want := range []string{"yara_list_novels", "yara_get_job", "yara_get_failed_jobs", "yara_get_comic_jobs", "yara_create_job", "yara_delete_job"} {
		if _, ok := tools[want]; !ok {
			t.Errorf("tools/list missing %q", want)
		}
	}
	for name := range tools {
		if !strings.HasPrefix(name, "yara_") {
			t.Errorf("tool name %q lacks yara_ prefix", name)
		}
	}
	for _, banned := range []string{"query_library", "ask_user", "propose_cleanup"} {
		if strings.Contains(raw, banned) {
			t.Errorf("tools/list must not mention excluded tool %q anywhere", banned)
		}
	}

	// Annotations: explicit on the classes that matter.
	if ann := tools["yara_get_job"].Annotations; ann == nil || !ann.ReadOnlyHint {
		t.Errorf("yara_get_job annotations = %+v, want readOnlyHint", ann)
	}
	if ann := tools["yara_delete_job"].Annotations; ann == nil || ann.ReadOnlyHint || ann.DestructiveHint == nil || !*ann.DestructiveHint {
		t.Errorf("yara_delete_job annotations = %+v, want destructive write", ann)
	}
	if ann := tools["yara_check_novel_updates"].Annotations; ann == nil || ann.OpenWorldHint == nil || !*ann.OpenWorldHint {
		t.Errorf("yara_check_novel_updates annotations = %+v, want openWorldHint", ann)
	}

	// Read-only tokens do not see write tools at all.
	readTools, _ := mcpToolsList(t, env, readToken)
	if _, ok := readTools["yara_list_novels"]; !ok {
		t.Error("read token should list yara_list_novels")
	}
	if _, ok := readTools["yara_create_job"]; ok {
		t.Error("read token must not list yara_create_job")
	}
}

func TestMcpToolsCallIsolationAndScopes(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-mcp-call@example.com", "secret123", "Alice")
	bob := registerUser(t, env, "bob-mcp-call@example.com", "secret123", "Bob")
	createNovel(t, env.handler, alice.Token, "Alice MCP Novel", "es", "en")
	createNovel(t, env.handler, bob.Token, "Bob MCP Novel", "es", "en")

	aliceToken := mcpCreateToken(t, env, alice.Token, "write")
	readToken := mcpCreateToken(t, env, alice.Token, "read")

	call := func(token, name string, args map[string]any) mcpRPCResponse {
		return mcpCall(t, env, token, 3, "tools/call", map[string]any{"name": name, "arguments": args})
	}
	textOf := func(out mcpRPCResponse) string {
		var result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		}
		if err := json.Unmarshal(out.Result, &result); err != nil || len(result.Content) == 0 {
			return ""
		}
		return result.Content[0].Text
	}

	out := call(aliceToken, "yara_list_novels", map[string]any{})
	text := textOf(out)
	if !strings.Contains(text, "Alice MCP Novel") {
		t.Fatalf("alice list_novels missing her novel: %s", text)
	}
	if strings.Contains(text, "Bob MCP Novel") {
		t.Fatalf("alice list_novels leaked Bob's novel: %s", text)
	}

	// A read-only token calling a write tool gets an error and creates nothing.
	out = call(readToken, "yara_create_job", map[string]any{"novelId": "x", "operation": "translate"})
	var result struct {
		IsError bool `json:"isError"`
	}
	_ = json.Unmarshal(out.Result, &result)
	if out.Error == nil && !result.IsError {
		t.Fatalf("read token write call should error, got result %s", string(out.Result))
	}
	jobs, err := env.store.ListOwnedJobOverviews(alice.User.ID, "", false, false, 20)
	if err != nil {
		t.Fatalf("list jobs: %v", err)
	}
	if len(jobs) != 0 {
		t.Fatalf("read token created %d jobs, want 0", len(jobs))
	}
}

func TestMcpRevokedTokenRejected(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-mcp-revoke@example.com", "secret123", "Alice")
	token := mcpCreateToken(t, env, alice.Token, "read")

	// Revoke through the REST CRUD surface.
	resp := doJSONRequest(t, env.handler, http.MethodGet, "/api/v1/mcp-tokens", alice.Token, nil)
	assertStatus(t, resp, http.StatusOK)
	var listed []struct {
		ID string `json:"id"`
	}
	decodeData(t, resp, &listed)
	if len(listed) != 1 {
		t.Fatalf("listed %d tokens, want 1", len(listed))
	}
	resp = doJSONRequest(t, env.handler, http.MethodDelete, "/api/v1/mcp-tokens/"+listed[0].ID, alice.Token, nil)
	assertStatus(t, resp, http.StatusNoContent)

	resp = mcpPost(t, env, token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"},
	}})
	assertStatus(t, resp, http.StatusUnauthorized)
}

func TestMcpStructuredContent(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-mcp-structured@example.com", "secret123", "Alice")
	novel := createNovel(t, env.handler, alice.Token, "Structured Novel", "es", "en")
	failed := seedJob(t, env, alice.User.ID, &store.Job{
		NovelID: novel.ID, Status: "failed", Operation: "download",
		ErrorMessage: "boom", ErrorCode: "blocked_no_worker", ErrorPhase: "plan",
		FailuresJSON: `[{"chapterOrder":2,"title":"Chapter 2","error":"HTTP 500"}]`,
	})
	token := mcpCreateToken(t, env, alice.Token, "write")

	// tools/list advertises outputSchema for core tools only.
	tools, _ := mcpToolsList(t, env, token)
	_ = tools
	out := mcpCall(t, env, token, 4, "tools/list", map[string]any{})
	var listResult struct {
		Tools []struct {
			Name         string          `json:"name"`
			OutputSchema json.RawMessage `json:"outputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(out.Result, &listResult); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	hasSchema := map[string]bool{}
	for _, tool := range listResult.Tools {
		hasSchema[tool.Name] = len(tool.OutputSchema) > 0
	}
	for _, want := range []string{"yara_get_job", "yara_list_novels", "yara_create_job"} {
		if !hasSchema[want] {
			t.Errorf("%s should advertise outputSchema", want)
		}
	}
	if hasSchema["yara_search_library"] {
		t.Error("yara_search_library should stay text-only in this phase")
	}

	// tools/call returns structuredContent alongside the text payload.
	callOut := mcpCall(t, env, token, 5, "tools/call", map[string]any{
		"name": "yara_get_job", "arguments": map[string]any{"jobId": failed.ID},
	})
	var callResult struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent map[string]any `json:"structuredContent"`
	}
	if err := json.Unmarshal(callOut.Result, &callResult); err != nil {
		t.Fatalf("decode tools/call: %v", err)
	}
	if len(callResult.Content) == 0 || callResult.Content[0].Text == "" {
		t.Fatal("structured call must keep the text payload as fallback")
	}
	if callResult.StructuredContent["errorCode"] != "blocked_no_worker" {
		t.Fatalf("structuredContent.errorCode = %v, want blocked_no_worker", callResult.StructuredContent["errorCode"])
	}
	if failures, _ := callResult.StructuredContent["failures"].([]any); len(failures) != 1 {
		t.Fatalf("structuredContent.failures = %v, want 1 entry", callResult.StructuredContent["failures"])
	}
}

// TestMcpHasCoverFlags pins the cover-presence signal over MCP: list/get
// tools for both media carry hasCover in text and structuredContent, the
// comic tools advertise outputSchema, and the rewritten list_novels
// description tells MCP clients to page and filter by hasCover instead of
// pointing at the (unexposed) query_library.
func TestMcpHasCoverFlags(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-mcp-cover@example.com", "secret123", "Alice")

	withCover := createNovel(t, env.handler, alice.Token, "MCP Con Portada", "es", "en")
	withoutCover := createNovel(t, env.handler, alice.Token, "MCP Sin Portada", "es", "en")
	resp := multipartRequest(t, env.handler, http.MethodPost, "/api/v1/novels/"+withCover.ID+"/cover", alice.Token, "cover", "cover.png", tinyPNG(t))
	assertStatus(t, resp, http.StatusOK)

	comicWithCover := createComicFor(t, env, alice.Token, "MCP Comic Con Portada")
	comicWithoutCover := createComicFor(t, env, alice.Token, "MCP Comic Sin Portada")
	resp = multipartRequest(t, env.handler, http.MethodPost, "/api/v1/comics/"+comicWithCover.ID+"/cover", alice.Token, "cover", "cover.png", tinyPNG(t))
	assertStatus(t, resp, http.StatusOK)

	token := mcpCreateToken(t, env, alice.Token, "read")

	// tools/list: descriptions rewritten for MCP, schemas advertised.
	tools, _ := mcpToolsList(t, env, token)
	if desc := tools["yara_list_novels"].Description; !strings.Contains(desc, "hasCover") || strings.Contains(desc, "query_library") {
		t.Errorf("yara_list_novels description must mention hasCover and not query_library, got %q", desc)
	}
	out := mcpCall(t, env, token, 4, "tools/list", map[string]any{})
	var listResult struct {
		Tools []struct {
			Name         string          `json:"name"`
			OutputSchema json.RawMessage `json:"outputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(out.Result, &listResult); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	hasSchema := map[string]bool{}
	for _, tool := range listResult.Tools {
		hasSchema[tool.Name] = len(tool.OutputSchema) > 0
	}
	for _, want := range []string{"yara_list_novels", "yara_get_novel", "yara_list_comics", "yara_get_comic"} {
		if !hasSchema[want] {
			t.Errorf("%s should advertise outputSchema", want)
		}
	}

	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		callOut := mcpCall(t, env, token, 5, "tools/call", map[string]any{"name": name, "arguments": args})
		var result struct {
			StructuredContent map[string]any `json:"structuredContent"`
		}
		if err := json.Unmarshal(callOut.Result, &result); err != nil {
			t.Fatalf("decode %s result: %v", name, err)
		}
		if result.StructuredContent == nil {
			t.Fatalf("%s must return structuredContent, got %s", name, string(callOut.Result))
		}
		return result.StructuredContent
	}
	itemsBy := func(structured map[string]any, key string) map[string]bool {
		t.Helper()
		out := map[string]bool{}
		items, _ := structured["items"].([]any)
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			label, _ := item[key].(string)
			out[label], _ = item["hasCover"].(bool)
		}
		return out
	}

	novels := itemsBy(call("yara_list_novels", map[string]any{}), "sourceTitle")
	if !novels["MCP Con Portada"] {
		t.Errorf("yara_list_novels: novel with cover must read hasCover=true, got %v", novels)
	}
	if _, ok := novels["MCP Sin Portada"]; !ok || novels["MCP Sin Portada"] {
		t.Errorf("yara_list_novels: novel without cover must read hasCover=false, got %v", novels)
	}

	one := call("yara_get_novel", map[string]any{"id": withoutCover.ID})
	if got, _ := one["hasCover"].(bool); got {
		t.Errorf("yara_get_novel (without cover): hasCover = %v, want false", got)
	}

	comics := itemsBy(call("yara_list_comics", map[string]any{}), "title")
	if !comics["MCP Comic Con Portada"] {
		t.Errorf("yara_list_comics: comic with cover must read hasCover=true, got %v", comics)
	}
	if _, ok := comics["MCP Comic Sin Portada"]; !ok || comics["MCP Comic Sin Portada"] {
		t.Errorf("yara_list_comics: comic without cover must read hasCover=false, got %v", comics)
	}

	one = call("yara_get_comic", map[string]any{"id": comicWithCover.ID})
	if got, _ := one["hasCover"].(bool); !got {
		t.Errorf("yara_get_comic (with cover): hasCover = %v, want true", got)
	}
	one = call("yara_get_comic", map[string]any{"id": comicWithoutCover.ID})
	if got, _ := one["hasCover"].(bool); got {
		t.Errorf("yara_get_comic (without cover): hasCover = %v, want false", got)
	}
}

func TestMcpRateLimit(t *testing.T) {
	env := newAPITestEnv(t)
	alice := registerUser(t, env, "alice-mcp-limit@example.com", "secret123", "Alice")
	token := mcpCreateToken(t, env, alice.Token, "read")

	saw429 := false
	for i := 0; i < 40 && !saw429; i++ {
		resp := mcpPost(t, env, token, map[string]any{
			"jsonrpc": "2.0", "id": i + 1, "method": "tools/list", "params": map[string]any{},
		})
		if resp.Code == http.StatusTooManyRequests {
			saw429 = true
			if resp.Header().Get("Retry-After") == "" {
				t.Fatal("429 must carry Retry-After")
			}
		}
	}
	if !saw429 {
		t.Fatal("expected a 429 once the MCP burst is exhausted")
	}
}
