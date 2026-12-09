<template>
  <AppLayout>
    <div class="stack-lg ops-page">
      <!-- Header: mismo patrón page-header que Biblioteca -->
      <header class="page-header">
        <div class="page-context">
          <h1 class="page-title">Operaciones</h1>
          <p class="muted small ops-subtitle" aria-live="polite">{{ subtitle }}</p>
        </div>
        <div class="page-actions">
          <!-- Drawer de trabajos activos: comunica en vivo (progreso por job)
               lo que la tabla de abajo no muestra. -->
          <n-button
            :secondary="hasActive"
            :quaternary="!hasActive"
            circle
            size="small"
            class="touch-target"
            :aria-label="hasActive ? 'Hay trabajos activos' : 'No hay trabajos activos'"
            :aria-expanded="jobsOpen"
            aria-controls="jobs-drawer"
            @click="jobsOpen = true"
          >
            <template #icon>
              <n-badge dot :show="hasActive" :offset="[-4, 4]">
                <n-icon><TimeOutline /></n-icon>
              </n-badge>
            </template>
          </n-button>
          <n-input
            v-model:value="searchQuery"
            clearable
            placeholder="Buscar título o autor"
            class="search-input"
            :input-props="{ type: 'search', inputmode: 'search', enterkeyhint: 'search' }"
            aria-label="Buscar novelas"
          >
            <template #prefix><n-icon><SearchOutline /></n-icon></template>
          </n-input>
        </div>
      </header>

      <!-- Filtros visibles con conteos + ayudas de selección -->
      <div class="ops-filters" role="group" aria-label="Filtrar novelas">
        <div class="ops-chips">
          <template v-for="opt in filterOptionsWithCounts" :key="opt.value">
            <span
              v-if="opt.value === 'actualizable'"
              class="ops-chip ops-split"
              role="group"
              aria-label="Filtrar actualizables por sitio"
            >
              <n-button
                size="small"
                class="ops-chip ops-split-main"
                :type="filter === 'actualizable' ? 'primary' : 'default'"
                :secondary="filter !== 'actualizable'"
                :aria-pressed="filter === 'actualizable'"
                @click="selectActualizables"
              >
                {{ actualizableChip.label }} ({{ actualizableChip.count }})
              </n-button>
              <n-dropdown trigger="click" placement="bottom-end" :options="hostMenuOptions" @select="handleHostMenuSelect">
                <n-button
                  size="small"
                  class="ops-chip ops-split-arrow"
                  :type="filter === 'actualizable' ? 'primary' : 'default'"
                  :secondary="filter !== 'actualizable'"
                  :disabled="hostMenuOptions.length <= 1"
                  aria-label="Elegir sitio de las actualizables"
                  aria-haspopup="menu"
                >
                  <template #icon><n-icon :size="14"><ChevronDownOutline /></n-icon></template>
                </n-button>
              </n-dropdown>
            </span>
            <n-button
              v-else
              size="small"
              round
              :type="filter === opt.value ? 'primary' : 'default'"
              :secondary="filter !== opt.value"
              :aria-pressed="filter === opt.value"
              class="ops-chip"
              @click="filter = opt.value"
            >
              {{ opt.label }} ({{ opt.count }})
            </n-button>
          </template>
        </div>
        <div class="ops-filter-helpers">
          <n-button size="tiny" quaternary @click="selectActualizable">Seleccionar actualizables</n-button>
          <n-button v-if="selectedRowKeys.length > 0" size="tiny" quaternary @click="selectedRowKeys = []">
            Limpiar ({{ selectedRowKeys.length }})
          </n-button>
        </div>
      </div>

      <n-card v-if="loading" content-style="padding: 12px;">
        <n-space vertical :size="8">
          <n-skeleton v-for="i in 6" :key="i" height="38px" :sharp="false" />
        </n-space>
      </n-card>

      <n-alert v-else-if="error" type="error" :title="error" show-icon closable @close="error = null" />

      <n-card v-else-if="filteredNovels.length === 0" role="status">
        <div class="empty-state">
          <div>
            <h2 class="empty-state-title">{{ emptyState.title }}</h2>
            <p class="muted empty-state-body">{{ emptyState.body }}</p>
          </div>
          <div class="empty-state-actions">
            <n-button secondary size="small" @click="clearFilters">Limpiar filtros</n-button>
          </div>
        </div>
      </n-card>

      <template v-else>
        <!-- Desktop: tabla compacta (selección + novela + estado + iconos).
             Solo se monta en su viewport: renderizar también las cards ocultas
             duplicaba el árbol y las descargas de portadas. -->
        <div v-if="!isMobile" class="ops-table-wrap">
          <n-data-table
            :columns="columns"
            :data="filteredNovels"
            :row-key="(row: Novel) => row.id"
            :checked-row-keys="selectedRowKeys"
            :pagination="pagination"
            :bordered="false"
            remote
            single-line
            size="small"
            :row-props="rowProps"
            aria-label="Novelas para operar"
            @update:checked-row-keys="selectedRowKeys = $event as string[]"
            @update:sorter="handleSorter"
          />
        </div>

        <!-- Móvil: cards apiladas a 44px, misma data y acciones -->
        <div v-if="isMobile" class="ops-cards" role="list" aria-label="Novelas para operar">
          <OperationsCard
            v-for="novel in pagedNovels"
            :key="novel.id"
            :novel="novel"
            :checked="selectedRowKeys.includes(novel.id)"
            :status="statusFor(novel)"
            @update:checked="setChecked(novel.id, $event)"
            @check="handleUpdateNovel(novel)"
            @download="handleDownloadSingle(novel)"
            @translate="handleTranslateNovel(novel)"
          />
        </div>
        <div v-if="isMobile" class="ops-cards-pagination">
          <n-pagination
            :page="pagination.page"
            :page-size="pagination.pageSize"
            :item-count="total"
            :page-sizes="[25, 50, 100]"
            show-size-picker
            size="small"
            @update:page="pagination.page = $event; loadNovels()"
            @update:page-size="pagination.pageSize = $event; pagination.page = 1; loadNovels()"
          />
        </div>

        <!-- Única barra de acción en lote: solo con selección -->
        <OperationsActionBar
          v-if="selectedRowKeys.length > 0"
          :selected-count="selectedRowKeys.length"
          :with-updates="selectedWithUpdatesIds.length"
          :translatable="selectedTranslatableIds.length"
          :actualizable="selectedActualizableIds.length"
          :checking="checkingSelected"
          :downloading="bulkDownloading"
          :translating="translatingSelected"
          :deleting="deletingSelected"
          @verify="handleCheckSelected"
          @download="handleDownloadSelected"
          @translate="handleTranslateSelected"
          @remove="handleDeleteSelected"
          @clear="selectedRowKeys = []"
        />
      </template>
    </div>

    <JobsDrawer id="jobs-drawer" v-model:visible="jobsOpen" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, onMounted, reactive, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import {
  NAlert,
  NBadge,
  NButton,
  NCard,
  NDataTable,
  NDropdown,
  NFlex,
  NIcon,
  NInput,
  NPagination,
  NSkeleton,
  NSpace,
  NTag,
  NTooltip,
  NAvatar,
  NEllipsis,
  useDialog,
  useMessage,
  type DataTableColumns,
  type DropdownOption,
} from "naive-ui";
import { CheckmarkOutline, ChevronDownOutline, GlobeOutline, SearchOutline, TimeOutline } from "@vicons/ionicons5";
import AppLayout from "@/components/AppLayout.vue";
import JobsDrawer from "@/components/JobsDrawer.vue";
import OperationsActionBar from "@/components/operations/OperationsActionBar.vue";
import OperationsCard from "@/components/operations/OperationsCard.vue";
import OperationsOriginTag from "@/components/operations/OperationsOriginTag.vue";
import OperationsRowActions from "@/components/operations/OperationsRowActions.vue";
import OperationsTranslation from "@/components/operations/OperationsTranslation.vue";
import { useAppServices } from "@/app/services";

