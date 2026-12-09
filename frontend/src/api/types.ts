import type { Novel, Chapter, TranslationJob } from "@/domain";

export type V1CollectionMeta = {
  total?: number;
  page?: number;
  per_page?: number;
  limit?: number;
  offset?: number;
  has_more?: boolean;
  next_page?: number;
  // Operations endpoint extras (absent elsewhere).
  counts?: { all: number; actualizable: number; updates: number; pending: number; active: number; completed: number };
  hosts?: { host: string; count: number }[];
  ids?: string[];
  eligible?: { actualizable: string[]; updates: string[]; pending: string[] };
};

export type V1Links = {
  self?: string;
  next?: string;
  prev?: string;
  first?: string;
  last?: string;
};

export type V1ErrorBody = {
  code: string;
  message: string;
  details?: Array<{ field?: string; message: string; code?: string }>;
};

export type V1Envelope = {
  data?: unknown;
  neighbors?: { prev: ChapterSummary | null; next: ChapterSummary | null };
  meta?: V1CollectionMeta;
  links?: V1Links;
  error?: V1ErrorBody;
};

// Paginated result. Constructed from the v1 list envelope after
// `unwrapCollection` — `items` is the unwrapped data array, `hasMore` and
// `total` come from `meta`.
export type PaginatedResult<T> = {
  items: T[];
  hasMore?: boolean;
  total?: number;
  page?: number;
  perPage?: number;
};

export type AuthUser = {
  id: string;
  email: string;
  name?: string;
  role?: "admin" | "user";
  theme: "light" | "dark" | "system";
  createdAt?: string;
  updatedAt?: string;
};

export type AuthResponse = {
  user: AuthUser;
};

export type SetupStatus = {
  needsSetup: boolean;
};

export type InvitationValidation = {
  valid: boolean;
  email?: string;
  role?: string;
  expiresAt?: string;
};

export type AdminUser = {
  id: string;
  email: string;
  name?: string;
  role: "admin" | "user";
  blocked?: boolean;
  createdAt?: string;
  updatedAt?: string;
};

export type AdminInvitation = {
  id: string;
  email: string;
  role: string;
  expiresAt?: string;
  usedAt?: string;
  createdAt?: string;
};

export type AdminProviderKey = {
  provider: string;
  label: string;
  enabled: boolean;
  configured: boolean;
  shared: boolean;
  apiKeyUpdatedAt?: string;
};

export type AdminPromptOverride = {
  key: string;
  systemPrompt?: string;
  userPrompt?: string;
  updatedAt?: string;
};

// Effective prompt as seen by the admin: embedded default with the admin's
// own global override applied on top, plus a flag to distinguish both cases.
export type AdminEffectivePrompt = {
  key: string;
  label?: string;
  description?: string;
  systemPrompt: string;
  userPrompt: string;
  hasOverride: boolean;
  updatedAt?: string;
};

export type AdminUserNovel = {
  id: string;
  sourceTitle: string;
  targetTitle?: string;
  isPublic: boolean;
  status?: string;
  chapterCount: number;
};

export type AdminUserStats = {
  user: AdminUser;
  ownedCount: number;
  sharedCount: number;
  novels: AdminUserNovel[];
};

export type PasswordResetValidation = {
  valid: boolean;
  email?: string;
  expiresAt?: string;
};

export type ImportEpubResult = {
  novel: Novel;
  epub: {
    id: string;
    novelId: string;
    fileKind: string;
    fileName: string;
    createdAt: string;
    updatedAt: string;
  };
  chaptersImported: number;
};

export type ImportZipResult = {
  novel: Novel;
  chaptersImported: number;
};

export type GeneralPromptKey = "translation" | "title" | "refine" | "check" | "glossary";

export type GeneralPromptRecord = {
  id: string;
  key: GeneralPromptKey;
  label?: string;
  description?: string;
  prompt: {
    systemPrompt?: string;
    userPrompt?: string;
  };
  active: boolean;
  updatedAt?: string;
};

export type NovelEpubRecord = {
  id: string;
  novelId: string;
  fileKind: "original" | "translated";
  sourceVariant?: "original" | "translated" | "refined";
  fileName?: string;
  url?: string;
  createdAt: string;
  updatedAt: string;
};

export type EpubPreviewChapter = {
  title: string;
  content: string;
};

export type EpubPreviewResult = {
  title: string;
  author: string;
  description: string;
  language: string;
  series: string;
  number: string;
  chapters: EpubPreviewChapter[];
};

