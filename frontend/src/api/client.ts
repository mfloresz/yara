import type { Ref } from "vue";
import { createHttpClient, unwrapCollection } from "@/api/http";
import type {
  AdminEffectivePrompt,
  AdminInvitation,
  AdminPromptOverride,
  AdminProviderKey,
  AdminUser,
  AdminUserStats,
  AgentChatEvent,
  AgentSession,
  AuthResponse,
  InvitationValidation,
  PasswordResetValidation,
  SetupStatus,
  BatchCheckResponse,
  BatchUpdateResponse,
  BatchUpdateSelection,
  BatchTranslateResponse,
  BatchTranslateSelection,
  BatchTranslateStartResponse,
  ChapterSummary,
  ChapterSummaryPage,
  CleanPreviewBulkResponse,
  CleanPreviewResponse,
  EpubPreviewResult,
  GeneralPromptKey,
  GeneralPromptRecord,
  ImportEpubResult,
  ImportIntoNovelResult,
  ImportUrlResult,
  ImportZipResult,
  NovelEpubRecord,
  PaginatedResult,
  PreviewUrlResult,
  ProvidersResponse,
  ReadingProgress,
  RedownloadFromUrlResult,
  ServerSettings,
  UpdateUrlPreviewResult,
  UpdateUrlResult,
  McpToken,
  WorkerToken,
  V1CollectionMeta,
} from "@/api/types";
import type {
  Chapter,
  ChapterUpsertInput,
  CreateNovelInput,
  Novel,
  ReadingStatus,
  TranslationJob,
  TranslationJobOptions,
  UpdateNovelInput,
  Comic,
  ComicChapter,
  ComicChapterStats,
  ComicChapterStatus,
  ComicChapterSummary,
  ComicPage,
  ComicReadingProgress,
  ComicMangaBlock,
  ComicMangaPageDetail,
  MangaTestResult,
  MangaVisualSettings,
} from "@/domain";
import {
  normalizePromptSettings,
  type ServerDefaults,
  type ServerTranslationDefaults,
  type GlossaryGenerationOptions,
} from "@/domain/project-settings";
import { getApiBaseUrl } from "@/utils/api-base-url";
import { ensureGlossaryIds } from "@/utils/project-settings";

function normalizeNovel(
  novel: Novel,
  translationDefaults?: ServerTranslationDefaults,
): Novel {
  return {
    ...novel,
    sourceTitle: typeof novel.sourceTitle === "string" ? novel.sourceTitle : "",
    sourceAuthor:
      typeof novel.sourceAuthor === "string" ? novel.sourceAuthor : "",
    sourceDescription:
      typeof novel.sourceDescription === "string"
        ? novel.sourceDescription
        : "",
    sourceSeries:
      typeof novel.sourceSeries === "string" ? novel.sourceSeries : "",
    sourceNumber:
      typeof novel.sourceNumber === "string" ? novel.sourceNumber : "",
    targetTitle: typeof novel.targetTitle === "string" ? novel.targetTitle : "",
    targetAuthor:
      typeof novel.targetAuthor === "string" ? novel.targetAuthor : "",
    targetDescription:
      typeof novel.targetDescription === "string"
        ? novel.targetDescription
        : "",
    targetSeries:
      typeof novel.targetSeries === "string" ? novel.targetSeries : "",
    targetNumber:
      typeof novel.targetNumber === "string" ? novel.targetNumber : "",
    glossary: ensureGlossaryIds(novel.glossary),
    prompts: normalizePromptSettings(novel.prompts),
    notes: typeof novel.notes === "string" ? novel.notes : "",
    aiOptions: {
      provider: novel.aiOptions?.provider ?? "",
      model: novel.aiOptions?.model ?? "",
      timeoutMs: novel.aiOptions?.timeoutMs ?? undefined,
      titleEnabled: novel.aiOptions?.titleEnabled ?? null,
      titleProvider: novel.aiOptions?.titleProvider ?? "",
      titleModel: novel.aiOptions?.titleModel ?? "",
    },
    translationOptions: {
      ...(translationDefaults ?? {}),
      ...(novel.translationOptions ?? {}),
    },
    cleanupRules: Array.isArray(novel.cleanupRules) ? novel.cleanupRules : [],
    url: typeof novel.url === "string" ? novel.url : "",
    customCommands:
      typeof novel.customCommands === "string" ? novel.customCommands : "",
    canUpdate: Boolean(novel.canUpdate),
    requiresBrowser: Boolean(novel.requiresBrowser),
    status:
      novel.status === "completed" ||
      novel.status === "hiatus" ||
      novel.status === "cancelled"
        ? novel.status
        : "ongoing",
    tags: Array.isArray(novel.tags)
      ? novel.tags.filter((tag): tag is string => typeof tag === "string")
      : [],
    ownerId: typeof novel.ownerId === "string" ? novel.ownerId : "",
    isPublic: Boolean(novel.isPublic),
    chapterCount: Number.isFinite(novel.chapterCount) ? novel.chapterCount : 0,
    translatedCount: Number.isFinite(novel.translatedCount)
      ? novel.translatedCount
      : 0,
    completedCount: Number.isFinite(novel.completedCount)
      ? novel.completedCount
      : 0,
    originalCharCount: Number.isFinite(novel.originalCharCount)
      ? novel.originalCharCount
      : 0,
    translatedCharCount: Number.isFinite(novel.translatedCharCount)
      ? novel.translatedCharCount
      : 0,
    refinedCharCount: Number.isFinite(novel.refinedCharCount)
      ? novel.refinedCharCount
      : 0,
    totalCharCount: Number.isFinite(novel.totalCharCount)
      ? novel.totalCharCount
      : 0,
    maxChapterOrder: Number.isFinite(novel.maxChapterOrder)
      ? novel.maxChapterOrder
      : 0,
  };
}

// Sparse fieldset for the dashboard / library list view. Excludes heavy
// fields (glossary, tags, aiOptions, translationOptions, cleanupRules,
// descriptions, notes) so the list payload stays small. The detail page
// fetches a full novel via `GET /api/v1/novels/{id}` (no fields filter).
const NOVEL_LIST_FIELDS =
  "id,sourceTitle,sourceAuthor,targetTitle,targetAuthor,status,chapterCount,translatedCount,completedCount,coverPath,createdAt,updatedAt,canUpdate,requiresBrowser,lastCheckedAt,lastCheckNewChapters,ownerId,isPublic,sourceLanguage,targetLanguage,url,glossaryCount,tags,lastReadAt,readingStatus";