import { useActiveJobs } from "@/composables/useActiveJobs";
import { useMediaQuery } from "@/composables/useMediaQuery";
import {
  buildNovelOperationStatus,
  hasNewChapters,
  hasPendingTranslation,

  isSameLanguage,

  type NovelOperationStatus,
} from "@/composables/useOperationDisplay";
import { emitJobChanged } from "@/utils/job-events";
import type { Novel, TranslationJob } from "@/domain";

// Server-side operations list: `novels` holds only the current page;
// totals, filter counts, hosts and bulk-eligibility id sets come from
// the endpoint meta (see GET /novels/operations).
const total = ref(0);
const serverCounts = ref({ all: 0, actualizable: 0, updates: 0, pending: 0, active: 0, completed: 0 });
const serverHosts = ref<{ host: string; count: number }[]>([]);
const filteredIds = ref<string[]>([]);
const eligibleIds = ref<{ actualizable: string[]; updates: string[]; pending: string[] }>({ actualizable: [], updates: [], pending: [] });
const titleCache = new Map<string, string>();
const sortState = ref<{ key: string; order: string } | null>(null);

const ALL_SITES_KEY = "__all__";

type FilterValue = "all" | "actualizable" | "updates" | "pending" | "completed" | "active";

const message = useMessage();
const dialog = useDialog();
const { api } = useAppServices();
const { jobs: activeJobs } = useActiveJobs();
// Punto y estado del drawer: la misma lista activa que ya sondea la página.
const hasActive = computed(() => activeJobs.value.length > 0);
const jobsOpen = ref(false);

