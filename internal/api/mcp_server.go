package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"translator-server/internal/ai"
)

// mcpToolMeta is the MCP-side classification of an internal agent tool: the
// scope a token needs to call it and the annotations advertised to clients.
// Annotations are hints for the host (confirmation prompts), never the
// security boundary — the scope check in the handler is.
type mcpToolMeta struct {
	Scope       string // store.McpScopeRead or store.McpScopeWrite
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
	// OutputSchema, when set, is advertised as the tool's outputSchema and
	// the JSON result is also returned as structuredContent.
	OutputSchema json.RawMessage
}

func mcpRead(openWorld bool) mcpToolMeta {
	return mcpToolMeta{Scope: "read", ReadOnly: true, Destructive: false, Idempotent: true, OpenWorld: openWorld}
}

func mcpWrite(destructive, idempotent, openWorld bool) mcpToolMeta {
	return mcpToolMeta{Scope: "write", ReadOnly: false, Destructive: destructive, Idempotent: idempotent, OpenWorld: openWorld}
}

// mcpToolCatalog maps every internal agent tool name to its MCP metadata.
// Tools absent from the map are never exposed over MCP: query_library (raw
// SQL), ask_user and propose_cleanup (terminal tools of the internal chat,
// whose value lives in ChatPage rendering, not in Execute).
var mcpToolCatalog = map[string]mcpToolMeta{
	// Novel catalog reads.
	"list_novels":             mcpRead(false),
	"list_tags":               mcpRead(false),
	"list_authors":            mcpRead(false),
	"list_series":             mcpRead(false),
	"get_novel":               mcpRead(false),
	"get_novel_stats":         mcpRead(false),
	"get_novel_chapters":      mcpRead(false),
	"get_chapter":             mcpRead(false),
	"search_chapters":         mcpRead(false),
	"search_library":          mcpRead(false),
	"get_reading_progress":    mcpRead(false),
	"list_novel_epubs":        mcpRead(false),
	"preview_chapter_cleanup": mcpRead(false),
	// Jobs reads.
	"get_active_jobs":     mcpRead(false),
	"get_novel_jobs":      mcpRead(false),
	"get_job":             mcpRead(false),
	"get_failed_jobs":     mcpRead(false),
	"get_glossary":        mcpRead(false),
	"check_novel_updates": mcpRead(true),
	// Comic reads.
	"list_comics":         mcpRead(false),
	"get_comic":           mcpRead(false),
	"get_comic_chapters":  mcpRead(false),
	"get_comic_jobs":      mcpRead(false),
	"check_comic_updates": mcpRead(true),
	// Writes.
	"create_job":                  mcpWrite(true, false, false),
	"cancel_job":                  mcpWrite(false, true, false),
	"retry_job":                   mcpWrite(true, false, false),
	"delete_job":                  mcpWrite(true, false, false),
	"update_glossary":             mcpWrite(true, false, false),
	"generate_glossary":           mcpWrite(true, false, false),
	"update_novel_from_url":       mcpWrite(false, false, true),
	"set_reading_progress":        mcpWrite(false, true, false),
	"build_epub":                  mcpWrite(false, false, false),
	"translate_novel_description": mcpWrite(false, false, true),
	"update_novel":                mcpWrite(false, true, false),
	"update_chapter":              mcpWrite(true, true, false),
	"set_chapter_status":          mcpWrite(false, true, false),
	"set_chapter_excluded":        mcpWrite(false, true, false),
	"bulk_set_chapter_status":     mcpWrite(false, true, false),
	"bulk_set_chapter_excluded":   mcpWrite(false, true, false),
	"reindex_chapters":            mcpWrite(false, true, false),
	"move_chapter":                mcpWrite(false, true, false),
}

