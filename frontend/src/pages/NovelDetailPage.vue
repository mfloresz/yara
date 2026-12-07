<template>
  <AppLayout>
    <template #back-button>
      <n-button secondary circle @click="router.push('/')" aria-label="Volver a novelas">
        <template #icon><n-icon><ArrowBackOutline /></n-icon></template>
      </n-button>
    </template>

    <div v-if="!novel && novelLoading" class="novel-detail-layout">
      <aside class="novel-sidebar">
        <n-skeleton width="100%" height="320px" style="border-radius: 12px" />
        <div class="novel-sidebar-actions">
          <n-skeleton width="100%" height="2.5rem" style="border-radius: 8px" />
          <n-skeleton width="100%" height="2.5rem" style="border-radius: 8px" />
        </div>
        <div class="novel-sidebar-tags">
          <n-skeleton width="5rem" height="1.5rem" round />
          <n-skeleton width="6rem" height="1.5rem" round />
          <n-skeleton width="7rem" height="1.5rem" round />
        </div>
      </aside>

      <div class="novel-main">
        <header class="novel-main-header">
          <n-skeleton width="60%" height="2rem" style="margin-bottom: 0.5rem" />
          <n-skeleton width="30%" height="1rem" style="margin-bottom: 0.75rem" />
          <n-skeleton width="20%" height="0.875rem" />
          <n-skeleton width="90%" height="0.875rem" style="margin-top: 1rem" />
          <n-skeleton width="75%" height="0.875rem" style="margin-top: 0.5rem" />
        </header>
        <n-skeleton width="20rem" height="2rem" style="border-radius: 8px" />
        <div class="stack-sm">
          <div v-for="i in 6" :key="i" class="row-between" style="padding: 0.5rem 0; border-bottom: 1px solid var(--divide)">
            <div class="row-wrap" style="flex: 1; min-width: 0">
              <n-skeleton width="1.5rem" height="1.5rem" />
              <n-skeleton width="2.5rem" height="1rem" />
              <n-skeleton width="45%" height="1.1rem" />
              <n-skeleton width="6rem" height="1.4rem" />
            </div>
            <div class="row-wrap">
              <n-skeleton width="5rem" height="1rem" />
              <n-skeleton width="2.25rem" height="2.25rem" />
            </div>
          </div>
        </div>
      </div>
    </div>

    <div v-else-if="!novel" class="stack-md">
      <n-alert type="warning">Novela no encontrada.</n-alert>
      <n-button secondary @click="router.push('/')">Volver</n-button>
    </div>

    <div v-else class="novel-detail-layout">
      <NovelSidebar
        :novel="novel"
        :is-owner="isOwner"
        :is-novel-cached="isNovelCached"
        :downloading-offline="downloadingOffline"
        :total-chapters="chapterStats.totalChapters"
        :translated-chapters="chapterStats.translatedChapters"
        @read="onRead"
        @open-settings="settingsOpen = true"
        @copy-novel="copyCurrentNovel"
        @toggle-visibility="toggleVisibility"
        @open-update-url="updateUrlOpen = true"
        @toggle-offline="handleToggleOfflineCache"
      />

      <div class="novel-main">
        <header class="novel-main-header">
          <h1 class="novel-title">{{ getNovelDisplayTitle(novel) }}</h1>
          <div class="novel-meta">
            <span v-if="getNovelDisplayAuthor(novel)" class="muted clickable-author" @click="goToAuthor(getNovelDisplayAuthor(novel) || '')">{{ getNovelDisplayAuthor(novel) }}</span>
            <span v-if="getNovelDisplaySeries(novel) || getNovelDisplayNumber(novel)" class="novel-series muted small">
              <n-icon :size="14"><BookmarkOutline /></n-icon>
              <span v-if="getNovelDisplaySeries(novel)" class="clickable-series" @click="goToSeries(getNovelDisplaySeries(novel) || '')">{{ getNovelDisplaySeries(novel) }}</span>
              <span v-if="getNovelDisplaySeries(novel) && getNovelDisplayNumber(novel)">·</span>
              <span v-if="getNovelDisplayNumber(novel)">#{{ getNovelDisplayNumber(novel) }}</span>
            </span>
          </div>
          <DescriptionBlock
            :description="getNovelDisplayDescription(novel)"
            :reset-key="novel.id"
          />
          <div v-if="novel.tags.length > 0" class="novel-description-tags">
            <n-tag
              v-for="tagItem in novel.tags"
              :key="tagItem"
              size="small"
              :bordered="false"
              class="clickable-tag"
              @click="goToTag(tagItem)"
            >{{ tagItem }}</n-tag>
          </div>
        </header>

        <n-tabs v-model:value="activeTab" type="bar" animated>
          <n-tab v-for="tab in visibleTabs" :key="tab.value" :name="tab.value">
            {{ tab.label }}
          </n-tab>
        </n-tabs>

        <div v-show="activeTab === 'chapters'" class="stack-md tab-panel" aria-labelledby="tab-chapters">
          <ChaptersTab
            :active="true"
            :chapters="chapterSummaries"
            :total="chapterSummaryTotal"
            :loading="chapterSummariesLoading"
            :page="chapterPage"
            :page-size="chapterPageSize"
            v-model:selected="selectedChapters"
            :is-owner="isOwner"
            :gaps="chapterGaps"
            @delete="onDeleteChapter"
            @bulk-delete="onBulkDeleteChapters"
            @create="openCreateChapter"
            @import="bulkImportOpen = true"
            @open="openChapterPreview"
            @translate="onTranslateSelected"
            @clean="onCleanSelected"
            @update:page="chapterPage = $event"
          >
            <template v-if="isOwner" #actions>
              <n-button
                size="small"
                secondary
                :disabled="chapterSummaryTotal === 0"
                :loading="chapterSummariesLoading"
                @click="openReorder"
              >
                <template #icon><n-icon><SwapVerticalOutline /></n-icon></template>
                Reordenar
              </n-button>
            </template>
          </ChaptersTab>
          <div v-if="excludedChapters.length > 0" class="stack-sm">
            <h3 class="small muted" style="margin: 0">Capítulos excluidos ({{ excludedChapters.length }})</h3>
            <n-card size="small">
              <div
                v-for="chapter in excludedChapters"
                :key="chapter.id"
                style="display: flex; gap: 0.75rem; align-items: center; padding: 0.5rem 0; border-bottom: 1px solid var(--divide)"
              >
                <span class="mono small muted" style="width: 48px">#{{ chapterPosition(chapter) }}</span>
                <span style="flex: 1; min-width: 0">{{ chapter.title }}</span>
                <n-button size="tiny" secondary @click="restoreChapter(chapter)">
                  <template #icon><n-icon><RefreshOutline /></n-icon></template>
                  Restaurar
                </n-button>
              </div>
            </n-card>
          </div>
        </div>

        <TranslateTab
          v-show="activeTab === 'translate'"
          :novel-id="novelId"
          :operation="translateOperation"
          :all-summaries="allSummaries"
          :all-summaries-loading="allSummariesLoading"
          :translate-all-summaries="translateAllSummaries"
          :translate-all-loading="translateAllLoading"
          :create-job="createTranslateJob"
          :mark-failed-jobs-dirty="markFailedJobsDirty"
          :on-patch-status="patchTranslateStatus"
          @operation-change="onTranslateOperationChange"
          @show-all-change="onTranslateShowAllChange"
        />

        <CleanTab
          v-show="activeTab === 'clean'"
          :novel-id="novelId"
          :clean-all-summaries="cleanAllSummaries"
          :clean-all-summaries-loading="cleanAllSummariesLoading"
          :selection-seed="cleanSelectionSeed"
        />

        <ExportTab
          v-show="activeTab === 'export'"
          :novel="novel"
        />

        <JobsTab
          v-show="activeTab === 'jobs'"
          :jobs="failedJobs"
          :all-summaries="allSummaries"
          @cancel-job="cancelFailedHistoryJob"
          @delete-job="deleteFailedHistoryJob"
        />
      </div>
    </div>

    <NovelChapterDialog
      :open="chapterDialogOpen"
      :editing-chapter="editingChapter"
      :chapter-count="chapterStats.totalChapters"
      :saving="chapterSaving"
      @update:open="chapterDialogOpen = $event"
      @save="saveChapter"
    />

    <ChapterPreviewDrawer
      v-model:open="previewOpen"
      :chapter="previewChapter"
      :is-owner="isOwner"
      :create-job="createChapterJob"
      @job-created="onChapterJobCreated"
    />

    <BulkImportDialog
      :open="bulkImportOpen"
      :next-order="nextChapterOrder"
      :on-import="handleBulkImport"
      :on-epub-files-imported="handleImportedEpubFiles"
      :preview-epub="previewEpub"
      @update:open="bulkImportOpen = $event"
    />

    <ProjectSettingsDialog
      v-if="novel"
      :open="settingsOpen"
      :novel="novel"
      :on-save-novel="saveProjectSettings"
      @update:open="settingsOpen = $event"
      @cover-updated="onCoverUpdated"
    />

    <UpdateUrlDialog
      v-if="novel && novel.url"
      :open="updateUrlOpen"
      :novel-id="novel.id"
      @update:open="updateUrlOpen = $event"
      @updated="onUrlUpdated"
    />

    <n-modal v-model:show="reorderOpen" preset="card" title="Reordenar capítulos" :style="{ width: 'min(520px, 96vw)' }">
      <div class="stack-md">
        <p class="small muted">
          El orden de lectura, traducción y exportación es independiente del número de capítulo fuente. Los capítulos
          excluidos se mantienen al final y pueden volver a ordenarse tras restaurarlos.
        </p>
        <div v-if="reorderSaving" class="muted small">Guardando orden…</div>
        <div v-else class="stack-sm">
          <div
            v-for="(chapter, index) in reorderItems"
            :key="chapter.id"
            style="display: flex; gap: 0.5rem; align-items: center; padding: 0.375rem 0; border-bottom: 1px solid var(--divide)"
          >
            <span class="mono small muted" style="width: 2ch">{{ index + 1 }}</span>
            <span style="flex: 1; min-width: 0">{{ chapter.title }}</span>
            <n-button
              quaternary
              circle
              size="tiny"
              :disabled="index === 0"
              aria-label="Subir"
              @click="moveReorderChapter(index, -1)"
            >
              <template #icon><n-icon :size="14"><ChevronUpOutline /></n-icon></template>
            </n-button>
            <n-button
              quaternary
              circle
              size="tiny"
              :disabled="index === reorderItems.length - 1"
              aria-label="Bajar"
              @click="moveReorderChapter(index, 1)"
            >
              <template #icon><n-icon :size="14"><ChevronDownOutline /></n-icon></template>
            </n-button>
          </div>
        </div>
      </div>
      <template #action>
        <n-button secondary @click="reorderOpen = false">Cancelar</n-button>
        <n-button
          type="primary"
          :loading="reorderSaving"
          :disabled="reorderItems.length === 0"
          @click="saveReorder"
        >
          Guardar orden
        </n-button>
      </template>
    </n-modal>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, h, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { emitJobChanged } from "@/utils/job-events";