const isMobile = useMediaQuery("(max-width: 768px)");

const loading = ref(true);
const error = ref<string | null>(null);
const novels = ref<Novel[]>([]);
const filter = ref<FilterValue>("all");
/** Sitio (host de la URL de origen) al que se acota el filtro «Actualizables». null = todos. */
const hostFilter = ref<string | null>(null);
const searchQuery = ref("");
const selectedRowKeys = ref<string[]>([]);

const checkingSelected = ref(false);
const bulkDownloading = ref(false);
const translatingSelected = ref(false);
const deletingSelected = ref(false);

const pendingDeleteIds = ref<string[]>([]);
const pendingDeleteTitles = ref<Map<string, string>>(new Map());

const updateResults = ref<Map<string, { added: number; error?: string }>>(new Map());

const pagination = reactive({
  page: 1,
  pageSize: 30,
  itemCount: 0,
  showSizePicker: true,
  pageSizes: [25, 50, 100],
  onUpdatePage: (page: number) => {
    pagination.page = page;
    void loadNovels();
  },
  onUpdatePageSize: (pageSize: number) => {
    pagination.pageSize = pageSize;
    pagination.page = 1;
    void loadNovels();
  },
});

// Trabajos activos indexados por novela. Espeja el filtrado de
// useOperationDisplay.hasAnyActive: solo check/download/translate/refine
// cuentan como actividad de una novela.
const jobsByNovelId = computed(() => {
  const map = new Map<string, { checkJob?: TranslationJob; downloadJob?: TranslationJob; translateJob?: TranslationJob }>();
  for (const job of activeJobs.value) {
    if (job.operation !== "check" && job.operation !== "download" && job.operation !== "translate" && job.operation !== "refine") continue;
    const ctx = map.get(job.novelId) ?? {};
    if (job.operation === "check") ctx.checkJob = job;
    else if (job.operation === "download") ctx.downloadJob = job;
    else ctx.translateJob = job;
    map.set(job.novelId, ctx);
  }
  return map;
});

function hasAnyActive(novelId: string): boolean {
  return jobsByNovelId.value.has(novelId);
}

// Counts come from the server (full own set, unfiltered by search);
// `active` is the one count the client refines live from polled jobs.
const filterCounts = computed(() => ({
  all: serverCounts.value.all,
  actualizable: serverCounts.value.actualizable,
  updates: serverCounts.value.updates,
  pending: serverCounts.value.pending,
  active: serverCounts.value.active,
  completed: serverCounts.value.completed,
}));

const filterOptionsWithCounts = computed(() => [
  { label: "Todas", value: "all" as FilterValue, count: filterCounts.value.all },
  { label: "Actualizables", value: "actualizable" as FilterValue, count: filterCounts.value.actualizable },
  { label: "Con novedades", value: "updates" as FilterValue, count: filterCounts.value.updates },
  { label: "Con pendientes", value: "pending" as FilterValue, count: filterCounts.value.pending },
  { label: "Activas", value: "active" as FilterValue, count: filterCounts.value.active },
  { label: "Completadas", value: "completed" as FilterValue, count: filterCounts.value.completed },
]);


/** Nombre corto para mostrar: sin «www.» ni dominio (novelfire.net → Novelfire). El host completo sigue siendo la clave del filtro. */
function hostLabel(host: string): string {
  const bare = host.replace(/^www\./, "");
  const name = bare.includes(".") ? bare.slice(0, bare.lastIndexOf(".")) : bare;
  return name ? name[0].toUpperCase() + name.slice(1) : host;
}

