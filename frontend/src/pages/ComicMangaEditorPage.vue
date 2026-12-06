<template>
  <AppLayout>
    <div class="manga-editor">
      <header class="manga-header">
        <n-button secondary circle size="small" aria-label="Volver" @click="goBack">
          <template #icon><n-icon><ArrowBackOutline /></n-icon></template>
        </n-button>
        <div class="manga-title">
          <h1 :title="chapterTitle">{{ chapterTitle }}</h1>
          <p v-if="comicTitle && !chapterTitle.startsWith(comicTitle)" class="muted small" :title="comicTitle">{{ comicTitle }}</p>
        </div>
        <n-tag v-if="chapterStatus" :type="chapterTag" size="small" round>{{ chapterLabel }}</n-tag>
        <span class="small muted manga-progress">{{ mangaDoneCount }}/{{ pages.length }} traducidas</span>
        <div class="manga-header-actions">
          <n-button-group size="small">
            <n-button :disabled="!canPrev" aria-label="Página anterior" @click="step(-1)">‹</n-button>
            <span class="stepper-label" aria-live="polite">{{ pageIndex + 1 }}/{{ pages.length || 0 }}</span>
            <n-button :disabled="!canNext" aria-label="Página siguiente" @click="step(1)">›</n-button>
          </n-button-group>
          <n-button-group v-if="current" size="small">
            <n-button :type="viewMode === 'original' ? 'primary' : 'default'" @click="viewMode = 'original'">Original</n-button>
            <n-button :type="viewMode === 'cleaned' ? 'primary' : 'default'" :disabled="!current.cleanedUrl" @click="viewMode = 'cleaned'">Limpia</n-button>
            <n-button :type="viewMode === 'translated' ? 'primary' : 'default'" :disabled="!current.translatedUrl" @click="viewMode = 'translated'">Traducida</n-button>
          </n-button-group>
          <n-switch v-if="isDesktop" v-model:value="showBoxes" size="small">
            <template #checked>Ver cajas</template>
            <template #unchecked>Ocultar cajas</template>
          </n-switch>
          <n-button
            v-if="pendingCount > 0"
            type="primary"
            size="small"
            :loading="translating"
            @click="translateChapter"
          >
            Traducir {{ pendingCount }} pendientes
          </n-button>
          <n-button
            v-if="isDesktop && current && current.mangaStatus !== 'processing'"
            secondary
            size="small"
            :loading="translatingPage"
            @click="translateSinglePage"
          >
            Traducir esta página
          </n-button>
          <n-button
            v-if="isDesktop && failedCount > 0"
            secondary
            size="small"
            :loading="retrying"
            @click="retryFailed"
          >
            Reintentar {{ failedCount }} fallidas
          </n-button>
          <n-button
            v-if="isDesktop"
            type="primary"
            size="small"
            :disabled="!dirty || saving"
            :loading="saving"
            @click="save"
          >
            Guardar + re-render
          </n-button>
        </div>
      </header>

      <n-alert v-if="!isDesktop" type="info">
        La edición manual está disponible solo en escritorio. En móvil puedes navegar y revisar, pero no editar.
      </n-alert>
      <n-alert v-if="error" type="error">{{ error }}</n-alert>

      <div v-if="loading" class="manga-loading">
        <n-skeleton width="100%" height="100%" style="border-radius: 12px" />
      </div>

      <div v-else-if="current" class="manga-grid">
        <aside class="manga-pages" aria-label="Páginas del capítulo">
          <button
            v-for="(p, i) in pages"
            v-memo="[p.id, p.mangaStatus, p.translatedThumbnailUrl]"
            :key="p.id"
            type="button"
            class="page-thumb"
            :class="{ active: i === pageIndex, excluded: p.excluded }"
            :aria-label="`Ir a página ${p.pageOrder}${p.excluded ? ' (excluida)' : ''}`"
            :aria-current="i === pageIndex ? 'true' : undefined"
            @click="goTo(i)"
          >
            <img :src="thumbSrc(p)" :alt="`Página ${p.pageOrder}`" loading="lazy" decoding="async" width="72" height="96" draggable="false" />
            <span class="dot" :class="p.mangaStatus || 'pending'" />
            <span class="num">{{ p.pageOrder }}</span>
          </button>
        </aside>

        <section class="manga-stage">
          <div class="stage-frame">
            <img :src="stageSrc" :alt="`Página ${current.pageOrder}`" draggable="false" referrerpolicy="no-referrer" decoding="async" fetchpriority="high" />
            <svg
              v-if="showBoxes && blocks.length > 0 && stageSize.w > 0"
              class="stage-overlay"
              :viewBox="`0 0 ${stageSize.w} ${stageSize.h}`"
              role="group"
              aria-label="Cajas de texto"
            >
              <g v-for="(b, i) in blocks" :key="i">
                <rect
                  :x="b.xyxy[0]" :y="b.xyxy[1]"
                  :width="Math.max(1, b.xyxy[2] - b.xyxy[0])"
                  :height="Math.max(1, b.xyxy[3] - b.xyxy[1])"
                  :class="['box', { selected: i === selected }]"
                  @click="isDesktop && select(i)"
                />
                <text :x="b.xyxy[0] + 4" :y="Math.max(12, b.xyxy[1] - 4)" class="box-label">{{ i }}</text>
              </g>
            </svg>
          </div>
        </section>

        <aside class="manga-inspector">
          <n-card size="small">
            <div class="row-between">
              <strong>Bloques ({{ blocks.length }})</strong>
              <n-tag v-if="current.mangaStatus" :type="pageTagType(current.mangaStatus)" size="small" round>
                {{ pageStatusLabel(current.mangaStatus) }}
              </n-tag>
            </div>
            <p v-if="current.mangaError" class="small" style="color: var(--danger)">{{ current.mangaError }}</p>
            <p v-if="current.excluded" class="small muted">Página excluida: no entra en la traducción.</p>
            <div v-if="isDesktop" style="margin-top: 0.5rem">
              <n-button size="small" secondary :loading="togglingExcluded" @click="toggleExcluded">
                {{ current.excluded ? "Incluir página" : "Excluir página" }}
              </n-button>
            </div>
            <div v-if="blocks.length === 0" class="muted small">Sin bloques detectados en esta página.</div>
            <div v-for="(b, i) in blocks" :key="i" class="block-card" :class="{ selected: i === selected }">
              <div class="row-between">
                <span class="mono small muted">#{{ i }} · {{ b.text_class || "texto" }}</span>
                <n-button
                  v-if="isDesktop"
                  quaternary
                  circle
                  size="small"
                  aria-label="Eliminar bloque"
                  @click="removeBlock(i)"
                >
                  <template #icon><n-icon><TrashOutline /></n-icon></template>
                </n-button>
              </div>
              <p class="small muted" style="margin: 0.25rem 0">{{ b.text }}</p>
              <n-input
                v-model:value="b.translation"
                type="textarea"
                :rows="2"
                :disabled="!isDesktop"
                placeholder="Traducción"
                @update:value="dirty = isDesktop ? true : dirty"
              />
              <p v-if="(b.translation || '').trim().length === 1" class="small muted">Un carácter se omite en el render.</p>
            </div>
          </n-card>
        </aside>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { NAlert, NButton, NButtonGroup, NCard, NIcon, NInput, NSkeleton, NSwitch, NTag, useMessage } from "naive-ui";
