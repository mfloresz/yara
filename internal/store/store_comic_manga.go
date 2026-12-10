package store

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/jpeg"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"golang.org/x/image/draw"
)

func (s *Store) ensureMangaSettingsCollection(users *core.Collection) (*core.Collection, error) {
	existing, err := s.App.FindCollectionByNameOrId(MangaSettingsCollection)
	if err == nil {
		for _, f := range []core.Field{
			&core.TextField{Name: "server_url", Max: 500},
			&core.TextField{Name: "token_encrypted"},
			&core.BoolField{Name: "token_configured"},
			&core.DateField{Name: "token_updated_at"},
			&core.TextField{Name: "ocr_lang", Max: 16},
			&core.NumberField{Name: "hd_limit"},
			&core.TextField{Name: "img_fmt", Max: 16},
			&core.TextField{Name: "font_family", Max: 200},
			&core.NumberField{Name: "font_size_max"},
			&core.NumberField{Name: "font_size_min"},
			&core.TextField{Name: "font_color", Max: 16},
			&core.TextField{Name: "outline_color", Max: 16},
			&core.BoolField{Name: "outline"},
		} {
			if err := s.ensureField(existing, f); err != nil {
				return nil, err
			}
		}
		return existing, nil
	}
	c := core.NewBaseCollection(MangaSettingsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "server_url", Max: 500})
	c.Fields.Add(&core.TextField{Name: "token_encrypted"})
	c.Fields.Add(&core.BoolField{Name: "token_configured"})
	c.Fields.Add(&core.DateField{Name: "token_updated_at"})
	c.Fields.Add(&core.TextField{Name: "ocr_lang", Max: 16})
	c.Fields.Add(&core.NumberField{Name: "hd_limit"})
	c.Fields.Add(&core.TextField{Name: "img_fmt", Max: 16})
	c.Fields.Add(&core.TextField{Name: "font_family", Max: 200})
	c.Fields.Add(&core.NumberField{Name: "font_size_max"})
	c.Fields.Add(&core.NumberField{Name: "font_size_min"})
	c.Fields.Add(&core.TextField{Name: "font_color", Max: 16})
	c.Fields.Add(&core.TextField{Name: "outline_color", Max: 16})
	c.Fields.Add(&core.BoolField{Name: "outline"})
	c.AddIndex("idx_manga_settings_owner_unique", true, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) GetMangaSettings(userID string) (MangaVisualSettings, error) {
	def := DefaultMangaVisualSettings()
	rec, err := s.App.FindFirstRecordByFilter(MangaSettingsCollection, "owner = {:owner}", dbx.Params{"owner": userID})
	if err != nil {
		return def, nil
	}
	out := def
	if v := strings.TrimSpace(rec.GetString("server_url")); v != "" {
		out.ServerURL = v
	}
	out.TokenConfigured = rec.GetBool("token_configured")
	out.TokenUpdatedAt = rec.GetString("token_updated_at")
	if v := strings.TrimSpace(rec.GetString("ocr_lang")); v != "" {
		out.OcrLang = NormalizeOcrLang(v)
	}
	if rec.GetFloat("hd_limit") > 0 {
		out.HdLimit = int(rec.GetFloat("hd_limit"))
	}
	if v := strings.TrimSpace(rec.GetString("img_fmt")); v != "" {
		out.ImgFmt = NormalizeImgFmt(v)
	}
	out.FontFamily = rec.GetString("font_family")
	if rec.GetFloat("font_size_max") > 0 {
		out.FontSizeMax = int(rec.GetFloat("font_size_max"))
	}
	if rec.GetFloat("font_size_min") > 0 {
		out.FontSizeMin = int(rec.GetFloat("font_size_min"))
	}
	if v := strings.TrimSpace(rec.GetString("font_color")); v != "" {
		out.FontColor = v
	}
	if v := strings.TrimSpace(rec.GetString("outline_color")); v != "" {
		out.OutlineColor = v
	}
	outline := rec.GetBool("outline")
	// A stored false is indistinguishable from unset on a fresh row; the
	// default (true) only applies when no row exists, handled above.
	out.Outline = &outline
	return out, nil
}