export type ServerSettings = {
  theme: "light" | "dark" | "system";
  ai: {
    provider: string;
    baseUrl: string;
    model: string;
    timeoutMs: number;
    concurrency: number;
  };
  titleProvider: string;
  titleModel: string;
  agentProvider?: string;
  agentModel?: string;
  checkModel?: string;
  translation: {
    autoSegment: boolean;
    thresholdChars: number;
    maxChars: number;
    minChars: number;
    maxRetries: number;
    enableCheck: boolean;
    includePreviousChapterTitles: boolean;
    concurrency: number;
  };
};

export type ProviderInfo = {
  id: string;
  name: string;
  baseUrl: string;
  models: string[];
  defaultModel: string;
  openaiCompat: boolean;
  apiKeyConfigured?: boolean;
  apiKeyUpdatedAt?: string;
  enabled?: boolean;
  concurrency?: number;
  timeoutMs?: number;
  sharedKeyAvailable?: boolean;
  usingSharedKey?: boolean;
};

export type ProvidersResponse = {
  providers: ProviderInfo[];
};

export type ApiErrorPayload = {
  // v1 envelope error shape: {error: {code, message, details?}}
  error?: {
    code?: string;
    message?: string;
  };
};

export type ImportUrlResult = {
  novel: Novel;
  chaptersImported: number;
  totalChapters: number;
  downloadJob?: {
    id: string;
    totalChapters: number;
  };
};

export type PreviewUrlResult = {
  title: string;
  author?: string;
  description?: string;
  coverURL?: string;
  totalChapters: number;
  sourceURL: string;
};

// POST /api/v1/novels/{id}/import-url — append chapters from an arbitrary
// supported URL to an existing novel (always a background download job).
export type ImportIntoNovelResult = {
  pendingChapters: number;
  downloadJobId?: string;
  totalChapters: number;
  message?: string;
};

export type UpdateUrlResult = {
  chaptersAdded: number;
  chapters: Chapter[];
  totalChapters: number;
  pendingChapters?: number;
  downloadJobId?: string;
  message?: string;
};

export type RedownloadMismatch = {
  order: number;
  sourceTitle: string;
  storedTitle: string;
};

export type RedownloadFromUrlResult = {
  pendingChapters: number;
  downloadJobId?: string;
  message?: string;
  /** Present when the source titles no longer match the stored ones and the user must confirm before the job is created. */
  needsConfirmation?: boolean;
  titleMismatches?: number;
  chapters?: RedownloadMismatch[];
};

export type UpdateUrlPreviewResult = {
  title: string;
  author?: string;
  description?: string;
  coverURL?: string;
  sourceURL: string;
  currentChapters: number;
  totalChapters: number;
  newChapters: number;
  firstNewChapter: number;
  lastNewChapter: number;
};

export type ChapterSummary = {
  id: string;
  novelId: string;
  chapterOrder: number;
  position?: number;
  excluded?: boolean;
  title: string;
  translatedTitle?: string;
  status: Chapter["status"];
  errorMessage?: string;
  hasOriginalContent: boolean;
  hasTranslatedContent: boolean;
  hasRefinedContent: boolean;
  originalChars: number;
  translatedChars: number;
  refinedChars: number;
  createdAt: string;
  updatedAt: string;
};

export type ChapterSummaryPage = {
  items: ChapterSummary[];
  total: number;
  limit: number;
  offset: number;
};

export type ChapterStats = {
  totalChapters: number;
  completedChapters: number;
  translatedChapters: number;
  originalCharacters: number;
  translatedCharacters: number;
  refinedCharacters: number;
  totalCharacters: number;
  maxChapterOrder: number;
};

export type ChapterGap = { from: number; to: number; count: number };

export type ChapterGapsResponse = {
  gaps: ChapterGap[];
  excludedOrders: number[];
};

export type ChapterOrderResponse = {
  items: ChapterSummary[];
};

export type CleanPreviewResponse = {
  chapterTitle: string;
  changes: CleanDiffHunk[];
  original: string;
  cleaned: string;
  changed: boolean;
  removedLines: number;
};

export type CleanDiffHunk = {
  before: string[];
  after: string[];
};

export type CleanPreviewItem = {
  chapterId: string;
  chapterOrder: number;
  chapterTitle: string;
  changes: CleanDiffHunk[];
  // Full chapter texts: only present when the preview request does not pass
  // includeText: false (the chat's proposal panel omits them to keep the
  // payload small on whole-novel proposals).
  original?: string;
  cleaned?: string;
  changed: boolean;
  removedLines: number;
};