/** Sitios de las novelas actualizables con su número, mayor primero (servidor). */
const actualizableHosts = computed(() => serverHosts.value.map((h) => [h.host, h.count] as [string, number]));

const actualizableChip = computed(() => {
  if (hostFilter.value) {
    const count = actualizableHosts.value.find(([host]) => host === hostFilter.value)?.[1] ?? 0;
    return { label: `Actualizables · ${hostLabel(hostFilter.value)}`, count };
  }
  return { label: "Actualizables", count: filterCounts.value.actualizable };
});

const hostMenuOptions = computed<DropdownOption[]>(() => {
  const options: DropdownOption[] = [
    { label: "Todos los sitios", key: ALL_SITES_KEY, icon: () => hostMenuIcon(hostFilter.value === null) },
  ];
  for (const [host, count] of actualizableHosts.value) {
    options.push({ label: `${hostLabel(host)} (${count})`, key: host, icon: () => hostMenuIcon(hostFilter.value === host) });
  }
  return options;
});

function hostMenuIcon(active: boolean) {
  return h(NIcon, { style: active ? undefined : "visibility:hidden" }, { default: () => h(CheckmarkOutline) });
}

function selectActualizables() {
  filter.value = "actualizable";
  hostFilter.value = null;
}

function handleHostMenuSelect(key: string | number) {
  hostFilter.value = key === ALL_SITES_KEY ? null : String(key);
  filter.value = "actualizable";
}

const subtitle = computed(() => {
  const parts = [`${total.value} en vista`];
  if (filterCounts.value.updates > 0) parts.push(`${filterCounts.value.updates} con novedades`);
  if (filterCounts.value.active > 0) parts.push(`${filterCounts.value.active} activas`);
  else if (filterCounts.value.actualizable > 0) parts.push(`${filterCounts.value.actualizable} actualizables`);
  return parts.join(" · ");
});

const emptyState = computed(() => {
  if (searchQuery.value.trim()) {
    return {
      title: "Sin coincidencias",
      body: `No se encontraron novelas para «${searchQuery.value.trim()}». Prueba con otro término o limpia los filtros.`,
    };
  }
  switch (filter.value) {
    case "updates":
      return {
        title: "Sin novedades",
        body: "Ninguna novela tiene capítulos nuevos detectados. Verifica las actualizables para buscar novedades.",
      };
    case "actualizable":
      return {
        title: "Nada que verificar",
        body: hostFilter.value
          ? `Ninguna novela actualizable de ${hostLabel(hostFilter.value)}. Prueba con otro sitio o vuelve a «Todos los sitios».`
          : "No hay novelas con URL actualizable pendientes. Todas están al día o completadas.",
      };
    case "pending":
      return {
        title: "Nada pendiente",
        body: "No hay capítulos sin traducir. Las novelas con origen y destino en el mismo idioma no se listan aquí.",
      };
    case "active":
      return {
        title: "Sin trabajos activos",
        body: "No hay verificaciones, descargas ni traducciones en curso ahora mismo.",
      };
    case "completed":
      return {
        title: "Sin completadas",
        body: "Todavía no hay novelas marcadas como completadas.",
      };
    default:
      return {
        title: "Sin novelas",
        body: "Importa una novela para empezar a operar con ella.",
      };
  }
});

function clearFilters() {
  searchQuery.value = "";
  filter.value = "all";
  hostFilter.value = null;
}

// `novels` is already the server-filtered current page; these aliases
// keep the template bindings (desktop table / mobile cards) unchanged.
const filteredNovels = computed(() => novels.value);
const pagedNovels = computed(() => novels.value);


// Bulk eligibility comes from the server id sets (q-scoped), intersected
// with the selection and live active jobs — selected rows may live on
// other pages and are not in `novels`.
const selectedActualizableIds = computed(() => selectedRowKeys.value.filter((id) => eligibleIds.value.actualizable.includes(id) && !hasAnyActive(id)));
const selectedWithUpdatesIds = computed(() => selectedRowKeys.value.filter((id) => eligibleIds.value.updates.includes(id) && !hasAnyActive(id)));
const selectedTranslatableIds = computed(() => selectedRowKeys.value.filter((id) => eligibleIds.value.pending.includes(id) && !hasAnyActive(id)));