func (s *Store) UpdateMangaSettings(userID string, patch MangaVisualSettings) (MangaVisualSettings, error) {
	collection, err := s.App.FindCollectionByNameOrId(MangaSettingsCollection)
	if err != nil {
		return MangaVisualSettings{}, err
	}
	rec, err := s.App.FindFirstRecordByFilter(MangaSettingsCollection, "owner = {:owner}", dbx.Params{"owner": userID})
	if err != nil {
		rec = core.NewRecord(collection)
		rec.Set("owner", userID)
	}
	rec.Set("server_url", NormalizeMangaServerURL(patch.ServerURL))
	if strings.TrimSpace(patch.OcrLang) != "" {
		rec.Set("ocr_lang", NormalizeOcrLang(patch.OcrLang))
	}
	if patch.HdLimit > 0 {
		rec.Set("hd_limit", patch.HdLimit)
	}
	if strings.TrimSpace(patch.ImgFmt) != "" {
		rec.Set("img_fmt", NormalizeImgFmt(patch.ImgFmt))
	}
	rec.Set("font_family", patch.FontFamily)
	if patch.FontSizeMax > 0 {
		rec.Set("font_size_max", patch.FontSizeMax)
	}
	if patch.FontSizeMin > 0 {
		rec.Set("font_size_min", patch.FontSizeMin)
	}
	if strings.TrimSpace(patch.FontColor) != "" {
		rec.Set("font_color", patch.FontColor)
	}
	if strings.TrimSpace(patch.OutlineColor) != "" {
		rec.Set("outline_color", patch.OutlineColor)
	}
	if patch.Outline != nil {
		rec.Set("outline", *patch.Outline)
	}
	if err := s.App.Save(rec); err != nil {
		return MangaVisualSettings{}, err
	}
	return s.GetMangaSettings(userID)
}

func (s *Store) SetMangaToken(userID, token string) error {
	collection, err := s.App.FindCollectionByNameOrId(MangaSettingsCollection)
	if err != nil {
		return err
	}
	rec, err := s.App.FindFirstRecordByFilter(MangaSettingsCollection, "owner = {:owner}", dbx.Params{"owner": userID})
	if err != nil {
		rec = core.NewRecord(collection)
		rec.Set("owner", userID)
	}
	enc, err := s.Encryptor.Encrypt(strings.TrimSpace(token))
	if err != nil {
		return err
	}
	rec.Set("token_encrypted", enc)
	rec.Set("token_configured", true)
	rec.Set("token_updated_at", time.Now().UTC().Format(time.RFC3339))
	if err := s.App.Save(rec); err != nil {
		return err
	}
	return nil
}

func (s *Store) DeleteMangaToken(userID string) error {
	rec, err := s.App.FindFirstRecordByFilter(MangaSettingsCollection, "owner = {:owner}", dbx.Params{"owner": userID})
	if err != nil {
		return ErrNotFound
	}
	rec.Set("token_encrypted", "")
	rec.Set("token_configured", false)
	return s.App.Save(rec)
}

func (s *Store) GetMangaTokenPlaintext(userID string) (string, error) {
	rec, err := s.App.FindFirstRecordByFilter(MangaSettingsCollection, "owner = {:owner}", dbx.Params{"owner": userID})
	if err != nil {
		return "", nil
	}
	enc := strings.TrimSpace(rec.GetString("token_encrypted"))
	if enc == "" {
		return "", nil
	}
	return s.Encryptor.Decrypt(enc)
}

func mangaPageFileName(pageID, kind, mimeType string) string {
	ext := pageImageExtension(mimeType)
	if ext == ".jpe" {
		ext = ".jpg"
	}
	return "manga-" + pageID + "-" + kind + ext
}