import { ArrowBackOutline, TrashOutline } from "@vicons/ionicons5";
import AppLayout from "@/components/AppLayout.vue";
import { useAppServices } from "@/app/services";
import { useComicMangaPages } from "@/composables/useComicMangaPages";
import type { ComicMangaBlock, ComicPage } from "@/domain";

const route = useRoute();
const router = useRouter();
const message = useMessage();
const { api } = useAppServices();

const comicId = computed(() => String(route.params.comicId || ""));
const chapterId = computed(() => String(route.params.chapterId || ""));
const { pages, loading, load, getDetail, saveTranslation } = useComicMangaPages(comicId.value, chapterId.value);

const pageIndex = ref(0);
const blocks = ref<ComicMangaBlock[]>([]);
const selected = ref(-1);
const dirty = ref(false);
const saving = ref(false);
const retrying = ref(false);
const error = ref<string | null>(null);
const viewMode = ref<"original" | "cleaned" | "translated">("translated");
const showBoxes = ref(true);
const chapterTitle = ref("Capítulo");
const comicTitle = ref("");
const chapterStatus = ref<string>("pending");
const stageSize = ref({ w: 0, h: 0 });

const isDesktop = ref(window.matchMedia("(min-width:1024px)").matches);
function onResize(e: MediaQueryListEvent) { isDesktop.value = e.matches; }
let mq: MediaQueryList | null = null;