import { useMessage, useDialog } from "naive-ui";
import AppLayout from "@/components/AppLayout.vue";
import BulkImportDialog from "@/features/novels/BulkImportDialog.vue";
import UpdateUrlDialog from "@/features/novels/UpdateUrlDialog.vue";
import ProjectSettingsDialog from "@/features/projects/ProjectSettingsDialog.vue";
import NovelSidebar from "@/features/novels/NovelSidebar.vue";
import NovelChapterDialog from "@/features/novels/NovelChapterDialog.vue";
import ChapterPreviewDrawer from "@/features/novels/ChapterPreviewDrawer.vue";
import DescriptionBlock from "@/features/novels/DescriptionBlock.vue";
import ChaptersTab from "@/features/novels/tabs/ChaptersTab.vue";
import TranslateTab from "@/features/novels/tabs/TranslateTab.vue";
import CleanTab from "@/features/novels/tabs/CleanTab.vue";
import ExportTab from "@/features/novels/tabs/ExportTab.vue";
import JobsTab from "@/features/novels/tabs/JobsTab.vue";
import { NAlert, NButton, NCard, NIcon, NModal, NSkeleton, NTab, NTag, NTabs } from "naive-ui";
import {
  ArrowBackOutline,
  BookmarkOutline,
  ChevronDownOutline,
  ChevronUpOutline,
  RefreshOutline,
  SwapVerticalOutline,
} from "@vicons/ionicons5";
import type { ChapterSummary } from "@/api/types";
import { useAppServices } from "@/app/services";
import { useChapters } from "@/composables/useChapters";
import { useNovels } from "@/composables/useNovels";
import { useActiveJobStatus } from "@/composables/useActiveJobStatus";
import { useTranslationJobs } from "@/composables/useTranslationJobs";
import { useOfflineCache } from "@/composables/useOfflineCache";
import { useChapterSummaries } from "@/composables/useChapterSummaries";
import { useDocumentTitle } from "@/composables/useDocumentTitle";
import {
  chapterPosition,
  getNovelDisplayAuthor,
  getNovelDisplayDescription,
  getNovelDisplayNumber,
  getNovelDisplaySeries,
  getNovelDisplayTitle,
  type Chapter,
  type ChapterUpsertInput,
  type CreateNovelInput,
  type Novel,
} from "@/domain";
import { resolvedChapterStatus } from "@/composables/useChapterStatus";