func mangaImageMime(b64 string) string {
	raw := b64
	if i := strings.Index(raw, ","); i >= 0 {
		raw = raw[i+1:]
	}
	raw = strings.TrimSpace(raw)
	if len(raw) > 24 {
		raw = raw[:24]
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) < 4 {
		return "image/jpeg"
	}
	if len(b) >= 8 && b[0] == 0x89 && b[1] == 'P' && b[2] == 'N' && b[3] == 'G' {
		return "image/png"
	}
	if len(b) >= 4 && b[0] == 'R' && b[1] == 'I' && b[2] == 'F' && b[3] == 'F' {
		return "image/webp"
	}
	return "image/jpeg"
}

func decodeMangaB64(b64 string) ([]byte, error) {
	raw := strings.TrimSpace(b64)
	if i := strings.Index(raw, ","); i >= 0 {
		raw = raw[i+1:]
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
}

// SaveMangaPageResult persists blocks + cleaned + translated variants for a
// page and marks it done.
func (s *Store) SaveMangaPageResult(pageID, blocksJSON, cleanedB64, finalB64 string) error {
	rec, err := s.App.FindRecordById(ComicPagesCollection, pageID)
	if err != nil {
		return ErrNotFound
	}
	var blocks []map[string]any
	_ = json.Unmarshal([]byte(blocksJSON), &blocks)
	rec.Set("blocks_json", blocksJSON)
	rec.Set("block_count", len(blocks))
	if strings.TrimSpace(cleanedB64) != "" {
		blob, err := decodeMangaB64(cleanedB64)
		if err != nil {
			return err
		}
		f, err := filesystem.NewFileFromBytes(blob, mangaPageFileName(pageID, "cleaned", mangaImageMime(cleanedB64)))
		if err != nil {
			return err
		}
		rec.Set("cleaned_image", []*filesystem.File{f})
	}
	if strings.TrimSpace(finalB64) != "" {
		blob, err := decodeMangaB64(finalB64)
		if err != nil {
			return err
		}
		f, err := filesystem.NewFileFromBytes(blob, mangaPageFileName(pageID, "translated", mangaImageMime(finalB64)))
		if err != nil {
			return err
		}
		rec.Set("translated_image", []*filesystem.File{f})
	}
	rec.Set("manga_status", ComicPageStatusDone)
	rec.Set("manga_error", "")
	rec.Set("translated_at", time.Now().Format(time.RFC3339))
	if err := s.App.Save(rec); err != nil {
		return err
	}
	return nil
}

func (s *Store) SaveMangaPageBlocks(pageID, blocksJSON string) error {
	rec, err := s.App.FindRecordById(ComicPagesCollection, pageID)
	if err != nil {
		return ErrNotFound
	}
	var blocks []map[string]any
	_ = json.Unmarshal([]byte(blocksJSON), &blocks)
	rec.Set("blocks_json", blocksJSON)
	rec.Set("block_count", len(blocks))
	if err := s.App.Save(rec); err != nil {
		return err
	}
	return nil
}

func (s *Store) SetMangaPageStatus(pageID, status, errMsg string) error {
	rec, err := s.App.FindRecordById(ComicPagesCollection, pageID)
	if err != nil {
		return ErrNotFound
	}
	rec.Set("manga_status", status)
	rec.Set("manga_error", errMsg)
	return s.App.Save(rec)
}

// SaveMangaPageTranslatedImage stores a re-rendered page and marks it done.
func (s *Store) SaveMangaPageTranslatedImage(pageID string, blob []byte, mimeType string) error {
	rec, err := s.App.FindRecordById(ComicPagesCollection, pageID)
	if err != nil {
		return ErrNotFound
	}
	f, err := filesystem.NewFileFromBytes(blob, mangaPageFileName(pageID, "translated", mimeType))
	if err != nil {
		return err
	}
	rec.Set("translated_image", []*filesystem.File{f})
	rec.Set("manga_status", ComicPageStatusDone)
	rec.Set("manga_error", "")
	if err := s.App.Save(rec); err != nil {
		return err
	}
	return nil
}

// DeriveComicChapterMangaStatus derives a chapter's status from its
// non-excluded pages: all done → translated, some done → partial, any
// failed → failed, else pending. Excluded pages (covers, credits, ads)
// never block translation; a chapter with every page excluded stays
// `done` (downloaded, nothing to translate).
func (s *Store) DeriveComicChapterMangaStatus(chapterID string) string {
	records, err := s.App.FindRecordsByFilter(ComicPagesCollection, "chapter = {:chapter}", "", 5000, 0, dbx.Params{"chapter": chapterID})
	if err != nil || len(records) == 0 {
		return ComicChapterPending
	}
	done, failed, counted := 0, 0, 0
	for _, r := range records {
		if r.GetBool("excluded") {
			continue
		}
		counted++
		switch r.GetString("manga_status") {
		case ComicPageStatusDone:
			done++
		case ComicPageStatusFailed:
			failed++
		}
	}
	if counted == 0 {
		return ComicChapterDone
	}
	switch {
	case done == counted:
		return ComicChapterTranslated
	case done > 0:
		return ComicChapterPartial
	case failed > 0:
		return ComicChapterFailed
	default:
		// Pages exist but nothing was attempted yet: the chapter is
		// downloaded, not pending.
		return ComicChapterDone
	}
}

// SetComicPageExcluded toggles a page's persistent exclusion from visual
// translation (covers, credits, ads). Excluded pages keep any existing
// translated variant; they simply stop entering manga-translate jobs.
func (s *Store) SetComicPageExcluded(pageID string, excluded bool) error {
	rec, err := s.App.FindRecordById(ComicPagesCollection, pageID)
	if err != nil {
		return ErrNotFound
	}
	rec.Set("excluded", excluded)
	return s.App.Save(rec)
}

func (s *Store) UpdateComicChapterMangaStatus(chapterID string) error {
	rec, err := s.App.FindRecordById(ComicChaptersCollection, chapterID)
	if err != nil {
		return ErrNotFound
	}
	status := s.DeriveComicChapterMangaStatus(chapterID)
	rec.Set("status", status)
	if status == ComicChapterTranslated || status == ComicChapterPartial {
		rec.Set("error_message", "")
	}
	if err := s.App.Save(rec); err != nil {
		return err
	}
	return s.RecalculateComicStats(rec.GetString("comic"))
}

// ListMangaEligibleComicChapterSummariesAccessible returns chapters that can
// enter a manga-translate job: not excluded, not processing, with pages.
func (s *Store) ListMangaEligibleComicChapterSummariesAccessible(userID, comicID string) ([]ComicChapterSummary, error) {
	if _, err := s.GetComicAccessible(userID, comicID); err != nil {
		return nil, err
	}
	records, err := s.App.FindRecordsByFilter(ComicChaptersCollection,
		"comic = {:comic} && excluded = false && status != 'processing'",
		"position,chapter_order", 5000, 0, dbx.Params{"comic": comicID})
	if err != nil {
		return nil, err
	}
	out := make([]ComicChapterSummary, 0, len(records))
	for _, record := range records {
		if asInt(record.GetFloat("page_count"), 0) <= 0 {
			continue
		}
		out = append(out, comicChapterSummaryFromRecord(record))
	}
	return out, nil
}

// ponytail: in-memory thumbnail cache with clear-all eviction at 1024
// entries (~40MB worst case). Upgrade path: disk-backed thumbs generated at
// save time (like cover thumbnails) if editor opens get slow on huge comics.
var comicThumbCache = struct {
	sync.Mutex
	m map[string][]byte
}{m: map[string][]byte{}}

// Comic page thumbnails are width-driven: comic pages are tall and narrow,
// so scaling by height (the cover recipe) leaves them only ~90px wide and
// blurry. Target 256px wide (never upscale), height cropped at 384px from
// the top — the filmstrip only needs an identifiable slice of the page.
const (
	comicThumbWidth   = 256
	comicThumbMaxH    = 384
	comicThumbQuality = 80
)

func generateComicPageThumbnailBlob(src []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	newW := srcW
	if newW > comicThumbWidth {
		newW = comicThumbWidth
	}
	newH := srcH * newW / srcW
	if newH < 1 {
		newH = 1
	}
	outH := newH
	if outH > comicThumbMaxH {
		outH = comicThumbMaxH
	}
	// Opaque white background first (same reason as cover thumbnails:
	// transparency in the source must not produce corrupt thumbs).
	rgba := image.NewRGBA(image.Rect(0, 0, newW, outH))
	stddraw.Draw(rgba, rgba.Bounds(), &image.Uniform{C: color.White}, image.Point{}, stddraw.Src)
	scaled := image.NewRGBA(image.Rect(0, 0, newW, newH))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, b, draw.Over, nil)
	// Draw clips to the destination bounds, which crops the excess height.
	stddraw.Draw(rgba, rgba.Bounds(), scaled, image.Point{}, stddraw.Over)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: comicThumbQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ReadComicPageThumbnail returns a server-resized JPEG thumbnail (256px
// wide, height cropped) for the original ("original") or translated
// ("translated") variant of a page. PocketBase's built-in thumbs don't
// apply: page files are Protected and only served through /api/v1.
func (s *Store) ReadComicPageThumbnail(userID, comicID, chapterID, pageID, variant string) ([]byte, error) {
	if _, err := s.GetComicAccessible(userID, comicID); err != nil {
		return nil, err
	}
	rec, err := s.App.FindRecordById(ComicPagesCollection, pageID)
	if err != nil || rec.GetString("chapter") != chapterID || rec.GetString("comic") != comicID {
		return nil, ErrNotFound
	}
	field := "image"
	if variant == "translated" {
		field = "translated_image"
	}
	fileName := firstString(rec.GetStringSlice(field))
	if fileName == "" {
		return nil, ErrNotFound
	}
	cacheKey := pageID + "|" + variant + "|" + fileName + "|" + rec.GetString("updated")
	comicThumbCache.Lock()
	if hit, ok := comicThumbCache.m[cacheKey]; ok {
		comicThumbCache.Unlock()
		return hit, nil
	}
	comicThumbCache.Unlock()

	blob, _, err := s.readComicPageField(rec, field)
	if err != nil {
		return nil, err
	}
	thumb, err := generateComicPageThumbnailBlob(blob)
	if err != nil {
		return nil, err
	}
	comicThumbCache.Lock()
	if len(comicThumbCache.m) >= 1024 {
		comicThumbCache.m = map[string][]byte{}
	}
	comicThumbCache.m[cacheKey] = thumb
	comicThumbCache.Unlock()
	return thumb, nil
}

// ReconcileMangaChaptersForJob derives chapter statuses from pages for every
// chapter a manga job left in `processing` (cancel, queue-full, crash).
func (s *Store) ReconcileMangaChaptersForJob(jobID string) error {
	job, err := s.GetJob(jobID)
	if err != nil {
		return err
	}
	var ids []string
	if trimmed := strings.TrimSpace(job.ChapterIDs); trimmed != "" && trimmed != "[]" {
		if err := json.Unmarshal([]byte(trimmed), &ids); err != nil {
			return err
		}
	}
	for _, id := range ids {
		rec, err := s.App.FindRecordById(ComicChaptersCollection, id)
		if err != nil {
			continue
		}
		if rec.GetString("status") != ComicChapterProcessing {
			continue
		}
		derived := s.DeriveComicChapterMangaStatus(id)
		if derived == ComicChapterPending {
			rec.Set("status", ComicChapterPending)
			rec.Set("error_message", "")
			_ = s.App.Save(rec)
			continue
		}
		rec.Set("status", derived)
		rec.Set("error_message", "")
		_ = s.App.Save(rec)
	}
	return s.RecalculateComicStats(job.ComicID)
}