export type CleanPreviewBulkResponse = {
  items: CleanPreviewItem[];
  total: number;
  changed: number;
};

export type TranslationJobPatch = Partial<TranslationJob>;
export type ChapterList = Chapter[];

export type BatchCheckNovelResult = {
  novelId: string;
  sourceTitle: string;
  sourceAuthor?: string;
  coverUrl?: string;
  newChapters: number;
  firstNewChapter: number;
  lastNewChapter: number;
  startOrder: number;
  currentChapters: number;
  totalChapters: number;
  newChapterInfo: { url: string; title: string }[];
  error?: string;
};

export type BatchCheckResponse = {
  results: BatchCheckNovelResult[];
  checked: number;
  withUpdates: number;
  errors: number;
};

export type BatchUpdateSelection = {
  novelId: string;
  startOrder: number;
  startChapter?: number;
  endChapter?: number;
  newChapterInfo: { url: string; title: string }[];
};

export type BatchUpdateJobResult = {
  novelId: string;
  jobId: string;
  pendingChapters: number;
};

export type BatchUpdateResponse = {
  jobs: BatchUpdateJobResult[];
  totalPending: number;
};

export type BatchTranslateNovelResult = {
  novelId: string;
  sourceTitle: string;
  sourceAuthor?: string;
  coverUrl?: string;
  pendingChapters: number;
  totalChapters: number;
  translatedCount: number;
  completedCount: number;
  hasOriginalContent: boolean;
};

export type BatchTranslateResponse = {
  results: BatchTranslateNovelResult[];
  totalNovels: number;
  withPending: number;
};

export type BatchTranslateSelection = {
  novelId: string;
  chapterIds?: string[];
};

export type BatchTranslateJobResult = {
  novelId: string;
  jobId: string;
  pendingChapters: number;
};

export type ReadingProgress = {
  id: string;
  userId: string;
  novelId: string;
  chapterId: string;
  scrollPercent: number;
  status?: "reading" | "paused" | "finished";
  createdAt: string;
  updatedAt: string;
};

export type BatchTranslateStartResponse = {
  jobs: BatchTranslateJobResult[];
  totalPending: number;
};

export type WorkerToken = {
  id: string;
  userId: string;
  extensionId: string;
  label: string;
  lastUsedAt?: string;
  expiresAt?: string;
  createdAt?: string;
  revoked: boolean;
};

export type McpToken = {
  id: string;
  userId: string;
  label: string;
  scopes: string;
  lastUsedAt?: string;
  expiresAt?: string;
  createdAt?: string;
  revoked: boolean;
};

export type AgentSessionMessage = {
  role: "user" | "assistant" | "tool";
  content?: string;
  reasoningContent?: string;
  toolCallId?: string;
  toolName?: string;
  toolCalls?: { id: string; name: string; args: string }[];
};

export type AgentSession = {
  id: string;
  ownerId: string;
  messages: AgentSessionMessage[];
  createdAt?: string;
  updatedAt?: string;
};

export type AgentChatOption = {
  label: string;
  value: string;
};

// A cleanup the assistant proposes: the interpreted rule, the requested scope
// and the dry-run counts. The chat renders it as an interactive approval card;
// the cleanup only runs if the user approves the card there.
export type AgentCleanupProposal = {
  novelId: string;
  novelTitle: string;
  mode: string;
  searchText?: string;
  replaceText?: string;
  caseSensitive: boolean;
  useRegex: boolean;
  applyTo: string;
  chapterIds?: string[];
  fromOrder?: number;
  toOrder?: number;
  considered: number;
  affected: number;
  removedLines: number;
};

export type AgentChatUsage = {
  promptTokens: number;
  completionTokens: number;
  totalTokens: number;
  cachedTokens?: number;
  reasoningTokens?: number;
};

export type AgentChatEvent = {
  type:
    | "session"
    | "text_delta"
    | "reasoning_delta"
    | "tool_call"
    | "tool_result"
    | "question"
    | "proposal"
    | "done"
    | "error";
  sessionId?: string;
  step?: number;
  text?: string;
  reasoning?: string;
  tool?: string;
  args?: string;
  result?: string;
  question?: string;
  options?: AgentChatOption[];
  proposal?: AgentCleanupProposal;
  usage?: AgentChatUsage;
  model?: string;
  contextWindow?: number;
  message?: { role: string; content: string };
  steps?: number;
  code?: string;
  error?: string;
};