const current = computed(() => pages.value[pageIndex.value] ?? null);
const stageSrc = computed(() => {
  if (!current.value) return "";
  if (viewMode.value === "cleaned" && current.value.cleanedUrl) return current.value.cleanedUrl;
  if (viewMode.value === "translated" && current.value.translatedUrl) return current.value.translatedUrl;
  return current.value.url;
});
const canPrev = computed(() => pageIndex.value > 0);
const canNext = computed(() => pageIndex.value < pages.value.length - 1);
const failedCount = computed(() => pages.value.filter((p) => !p.excluded && p.mangaStatus === "failed").length);
const pendingCount = computed(() => pages.value.filter((p) => !p.excluded && p.mangaStatus !== "done").length);
const mangaDoneCount = computed(() => pages.value.filter((p) => p.mangaStatus === "done").length);
const translating = ref(false);
let pollTimer: ReturnType<typeof setInterval> | null = null;
const chapterTag = computed(() => chapterStatus.value === "translated" || chapterStatus.value === "done" ? "success" : chapterStatus.value === "failed" ? "error" : chapterStatus.value === "partial" || chapterStatus.value === "processing" ? "warning" : "default");
const chapterLabel = computed(() => ({ pending: "Pendiente", processing: "Procesando", done: "Descargado", translated: "Traducido", partial: "Parcial", failed: "Error" } as Record<string, string>)[chapterStatus.value] ?? chapterStatus.value);

function thumbSrc(p: ComicPage): string {
  return p.translatedThumbnailUrl || p.thumbnailUrl || p.translatedUrl || p.url;
}

function pageStatusLabel(s: string) {
  return s === "done" ? "Lista" : s === "failed" ? "Error" : s === "processing" ? "Procesando" : "Pendiente";
}
function pageTagType(s: string): "success" | "error" | "warning" | "default" {
  return s === "done" ? "success" : s === "failed" ? "error" : s === "processing" ? "warning" : "default";
}

function select(i: number) {
  selected.value = i;
  document.querySelector(`.block-card.selected`)?.scrollIntoView({ block: "nearest" });
}
function step(d: number) { goTo(pageIndex.value + d); }
async function goTo(i: number) {
  if (i < 0 || i >= pages.value.length) return;
  if (dirty.value && isDesktop.value && !confirm("Hay cambios sin guardar. ¿Continuar?")) return;
  pageIndex.value = i;
  await loadDetail();
}
function removeBlock(i: number) {
  if (!isDesktop.value) return;
  blocks.value.splice(i, 1);
  dirty.value = true;
  selected.value = -1;
}

async function loadDetail() {
  const p = current.value;
  if (!p) return;
  error.value = null;
  try {
    const detail = await getDetail(p.id);
    blocks.value = detail.blocks ?? [];
    pages.value[pageIndex.value] = { ...p, excluded: detail.excluded ?? p.excluded };
    selected.value = -1;
    dirty.value = false;
    if (!detail.translatedUrl) viewMode.value = "original";
    else if (viewMode.value === "translated" && !detail.translatedUrl) viewMode.value = "original";
    const img = new Image();
    img.onload = () => { stageSize.value = { w: img.naturalWidth, h: img.naturalHeight }; };
    img.src = detail.originalUrl || p.url;
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  }
}

async function save() {
  const p = current.value;
  if (!p || !isDesktop.value) return;
  saving.value = true;
  try {
    const updated = await saveTranslation(p.id, blocks.value);
    pages.value[pageIndex.value] = { ...p, translatedUrl: updated.translatedUrl, translatedThumbnailUrl: updated.translatedThumbnailUrl, hasBlocks: true, blockCount: blocks.value.length, mangaStatus: "done" };
    dirty.value = false;
    viewMode.value = "translated";
    message.success("Página re-renderizada");
  } catch (err) {
    message.error(`Error al guardar: ${err instanceof Error ? err.message : String(err)}`);
  } finally {
    saving.value = false;
  }
}

let pollJobId: string | null = null;
let pollTimeout: ReturnType<typeof setTimeout> | null = null;

function stopPolling() {
  if (pollTimer) { clearInterval(pollTimer); pollTimer = null; }
  if (pollTimeout) { clearTimeout(pollTimeout); pollTimeout = null; }
  pollJobId = null;
}

function pageSignature(p: ComicPage): string {
  return `${p.mangaStatus ?? ""}|${p.translatedUrl ?? ""}|${p.excluded ? 1 : 0}|${p.mangaError ?? ""}`;
}