function selectActualizable() {
  const inView = new Set(filteredIds.value);
  selectedRowKeys.value = eligibleIds.value.actualizable.filter((id) => inView.has(id) && !hasAnyActive(id));
  if (selectedRowKeys.value.length === 0) message.info("No hay novelas actualizables seleccionables en esta vista.");
}

function setChecked(id: string, checked: boolean) {
  if (checked && !selectedRowKeys.value.includes(id)) selectedRowKeys.value.push(id);
  else if (!checked) selectedRowKeys.value = selectedRowKeys.value.filter((k) => k !== id);
}

let searchDebounce: ReturnType<typeof setTimeout> | undefined;
watch([filter, hostFilter], () => {
  pagination.page = 1;
  void loadNovels();
});
watch(searchQuery, () => {
  clearTimeout(searchDebounce);
  searchDebounce = setTimeout(() => {
    pagination.page = 1;
    void loadNovels();
  }, 300);
});

const rowProps = () => ({ style: "height: 52px;" });

// Estado de operación por novela, construido una vez por cambio de datos
// (novelas, jobs activos, resultados de verificación) en lugar de tres veces
// por fila renderizada; la referencia estable por novela permite a las filas
// intactas saltarse el re-render.
const statusById = computed(() => {
  const jobs = jobsByNovelId.value;
  const map = new Map<string, NovelOperationStatus>();
  for (const novel of novels.value) {
    map.set(novel.id, buildNovelOperationStatus(novel, { ...jobs.get(novel.id), updateResult: updateResults.value.get(novel.id) }));
  }
  return map;
});

function statusFor(novel: Novel): NovelOperationStatus {
  const cached = statusById.value.get(novel.id);
  if (cached) return cached;
  // Inalcanzable con datos coherentes (toda fila visible viene de novels);
  // si ocurriera, construir al vuelo en lugar de renderizar un hueco.
  return buildNovelOperationStatus(novel, {
    ...jobsByNovelId.value.get(novel.id),
    updateResult: updateResults.value.get(novel.id),
  });
}

const columns: DataTableColumns<Novel> = [
  { type: "selection", width: 36 },
  {
    title: "Novela",
    key: "sourceTitle",
    ellipsis: { tooltip: true },
    sorter: true,
    render(row) {
      const needsBrowser = row.requiresBrowser === true;
      return h(
        NFlex,
        { align: "center", wrap: false, size: 8, style: "min-width:0" },
        {
          default: () => [
            row.coverPath
              ? h(NAvatar, { size: 32, src: row.coverPath, style: "border-radius: 8px; flex-shrink:0" })
              : h(NAvatar, { size: 32, style: "border-radius: 8px; flex-shrink:0; font-size: 11px" }, { default: () => row.sourceTitle.slice(0, 2).toUpperCase() }),
            h(
              NFlex,
              { vertical: true, size: 0, style: "min-width:0; flex:1" },
              {
                default: () => [
                  h(
                    NFlex,
                    { align: "center", wrap: false, size: 4, style: "min-width:0" },
                    {
                      default: () => [
                        h(RouterLink, { to: `/novels/${row.id}`, class: "ops-novel-link" }, { default: () => h(NEllipsis, { tooltip: true, style: "max-width: 100%" }, { default: () => row.sourceTitle }) }),
                        needsBrowser
                          ? h(
                              NTooltip,
                              {},
                              {
                                trigger: () =>
                                  h(NIcon, { size: 13, style: "color: var(--warning); flex-shrink:0; cursor: help", component: GlobeOutline } as unknown as Record<string, unknown>, { "aria-label": "Requiere extensión de navegador" }),
                                default: () => "Requiere extensión de navegador (Cloudflare). Instala el worker para verificar/descargar.",
                              },
                            )
                          : null,
                      ],
                    },
                  ),
                  h(NEllipsis, { tooltip: true, style: "max-width: 100%; font-size: 12px; color: var(--text-tertiary)" }, { default: () => row.sourceAuthor || "Autor desconocido" }),
                ],
              },
            ),
          ],
        },
      );
    },
  },
  {
    title: "Origen",
    key: "originStatus",
    width: 135,
    align: "center",
    render(row) {
      const s = statusFor(row);
      return h(OperationsOriginTag, {
        type: s.origin.type,
        text: s.origin.text,
        tip: s.origin.tip,
      });
    },
  },
  {
    title: "Traducción",
    key: "translationStatus",
    width: 165,
    align: "center",
    // Ordena por capítulos pendientes (no por % de avance: con todo en 0% el ratio empata y no ordena nada).
    sorter: true,
    render(row) {
      const s = statusFor(row);
      return h(OperationsTranslation, { status: s.translation });
    },
  },
  {
    title: "Acciones",
    key: "actions",
    width: 150,
    align: "right",
    render(row) {
      const s = statusFor(row);
      return h(OperationsRowActions, {
        canDownload: s.canDownload,
        canTranslate: s.canTranslate,
        checkLabel: s.checkLabel,
        downloadLabel: s.downloadLabel,
        translateLabel: s.translateLabel,
        checkBusy: s.checkBusy,
        downloadBusy: s.downloadBusy,
        translateBusy: s.translateBusy,
        checkDisabled: s.checkDisabled,
        downloadDisabled: s.downloadDisabled,
        translateDisabled: s.translateDisabled,
        onCheck: () => handleUpdateNovel(row),
        onDownload: () => handleDownloadSingle(row),
        onTranslate: () => handleTranslateNovel(row),
      });
    },
  },
];