// mcpOutputSchemas declares outputSchema for the core tools. The schemas
// describe the JSON the internal tools return today (after the adapter's
// array wrapping), so clients can consume structuredContent without
// parsing the text payload. Tools not listed here stay text-only.
var mcpOutputSchemas = map[string]string{
	"list_novels":     `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"sourceTitle":{"type":"string"},"targetTitle":{"type":"string"},"author":{"type":"string"},"series":{"type":"string"},"status":{"type":"string"},"tags":{"type":"string"},"hasDescription":{"type":"boolean"},"hasSourceDescription":{"type":"boolean"},"hasCover":{"type":"boolean"}}}},"count":{"type":"integer"}}}`,
	"list_comics":     `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"title":{"type":"string"},"author":{"type":"string"},"chapterCount":{"type":"integer"},"downloadedCount":{"type":"integer"},"status":{"type":"string"},"isPublic":{"type":"boolean"},"hasCover":{"type":"boolean"}}}},"count":{"type":"integer"}}}`,
	"get_comic":       `{"type":"object","properties":{"id":{"type":"string"},"title":{"type":"string"},"author":{"type":"string"},"description":{"type":"string"},"status":{"type":"string"},"tags":{"type":"string"},"url":{"type":"string"},"hasCover":{"type":"boolean"},"stats":{"type":"object"}}}`,
	"get_novel":       `{"type":"object","properties":{"id":{"type":"string"},"sourceLanguage":{"type":"string"},"targetLanguage":{"type":"string"},"sourceTitle":{"type":"string"},"targetTitle":{"type":"string"},"sourceAuthor":{"type":"string"},"targetAuthor":{"type":"string"},"sourceSeries":{"type":"string"},"targetSeries":{"type":"string"},"sourceNumber":{"type":"string"},"targetNumber":{"type":"string"},"sourceDescription":{"type":"string"},"targetDescription":{"type":"string"},"status":{"type":"string"},"tags":{"type":"string"},"url":{"type":"string"},"hasCover":{"type":"boolean"},"notes":{"type":"string"}}}`,
	"get_chapter":     `{"type":"object","properties":{"id":{"type":"string"},"novelId":{"type":"string"},"chapterOrder":{"type":"integer"},"title":{"type":"string"},"translatedTitle":{"type":"string"},"status":{"type":"string"},"originalContent":{"type":"string"},"translatedContent":{"type":"string"},"refinedContent":{"type":"string"},"contentWindow":{"type":"object"}}}`,
	"get_active_jobs": `{"type":"object","properties":{"jobs":{"type":"array","items":` + mcpJobOverviewSchema + `},"hasActive":{"type":"boolean"}}}`,
	"get_failed_jobs": `{"type":"object","properties":{"jobs":{"type":"array","items":` + mcpJobOverviewSchema + `},"total":{"type":"integer"}}}`,
	"get_novel_jobs":  `{"type":"object","properties":{"jobs":{"type":"array","items":` + mcpJobOverviewSchema + `},"total":{"type":"integer"}}}`,
	"get_job":         `{"type":"object","properties":{"id":{"type":"string"},"novelId":{"type":"string"},"novelTitle":{"type":"string"},"comicId":{"type":"string"},"comicTitle":{"type":"string"},"operation":{"type":"string"},"status":{"type":"string"},"provider":{"type":"string"},"model":{"type":"string"},"totalChapters":{"type":"integer"},"completedChapters":{"type":"integer"},"failedChapters":{"type":"integer"},"errorMessage":{"type":"string"},"errorCode":{"type":"string"},"errorPhase":{"type":"string"},"failures":{"type":"array","items":{"type":"object","properties":{"chapterOrder":{"type":"integer"},"title":{"type":"string"},"url":{"type":"string"},"error":{"type":"string"}}}},"failuresTotal":{"type":"integer"},"failuresTruncated":{"type":"boolean"},"createdAt":{"type":"string"},"updatedAt":{"type":"string"}}}`,
	"create_job":      `{"type":"object","properties":{"jobId":{"type":"string"},"operation":{"type":"string"},"totalChapters":{"type":"integer"},"status":{"type":"string"}}}`,
}

const mcpJobOverviewSchema = `{"type":"object","properties":{"id":{"type":"string"},"novelId":{"type":"string"},"novelTitle":{"type":"string"},"comicId":{"type":"string"},"comicTitle":{"type":"string"},"operation":{"type":"string"},"status":{"type":"string"},"provider":{"type":"string"},"model":{"type":"string"},"totalChapters":{"type":"integer"},"completedChapters":{"type":"integer"},"failedChapters":{"type":"integer"},"errorMessage":{"type":"string"},"errorCode":{"type":"string"},"errorPhase":{"type":"string"},"createdAt":{"type":"string"}}}`

func init() {
	for name, schema := range mcpOutputSchemas {
		meta, ok := mcpToolCatalog[name]
		if !ok {
			continue
		}
		meta.OutputSchema = json.RawMessage(schema)
		mcpToolCatalog[name] = meta
	}
}