const router = useRouter();
const route = useRoute();
const message = useMessage();
const dialog = useDialog();
const { api, auth } = useAppServices();
const { getNovel, updateNovel, replaceNovelInList } = useNovels();
const novelId = computed(() => String(route.params.novelId || ""));
const { listChapters, createChapter, updateChapter, bulkCreateChapters, deleteChapter, bulkDeleteChapters, reindexChapters } = useChapters(novelId, { autoLoad: false });
const { hasActive } = useActiveJobStatus();
const { jobs: failedJobs, listJobs: listFailedJobs, createJob, updateJob } = useTranslationJobs(novelId, { failedOnly: true, autoLoad: false });
const { isOnline, isNovelCached, getCachedNovel, downloadNovelForOffline, removeCachedNovel } = useOfflineCache(novelId);

const chapterPage = ref(0);
const chapterPageSize = 50;
const failedJobsLoaded = ref(false);
const failedJobsDirty = ref(false);
const selectedChapters = ref<ChapterSummary[]>([]);
const cleanSelectionSeed = ref<{ ids: string[]; nonce: number } | null>(null);

const {
  chapterSummaries,
  chapterSummaryTotal,
  chapterSummariesLoading,
  chapterGaps,
  allSummaries,
  allSummariesLoading,
  cleanAllSummaries,
  cleanAllSummariesLoading,
  translateAllSummaries,
  translateAllLoading,
  fullChaptersLoaded,
  loadChapterSummaries,
  loadAllSummaries,
  loadCleanAllSummaries,
  loadTranslateAll,
  ensureFullChaptersLoaded,
  patchSummaryStatus,
  markAllSummariesDirty,
} = useChapterSummaries(novelId, chapterPage, chapterPageSize, { isOnline, getCachedNovel });