watch(activeJobs, (current, prev) => {
  const prevIds = new Set(prev.map((j) => `${j.novelId}:${j.operation}`));
  const currIds = new Set(current.map((j) => `${j.novelId}:${j.operation}`));
  let finished = false;
  for (const key of prevIds) {
    if (!currIds.has(key)) {
      finished = true;
      const [novelId, operation] = key.split(":");
      const title = titleCache.get(novelId);
      if (operation === "check" && title) {
        const completedJob = prev.find((j) => j.novelId === novelId && j.operation === "check");
        const newChapters = completedJob?.newChapters ?? 0;
        if (completedJob?.status === "failed") message.error(`${title}: Error al verificar`);
        else if (newChapters > 0) message.success(`${title}: ${newChapters} capítulos nuevos`);
      }
    }
  }
  // One page reload refreshes counters/check fields for every finished
  // job at once, instead of one GET per novel.
  if (finished) void loadNovels();
});

let loadGeneration = 0;

async function loadNovels() {
  const generation = ++loadGeneration;
  loading.value = true;
  error.value = null;
  try {
    const resp = await api.novels.listOperations({
      page: pagination.page,
      perPage: pagination.pageSize,
      q: searchQuery.value.trim() || undefined,
      filter: filter.value,
      host: hostFilter.value ?? undefined,
      sort: sortState.value?.key,
      order: sortState.value?.order ?? undefined,
    });
    // Una recarga posterior (p. ej. tras eliminar) toma el relevo: esta se
    // retira sin tocar estado compartido.
    if (generation !== loadGeneration) return;
    novels.value = resp.items;
    total.value = resp.total;
    pagination.itemCount = resp.total;
    serverCounts.value = resp.counts;
    serverHosts.value = resp.hosts;
    filteredIds.value = resp.ids;
    eligibleIds.value = resp.eligible;
    for (const n of resp.items) titleCache.set(n.id, n.sourceTitle);
  } catch (err) {
    if (generation !== loadGeneration) return;
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    if (generation === loadGeneration) loading.value = false;
  }
}

function handleSorter(sorter: { columnKey?: string | number; order?: string | false } | null) {
  if (!sorter?.columnKey || !sorter.order) {
    sortState.value = null;
  } else {
    sortState.value = {
      key: sorter.columnKey === "translationStatus" ? "pending" : "title",
      order: sorter.order === "descend" ? "desc" : "asc",
    };
  }
  pagination.page = 1;
  void loadNovels();
}

async function handleCheckSelected() {
  const ids = selectedActualizableIds.value;
  if (ids.length === 0) {
    message.info("Selecciona al menos una novela actualizable sin trabajos activos.");
    return;
  }
  checkingSelected.value = true;
  try {
    const result = await api.novels.batchCheck(ids);
    emitJobChanged();
    message.info(`${result.jobs.length} novelas en verificación`);
  } catch (err) {
    message.error(err instanceof Error ? err.message : String(err));
  } finally {
    checkingSelected.value = false;
  }
}

async function handleUpdateNovel(novel: Novel) {
  updateResults.value.delete(novel.id);
  try {
    const result = await api.novels.batchCheck([novel.id]);
    emitJobChanged();
    if (result.jobs.length > 0) message.info(`${novel.sourceTitle}: Verificando...`);
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    updateResults.value.set(novel.id, { added: 0, error: msg });
    message.error(`${novel.sourceTitle}: ${msg}`);
  }
}

