import { ref } from "vue";
import { useAppServices } from "@/app/services";
import type { ComicMangaBlock, ComicMangaPageDetail, ComicPage } from "@/domain";

export function useComicMangaPages(comicId: string, chapterId: string) {
  const { api } = useAppServices();
  const pages = ref<ComicPage[]>([]);
  const loading = ref(false);
  const error = ref<string | null>(null);

  async function load() {
    loading.value = true;
    error.value = null;
    try {
      const chapter = await api.comics.chapter(comicId, chapterId);
      pages.value = chapter.pages ?? [];
    } catch (err) {
      error.value = err instanceof Error ? err.message : String(err);
    } finally {
      loading.value = false;
    }
  }

  async function getDetail(pageId: string): Promise<ComicMangaPageDetail> {
    return api.comics.manga.get(comicId, chapterId, pageId);
  }

  async function saveTranslation(pageId: string, blocks: ComicMangaBlock[]): Promise<ComicMangaPageDetail> {
    return api.comics.manga.updateTranslation(comicId, chapterId, pageId, blocks);
  }

  return { pages, loading, error, load, getDetail, saveTranslation };
}