// Diff-based refresh: patch only pages whose signature changed, reload the
// current page's detail only on its own status transition (and never while
// the user has unsaved edits), and stop as soon as the job is terminal.
// The previous version reloaded everything every 5s, which flickered the
// stage, reset scroll/dirty state, and kept polling after failures.
async function refreshPages() {
  try {
    const before = new Map(pages.value.map((p) => [p.id, pageSignature(p)]));
    const prevStatus = current.value?.mangaStatus;
    const ch = await api.comics.chapter(comicId.value, chapterId.value);
    const fresh = ch.pages ?? [];
    if (fresh.length !== pages.value.length) {
      pages.value = fresh;
    } else {
      for (let i = 0; i < fresh.length; i++) {
        if (pages.value[i].id !== fresh[i].id || pageSignature(pages.value[i]) !== pageSignature(fresh[i])) {
          pages.value[i] = { ...pages.value[i], ...fresh[i] };
        }
      }
    }
    chapterStatus.value = ch.status;

    const cur = current.value;
    if (cur && !dirty.value && before.get(cur.id) !== pageSignature(cur) && prevStatus !== cur.mangaStatus) {
      await loadDetail();
    }

    if (pollJobId) {
      const job = await api.jobs.get(pollJobId);
      if (job.status === "done" || job.status === "failed" || job.status === "cancelled") {
        const failed = job.status === "failed";
        const jobError = job.errorMessage;
        stopPolling();
        if (failed) {
          message.error(`Traducción fallida${jobError ? `: ${jobError}` : ""}`);
        }
      }
    } else if (pages.value.length > 0 && pages.value.every((p) => p.excluded || p.mangaStatus === "done" || p.mangaStatus === "failed")) {
      stopPolling();
    }
  } catch { /* ignore transient poll errors */ }
}

function startPolling(jobId?: string) {
  stopPolling();
  pollJobId = jobId ?? null;
  pollTimer = setInterval(() => { void refreshPages(); }, 5000);
  pollTimeout = setTimeout(stopPolling, 300000);
}

async function translateChapter() {
  translating.value = true;
  try {
    const job = await api.comics.createJob(comicId.value, [chapterId.value]);
    message.success("Traducción iniciada — las páginas se actualizarán solas");
    startPolling(job.id);
  } catch (err) {
    message.error(`Error: ${err instanceof Error ? err.message : String(err)}`);
  } finally {
    translating.value = false;
  }
}

const translatingPage = ref(false);
async function translateSinglePage() {
  const p = current.value;
  if (!p) return;
  translatingPage.value = true;
  try {
    const job = await api.comics.createJob(comicId.value, [chapterId.value], { pageIds: [p.id] });
    message.success("Traducción de la página iniciada");
    startPolling(job.id);
  } catch (err) {
    message.error(`Error: ${err instanceof Error ? err.message : String(err)}`);
  } finally {
    translatingPage.value = false;
  }
}

const togglingExcluded = ref(false);
async function toggleExcluded() {
  const p = current.value;
  if (!p || !isDesktop.value) return;
  togglingExcluded.value = true;
  try {
    const updated = await api.comics.manga.setExcluded(comicId.value, chapterId.value, p.id, !p.excluded);
    pages.value[pageIndex.value] = { ...p, excluded: updated.excluded };
    message.success(updated.excluded ? "Página excluida de la traducción" : "Página incluida de nuevo");
  } catch (err) {
    message.error(`Error: ${err instanceof Error ? err.message : String(err)}`);
  } finally {
    togglingExcluded.value = false;
  }
}

async function retryFailed() {
  retrying.value = true;
  try {
    const failed = pages.value.filter((p) => p.mangaStatus === "failed");
    if (failed.length === 0) return;
    const job = await api.comics.createJob(comicId.value, [chapterId.value]);
    message.success("Trabajo de reintento creado");
    startPolling(job.id);
  } catch (err) {
    message.error(`Error: ${err instanceof Error ? err.message : String(err)}`);
  } finally {
    retrying.value = false;
  }
}

function goBack() { router.push(`/comics/${comicId.value}`); }

function onKey(e: KeyboardEvent) {
  if ((e.target as HTMLElement | null)?.closest("input, textarea, select, [contenteditable]")) return;
  if (e.key === "ArrowLeft") step(-1);
  else if (e.key === "ArrowRight") step(1);
  else if (e.key === "Escape") goBack();
}