async function handleDownloadSingle(novel: Novel) {
  if (!hasNewChapters(novel)) {
    message.warning("Primero verifica novedades.");
    return;
  }
  try {
    const result = await api.novels.updateFromUrl(novel.id, {});
    if (result.downloadJobId) {
      emitJobChanged();
      message.info(`${novel.sourceTitle}: Descargando ${result.pendingChapters ?? ""} capítulos`);
    }
  } catch (err) {
    message.error(`${novel.sourceTitle}: ${err instanceof Error ? err.message : String(err)}`);
  }
}

async function handleDownloadSelected() {
  const ids = selectedWithUpdatesIds.value;
  if (ids.length === 0) {
    message.info("Selecciona novelas con novedades detectadas (verifica primero).");
    return;
  }
  bulkDownloading.value = true;
  let enqueued = 0;
  let errors = 0;
  for (const novelId of ids) {
    try {
      const result = await api.novels.updateFromUrl(novelId, {});
      if (result.downloadJobId) enqueued++;
    } catch {
      errors++;
    }
  }
  bulkDownloading.value = false;
  emitJobChanged();
  message.success(`${enqueued} novelas en descarga${errors > 0 ? ` · ${errors} errores` : ""}`);
}

async function handleTranslateNovel(novel: Novel) {
  if (novel.chapterCount === 0) {
    message.warning("Esta novela no tiene capítulos.");
    return;
  }
  if (!hasPendingTranslation(novel)) {
    message.info("No hay capítulos pendientes por traducir.");
    return;
  }
  if (isSameLanguage(novel)) {
    message.info("Origen y destino son el mismo idioma, no requiere traducción.");
    return;
  }
  try {
    await api.novels.batchTranslate([{ novelId: novel.id }]);
    emitJobChanged();
    message.success(`${novel.sourceTitle}: Traducción iniciada`);
  } catch (err) {
    message.error(`${novel.sourceTitle}: ${err instanceof Error ? err.message : String(err)}`);
  }
}

async function handleTranslateSelected() {
  const ids = selectedTranslatableIds.value;
  if (ids.length === 0) {
    message.info("Selecciona novelas con capítulos pendientes.");
    return;
  }
  translatingSelected.value = true;
  try {
    const selections = ids.map((novelId) => ({ novelId }));
    const result = await api.novels.batchTranslate(selections);
    emitJobChanged();
    const failed = result.jobs.filter((j: { jobId: string }) => !j.jobId).length;
    message.success(`${result.jobs.length} novelas en traducción${failed ? ` · ${failed} con cola llena` : ""}`);
  } catch (err) {
    message.error(err instanceof Error ? err.message : String(err));
  } finally {
    translatingSelected.value = false;
  }
}