const tabs = [
  { value: "chapters", label: "Capítulos" },
  { value: "translate", label: "Traducir" },
  { value: "clean", label: "Limpieza" },
  { value: "export", label: "Exportar" },
  { value: "jobs", label: "Trabajos" },
];

const activeTab = ref(
  typeof route.query.tab === "string" && tabs.some((tab) => tab.value === route.query.tab)
    ? route.query.tab
    : "chapters",
);
const settingsOpen = ref(false);
const bulkImportOpen = ref(false);
const updateUrlOpen = ref(false);
const chapterDialogOpen = ref(false);
const chapterSaving = ref(false);
const editingChapter = ref<Chapter | null>(null);
const previewOpen = ref(false);
const previewChapter = ref<ChapterSummary | null>(null);
const pendingDeleteChapterId = ref<string | null>(null);
const bulkDeleting = ref(false);

const downloadingOffline = ref(false);

const excludedChapters = ref<ChapterSummary[]>([]);
const reorderOpen = ref(false);
const reorderSaving = ref(false);
const reorderItems = ref<ChapterSummary[]>([]);

function chapterToSummary(chapter: Chapter): ChapterSummary {
  return {
    id: chapter.id,
    novelId: chapter.novelId,
    chapterOrder: chapter.chapterOrder,
    position: chapter.position,
    excluded: chapter.excluded,
    title: chapter.title,
    translatedTitle: chapter.translatedTitle,
    status: chapter.status,
    errorMessage: chapter.errorMessage,
    hasOriginalContent: !!chapter.originalContent,
    hasTranslatedContent: !!chapter.translatedContent,
    hasRefinedContent: !!chapter.refinedContent,
    originalChars: chapter.originalContent?.length || 0,
    translatedChars: chapter.translatedContent?.length || 0,
    refinedChars: chapter.refinedContent?.length || 0,
    createdAt: chapter.createdAt,
    updatedAt: chapter.updatedAt,
  };
}

const novelLoading = ref(true);
const novel = ref<Novel | null>(null);
useDocumentTitle(() => (novel.value ? getNovelDisplayTitle(novel.value) : null));
const isOwner = computed(() => novel.value?.ownerId === auth.user.value?.id);
const visibleTabs = computed(() => (isOwner.value ? tabs : tabs.filter((tab) => tab.value === "chapters")));
const chapterStats = computed(() => ({
  totalChapters: novel.value?.chapterCount ?? 0,
  translatedChapters: novel.value?.translatedCount ?? 0,
  completedChapters: novel.value?.completedCount ?? 0,
  maxChapterOrder: novel.value?.maxChapterOrder ?? 0,
}));
const nextChapterOrder = computed(() => chapterStats.value.maxChapterOrder + 1);