// mcpDescriptionReplacer rewrites internal tool references in descriptions to
// their MCP names and removes references to tools that MCP does not expose.
// Longest patterns first so e.g. get_novel_jobs wins over get_novel.
func mcpDescriptionReplacer() *strings.Replacer {
	pairs := []string{
		// Clauses that pointed at query_library (not exposed over MCP).
		"for a filter over BOTH descriptions at once, query_library is cheaper",
		"page through the results and filter by hasCover/hasDescription/hasSourceDescription when needed",
		"Use query_library for aggregate questions over many chapters at once.",
		"For aggregate questions over many chapters, page through the summaries with yara_get_novel_chapters.",
		"Answer \"which novels still have unfinished chapters\" with query_library (chapters_pending > 0).",
		"Answer \"which novels still have unfinished chapters\" by checking yara_get_novel_stats per novel.",
		"or a query_library analysis (e.g. re-translate the chapters whose translation came out too short)",
		"or from your own analysis of yara_get_novel_chapters summaries (e.g. re-translate chapters whose translation came out too short)",
		// propose_cleanup is the internal chat's approval card; over MCP the
		// dry-run preview is the sanity check.
		"Use it to sanity-check a rule before propose_cleanup, which surfaces the interactive approval card the user acts on.",
		"Use it to sanity-check a rule before applying any cleanup in the app.",
		// Safety nets for any remaining mention (e.g. inside input schemas).
		"query_library", "yara_search_library",
		"propose_cleanup", "yara_preview_chapter_cleanup",
		"ask_user", "the user",
	}
	names := make([]string, 0, len(mcpToolCatalog))
	for name := range mcpToolCatalog {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for _, name := range names {
		pairs = append(pairs, name, "yara_"+name)
	}
	return strings.NewReplacer(pairs...)
}

func boolPtr(b bool) *bool { return &b }

// normalizeMcpResult wraps bare JSON array results in an envelope so list
// tools return a consistent paginated shape; object results (which already
// carry their own pagination metadata) pass through untouched.
func normalizeMcpResult(result string) string {
	trimmed := strings.TrimSpace(result)
	if !strings.HasPrefix(trimmed, "[") {
		return result
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return result
	}
	wrapped, err := json.Marshal(map[string]any{"items": items, "count": len(items)})
	if err != nil {
		return result
	}
	return string(wrapped)
}

// buildMcpServer creates the per-request MCP server for one authenticated
// token: the internal agent tools for userID, filtered by scope, renamed
// with the yara_ prefix and annotated per mcpToolCatalog.
func (s *Server) buildMcpServer(userID, tokenID, scopes string) *mcp.Server {
	version := s.Version
	if version == "" {
		version = "dev"
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "yara", Title: "Yara", Version: version}, nil)
	replacer := mcpDescriptionReplacer()

	tools := append(s.agentNovelTools(userID), s.agentComicTools(userID)...)
	for _, tool := range tools {
		meta, ok := mcpToolCatalog[tool.Name]
		if !ok {
			continue
		}
		if meta.Scope == "write" && scopes != "write" {
			continue
		}
		s.registerMcpTool(server, tool, meta, userID, tokenID, scopes, replacer)
	}
	return server
}

func (s *Server) registerMcpTool(server *mcp.Server, tool ai.AgentTool, meta mcpToolMeta, userID, tokenID, scopes string, replacer *strings.Replacer) {
	mcpTool := &mcp.Tool{
		Name:        "yara_" + tool.Name,
		Description: replacer.Replace(tool.Description),
		// Schemas also mention internal tool names in field descriptions;
		// sanitize them the same way so no excluded tool leaks through.
		InputSchema: json.RawMessage(replacer.Replace(string(tool.InputSchema))),
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    meta.ReadOnly,
			DestructiveHint: boolPtr(meta.Destructive),
			IdempotentHint:  meta.Idempotent,
			OpenWorldHint:   boolPtr(meta.OpenWorld),
		},
	}
	if len(meta.OutputSchema) > 0 {
		mcpTool.OutputSchema = meta.OutputSchema
	}

	handler := func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// Defense in depth: tools/list already hides write tools from
		// read-only tokens, but a client can call an unlisted name.
		if meta.Scope == "write" && scopes != "write" {
			slog.Warn("mcp write tool called with read-only token", "userId", userID, "tokenId", tokenID, "tool", tool.Name)
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "this MCP token is read-only; create a write-scoped token in Yara Settings to call " + tool.Name}},
				IsError: true,
			}, nil
		}

		args := req.Params.Arguments
		if len(args) == 0 {
			args = json.RawMessage("{}")
		}
		result, err := tool.Execute(ctx, args)
		if err != nil {
			slog.Warn("mcp tool call failed", "userId", userID, "tokenId", tokenID, "tool", tool.Name, "error", err)
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}},
				IsError: true,
			}, nil
		}
		slog.Info("mcp tool call", "userId", userID, "tokenId", tokenID, "tool", tool.Name)

		normalized := normalizeMcpResult(result)
		callResult := &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: normalized}},
		}
		if len(meta.OutputSchema) > 0 {
			var structured any
			if err := json.Unmarshal([]byte(normalized), &structured); err == nil {
				callResult.StructuredContent = structured
			}
		}
		return callResult, nil
	}

	server.AddTool(mcpTool, handler)
}