// Sparse fieldset for the operations page. It only reads counters, languages,
// the origin-URL check fields and status; the library/detail fields above
// would be downloaded and discarded there.
export const NOVEL_OPS_FIELDS =
  "id,sourceTitle,sourceAuthor,coverPath,status,chapterCount,translatedCount,sourceLanguage,targetLanguage,url,canUpdate,requiresBrowser,lastCheckedAt,lastCheckNewChapters";

function buildQuery(
  params: Record<string, string | number | undefined | null>,
): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === "") continue;
    search.set(key, String(value));
  }
  return search.size > 0 ? `?${search.toString()}` : "";
}

export function createApiClient(defaultsRef: Ref<ServerDefaults | null>) {
  const http = createHttpClient({ baseUrl: getApiBaseUrl() });
  const withDefaults = (novel: Novel) =>
    normalizeNovel(novel, defaultsRef.value?.translation);

  return {
    auth: {
      register(input: { email: string; password: string; name?: string; setupToken?: string }) {
        return http.post<AuthResponse>("/api/v1/auth/register", input);
      },
      async setupStatus(): Promise<SetupStatus> {
        return http.get<SetupStatus>("/api/v1/auth/setup-status");
      },
      async validateInvitation(token: string): Promise<InvitationValidation> {
        return http.post<InvitationValidation>(
          "/api/v1/auth/invitations/validate",
          { token },
        );
      },
      async acceptInvitation(input: { token: string; password: string }) {
        return http.post<{ email: string; role: string }>(
          "/api/v1/auth/invitations/accept",
          input,
        );
      },
      login(input: { email: string; password: string }) {
        return http.post<AuthResponse>("/api/v1/auth/login", input);
      },
      async validatePasswordReset(token: string): Promise<PasswordResetValidation> {
        return http.post<PasswordResetValidation>(
          "/api/v1/auth/password-reset/validate",
          { token },
        );
      },
      async acceptPasswordReset(input: { token: string; password: string }) {
        return http.post<{ email: string }>(
          "/api/v1/auth/password-reset/accept",
          input,
        );
      },
      refresh() {
        return http.post<AuthResponse>("/api/v1/auth/refresh");
      },
      logout() {
        return http.post<void>("/api/v1/auth/logout");
      },
      logoutAll() {
        return http.post<void>("/api/v1/auth/logout-all");
      },
      changePassword(input: { currentPassword: string; newPassword: string; newPasswordConfirm: string }) {
        return http.post<void>("/api/v1/auth/change-password", input);
      },
    },
    admin: {
      async listUsers(): Promise<AdminUser[]> {
        const result = await http.get<unknown>("/api/v1/admin/users");
        const { data } = unwrapCollection<AdminUser[]>(result);
        return Array.isArray(data) ? data : [];
      },
      async updateUserRole(userId: string, role: "admin" | "user") {
        return http.patch<AdminUser>(`/api/v1/admin/users/${userId}`, { role });
      },
      async getUserStats(userId: string): Promise<AdminUserStats> {
        return http.get<AdminUserStats>(`/api/v1/admin/users/${userId}/stats`);
      },
      async blockUser(userId: string) {
        return http.post<AdminUser>(`/api/v1/admin/users/${userId}/block`);
      },
      async unblockUser(userId: string) {
        return http.post<AdminUser>(`/api/v1/admin/users/${userId}/unblock`);
      },
      async deleteUser(
        userId: string,
        input: { mode: "with-novels" | "transfer"; transferToUserId?: string },
      ) {
        return http.deleteWithBody<void>(`/api/v1/admin/users/${userId}`, input);
      },
      async createPasswordReset(userId: string) {
        return http.post<{ resetUrl: string; expiresAt?: string }>(
          `/api/v1/admin/users/${userId}/password-resets`,
          {},
        );
      },
      async listInvitations(): Promise<AdminInvitation[]> {
        const result = await http.get<unknown>("/api/v1/admin/invitations");
        const { data } = unwrapCollection<AdminInvitation[]>(result);
        return Array.isArray(data) ? data : [];
      },
      async createInvitation(input: { email: string; role: string }) {
        return http.post<{ invitation: AdminInvitation; invitationUrl: string }>(
          "/api/v1/admin/invitations",
          input,
        );
      },
      async deleteInvitation(invitationId: string) {
        return http.delete<void>(`/api/v1/admin/invitations/${invitationId}`);
      },
      async listProviderKeys(): Promise<AdminProviderKey[]> {
        const result = await http.get<unknown>("/api/v1/admin/provider-keys");
        const { data } = unwrapCollection<AdminProviderKey[]>(result);
        return Array.isArray(data) ? data : [];
      },
      async upsertProviderKey(
        provider: string,
        payload: { apiKey?: string; shared: boolean },
      ) {
        return http.put<AdminProviderKey>(
          `/api/v1/admin/provider-keys/${provider}`,
          payload,
        );
      },
      async deleteProviderKey(provider: string) {
        return http.delete<void>(`/api/v1/admin/provider-keys/${provider}`);
      },
      async listPromptOverrides(): Promise<AdminPromptOverride[]> {
        const result = await http.get<unknown>("/api/v1/admin/prompt-overrides");
        const { data } = unwrapCollection<AdminPromptOverride[]>(result);
        return Array.isArray(data) ? data : [];
      },
      async upsertPromptOverride(
        key: string,
        prompt: { systemPrompt?: string; userPrompt?: string },
      ) {
        return http.put<AdminPromptOverride>(
          `/api/v1/admin/prompt-overrides/${key}`,
          { prompt },
        );
      },
      async deletePromptOverride(key: string) {
        return http.delete<void>(`/api/v1/admin/prompt-overrides/${key}`);
      },
      async listEffectivePrompts(): Promise<AdminEffectivePrompt[]> {
        const result = await http.get<unknown>("/api/v1/admin/prompts");
        const { data } = unwrapCollection<AdminEffectivePrompt[]>(result);
        return Array.isArray(data) ? data : [];
      },
    },
    defaults: {
      async get(): Promise<ServerDefaults> {
        return http.get<ServerDefaults>("/api/v1/defaults");
      },
    },
    settings: {
      async get(): Promise<ServerSettings> {
        return http.get<ServerSettings>("/api/v1/settings");
      },
      async update(payload: ServerSettings): Promise<ServerSettings> {
        return http.put<ServerSettings>("/api/v1/settings", payload);
      },
    },
    providers: {
      async list(): Promise<ProvidersResponse> {
        const result = await http.get<{
          providers: Array<{
            provider: string;
            label: string;
            baseUrl: string;
            model: string;
            models?: string[];
            kind: string;
            apiKeyConfigured?: boolean;
            apiKeyUpdatedAt?: string;
            enabled?: boolean;
            concurrency?: number;
            timeoutMs?: number;
            sharedKeyAvailable?: boolean;
            usingSharedKey?: boolean;
          }>;
        }>("/api/v1/providers");
        return {
          providers: result.providers.map((provider) => ({
            id: provider.provider,
            name: provider.label,
            baseUrl: provider.baseUrl,
            models: provider.models ?? [],
            defaultModel: provider.model,
            openaiCompat: provider.kind === "openai-compatible",
            apiKeyConfigured: provider.apiKeyConfigured,
            apiKeyUpdatedAt: provider.apiKeyUpdatedAt,
            enabled: provider.enabled,
            concurrency: provider.concurrency ?? 1,
            timeoutMs: provider.timeoutMs,
            sharedKeyAvailable: provider.sharedKeyAvailable,
            usingSharedKey: provider.usingSharedKey,
          })),
        };
      },
      async update(
        providerKey: string,
        payload: { model: string; baseUrl: string; timeoutMs?: number; concurrency?: number },
      ) {
        return http.put(`/api/v1/providers/${providerKey}`, payload);
      },
      async replaceKey(providerKey: string, apiKey: string) {
        return http.put(`/api/v1/providers/${providerKey}/key`, { apiKey });
      },
      async deleteKey(providerKey: string) {
        return http.delete(`/api/v1/providers/${providerKey}/key`);
      },
    },
    novels: {
      async previewFromUrl(url: string): Promise<PreviewUrlResult> {
        return http.post<PreviewUrlResult>("/api/v1/novels/preview-from-url", {
          url,
        });
      },
      async importFromUrl(input: {
        url: string;
        sourceLanguage?: string;
        targetLanguage?: string;
        startChapter?: number;
        endChapter?: number;
      }): Promise<ImportUrlResult> {
        const result = await http.post<ImportUrlResult>(
          "/api/v1/novels/import-from-url",
          input,
        );
        return { ...result, novel: withDefaults(result.novel) };
      },
      async updateFromUrl(
        novelId: string,
        input: { startChapter?: number; endChapter?: number },
      ): Promise<UpdateUrlResult> {
        return http.post<UpdateUrlResult>(
          `/api/v1/novels/${novelId}/update-from-url`,
          input,
        );
      },
      async redownloadFromUrl(
        novelId: string,
        input: {
          startChapter?: number;
          endChapter?: number;
          confirm?: boolean;
        },
      ): Promise<RedownloadFromUrlResult> {
        return http.post<RedownloadFromUrlResult>(
          `/api/v1/novels/${novelId}/redownload-from-url`,
          input,
        );
      },
      async importIntoNovel(
        novelId: string,
        input: { url: string },
      ): Promise<ImportIntoNovelResult> {
        return http.post<ImportIntoNovelResult>(
          `/api/v1/novels/${novelId}/import-url`,
          input,
        );
      },
      async updatePreviewFromUrl(
        novelId: string,
      ): Promise<UpdateUrlPreviewResult> {
        // v1: was GET, now POST (writes lastCheckedAt; not idempotent).
        return http.post<UpdateUrlPreviewResult>(
          `/api/v1/novels/${novelId}/check-preview`,
        );
      },
      async importFromEpub(input: {
        file: Blob;
        fileName: string;
        sourceLanguage?: string;
        targetLanguage: string;
      }) {
        const form = new FormData();
        form.set(
          "file",
          new File([input.file], input.fileName, {
            type: "application/epub+zip",
          }),
        );
        if (input.sourceLanguage)
          form.set("sourceLanguage", input.sourceLanguage);
        form.set("targetLanguage", input.targetLanguage);
        const result = await http.post<ImportEpubResult>(
          "/api/v1/novels/import-epub",
          form,
        );
        return { ...result, novel: withDefaults(result.novel) };
      },
      async importFromZip(file: Blob, fileName: string): Promise<ImportZipResult> {
        const form = new FormData();
        form.set("file", new File([file], fileName, { type: "application/zip" }));
        const result = await http.post<ImportZipResult>(
          "/api/v1/novels/import-zip",
          form,
        );
        return { ...result, novel: withDefaults(result.novel) };
      },
      async list(
        params: {
          limit?: number;
          offset?: number;
          page?: number;
          perPage?: number;
          select?: string[];
          fields?: string;
          q?: string;
          field?: "all" | "title" | "author" | "series";
          sort?: "title" | "created" | "lastRead";
          order?: "asc" | "desc";
          tag?: string;
          author?: string;
          series?: string;
          shared?: "all" | "own" | "shared";
          progress?: "all" | "translated" | "completed" | "ongoing";
        } = {},
      ): Promise<PaginatedResult<Novel>> {
        // List views pass a sparse fieldset to keep payloads small; callers
        // that need a full novel fetch by id. `select` is a frontend-only
        // signal consumed by useNovels.ts to control field-level merging;
        // it does not affect the wire query.
        const fields = params.fields ?? (params.select ? undefined : NOVEL_LIST_FIELDS);
        const query = buildQuery({
          limit: params.limit,
          offset: params.offset,
          page: params.page,
          per_page: params.perPage,
          fields,
          q: params.q,
          field: params.field === "all" ? undefined : params.field,
          sort: params.sort,
          order: params.order,
          tag: params.tag,
          author: params.author,
          series: params.series,
          shared: params.shared === "all" ? undefined : params.shared,
          progress: params.progress === "all" ? undefined : params.progress,
        });
        const result = await http.get<unknown>(`/api/v1/novels${query}`);
        const { data, meta } = unwrapCollection<Novel[]>(result);
        const items = (Array.isArray(data) ? data : []).map(withDefaults);
        return {
          items,
          hasMore: meta?.has_more,
          total: meta?.total,
          page: meta?.page,
          perPage: meta?.per_page,
        };
      },
      // Server-side operations list: one page + filter counts/hosts and
      // bulk-eligibility id sets in meta, instead of downloading the
      // whole own library and filtering in the browser.
      async listOperations(params: {
        page?: number;
        perPage?: number;
        q?: string;
        filter?: string;
        host?: string;
        sort?: string;
        order?: string;
      } = {}): Promise<{
        items: Novel[];
        total: number;
        counts: NonNullable<V1CollectionMeta["counts"]>;
        hosts: NonNullable<V1CollectionMeta["hosts"]>;
        ids: string[];
        eligible: NonNullable<V1CollectionMeta["eligible"]>;
      }> {
        const query = buildQuery({
          page: params.page,
          per_page: params.perPage,
          fields: NOVEL_OPS_FIELDS,
          q: params.q,
          filter: params.filter && params.filter !== "all" ? params.filter : undefined,
          host: params.host,
          sort: params.sort,
          order: params.order,
        });
        const result = await http.get<unknown>(`/api/v1/novels/operations${query}`);
        const { data, meta } = unwrapCollection<Novel[]>(result);
        return {
          items: (Array.isArray(data) ? data : []).map(withDefaults),
          total: meta?.total ?? 0,
          counts: meta?.counts ?? { all: 0, actualizable: 0, updates: 0, pending: 0, active: 0, completed: 0 },
          hosts: meta?.hosts ?? [],
          ids: meta?.ids ?? [],
          eligible: {
            actualizable: meta?.eligible?.actualizable ?? [],
            updates: meta?.eligible?.updates ?? [],
            pending: meta?.eligible?.pending ?? [],
          },
        };
      },
      async get(novelId: string): Promise<Novel | null> {
        const novel = await http.get<Novel | null>(`/api/v1/novels/${novelId}`);
        return novel ? withDefaults(novel) : null;
      },
      async getFull(novelId: string): Promise<{ novel: Novel; chapters: Chapter[] } | null> {
        // /full returns the {novel,chapters} composite in a single envelope;
        // http auto-unwraps to the inner object.
        const result = await http.get<{ novel: Novel; chapters: Chapter[] } | null>(
          `/api/v1/novels/${novelId}/full`,
        );
        if (!result) return null;
        return { novel: withDefaults(result.novel), chapters: result.chapters };
      },
      async listTagSuggestions(query = "", limit = 100): Promise<string[]> {
        const suffix = buildQuery({ q: query.trim(), limit: limit > 0 ? limit : undefined });
        const result = await http.get<unknown>(
          `/api/v1/novels/tags/suggestions${suffix}`,
        );
        const { data } = unwrapCollection<string[]>(result);
        return Array.isArray(data)
          ? data.filter((item): item is string => typeof item === "string")
          : [];
      },
      async listSeriesSuggestions(query = "", limit = 100): Promise<string[]> {
        const suffix = buildQuery({ q: query.trim(), limit: limit > 0 ? limit : undefined });
        const result = await http.get<unknown>(
          `/api/v1/novels/series/suggestions${suffix}`,
        );
        const { data } = unwrapCollection<string[]>(result);
        return Array.isArray(data)
          ? data.filter((item): item is string => typeof item === "string")
          : [];
      },
      async listAuthorSuggestions(query = "", limit = 100): Promise<string[]> {
        const suffix = buildQuery({ q: query.trim(), limit: limit > 0 ? limit : undefined });
        const result = await http.get<unknown>(
          `/api/v1/novels/authors/suggestions${suffix}`,
        );
        const { data } = unwrapCollection<string[]>(result);
        return Array.isArray(data)
          ? data.filter((item): item is string => typeof item === "string")
          : [];
      },
      async create(data: CreateNovelInput): Promise<Novel> {
        const novel = await http.post<Novel>("/api/v1/novels", data);
        return withDefaults(novel);
      },
      async update(novelId: string, patch: UpdateNovelInput): Promise<Novel> {
        const novel = await http.patch<Novel>(
          `/api/v1/novels/${novelId}`,
          patch,
        );
        return withDefaults(novel);
      },
      async remove(novelId: string): Promise<void> {
        // v1: returns 204 No Content.
        await http.delete<void>(`/api/v1/novels/${novelId}`);
      },
      async uploadCover(novelId: string, file: File): Promise<Novel> {
        const form = new FormData();
        form.set("cover", file);
        const novel = await http.post<Novel>(
          `/api/v1/novels/${novelId}/cover`,
          form,
        );
        return withDefaults(novel);
      },
      async copy(novelId: string): Promise<Novel> {
        const novel = await http.post<Novel>(`/api/v1/novels/${novelId}/clone`);
        return withDefaults(novel);
      },
      async updateVisibility(
        novelId: string,
        isPublic: boolean,
      ): Promise<Novel> {
        const novel = await http.patch<Novel>(
          `/api/v1/novels/${novelId}/visibility`,
          { isPublic },
        );
        return withDefaults(novel);
      },
      async checkBatchUpdates(): Promise<BatchCheckResponse> {
        // v1: was GET /check-batch-updates, now POST /batch-check.
        return http.post<BatchCheckResponse>("/api/v1/novels/batch-check", {});
      },
      async batchCheck(novelIds: string[]): Promise<{ jobs: { novelId: string; jobId: string }[] }> {
        return http.post("/api/v1/novels/batch-check-scheduled", { novelIds });
      },
      async batchUpdateFromUrl(
        selections: BatchUpdateSelection[],
      ): Promise<BatchUpdateResponse> {
        return http.post<BatchUpdateResponse>(
          "/api/v1/novels/batch-update",
          { selections },
        );
      },
      async batchTranslatePreview(): Promise<BatchTranslateResponse> {
        // v1: was GET, now POST (the request triggers enqueueable work).
        return http.post<BatchTranslateResponse>(
          "/api/v1/novels/batch-translate-preview",
          {},
        );
      },
      async batchTranslate(
        selections: BatchTranslateSelection[],
      ): Promise<BatchTranslateStartResponse> {
        return http.post<BatchTranslateStartResponse>(
          "/api/v1/novels/batch-translate",
          { selections },
        );
      },
      async generateGlossary(
        novelId: string,
        options: GlossaryGenerationOptions,
      ): Promise<{ jobId: string; status: string; operation: string }> {
        return http.post(`/api/v1/novels/${novelId}/glossary/generate`, options);
      },
      async estimateGlossaryTokens(
        novelId: string,
        from: number,
        to: number,
      ): Promise<{ totalTokens: number; chapterCount: number }> {
        const params = new URLSearchParams({ from: String(from) });
        if (to > 0) params.set("to", String(to));
        return http.get(`/api/v1/novels/${novelId}/glossary/estimate-tokens?${params}`);
      },
      async translateDescription(novelId: string, sourceText: string): Promise<string> {
        const result = await http.post<{ translatedText: string }>(
          `/api/v1/novels/${novelId}/translate-description`,
          { sourceText },
        );
        return result?.translatedText ?? "";
      },
    },
    chapters: {
      async list(novelId: string): Promise<ChapterSummary[]> {
        const result = await http.get<unknown>(`/api/v1/novels/${novelId}/chapters`);
        const { data } = unwrapCollection<ChapterSummary[]>(result);
        return Array.isArray(data) ? data : [];
      },
      async listEligible(novelId: string, operation: "translate" | "refine"): Promise<ChapterSummary[]> {
        const result = await http.get<unknown>(
          `/api/v1/novels/${novelId}/chapters/eligible?operation=${operation}`,
        );
        const { data } = unwrapCollection<ChapterSummary[]>(result);
        return Array.isArray(data) ? data : [];
      },
      // Full chapter array (with content). v1 has no /chapters/full route;
      // use ?includeContent=true on the /chapters list.
      async listFull(novelId: string): Promise<Chapter[]> {
        const result = await http.get<unknown>(
          `/api/v1/novels/${novelId}/chapters?includeContent=true`,
        );
        const { data } = unwrapCollection<Chapter[]>(result);
        return Array.isArray(data) ? data : [];
      },
      listSummaries(
        novelId: string,
        params: { page?: number; perPage?: number; limit?: number; offset?: number } = {},
      ) {
        const suffix = buildQuery({
          page: params.page,
          per_page: params.perPage,
          limit: params.limit,
          offset: params.offset,
        });
        return http
          .get<unknown>(`/api/v1/novels/${novelId}/chapter-summaries${suffix}`)
          .then((result) => {
            const { data, meta } = unwrapCollection<ChapterSummary[]>(result);
            const items = Array.isArray(data) ? data : [];
            const perPage = meta?.per_page ?? params.perPage ?? items.length;
            const total = meta?.total ?? items.length;
            const offset = meta?.offset ?? params.offset ?? 0;
            return { items, total, limit: perPage, offset } satisfies ChapterSummaryPage;
          });
      },
      async gaps(novelId: string): Promise<{ gaps: Array<{ from: number; to: number; count: number }>; excludedOrders: number[] }> {
        const result = await http.get<{ gaps?: Array<{ from: number; to: number; count: number }>; excludedOrders?: number[] }>(
          `/api/v1/novels/${novelId}/chapters/gaps`,
        );
        return {
          gaps: Array.isArray(result?.gaps) ? result.gaps : [],
          excludedOrders: Array.isArray(result?.excludedOrders) ? result.excludedOrders : [],
        };
      },
      async listExcluded(novelId: string): Promise<ChapterSummary[]> {
        const result = await http.get<unknown>(`/api/v1/novels/${novelId}/chapters/excluded`);
        const { data } = unwrapCollection<ChapterSummary[]>(result);
        return Array.isArray(data) ? data : [];
      },
      async reorder(novelId: string, chapterIds: string[]): Promise<{ items: ChapterSummary[] }> {
        const result = await http.patch<{ items?: ChapterSummary[] }>(
          `/api/v1/novels/${novelId}/chapters/order`,
          { chapterIds },
        );
        return { items: Array.isArray(result?.items) ? result.items : [] };
      },
      async reindex(novelId: string): Promise<{ visible: number; excluded: number }> {
        const result = await http.post<{ visible?: number; excluded?: number }>(
          `/api/v1/novels/${novelId}/chapters/reindex`,
          {},
        );
        return {
          visible: typeof result?.visible === "number" ? result.visible : 0,
          excluded: typeof result?.excluded === "number" ? result.excluded : 0,
        };
      },
      async setVisibility(novelId: string, chapterId: string, excluded: boolean): Promise<Chapter> {
        return http.patch<Chapter>(`/api/v1/novels/${novelId}/chapters/${chapterId}/visibility`, { excluded });
      },

      get(novelId: string, chapterId: string) {
        return http.get<Chapter | null>(
          `/api/v1/novels/${novelId}/chapters/${chapterId}`,
        );
      },
      // Chapter + prev/next summaries in reading order (position) in a
      // single request. Use it for prev/next navigation so the full list
      // is only fetched when the chapter picker modal opens.
      async getWithNeighbors(novelId: string, chapterId: string): Promise<{
        chapter: Chapter | null;
        prev: ChapterSummary | null;
        next: ChapterSummary | null;
      }> {
        const result = await http.get<unknown>(
          `/api/v1/novels/${novelId}/chapters/${chapterId}?neighbors=true`,
        );
        if (typeof result === "object" && result !== null && !Array.isArray(result) && "data" in result) {
          const envelope = result as {
            data: Chapter | null;
            neighbors?: { prev?: ChapterSummary | null; next?: ChapterSummary | null };
          };
          return {
            chapter: envelope.data ?? null,
            prev: envelope.neighbors?.prev ?? null,
            next: envelope.neighbors?.next ?? null,
          };
        }
        return { chapter: (result as Chapter | null) ?? null, prev: null, next: null };
      },
      upsert(novelId: string, chapter: ChapterUpsertInput) {
        return http.post<Chapter>(
          `/api/v1/novels/${novelId}/chapters`,
          chapter,
        );
      },
      async remove(novelId: string, chapterId: string) {
        // v1: returns 204 No Content.
        await http.delete<void>(
          `/api/v1/novels/${novelId}/chapters/${chapterId}`,
        );
      },
      async bulkRemove(novelId: string, ids: string[]) {
        const result = await http.post<{ deleted?: number; requested?: number }>(
          `/api/v1/novels/${novelId}/chapters/bulk-delete`,
          { ids },
        );
        return {
          deleted: result?.deleted ?? 0,
          requested: result?.requested ?? ids.length,
        };
      },
      clean(
        novelId: string,
        input: {
          chapterIds: string[];
          mode: string;
          searchText: string;
          replaceText?: string;
          caseSensitive: boolean;
          useRegex: boolean;
          applyTo: string;
        },
      ) {
        return http.post<{
          modified: number;
          total: number;
          skipped: number;
          notFound: number;
          failed: number;
        }>(`/api/v1/novels/${novelId}/chapters/clean`, input);
      },
      cleanPreview(
        novelId: string,
        input: {
          chapterId: string;
          mode: string;
          searchText: string;
          replaceText?: string;
          caseSensitive: boolean;
          useRegex: boolean;
          applyTo: string;
        },
      ) {
        return http.post<CleanPreviewResponse>(
          `/api/v1/novels/${novelId}/chapters/clean-preview`,
          input,
        );
      },
      cleanPreviewBulk(
        novelId: string,
        input: {
          chapterIds: string[];
          mode: string;
          searchText: string;
          replaceText?: string;
          caseSensitive: boolean;
          useRegex: boolean;
          applyTo: string;
          includeText?: boolean;
        },
      ) {
        return http.post<CleanPreviewBulkResponse>(
          `/api/v1/novels/${novelId}/chapters/clean-preview-bulk`,
          input,
        );
      },
      async updateStatus(
        novelId: string,
        chapterId: string,
        status: Chapter["status"],
        errorMessage?: string,
      ) {
        await http.patch<Chapter>(
          `/api/v1/novels/${novelId}/chapters/${chapterId}/status`,
          { status, errorMessage },
        );
      },
    },
    jobs: {
      create(
        novelId: string,
        chapterIds: string[],
        options: TranslationJobOptions = {},
      ) {
        return http.post<TranslationJob>(
          `/api/v1/novels/${novelId}/jobs`,
          {
            chapterIds,
            operation: options.operation,
            options: {
              provider: options.provider,
              model: options.model,
            },
          },
        );
      },
      async list(
        novelId: string,
        options: { failedOnly?: boolean; page?: number; perPage?: number } = {},
      ): Promise<TranslationJob[]> {
        const suffix = buildQuery({
          failedOnly: options.failedOnly ? "1" : undefined,
          page: options.page,
          per_page: options.perPage,
        });
        const result = await http.get<unknown>(
          `/api/v1/novels/${novelId}/jobs${suffix}`,
        );
        const { data } = unwrapCollection<TranslationJob[]>(result);
        return Array.isArray(data) ? data : [];
      },
      // v1 returns hasActive alongside the active jobs list, so a single
      // /jobs/active fetch powers both `status` and `listActive` callers.
      async status(): Promise<{ hasActive: boolean }> {
        const result = await http.get<{ data?: { hasActive?: boolean } }>(
          "/api/v1/jobs/active",
        );
        return { hasActive: Boolean(result.data?.hasActive) };
      },
      async listActive(): Promise<TranslationJob[]> {
        const result = await http.get<{ data?: { jobs?: TranslationJob[] } }>(
          "/api/v1/jobs/active",
        );
        return Array.isArray(result.data?.jobs) ? result.data.jobs : [];
      },
      // listDrawer powers the jobs drawer: active jobs plus the failed
      // jobs that stay listed until deleted (`attention`). hasActive only
      // mirrors pending/running work, for the shell badge.
      async listDrawer(): Promise<{
        jobs: TranslationJob[];
        attention: TranslationJob[];
        hasActive: boolean;
      }> {
        const result = await http.get<{
          data?: {
            jobs?: TranslationJob[];
            attention?: TranslationJob[];
            hasActive?: boolean;
          };
        }>("/api/v1/jobs/active");
        return {
          jobs: Array.isArray(result.data?.jobs) ? result.data.jobs : [],
          attention: Array.isArray(result.data?.attention) ? result.data.attention : [],
          hasActive: Boolean(result.data?.hasActive),
        };
      },
      async get(jobId: string): Promise<TranslationJob> {
        return http.get<TranslationJob>(`/api/v1/jobs/${jobId}`);
      },
      async delete(jobId: string): Promise<void> {
        await http.delete<void>(`/api/v1/jobs/${jobId}`);
      },
      async update(jobId: string, patch: Partial<TranslationJob>): Promise<TranslationJob> {
        // v1 split PATCH /jobs/{jobId} into two explicit sub-routes: cancel
        // and retry. Any other status is a no-op; we just refetch the job.
        const status = (patch as { status?: string }).status;
        if (status === "cancelled") {
          return http.post<TranslationJob>(`/api/v1/jobs/${jobId}/cancel`);
        }
        if (status === "pending") {
          return http.post<TranslationJob>(`/api/v1/jobs/${jobId}/retry`);
        }
        return http.get<TranslationJob>(`/api/v1/jobs/${jobId}`);
      },
    },
    prompts: {
      async list() {
        const result = await http.get<unknown>("/api/v1/prompts");
        const { data } = unwrapCollection<GeneralPromptRecord[]>(result);
        return (Array.isArray(data) ? data : []) as GeneralPromptRecord[];
      },
      upsert(input: {
        key: GeneralPromptKey;
        label?: string;
        description?: string;
        prompt: { systemPrompt?: string; userPrompt?: string };
        active?: boolean;
      }) {
        return http.put<GeneralPromptRecord>(
          `/api/v1/prompts/${input.key}`,
          input,
        );
      },
      async reset(key: GeneralPromptKey) {
        return http.delete<GeneralPromptRecord>(`/api/v1/prompts/${key}`);
      },
    },

    comics: {
      async list(
        params: {
          limit?: number;
          offset?: number;
          page?: number;
          perPage?: number;
          fields?: string;
          q?: string;
          field?: "all" | "title" | "author" | "series";
          sort?: "title" | "created" | "lastRead";
          order?: "asc" | "desc";
          tag?: string;
          author?: string;
          series?: string;
          shared?: "all" | "own" | "shared";
          progress?: "all" | "downloaded" | "completed" | "ongoing";
        } = {},
      ): Promise<PaginatedResult<Comic>> {
        const query = buildQuery({
          limit: params.limit,
          offset: params.offset,
          page: params.page,
          per_page: params.perPage,
          fields: params.fields,
          q: params.q,
          field: params.field === "all" ? undefined : params.field,
          sort: params.sort,
          order: params.order,
          tag: params.tag,
          author: params.author,
          series: params.series,
          shared: params.shared === "all" ? undefined : params.shared,
          progress: params.progress === "all" ? undefined : params.progress,
        });
        const result = await http.get<unknown>(`/api/v1/comics${query}`);
        const { data, meta } = unwrapCollection<Comic[]>(result);
        return {
          items: Array.isArray(data) ? data : [],
          hasMore: meta?.has_more,
          total: meta?.total,
          page: meta?.page,
          perPage: meta?.per_page,
        };
      },
      async create(data: Partial<Comic>): Promise<Comic> {
        return http.post<Comic>("/api/v1/comics", data);
      },
      async get(comicId: string): Promise<Comic | null> {
        try {
          return await http.get<Comic | null>(`/api/v1/comics/${comicId}`);
        } catch {
          return null;
        }
      },
      async patch(comicId: string, patch: Partial<Comic>): Promise<Comic> {
        return http.patch<Comic>(`/api/v1/comics/${comicId}`, patch);
      },
      async delete(comicId: string): Promise<void> {
        await http.delete(`/api/v1/comics/${comicId}`);
      },
      async setVisibility(comicId: string, isPublic: boolean): Promise<Comic> {
        return http.patch<Comic>(`/api/v1/comics/${comicId}/visibility`, { isPublic });
      },
      async uploadCover(comicId: string, file: File): Promise<Comic> {
        const form = new FormData();
        form.set("cover", file);
        return http.post<Comic>(`/api/v1/comics/${comicId}/cover`, form);
      },
      async getFull(
        comicId: string,
      ): Promise<{ comic: Comic; chapters: ComicChapterSummary[] } | null> {
        try {
          return await http.get<{ comic: Comic; chapters: ComicChapterSummary[] } | null>(
            `/api/v1/comics/${comicId}/full`,
          );
        } catch {
          return null;
        }
      },
      async chapters(
        comicId: string,
        params: { includeContent?: boolean } = {},
      ): Promise<ComicChapterSummary[] | ComicChapter[]> {
        const query = buildQuery({
          includeContent: params.includeContent ? "true" : undefined,
        });
        return http.get<ComicChapterSummary[] | ComicChapter[]>(
          `/api/v1/comics/${comicId}/chapters${query}`,
        );
      },
      async chapter(comicId: string, chapterId: string): Promise<ComicChapter> {
        return http.get<ComicChapter>(
          `/api/v1/comics/${comicId}/chapters/${chapterId}`,
        );
      },
      async chapterNeighbors(
        comicId: string,
        chapterId: string,
      ): Promise<{ prev?: ComicChapterSummary; next?: ComicChapterSummary }> {
        return http.get<{ prev?: ComicChapterSummary; next?: ComicChapterSummary }>(
          `/api/v1/comics/${comicId}/chapters/${chapterId}/neighbors`,
        );
      },
      async createChapter(
        comicId: string,
        data: { title: string; chapterOrder?: number; position?: number },
      ): Promise<ComicChapterSummary> {
        return http.post<ComicChapterSummary>(
          `/api/v1/comics/${comicId}/chapters`,
          data,
        );
      },
      async excludeChapter(comicId: string, chapterId: string): Promise<void> {
        await http.delete(`/api/v1/comics/${comicId}/chapters/${chapterId}`);
      },
      async bulkExcludeChapters(
        comicId: string,
        chapterIds: string[],
      ): Promise<{ excluded: number }> {
        return http.post<{ excluded: number }>(
          `/api/v1/comics/${comicId}/chapters/bulk-delete`,
          { chapterIds },
        );
      },
      async setChapterExcluded(
        comicId: string,
        chapterId: string,
        excluded: boolean,
      ): Promise<void> {
        await http.patch(
          `/api/v1/comics/${comicId}/chapters/${chapterId}/visibility`,
          { excluded },
        );
      },
      async setChapterStatus(
        comicId: string,
        chapterId: string,
        status: ComicChapterStatus,
        errorMessage = "",
      ): Promise<void> {
        await http.patch(
          `/api/v1/comics/${comicId}/chapters/${chapterId}/status`,
          { status, errorMessage },
        );
      },
      async reorderChapters(comicId: string, chapterIds: string[]): Promise<void> {
        await http.patch(`/api/v1/comics/${comicId}/chapters/order`, { chapterIds });
      },
      async searchChapters(
        comicId: string,
        q: string,
        limit = 10,
      ): Promise<{ chapter: ComicChapterSummary; matchedFields: string[] }[]> {
        const query = buildQuery({ q, limit });
        return http.get(`/api/v1/comics/${comicId}/chapters/search${query}`);
      },
      async chapterStats(comicId: string): Promise<ComicChapterStats> {
        return http.get<ComicChapterStats>(
          `/api/v1/comics/${comicId}/chapter-stats`,
        );
      },
      readingProgress: {
        async get(comicId: string): Promise<ComicReadingProgress | null> {
          try {
            return await http.get<ComicReadingProgress>(
              `/api/v1/comics/${comicId}/reading-progress`,
            );
          } catch {
            return null;
          }
        },
        async update(
          comicId: string,
          data: { chapterId?: string; scrollPercent?: number; status?: ReadingStatus },
        ): Promise<ComicReadingProgress> {
          return http.put<ComicReadingProgress>(
            `/api/v1/comics/${comicId}/reading-progress`,
            data,
          );
        },
        async remove(comicId: string): Promise<void> {
          await http.delete(`/api/v1/comics/${comicId}/reading-progress`);
        },
      },
      async previewFromUrl(url: string): Promise<PreviewUrlResult> {
        return http.post<PreviewUrlResult>("/api/v1/comics/preview-from-url", {
          url,
        });
      },
      async importFromUrl(data: {
        url: string;
        sourceLanguage: string;
        targetLanguage: string;
        startChapter: number;
        endChapter: number;
      }): Promise<{
        comic: Comic;
        chaptersImported: number;
        totalChapters: number;
        downloadJob?: { id: string; totalChapters: number };
      }> {
        return http.post("/api/v1/comics/import-from-url", data);
      },
      async importZip(file: File): Promise<{ comic: Comic; chaptersImported: number }> {
        const form = new FormData();
        form.set("file", file);
        return http.post("/api/v1/comics/import-zip", form);
      },
      async checkPreview(
        comicId: string,
      ): Promise<{
        title: string;
        author: string;
        currentChapters: number;
        totalChapters: number;
        newChapters: number;
        firstNewChapter: number;
        lastNewChapter: number;
      }> {
        return http.post(`/api/v1/comics/${comicId}/check-preview`, {});
      },
      async updateFromUrl(
        comicId: string,
        data: { startChapter?: number; endChapter?: number } = {},
      ): Promise<{
        jobId: string;
        chaptersQueued: number;
        totalChapters: number;
      }> {
        return http.post(`/api/v1/comics/${comicId}/update-from-url`, data);
      },
      async redownloadFromUrl(
        comicId: string,
        chapterIds: string[] = [],
      ): Promise<{ jobId: string; chaptersQueued: number }> {
        return http.post(`/api/v1/comics/${comicId}/redownload-from-url`, {
          chapterIds,
        });
      },
      async jobs(
        comicId: string,
        params: { failed?: boolean } = {},
      ): Promise<TranslationJob[]> {
        const query = buildQuery({ failed: params.failed ? "true" : undefined });
        return http.get(`/api/v1/comics/${comicId}/jobs${query}`);
      },
      async createJob(
        comicId: string,
        chapterIds: string[],
        options: { operation?: string; provider?: string; model?: string; force?: boolean; pageIds?: string[] } = {},
      ): Promise<TranslationJob> {
        return http.post<TranslationJob>(`/api/v1/comics/${comicId}/jobs`, {
          chapterIds,
          operation: options.operation ?? "manga-translate",
          options: {
            provider: options.provider,
            model: options.model,
            force: options.force ?? false,
            ...(options.pageIds?.length ? { pageIds: options.pageIds } : {}),
          },
        });
      },
      async eligibleChapters(comicId: string): Promise<ComicChapterSummary[]> {
        return http.get(`/api/v1/comics/${comicId}/chapters/eligible?operation=manga-translate`);
      },
      manga: {
        async get(comicId: string, chapterId: string, pageId: string): Promise<ComicMangaPageDetail> {
          return http.get<ComicMangaPageDetail>(
            `/api/v1/comics/${comicId}/chapters/${chapterId}/pages/${pageId}/manga`,
          );
        },
        async updateTranslation(comicId: string, chapterId: string, pageId: string, blocks: ComicMangaBlock[]): Promise<ComicMangaPageDetail> {
          return http.put<ComicMangaPageDetail>(
            `/api/v1/comics/${comicId}/chapters/${chapterId}/pages/${pageId}/translation`,
            { blocks },
          );
        },
        async setExcluded(comicId: string, chapterId: string, pageId: string, excluded: boolean): Promise<ComicPage> {
          return http.put<ComicPage>(
            `/api/v1/comics/${comicId}/chapters/${chapterId}/pages/${pageId}/excluded`,
            { excluded },
          );
        },
      },
    },
    mangaSettings: {
      async get(): Promise<MangaVisualSettings> {
        return http.get<MangaVisualSettings>("/api/v1/manga-settings");
      },
      async update(payload: MangaVisualSettings): Promise<MangaVisualSettings> {
        return http.put<MangaVisualSettings>("/api/v1/manga-settings", payload);
      },
      async saveToken(token: string): Promise<MangaVisualSettings> {
        return http.put<MangaVisualSettings>("/api/v1/manga-settings/token", { token });
      },
      async deleteToken(): Promise<void> {
        await http.delete<void>("/api/v1/manga-settings/token");
      },
      async test(): Promise<MangaTestResult> {
        return http.post<MangaTestResult>("/api/v1/manga-settings/test", {});
      },
    },
    readingProgress: {
      async get(novelId: string): Promise<ReadingProgress | null> {
        try {
          return await http.get<ReadingProgress>(
            `/api/v1/novels/${novelId}/reading-progress`,
          );
        } catch {
          return null;
        }
      },
      async update(
        novelId: string,
        data: { chapterId?: string; scrollPercent?: number; status?: ReadingStatus },
      ): Promise<ReadingProgress> {
        return http.put<ReadingProgress>(
          `/api/v1/novels/${novelId}/reading-progress`,
          data,
        );
      },
      async remove(novelId: string): Promise<void> {
        await http.delete(`/api/v1/novels/${novelId}/reading-progress`);
      },
    },
    epubs: {
      async listByNovel(novelId: string): Promise<NovelEpubRecord[]> {
        const result = await http.get<unknown>(
          `/api/v1/epubs?novelId=${encodeURIComponent(novelId)}`,
        );
        const { data } = unwrapCollection<NovelEpubRecord[]>(result);
        return Array.isArray(data) ? data : [];
      },
      build(input: {
        novelId: string;
        source: "original" | "translated" | "refined";
      }) {
        return http.post<NovelEpubRecord>("/api/v1/epubs/build", input);
      },
      save(input: {
        novelId: string;
        fileKind: "original" | "translated";
        sourceVariant?: "original" | "translated" | "refined";
        fileName: string;
        blob: Blob;
      }) {
        const form = new FormData();
        form.set("novelId", input.novelId);
        form.set("fileKind", input.fileKind);
        if (input.sourceVariant) form.set("sourceVariant", input.sourceVariant);
        form.set(
          "file",
          new File([input.blob], input.fileName, {
            type: input.blob.type || "application/epub+zip",
          }),
        );
        return http.post<NovelEpubRecord>("/api/v1/epubs", form);
      },
      preview(file: Blob, fileName: string) {
        const form = new FormData();
        form.set(
          "file",
          new File([file], fileName, { type: "application/epub+zip" }),
        );
        return http.post<EpubPreviewResult>("/api/v1/epubs/preview", form);
      },
      download(id: string, cacheBust?: string) {
        const suffix = cacheBust ? `?v=${encodeURIComponent(cacheBust)}` : "";
        return http.downloadBlob(`/api/v1/epubs/${id}/download${suffix}`);
      },
    },
    workerTokens: {
      async list(): Promise<WorkerToken[]> {
        const result = await http.get<{ tokens?: WorkerToken[] }>(
          "/api/v1/worker-auth/tokens",
        );
        return Array.isArray(result?.tokens) ? result.tokens : [];
      },
      async revoke(tokenId: string): Promise<void> {
        await http.post<void>(`/api/v1/worker-auth/revoke/${tokenId}`);
      },
      async delete(tokenId: string): Promise<void> {
        await http.post<void>(`/api/v1/worker-auth/delete/${tokenId}`);
      },
    },
    mcpTokens: {
      async list(): Promise<McpToken[]> {
        const result = await http.get<unknown>("/api/v1/mcp-tokens");
        const { data } = unwrapCollection<McpToken[]>(result);
        return Array.isArray(data) ? data : [];
      },
      async create(
        label: string,
        scopes: string,
      ): Promise<McpToken & { token: string }> {
        return http.post<McpToken & { token: string }>("/api/v1/mcp-tokens", {
          label,
          scopes,
        });
      },
      async revoke(tokenId: string): Promise<void> {
        await http.delete<void>(`/api/v1/mcp-tokens/${tokenId}`);
      },
    },
    agent: {
      async getSession(): Promise<AgentSession | null> {
        return http.get<AgentSession | null>("/api/v1/agent/session");
      },
      async resetSession(): Promise<void> {
        await http.delete<void>("/api/v1/agent/session");
      },
      chat(
        payload: {
          sessionId?: string;
          novelId?: string;
          // Media scopes the assistant's toolset: "novels" (default),
          // "comics" or "both".
          media?: "novels" | "comics" | "both";
          message: string;
          // Regenerate re-runs the last turn: the server drops the stored
          // answer (and its tool trail) and re-asks with `message`, which the
          // client sends as the turn's original user text.
          regenerate?: boolean;
        },
        onEvent: (event: AgentChatEvent) => void,
        signal?: AbortSignal,
      ): Promise<void> {
        return http.streamNDJSON<AgentChatEvent>(
          "/api/v1/agent/chat",
          payload,
          onEvent,
          signal,
        );
      },
    },
  };
}

export type ApiClient = ReturnType<typeof createApiClient>;