// Owned by the page (as before the refactor) so the operation persists across
// tab switches and novel navigation; the tab mutates it via `operation-change`.
const translateOperation = ref<"translate" | "refine">("translate");

function tabNeedsAllSummaries(tab: string) {
  return tab === "translate" || tab === "jobs";
}

function tabNeedsCleanSummaries(tab: string) {
  return tab === "clean";
}

function tabNeedsFullChapters(_tab: string) {
  return false;
}

function markFailedJobsDirty() {
  failedJobsDirty.value = true;
}

async function ensureFailedJobsLoaded(force = false) {
  if (!novelId.value) {
    failedJobsLoaded.value = false;
    failedJobsDirty.value = false;
    return [] as typeof failedJobs.value;
  }
  if (!force && failedJobsLoaded.value && !failedJobsDirty.value) {
    return failedJobs.value;
  }
  const items = await listFailedJobs();
  failedJobsLoaded.value = true;
  failedJobsDirty.value = false;
  return items;
}

async function loadCurrentNovel() {
  if (!novelId.value) return;
  novelLoading.value = true;
  try {
    let current: Novel | null = null;
    if (!isOnline.value) {
      const cached = await getCachedNovel(novelId.value);
      if (cached) current = cached.novel;
    }
    if (!current) {
      current = await getNovel(novelId.value);
    }
    if (!current) {
      novel.value = null;
      return;
    }
    novel.value = current;
    replaceNovelInList(current);
  } finally {
    novelLoading.value = false;
  }
}

async function refreshNovelAndChapterMeta() {
  await Promise.all([loadCurrentNovel(), loadChapterSummaries(), loadExcludedChapters()]);
}

async function refreshChapterViews() {
  await refreshNovelAndChapterMeta();
  if (tabNeedsAllSummaries(activeTab.value)) {
    await loadAllSummaries(true, translateOperation.value);
  }
  if (tabNeedsCleanSummaries(activeTab.value)) {
    await loadCleanAllSummaries(true);
  }
  if (fullChaptersLoaded.value || tabNeedsFullChapters(activeTab.value)) {
    await ensureFullChaptersLoaded(true, listChapters);
  }
}

watch(activeTab, (tab) => {
  if (tabNeedsFullChapters(tab)) {
    void ensureFullChaptersLoaded(false, listChapters);
  }
  if (tabNeedsAllSummaries(tab)) {
    void loadAllSummaries(false, translateOperation.value);
  }
  if (tabNeedsCleanSummaries(tab)) {
    void loadCleanAllSummaries();
  }
  if (tab === "jobs") {
    void ensureFailedJobsLoaded();
  }
});

watch(novelId, () => {
  selectedChapters.value = [];
  failedJobsLoaded.value = false;
  failedJobsDirty.value = false;
  chapterPage.value = 0;
  void refreshNovelAndChapterMeta();
});

watch(chapterPage, () => {
  void loadChapterSummaries();
});

watch(chapterSummaries, (items) => {
  const validIds = new Set(items.map((item) => item.id));
  const pruned = selectedChapters.value.filter((selected) => validIds.has(selected.id));
  if (pruned.length !== selectedChapters.value.length) {
    selectedChapters.value = pruned;
  }
});

watch(hasActive, (active, previous) => {
  if (!previous || active) return;
  markFailedJobsDirty();
  if (activeTab.value === "jobs") {
    void Promise.all([refreshChapterViews(), ensureFailedJobsLoaded(true)]);
    return;
  }
  void refreshChapterViews();
});

async function onRead() {
  if (!novel.value) return;
  await router.push(`/novels/${novel.value.id}/read`);
}

function goToTag(tag: string) {
  // La biblioteca de novelas vive en /novels (/ ahora es Inicio) y es quien
  // lee tag/author/series/q de la URL para filtrar.
  void router.push({ path: "/novels", query: { tag } });
}

function goToAuthor(author: string) {
  if (!author) return;
  void router.push({ path: "/novels", query: { author } });
}

function goToSeries(series: string) {
  if (!series) return;
  void router.push({ path: "/novels", query: { series } });
}

async function copyCurrentNovel() {
  if (!novel.value) return;
  const copy = await api.novels.copy(novel.value.id);
  replaceNovelInList(copy);
  message.success("Novela copiada", { duration: 2500 });
  await router.push(`/novels/${copy.id}`);
}

async function toggleVisibility() {
  if (!novel.value || !isOwner.value) return;
  const wasPublic = novel.value.isPublic;
  await api.novels.updateVisibility(novel.value.id, !novel.value.isPublic);
  novel.value = { ...novel.value, isPublic: !novel.value.isPublic };
  replaceNovelInList(novel.value);
  message.success(wasPublic ? "Novela despublicada" : "Novela publicada", { duration: 2500 });
}