onMounted(async () => {
  window.addEventListener("keydown", onKey);
  mq = window.matchMedia("(min-width:1024px)");
  mq.addEventListener("change", onResize);
  await load();
  try {
    const ch = await api.comics.chapter(comicId.value, chapterId.value);
    if (ch) {
      chapterTitle.value = ch.title;
      chapterStatus.value = ch.status;
      const comic = await api.comics.get(comicId.value);
      comicTitle.value = comic?.sourceTitle ?? "";
    }
  } catch { /* ignore */ }
  await loadDetail();
});
onBeforeUnmount(() => { window.removeEventListener("keydown", onKey); mq?.removeEventListener("change", onResize); stopPolling(); });
watch(pageIndex, () => {
  selected.value = -1;
  void nextTick(() => {
    document.querySelector(".page-thumb.active")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  });
});
</script>

<style scoped>
.manga-editor { flex: 1; min-height: 0; display: flex; flex-direction: column; gap: 0.6rem; }
.manga-header { display: flex; align-items: center; gap: 0.6rem; flex-wrap: wrap; }
.manga-title { min-width: 0; flex: 1 1 200px; }
.manga-title h1 { margin: 0; font-size: 1.05rem; line-height: 1.25; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.manga-title p { margin: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.manga-progress { white-space: nowrap; }
.manga-header-actions { display: flex; align-items: center; gap: 0.5rem; flex-wrap: wrap; margin-left: auto; }
.stepper-label { display: inline-flex; align-items: center; justify-content: center; min-width: 3.4rem; padding: 0 0.4rem; font-size: 0.85rem; border-top: 1px solid var(--divide); border-bottom: 1px solid var(--divide); align-self: stretch; }
.manga-loading { flex: 1; min-height: 0; }
.manga-grid { flex: 1; min-height: 0; display: grid; grid-template-columns: 104px minmax(0, 1fr) 360px; gap: 0.75rem; }
.manga-pages { min-height: 0; overflow-y: auto; display: flex; flex-direction: column; gap: 0.5rem; padding-right: 2px; }
.page-thumb { position: relative; border: 1px solid var(--divide); border-radius: 8px; overflow: hidden; padding: 0; background: none; cursor: pointer; flex-shrink: 0; text-align: left; }
.page-thumb.active { outline: 2.5px solid var(--accent-link); }
.page-thumb img { display: block; width: 100%; height: 96px; object-fit: cover; background: var(--surface-muted); }
.page-thumb.excluded img { opacity: 0.45; filter: grayscale(1); }
.page-thumb .dot { position: absolute; top: 4px; right: 4px; width: 10px; height: 10px; border-radius: 999px; background: #8c887f; }
.page-thumb .dot.done { background: #16a34a; }
.page-thumb .dot.failed { background: #dc2626; }
.page-thumb .dot.processing { background: #a16207; }
.page-thumb .num { position: absolute; left: 4px; bottom: 4px; font-size: 11px; line-height: 1.4; background: rgba(0, 0, 0, 0.55); color: #fff; padding: 1px 6px; border-radius: 999px; }
.manga-stage { min-width: 0; min-height: 0; overflow-y: auto; }
.stage-frame { position: relative; border: 1px solid var(--divide); border-radius: 12px; overflow: hidden; background: var(--surface-muted); }
.stage-frame img { display: block; width: 100%; height: auto; }
.stage-overlay { position: absolute; inset: 0; width: 100%; height: 100%; }
.stage-overlay .box { fill: transparent; stroke: #16a34a; stroke-width: 3; cursor: pointer; }
.stage-overlay .box.selected { stroke: #2563eb; stroke-width: 4; }
.stage-overlay .box-label { fill: #16a34a; font-size: 22px; font-weight: 700; }
.manga-inspector { min-width: 0; min-height: 0; overflow-y: auto; }
.block-card { border: 1px solid var(--divide); border-radius: 12px; padding: 0.5rem; margin-top: 0.5rem; }
.block-card.selected { outline: 2px solid var(--accent-link); }
@media (max-width: 1023px) {
  .manga-grid { grid-template-columns: 1fr; grid-template-rows: auto minmax(0, 1fr) minmax(0, 38dvh); }
  .manga-pages { flex-direction: row; overflow-x: auto; overflow-y: hidden; padding-bottom: 2px; }
  .page-thumb img { width: 56px; height: 72px; }
}
</style>

<style>
/* No-scoped: reaches AppLayout internals (same pattern as ChatPage).
   Single-screen editor: the page container fills the viewport height so
   only the inner panels scroll, never the page itself. */
.page-container:has(> .manga-editor) {
  height: 100%;
  max-width: none;
  display: flex;
  flex-direction: column;
}
</style>