async function handleDeleteSelected() {
  const ids = selectedRowKeys.value.slice();
  if (ids.length === 0) return;

  const titlesById = new Map(titleCache);
  pendingDeleteIds.value = ids;
  pendingDeleteTitles.value = titlesById;

  const DeleteDialogBody = defineComponent({
    setup() {
      return () =>
        h("div", { style: "display: flex; flex-direction: column; gap: 12px;" }, [
          h(
            "p",
            { style: "margin: 0; line-height: 1.4;" },
            "Esta operación no se puede deshacer. Se eliminarán también todos sus capítulos, trabajos, EPUBs, glosario y progreso de lectura asociados.",
          ),
          h(
            "p",
            { style: "margin: 0; font-size: 12px; opacity: 0.85;" },
            "Quita del listado cualquier novela que no quieras incluir:",
          ),
          h(
            NSpace,
            { size: [6, 6], wrap: true, style: "max-height: 220px; overflow-y: auto; padding: 2px;" },
            pendingDeleteIds.value.length === 0
              ? [h("span", { style: "font-size: 12px; opacity: 0.7;" }, "Sin novelas seleccionadas")]
              : pendingDeleteIds.value.map((id) =>
                  h(
                    NTag,
                    {
                      key: id,
                      size: "small",
                      type: "error",
                      ghost: true,
                      closable: true,
                      onClose: () => {
                        pendingDeleteIds.value = pendingDeleteIds.value.filter((x) => x !== id);
                      },
                    },
                    { default: () => pendingDeleteTitles.value.get(id) ?? id },
                  ),
                ),
          ),
        ]);
    },
  });

  dialog.warning({
    title: () =>
      `Eliminar ${pendingDeleteIds.value.length === 1 ? "1 novela" : `${pendingDeleteIds.value.length} novelas`}`,
    content: () => h(DeleteDialogBody),
    positiveText: "Eliminar",
    negativeText: "Cancelar",
    onPositiveClick: async () => {
      const idsToDelete = pendingDeleteIds.value.slice();
      if (idsToDelete.length === 0) return;
      deletingSelected.value = true;
      const deleted: string[] = [];
      const failed: { id: string; error: string }[] = [];
      try {
        for (const id of idsToDelete) {
          try {
            await api.novels.remove(id);
            deleted.push(id);
          } catch (err) {
            failed.push({ id, error: err instanceof Error ? err.message : String(err) });
            break;
          }
        }
        if (deleted.length > 0) {
          selectedRowKeys.value = selectedRowKeys.value.filter((k) => !deleted.includes(k));
          await loadNovels();
        }
        if (failed.length === 0) {
          message.success(`${deleted.length === 1 ? "Novela eliminada" : `${deleted.length} novelas eliminadas`}.`);
        } else {
          const first = failed[0];
          const title = pendingDeleteTitles.value.get(first.id) ?? first.id;
          message.error(`No se pudo eliminar "${title}": ${first.error}. ${deleted.length} eliminadas antes del fallo.`);
        }
      } finally {
        pendingDeleteIds.value = [];
        deletingSelected.value = false;
      }
    },
    onClose: () => {
      pendingDeleteIds.value = [];
    },
  });
}

onMounted(loadNovels);
</script>

<style scoped>
.page-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem clamp(1rem, 3vw, 2rem);
  flex-wrap: wrap;
}

.page-context {
  flex: 0 1 auto;
  min-width: 7rem;
  padding-top: 0.6rem;
}

.page-title {
  margin: 0;
  font-size: 1.75rem;
  font-weight: 700;
  letter-spacing: -0.02em;
}

.ops-subtitle {
  margin: 0.125rem 0 0;
}

.page-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 0.5rem;
  flex: 1 1 auto;
  min-width: 0;
  flex-wrap: wrap;
}

.search-input {
  width: clamp(12rem, 22vw, 17rem);
}

.ops-filters {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  flex-wrap: wrap;
}

.ops-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.ops-chip {
  min-height: 36px;
}

/* Botón dividido «Actualizables | ▾»: pill en los extremos, plano en la unión */
.ops-split {
  display: inline-flex;
}

.ops-split-main {
  border-radius: 999px 0 0 999px;
}

.ops-split-arrow {
  border-radius: 0 999px 999px 0;
}

.ops-filter-helpers {
  display: flex;
  gap: 0.25rem;
  flex-wrap: wrap;
}

/* Solo una de las dos listas está montada (v-if por viewport); estos son los
   estilos de la lista de cards. */
.ops-cards {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.ops-cards-pagination {
  display: flex;
  justify-content: center;
  padding-top: 0.25rem;
}

.empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 1rem;
  padding: 2rem 1rem;
}

.empty-state-title {
  margin: 0 0 0.25rem;
  font-size: 1.125rem;
}

.empty-state-body {
  margin: 0;
  max-width: 52ch;
}

.empty-state-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 0.75rem;
}

:deep(.ops-novel-link) {
  font-weight: 600;
  font-size: 13px;
  color: inherit;
  min-width: 0;
}

:deep(.ops-novel-link:hover) {
  color: var(--accent-link-hover);
  text-decoration: underline;
  text-underline-offset: 3px;
}

:deep(.n-data-table-td) {
  padding-top: 6px !important;
  padding-bottom: 6px !important;
}

:deep(.n-data-table-th) {
  padding-top: 8px !important;
  padding-bottom: 8px !important;
}

@media (max-width: 820px) {
  .page-header {
    display: block;
  }

  .page-context {
    padding-top: 0;
    margin-bottom: 0.75rem;
  }

  .page-actions {
    justify-content: flex-start;
  }

  .search-input {
    flex: 1 1 100%;
    width: 100%;
  }

  .page-title {
    font-size: 1.5rem;
  }
}

@media (prefers-reduced-motion: reduce) {
  .ops-chip,
  .search-input {
    transition: none;
  }
}
</style>