async function onUrlUpdated(pending?: number) {
  fullChaptersLoaded.value = false;
  markAllSummariesDirty();
  markFailedJobsDirty();
  if (activeTab.value === "jobs") {
    await Promise.all([refreshChapterViews(), ensureFailedJobsLoaded(true)]);
  } else {
    await refreshChapterViews();
  }
  if (!pending || pending <= 0) {
    message.success("Novela actualizada desde internet", { duration: 2500 });
  }
}

function openCreateChapter() {
  editingChapter.value = null;
  chapterDialogOpen.value = true;
}

function openChapterPreview(chapter: ChapterSummary) {
  previewChapter.value = chapter;
  previewOpen.value = true;
}

async function createChapterJob(chapterIds: string[], operation: "translate" | "refine") {
  if (!novel.value) return;
  await createJob(chapterIds, {
    operation,
    provider: novel.value.aiOptions.provider || undefined,
    model: novel.value.aiOptions.model || undefined,
  });
}

function onChapterJobCreated(chapterId: string) {
  patchTranslateStatus([chapterId]);
  if (previewChapter.value?.id === chapterId) {
    previewChapter.value = chapterSummaries.value.find((chapter) => chapter.id === chapterId) ?? previewChapter.value;
  }
  markFailedJobsDirty();
}

