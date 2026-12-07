import { computed, onScopeDispose, ref, unref, watch, type Ref } from "vue";
import type { TranslationJob } from "@/domain";
import { useAppServices } from "@/app/services";
import { emitJobChanged, onJobChanged } from "@/utils/job-events";
import { createPoller } from "@/utils/poller";

type DrawerJobs = {
  jobs: TranslationJob[];
  attention: TranslationJob[];
  hasActive: boolean;
};

export function useActiveJobs(
  options: { enabled?: boolean | Ref<boolean> } = {},
) {
  const { api } = useAppServices();
  const jobs = ref<TranslationJob[]>([]);
  // Failed jobs stay listed until deleted; the drawer renders them as a
  // failure signal linking to the novel/comic detail. `jobs` keeps the
  // pending/running-only semantics the shell badge relies on.
  const attention = ref<TranslationJob[]>([]);
  const isEnabled = computed(() => unref(options.enabled) ?? true);

  const poller = createPoller<DrawerJobs>({
    fetcher: () => api.jobs.listDrawer(),
    shouldPoll: (latest) =>
      (latest?.jobs ?? []).some(
        (job) => job.status === "pending" || job.status === "running",
      ),
    enabled: isEnabled,
  });

  watch(
    poller.data,
    (latest) => {
      const nextJobs = latest?.jobs ?? [];
      const nextAttention = latest?.attention ?? [];
      // Los jobs se sondean cada 2s; si nada cambió, conservar la
      // identidad del array evita re-renderizar a todos los consumidores.
      if (
        JSON.stringify(jobs.value) === JSON.stringify(nextJobs) &&
        JSON.stringify(attention.value) === JSON.stringify(nextAttention)
      )
        return;
      jobs.value = nextJobs;
      attention.value = nextAttention;
    },
    { immediate: true },
  );

  const unsubscribeJobChanged = onJobChanged(() => {
    void poller.refresh();
  });
  onScopeDispose(unsubscribeJobChanged);

  async function cancelJob(jobId: string) {
    const updated = await api.jobs.update(jobId, { status: "cancelled" });
    jobs.value = jobs.value.filter((item) => item.id !== jobId);
    emitJobChanged();
    return updated;
  }

  return {
    jobs,
    attention,
    loading: poller.loading,
    activeCount: computed(() => jobs.value.length),
    listActiveJobs: () => poller.refresh().then(() => jobs.value),
    cancelJob,
  };
}