async function saveChapter(payload: ChapterUpsertInput & { id?: string }) {
  chapterSaving.value = true;
  try {
    if (payload.id) {
      await updateChapter(payload);
    } else {
      const { id: _id, ...rest } = payload;
      void _id;
      await createChapter({ ...rest, status: "pending" });
    }
    markAllSummariesDirty();
    chapterDialogOpen.value = false;
    await refreshChapterViews();
  } catch (err) {
    message.error(`Error al guardar capítulo: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  } finally {
    chapterSaving.value = false;
  }
}

async function confirmDeleteChapter(reindex: boolean) {
  const id = pendingDeleteChapterId.value;
  if (!id) return;
  try {
    await deleteChapter(id);
    if (reindex) await reindexChapters();
    markAllSummariesDirty();
    await refreshChapterViews();
  } catch (err) {
    message.error(`Error al excluir capítulo: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  } finally {
    pendingDeleteChapterId.value = null;
  }
}

function onDeleteChapter({ chapter, reindex }: { event: Event; chapter: ChapterSummary; reindex: boolean }) {
  pendingDeleteChapterId.value = chapter.id;
  void confirmDeleteChapter(reindex);
}

function onBulkDeleteChapters(_event: Event) {
  if (selectedChapters.value.length <= 1) return;
  const count = selectedChapters.value.length;
  const d = dialog.warning({
    title: `¿Excluir ${count} capítulos?`,
    content: "Los capítulos se conservarán ocultos y podrás restaurarlos cuando quieras. \"Excluir y reindexar\" renumera las posiciones para que la lista quede contigua.",
    action: () => [
      h(NButton, { size: "small", type: "primary", onClick: () => { d.destroy(); void confirmBulkDeleteChapters(true); } }, { default: () => "Excluir y reindexar" }),
      h(NButton, { size: "small", onClick: () => { d.destroy(); void confirmBulkDeleteChapters(false); } }, { default: () => "Solo excluir" }),
      h(NButton, { size: "small", quaternary: true, onClick: () => d.destroy() }, { default: () => "Cancelar" }),
    ],
  });
}

async function confirmBulkDeleteChapters(reindex: boolean) {
  const ids = selectedChapters.value.map((chapter) => chapter.id);
  if (ids.length === 0) {
    return;
  }
  bulkDeleting.value = true;
  try {
    const { deleted, requested } = await bulkDeleteChapters(ids);
    if (reindex && deleted > 0) await reindexChapters();
    markAllSummariesDirty();
    await refreshChapterViews();
    selectedChapters.value = [];
    const reindexNote = reindex && deleted > 0 ? " Posiciones reindexadas." : "";
    if (deleted === requested) {
      message.success(
        `Capítulos excluidos: ${deleted} ${deleted === 1 ? "capítulo excluido" : "capítulos excluidos"}.${reindexNote}`,
        { duration: 3000 },
      );
    } else {
      message.warning(
        `Exclusión parcial: ${deleted} de ${requested} capítulos excluidos.${reindexNote}`,
        { duration: 4500 },
      );
    }
  } catch (err) {
    message.error(`Error al eliminar capítulos: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  } finally {
    bulkDeleting.value = false;
  }
}

async function loadExcludedChapters() {
  if (!novelId.value) {
    excludedChapters.value = [];
    return;
  }
  try {
    excludedChapters.value = await api.chapters.listExcluded(novelId.value);
  } catch {
    excludedChapters.value = [];
  }
}

async function restoreChapter(chapter: ChapterSummary) {
  if (!novelId.value) return;
  try {
    await api.chapters.setVisibility(novelId.value, chapter.id, false);
    markAllSummariesDirty();
    await refreshChapterViews();
    message.success(`Capítulo #${chapterPosition(chapter)} restaurado`, { duration: 2500 });
  } catch (err) {
    message.error(`Error al restaurar capítulo: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  }
}

async function openReorder() {
  if (!novelId.value) return;
  try {
    const [visible, excluded] = await Promise.all([
      api.chapters.listFull(novelId.value),
      api.chapters.listExcluded(novelId.value),
    ]);
    reorderItems.value = [...visible.map(chapterToSummary), ...excluded];
    reorderOpen.value = true;
  } catch (err) {
    message.error(`Error al cargar el orden: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  }
}

function moveReorderChapter(index: number, delta: number) {
  const target = index + delta;
  if (target < 0 || target >= reorderItems.value.length) return;
  const items = [...reorderItems.value];
  const [moved] = items.splice(index, 1);
  items.splice(target, 0, moved);
  reorderItems.value = items;
}

async function saveReorder() {
  if (!novelId.value || reorderItems.value.length === 0) return;
  reorderSaving.value = true;
  try {
    await api.chapters.reorder(
      novelId.value,
      reorderItems.value.map((chapter) => chapter.id),
    );
    reorderOpen.value = false;
    markAllSummariesDirty();
    await refreshChapterViews();
    message.success("Orden de capítulos actualizado", { duration: 2500 });
  } catch (err) {
    message.error(`Error al reordenar capítulos: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  } finally {
    reorderSaving.value = false;
  }
}

async function handleBulkImport(inputs: ChapterUpsertInput[]) {
  try {
    await bulkCreateChapters(inputs);
    markAllSummariesDirty();
    await refreshChapterViews();
  } catch (err) {
    message.error(`Error en importación masiva: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
    throw err;
  }
}

async function previewEpub(input: { file: Blob; fileName: string }) {
  return api.epubs.preview(input.file, input.fileName);
}

async function handleImportedEpubFiles(files: File[]) {
  if (!novel.value) return;
  for (const file of files) {
    await api.epubs.save({
      novelId: novel.value.id,
      fileKind: "original",
      sourceVariant: "original",
      fileName: file.name,
      blob: file,
    });
  }
}

async function saveProjectSettings(patch: Partial<CreateNovelInput>) {
  if (!novel.value) return;
  try {
    const updated = await updateNovel(novel.value.id, patch);
    novel.value = updated;
    message.success("Proyecto actualizado", { duration: 2500 });
  } catch (err) {
    message.error(`Error al guardar configuración: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  }
}

function onCoverUpdated(updated: Novel) {
  novel.value = updated;
  replaceNovelInList(updated);
}

async function handleToggleOfflineCache() {
  if (!novel.value) return;
  if (isNovelCached.value) {
    try {
      await removeCachedNovel(novel.value.id);
      message.success("Novela eliminada de caché offline", { duration: 2500 });
    } catch (err) {
      message.error(`Error al eliminar de caché: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
    }
    return;
  }
  downloadingOffline.value = true;
  try {
    const result = await downloadNovelForOffline(novel.value.id);
    if (result) {
      message.success("Novela guardada para lectura offline", { duration: 2500 });
    } else {
      throw new Error("No se pudo descargar la novela");
    }
  } catch (err) {
    message.error(`Error al guardar offline: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  } finally {
    downloadingOffline.value = false;
  }
}

async function onTranslateSelected(chapters: ChapterSummary[]) {
  if (!novel.value) return;
  const eligible = chapters.filter((chapter) => {
    const status = resolvedChapterStatus(chapter);
    return chapter.hasOriginalContent && (status === "pending" || status === "failed");
  });
  if (eligible.length === 0) {
    message.info("Ninguno de los capítulos seleccionados es elegible para traducir.", { duration: 3500 });
    return;
  }
  const ids = eligible.map((chapter) => chapter.id);
  try {
    await createJob(ids, {
      operation: "translate",
      provider: novel.value.aiOptions.provider || undefined,
      model: novel.value.aiOptions.model || undefined,
    });
    patchTranslateStatus(ids);
    markFailedJobsDirty();
    selectedChapters.value = [];
    const skipped = chapters.length - ids.length;
    message.success(
      `Traducción encolada para ${ids.length} ${ids.length === 1 ? "capítulo" : "capítulos"}${skipped > 0 ? ` (${skipped} ya traducidos, omitidos)` : ""}.`,
      { duration: 3500 },
    );
  } catch (err) {
    message.error(`Error al iniciar la traducción: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  }
}

function onCleanSelected(chapters: ChapterSummary[]) {
  cleanSelectionSeed.value = { ids: chapters.map((chapter) => chapter.id), nonce: Date.now() };
  activeTab.value = "clean";
}

async function createTranslateJob(targetIds: string[]) {
  if (!novel.value) return;
  await createJob(targetIds, {
    operation: translateOperation.value,
    provider: novel.value.aiOptions.provider || undefined,
    model: novel.value.aiOptions.model || undefined,
  });
}

function onTranslateOperationChange(operation: "translate" | "refine") {
  translateOperation.value = operation;
  void loadAllSummaries(true, operation);
}

function onTranslateShowAllChange(showAll: boolean) {
  if (showAll) {
    void loadTranslateAll(true);
  } else {
    void loadAllSummaries(true, translateOperation.value);
  }
}

function patchTranslateStatus(targetIds: string[]) {
  allSummaries.value = patchSummaryStatus(allSummaries.value, targetIds, "processing");
  translateAllSummaries.value = patchSummaryStatus(translateAllSummaries.value, targetIds, "processing");
  chapterSummaries.value = patchSummaryStatus(chapterSummaries.value, targetIds, "processing");
}

async function cancelFailedHistoryJob(jobId: string) {
  try {
    await updateJob(jobId, { status: "cancelled" });
    markFailedJobsDirty();
    await ensureFailedJobsLoaded(true);
  } catch (err) {
    message.error(`Error al cancelar trabajo: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  }
}

async function deleteFailedHistoryJob(jobId: string) {
  try {
    await api.jobs.delete(jobId);
    emitJobChanged();
    markFailedJobsDirty();
    await ensureFailedJobsLoaded(true);
  } catch (err) {
    message.error(`Error al eliminar trabajo: ${err instanceof Error ? err.message : String(err)}`, { duration: 4000 });
  }
}

void refreshNovelAndChapterMeta();
</script>

<style scoped>
.novel-detail-layout {
  display: grid;
  grid-template-columns: minmax(150px, 200px) minmax(0, 1fr);
  gap: 1.5rem;
  align-items: start;
}

.novel-main {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  min-width: 0;
}

.novel-main-header {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.novel-title {
  margin: 0;
  font-size: 1.625rem;
  font-weight: 700;
  line-height: 1.15;
  letter-spacing: -0.02em;
}

.novel-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.25rem 0.875rem;
  font-size: 0.875rem;
}

.novel-description-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 0.375rem;
  margin-top: 0.375rem;
}

.clickable-series {
  cursor: pointer;
  text-decoration: underline;
  text-underline-offset: 2px;
  text-decoration-color: var(--divide);
}

.clickable-series:hover {
  text-decoration-color: var(--accent-link);
}

.clickable-tag {
  cursor: pointer;
}

.clickable-tag:hover {
  opacity: 0.85;
}

.clickable-author {
  cursor: pointer;
  text-decoration: underline;
  text-underline-offset: 2px;
  text-decoration-color: var(--divide);
}

.clickable-author:hover {
  text-decoration-color: var(--accent-link);
}

.tab-panel {
  content-visibility: auto;
  contain-intrinsic-size: auto 400px;
}

.novel-series {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  color: var(--text-secondary);
}

.novel-series i {
  font-size: 0.8rem;
  color: var(--accent-link);
}

/* Skeleton sidebar styles — kept here so the loading state mirrors the
   NovelSidebar layout without instantiating the component. */
.novel-sidebar {
  display: flex;
  flex-direction: column;
  gap: 0.875rem;
}

.novel-sidebar-actions {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.novel-sidebar-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}

@media (max-width: 768px) {
  .novel-detail-layout {
    grid-template-columns: 1fr;
    gap: 1rem;
  }

  .novel-sidebar {
    display: grid;
    grid-template-columns: 100px 1fr;
    gap: 0.75rem;
    align-items: start;
  }

  .novel-sidebar-actions {
    gap: 0.375rem;
  }

  .novel-sidebar-tags {
    grid-column: 1 / -1;
  }

  .novel-title {
    font-size: 1.375rem;
  }
}
</style>
