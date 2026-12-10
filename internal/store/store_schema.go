package store

import (
	"encoding/json"
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/dbutils"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"translator-server/internal/ai"
)

func addSystemDateFields(c *core.Collection) {
	if c.Fields.GetByName("created") == nil {
		c.Fields.Add(&core.AutodateField{Name: "created", OnCreate: true})
	}
	if c.Fields.GetByName("updated") == nil {
		c.Fields.Add(&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true})
	}
}

func (s *Store) migrateSystemDateFields(c *core.Collection) (*core.Collection, error) {
	if c.Fields.GetByName("created") != nil && c.Fields.GetByName("updated") != nil {
		return c, nil
	}
	addSystemDateFields(c)
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func enableNovelCascadeDelete(c *core.Collection) (bool, error) {
	rel, ok := c.Fields.GetByName("novel").(*core.RelationField)
	if !ok || rel == nil || rel.CascadeDelete {
		return false, nil
	}
	rel.CascadeDelete = true
	c.Fields.Add(rel)
	return true, nil
}

func enableComicCascadeDelete(c *core.Collection) (bool, error) {
	rel, ok := c.Fields.GetByName("comic").(*core.RelationField)
	if !ok || rel == nil || rel.CascadeDelete {
		return false, nil
	}
	rel.CascadeDelete = true
	c.Fields.Add(rel)
	return true, nil
}

func (s *Store) ensureField(collection *core.Collection, field core.Field) error {
	if existing := collection.Fields.GetByName(field.GetName()); existing != nil {
		return nil
	}
	collection.Fields.Add(field)
	return s.App.Save(collection)
}

func (s *Store) migrateChapterCascadeDelete(c *core.Collection) error {
	changed, err := enableNovelCascadeDelete(c)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return s.App.Save(c)
}

func (s *Store) migrateJobCascadeDelete(c *core.Collection) error {
	changedNovel, err := enableNovelCascadeDelete(c)
	if err != nil {
		return err
	}
	changedComic, err := enableComicCascadeDelete(c)
	if err != nil {
		return err
	}
	if !changedNovel && !changedComic {
		return nil
	}
	return s.App.Save(c)
}

// migrateComicChapterCascadeDelete mirrors migrateChapterCascadeDelete for the
// comics tree.
func (s *Store) migrateComicChapterCascadeDelete(c *core.Collection) error {
	changed, err := enableComicCascadeDelete(c)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return s.App.Save(c)
}

// migrateComicPagesCascadeDelete enables cascade delete on the "comic" and
// "chapter" relation fields of the comic_pages collection, so that when a
// comic or chapter is removed its pages are cleaned up automatically.
func (s *Store) migrateComicPagesCascadeDelete(c *core.Collection) error {
	changed := false

	if rel, ok := c.Fields.GetByName("comic").(*core.RelationField); ok && rel != nil && !rel.CascadeDelete {
		rel.CascadeDelete = true
		c.Fields.Add(rel)
		changed = true
	}
	if rel, ok := c.Fields.GetByName("chapter").(*core.RelationField); ok && rel != nil && !rel.CascadeDelete {
		rel.CascadeDelete = true
		c.Fields.Add(rel)
		changed = true
	}
	if !changed {
		return nil
	}
	return s.App.Save(c)
}

// migrateComicReadingProgressCascadeDelete enables cascade delete on the
// "comic" relation field of the comic_reading_progress collection, so that
// when a comic is removed its reading-progress rows are cleaned up.
func (s *Store) migrateComicReadingProgressCascadeDelete(c *core.Collection) error {
	changed, err := enableComicCascadeDelete(c)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return s.App.Save(c)
}

func (s *Store) migrateEpubCascadeDelete(c *core.Collection) error {
	changed, err := enableNovelCascadeDelete(c)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return s.App.Save(c)
}

func (s *Store) ensureUsersCollection() (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(UsersCollection); err == nil {
		return s.migrateUsersCollection(existing)
	}
	c := core.NewAuthCollection(UsersCollection)
	c.ListRule = types.Pointer("@request.auth.id != '' && @request.auth.id = id")
	c.ViewRule = types.Pointer("@request.auth.id != '' && @request.auth.id = id")
	c.UpdateRule = types.Pointer("@request.auth.id != '' && @request.auth.id = id")
	c.DeleteRule = nil
	c.CreateRule = nil
	c.Fields.Add(&core.TextField{Name: "name", Max: 120})
	c.Fields.Add(&core.SelectField{Name: "theme", Values: []string{"light", "dark", "system"}, MaxSelect: 1})
	// Hidden: only the Go store layer may read/write role and blocked. If they
	// were visible, the users UpdateRule (self-update) would let any
	// authenticated user PATCH their own record via PocketBase's native REST
	// API and set role to admin or blocked to false.
	c.Fields.Add(&core.SelectField{Name: "role", Values: []string{RoleAdmin, RoleUser}, MaxSelect: 1, Hidden: true})
	c.Fields.Add(&core.TextField{Name: "active_provider", Max: 120})
	c.Fields.Add(&core.TextField{Name: "title_provider", Max: 120})
	c.Fields.Add(&core.TextField{Name: "title_model", Max: 200})
	c.Fields.Add(&core.TextField{Name: "agent_provider", Max: 120})
	c.Fields.Add(&core.TextField{Name: "agent_model", Max: 200})
	c.Fields.Add(&core.TextField{Name: "check_model", Max: 200})
	c.Fields.Add(&core.BoolField{Name: "blocked", Hidden: true})
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) migrateUsersCollection(c *core.Collection) (*core.Collection, error) {
	if err := s.ensureField(c, &core.TextField{Name: "name", Max: 120}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.SelectField{Name: "theme", Values: []string{"light", "dark", "system"}, MaxSelect: 1}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.SelectField{Name: "role", Values: []string{RoleAdmin, RoleUser}, MaxSelect: 1, Hidden: true}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.TextField{Name: "active_provider", Max: 120}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.TextField{Name: "title_provider", Max: 120}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.TextField{Name: "title_model", Max: 200}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.TextField{Name: "agent_provider", Max: 120}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.TextField{Name: "agent_model", Max: 200}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.TextField{Name: "check_model", Max: 200}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.BoolField{Name: "blocked", Hidden: true}); err != nil {
		return nil, err
	}
	// ensureField is a no-op for fields that already exist, so installs that
	// gained the role/blocked fields before they were hidden need an explicit
	// flip. See the fresh-create path for why both must stay hidden.
	if roleField := c.Fields.GetByName("role"); roleField != nil && !roleField.GetHidden() {
		roleField.SetHidden(true)
		if err := s.App.Save(c); err != nil {
			return nil, err
		}
	}
	if blockedField := c.Fields.GetByName("blocked"); blockedField != nil && !blockedField.GetHidden() {
		blockedField.SetHidden(true)
		if err := s.App.Save(c); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (s *Store) ensureProvidersCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ProvidersCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(ProvidersCollection)
	c.ListRule = types.Pointer("@request.auth.id != ''")
	c.ViewRule = types.Pointer("@request.auth.id != ''")
	c.CreateRule = nil
	c.UpdateRule = nil
	c.DeleteRule = nil
	c.Fields.Add(&core.TextField{Name: "key", Required: true, Max: 120})
	c.Fields.Add(&core.TextField{Name: "label", Required: true, Max: 120})
	c.Fields.Add(&core.TextField{Name: "base_url", Required: true, Max: 500})
	c.Fields.Add(&core.TextField{Name: "default_model", Required: true, Max: 200})
	c.Fields.Add(&core.TextField{Name: "kind", Required: true, Max: 80})
	c.Fields.Add(&core.TextField{Name: "models_json"})
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	c.Fields.Add(&core.RelationField{Name: "owner", CollectionId: users.Id, MaxSelect: 1})
	c.AddIndex("idx_providers_key_unique", true, "key", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureUserProviderSettingsCollection(users, providers *core.Collection) (*core.Collection, error) {
	existing, err := s.App.FindCollectionByNameOrId(UserProviderSettingsCollection)
	if err == nil {
		if err := s.ensureField(existing, &core.NumberField{Name: "timeout_ms"}); err != nil {
			return nil, err
		}
		if err := s.ensureField(existing, &core.NumberField{Name: "concurrency"}); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(UserProviderSettingsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.RelationField{Name: "provider", Required: true, CollectionId: providers.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "model", Max: 200})
	c.Fields.Add(&core.TextField{Name: "base_url", Max: 500})
	c.Fields.Add(&core.TextField{Name: "api_key_encrypted"})
	c.Fields.Add(&core.BoolField{Name: "api_key_configured"})
	c.Fields.Add(&core.DateField{Name: "api_key_updated_at"})
	c.Fields.Add(&core.NumberField{Name: "timeout_ms"})
	c.Fields.Add(&core.NumberField{Name: "concurrency"})
	c.AddIndex("idx_user_provider_unique", true, "owner,provider", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureUserPromptSettingsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(UserPromptSettingsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(UserPromptSettingsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "key", Required: true, Max: 64})
	c.Fields.Add(&core.TextField{Name: "label", Max: 120})
	c.Fields.Add(&core.TextField{Name: "description"})
	c.Fields.Add(&core.EditorField{Name: "system_prompt"})
	c.Fields.Add(&core.EditorField{Name: "user_prompt"})
	c.Fields.Add(&core.BoolField{Name: "active"})
	c.AddIndex("idx_user_prompt_unique", true, "owner,key", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureUserTranslationSettingsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(UserTranslationCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(UserTranslationCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.BoolField{Name: "auto_segment"})
	c.Fields.Add(&core.NumberField{Name: "threshold_chars"})
	c.Fields.Add(&core.NumberField{Name: "max_chars"})
	c.Fields.Add(&core.NumberField{Name: "min_chars"})
	c.Fields.Add(&core.NumberField{Name: "max_retries"})
	c.Fields.Add(&core.BoolField{Name: "enable_check"})
	c.Fields.Add(&core.BoolField{Name: "include_previous_title_hints"})
	c.Fields.Add(&core.NumberField{Name: "concurrency"})
	c.AddIndex("idx_user_translation_owner_unique", true, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureNovelsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(NovelsCollection); err == nil {
		return s.migrateNovelsCollection(existing)
	}
	c := core.NewBaseCollection(NovelsCollection)
	c.ListRule = types.Pointer("@request.auth.id != '' && (owner = @request.auth.id || is_public = true)")
	c.ViewRule = types.Pointer("@request.auth.id != '' && (owner = @request.auth.id || is_public = true)")
	c.CreateRule = types.Pointer("@request.auth.id != '' && owner = @request.auth.id")
	c.UpdateRule = types.Pointer("@request.auth.id != '' && owner = @request.auth.id")
	c.DeleteRule = types.Pointer("@request.auth.id != '' && owner = @request.auth.id")
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "source_language", Required: true, Max: 32})
	c.Fields.Add(&core.TextField{Name: "target_language", Required: true, Max: 32})
	c.Fields.Add(&core.TextField{Name: "source_title", Required: true, Max: 250})
	c.Fields.Add(&core.TextField{Name: "source_author", Max: 250})
	c.Fields.Add(&core.EditorField{Name: "source_description"})
	c.Fields.Add(&core.TextField{Name: "source_series", Max: 250})
	c.Fields.Add(&core.TextField{Name: "source_number", Max: 64})
	c.Fields.Add(&core.TextField{Name: "target_title", Max: 250})
	c.Fields.Add(&core.TextField{Name: "target_author", Max: 250})
	c.Fields.Add(&core.EditorField{Name: "target_description"})
	c.Fields.Add(&core.TextField{Name: "target_series", Max: 250})
	c.Fields.Add(&core.TextField{Name: "target_number", Max: 64})
	c.Fields.Add(&core.TextField{Name: "glossary", Max: 10000000})
	c.Fields.Add(&core.EditorField{Name: "translation_system_prompt"})
	c.Fields.Add(&core.EditorField{Name: "translation_user_prompt"})
	c.Fields.Add(&core.EditorField{Name: "title_system_prompt"})
	c.Fields.Add(&core.EditorField{Name: "title_user_prompt"})
	c.Fields.Add(&core.EditorField{Name: "refine_system_prompt"})
	c.Fields.Add(&core.EditorField{Name: "refine_user_prompt"})
	c.Fields.Add(&core.EditorField{Name: "check_system_prompt"})
	c.Fields.Add(&core.EditorField{Name: "check_user_prompt"})
	c.Fields.Add(&core.EditorField{Name: "notes"})
	c.Fields.Add(&core.TextField{Name: "ai_options"})
	c.Fields.Add(&core.TextField{Name: "translation_options"})
	c.Fields.Add(&core.TextField{Name: "cleanup_rules"})
	c.Fields.Add(&core.TextField{Name: "url", Max: 1000})
	c.Fields.Add(&core.EditorField{Name: "custom_commands"})
	c.Fields.Add(&core.SelectField{Name: "status", Values: []string{"ongoing", "completed", "hiatus", "cancelled"}, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "tags"})
	c.Fields.Add(&core.FileField{Name: "cover", MaxSelect: 1, Protected: true})
	c.Fields.Add(&core.FileField{Name: "thumbnail", MaxSelect: 1, Protected: true})
	c.Fields.Add(&core.BoolField{Name: "is_public"})
	c.Fields.Add(&core.NumberField{Name: "chapter_count"})
	c.Fields.Add(&core.NumberField{Name: "translated_count"})
	c.Fields.Add(&core.NumberField{Name: "completed_count"})
	c.Fields.Add(&core.NumberField{Name: "original_char_count"})
	c.Fields.Add(&core.NumberField{Name: "translated_char_count"})
	c.Fields.Add(&core.NumberField{Name: "refined_char_count"})
	c.Fields.Add(&core.NumberField{Name: "total_char_count"})
	c.Fields.Add(&core.NumberField{Name: "max_chapter_order"})
	c.Fields.Add(&core.TextField{Name: "last_checked_at", Max: 30})
	c.Fields.Add(&core.NumberField{Name: "last_check_new_chapters"})
	addSystemDateFields(c)
	c.AddIndex("idx_novels_owner", false, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) migrateNovelsCollection(c *core.Collection) (*core.Collection, error) {
	c, err := s.migrateSystemDateFields(c)
	if err != nil {
		return nil, err
	}
	for _, f := range []core.Field{
		&core.TextField{Name: "source_title", Max: 250},
		&core.TextField{Name: "source_author", Max: 250},
		&core.EditorField{Name: "source_description"},
		&core.TextField{Name: "source_series", Max: 250},
		&core.TextField{Name: "source_number", Max: 64},
		&core.TextField{Name: "target_title", Max: 250},
		&core.TextField{Name: "target_author", Max: 250},
		&core.EditorField{Name: "target_description"},
		&core.TextField{Name: "target_series", Max: 250},
		&core.TextField{Name: "target_number", Max: 64},
		&core.NumberField{Name: "chapter_count"},
		&core.NumberField{Name: "translated_count"},
		&core.NumberField{Name: "completed_count"},
		&core.NumberField{Name: "original_char_count"},
		&core.NumberField{Name: "translated_char_count"},
		&core.NumberField{Name: "refined_char_count"},
		&core.NumberField{Name: "total_char_count"},
		&core.NumberField{Name: "max_chapter_order"},
		&core.TextField{Name: "last_checked_at", Max: 30},
		&core.NumberField{Name: "last_check_new_chapters"},
		&core.EditorField{Name: "translation_system_prompt"},
		&core.EditorField{Name: "translation_user_prompt"},
		&core.EditorField{Name: "title_system_prompt"},
		&core.EditorField{Name: "title_user_prompt"},
		&core.EditorField{Name: "refine_system_prompt"},
		&core.EditorField{Name: "refine_user_prompt"},
		&core.EditorField{Name: "check_system_prompt"},
		&core.EditorField{Name: "check_user_prompt"},
		&core.SelectField{Name: "status", Values: []string{"ongoing", "completed", "hiatus", "cancelled"}, MaxSelect: 1},
		&core.TextField{Name: "tags"},
	} {
		if err := s.ensureField(c, f); err != nil {
			return nil, err
		}
	}
	// Raise the glossary field max from the default (5000) to 10MB for novels
	// with large glossaries that exceed the original limit.
	if f := c.Fields.GetByName("glossary"); f != nil {
		if tf, ok := f.(*core.TextField); ok && tf.Max < 10000000 {
			tf.Max = 10000000
			if err := s.App.Save(c); err != nil {
				return nil, err
			}
		}
	}
	// ensureField is a no-op for fields that already exist, so installs created
	// before cover/thumbnail were protected need an explicit flip. Protected
	// files require a file token on PocketBase's native /api/files route, so
	// covers and thumbnails are only reachable through the authenticated
	// /api/v1/novels/{id}/cover handler.
	changed := false
	for _, name := range []string{"cover", "thumbnail"} {
		if f, ok := c.Fields.GetByName(name).(*core.FileField); ok && !f.Protected {
			f.Protected = true
			changed = true
		}
	}
	if changed {
		if err := s.App.Save(c); err != nil {
			return nil, err
		}
	}
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureChaptersCollection(novels *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ChaptersCollection); err == nil {
		c, err := s.migrateSystemDateFields(existing)
		if err != nil {
			return nil, err
		}
		for _, field := range []core.Field{
			&core.NumberField{Name: "original_char_count"},
			&core.NumberField{Name: "translated_char_count"},
			&core.NumberField{Name: "refined_char_count"},
			// position/excluded back the user-controlled reading order and the
			// logical deletion feature. They are added idempotently here, but
			// the position backfill and the (novel, position) unique index only
			// happen under the explicit --migrate-chapter-positions flag so that
			// existing databases are never bulk-processed on a normal boot.
			&core.NumberField{Name: "position"},
			&core.BoolField{Name: "excluded"},
			// source_key is the parser script's stable identity for a chapter
			// (chapterKey, defaulting to the chapter URL). It is the primary
			// input to the new/missing diff against a parser TOC snapshot. Rows
			// written before this field existed have it empty and fall back to
			// the title/order heuristic in GetExistingChapterURLs.
			&core.TextField{Name: "source_key", Max: 1000},
		} {
			if err := s.ensureField(c, field); err != nil {
				return nil, err
			}
		}
		if err := s.ensureChaptersIndexes(c); err != nil {
			return nil, err
		}
		return c, nil
	}
	c := core.NewBaseCollection(ChaptersCollection)
	visible := "@request.auth.id != '' && (novel.owner = @request.auth.id || novel.is_public = true)"
	ownerOnly := "@request.auth.id != '' && novel.owner = @request.auth.id"
	c.ListRule = types.Pointer(visible)
	c.ViewRule = types.Pointer(visible)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "novel", Required: true, CollectionId: novels.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.NumberField{Name: "chapter_order", Required: true})
	c.Fields.Add(&core.NumberField{Name: "position"})
	c.Fields.Add(&core.BoolField{Name: "excluded"})
	c.Fields.Add(&core.TextField{Name: "title", Max: 500})
	c.Fields.Add(&core.TextField{Name: "translated_title", Max: 500})
	c.Fields.Add(&core.EditorField{Name: "original_content"})
	c.Fields.Add(&core.EditorField{Name: "translated_content"})
	c.Fields.Add(&core.EditorField{Name: "refined_content"})
	c.Fields.Add(&core.SelectField{Name: "status", Values: []string{"pending", "processing", "translated", "refined", "done", "failed"}, MaxSelect: 1})
	c.Fields.Add(&core.EditorField{Name: "error_message"})
	c.Fields.Add(&core.NumberField{Name: "original_char_count"})
	c.Fields.Add(&core.NumberField{Name: "translated_char_count"})
	c.Fields.Add(&core.NumberField{Name: "refined_char_count"})
	c.Fields.Add(&core.TextField{Name: "source_key", Max: 1000})
	addSystemDateFields(c)
	c.AddIndex("idx_chapters_novel_order_unique", true, "novel,chapter_order", "")
	c.AddIndex("idx_chapters_novel_position_unique", true, "novel,position", "")
	c.AddIndex("idx_chapters_novel_stats", false, "novel,chapter_order,id,status,excluded,original_char_count,translated_char_count,refined_char_count,title,translated_title,error_message,updated", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// ensureChaptersIndexes backfills the covering index that lets per-novel
// chapter aggregates run as index-only scans. Every metadata column the stats
// recalculation (RecalculateNovelStats) and the agent analytics sandbox
// (store_agent_sql.go) read sits in the chapter record AFTER the megabyte-scale
// content columns — PocketBase stores fields alphabetically — so without this
// index those aggregates traverse the bodies' overflow chains and cost
// O(the library's total content bytes) instead of O(rows). Idempotent, same
// pattern as ensureJobIndexes: existing installs gain it on the next boot;
// the one-time CREATE INDEX on a large library is paid once at that boot.
func (s *Store) ensureChaptersIndexes(c *core.Collection) error {
	const name = "idx_chapters_novel_stats"
	const columns = "novel,chapter_order,id,status,excluded,original_char_count,translated_char_count,refined_char_count,title,translated_title,error_message,updated"
	for _, raw := range c.Indexes {
		if strings.EqualFold(dbutils.ParseIndex(raw).IndexName, name) {
			return nil
		}
	}
	c.AddIndex(name, false, columns, "")
	return s.App.Save(c)
}

// ensureJobIndexes backfills the query-supporting indexes on translation_jobs.
// The owner index ships with the collection, but every novel/comic-scoped query
// (HasActiveJobsForNovel, HasActiveJobsForComic, ...) and the scheduler's
// runnable-jobs scan used to be full table scans; jobs are never pruned, so
// the scans grew with the job history. Idempotent: existing installs gain the
// indexes on the next boot.
func (s *Store) ensureJobIndexes(c *core.Collection) error {
	added := false
	for _, idx := range []struct {
		name    string
		columns string
	}{
		{"idx_jobs_novel_status", "novel,status"},
		{"idx_jobs_comic_status", "comic,status"},
		{"idx_jobs_status_created", "status,created"},
	} {
		exists := false
		for _, raw := range c.Indexes {
			if strings.EqualFold(dbutils.ParseIndex(raw).IndexName, idx.name) {
				exists = true
				break
			}
		}
		if exists {
			continue
		}
		c.AddIndex(idx.name, false, idx.columns, "")
		added = true
	}
	if !added {
		return nil
	}
	return s.App.Save(c)
}

func (s *Store) ensureJobsCollection(users, novels, comics *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(JobsCollection); err == nil {
		c, err := s.migrateSystemDateFields(existing)
		if err != nil {
			return nil, err
		}
		// Jobs carry exactly one of novel|comic (enforced by the store layer's
		// CreateJob), so novel stops being required and comic joins as the
		// comics-tree target with the same cascade semantics.
		if f, ok := c.Fields.GetByName("novel").(*core.RelationField); ok && f.Required {
			f.Required = false
			c.Fields.Add(f)
			if err := s.App.Save(c); err != nil {
				return nil, err
			}
		}
		if err := s.ensureField(c, &core.RelationField{Name: "comic", CollectionId: comics.Id, MaxSelect: 1, CascadeDelete: true}); err != nil {
			return nil, err
		}
		for _, field := range []core.Field{
			&core.BoolField{Name: "auto_segment_enabled"},
			&core.BoolField{Name: "auto_segment_active"},
			&core.NumberField{Name: "auto_segment_count"},
			&core.NumberField{Name: "auto_segment_current_index"},
			&core.NumberField{Name: "auto_segment_completed_count"},
			&core.TextField{Name: "auto_segment_chapter_id", Max: 64},
			&core.TextField{Name: "auto_segment_chapter_title", Max: 500},
			&core.NumberField{Name: "new_chapters"},
			&core.TextField{Name: "error_code", Max: 120},
			&core.TextField{Name: "error_phase", Max: 64},
			&core.TextField{Name: "failures_json", Max: 1000000},
		} {
			if err := s.ensureField(c, field); err != nil {
				return nil, err
			}
		}
		if opField := c.Fields.GetByName("operation"); opField != nil {
			if sel, ok := opField.(*core.SelectField); ok {
				needed := []string{"download", "check", "generate-glossary", MangaJobOperation}
				changed := false
				for _, v := range needed {
					found := false
					for _, existing := range sel.Values {
						if existing == v {
							found = true
							break
						}
					}
					if !found {
						sel.Values = append(sel.Values, v)
						changed = true
					}
				}
				if changed {
					if err := s.App.Save(c); err != nil {
						return nil, err
					}
				}
			}
		}
		if f := c.Fields.GetByName("options_json"); f != nil {
			if tf, ok := f.(*core.TextField); ok && tf.Max < 10000000 {
				tf.Max = 10000000
				if err := s.App.Save(c); err != nil {
					return nil, err
				}
			}
		}
		if f := c.Fields.GetByName("chapter_ids"); f != nil {
			if tf, ok := f.(*core.TextField); ok && tf.Max < 10000000 {
				tf.Max = 10000000
				if err := s.App.Save(c); err != nil {
					return nil, err
				}
			}
		}
		if err := s.ensureJobIndexes(c); err != nil {
			return nil, err
		}
		return c, nil
	}
	c := core.NewBaseCollection(JobsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = nil
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.RelationField{Name: "novel", CollectionId: novels.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.RelationField{Name: "comic", CollectionId: comics.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.SelectField{Name: "status", Values: []string{"pending", "running", "done", "cancelled", "failed"}, MaxSelect: 1})
	c.Fields.Add(&core.SelectField{Name: "operation", Values: []string{"translate", "refine", "download", "check", "generate-glossary", MangaJobOperation}, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "provider", Max: 120})
	c.Fields.Add(&core.TextField{Name: "model", Max: 200})
	c.Fields.Add(&core.TextField{Name: "chapter_ids", Max: 10000000})
	c.Fields.Add(&core.TextField{Name: "options_json", Max: 10000000})
	c.Fields.Add(&core.EditorField{Name: "error_message"})
	c.Fields.Add(&core.NumberField{Name: "total_chapters"})
	c.Fields.Add(&core.NumberField{Name: "completed_chapters"})
	c.Fields.Add(&core.NumberField{Name: "failed_chapters"})
	c.Fields.Add(&core.BoolField{Name: "auto_segment_enabled"})
	c.Fields.Add(&core.BoolField{Name: "auto_segment_active"})
	c.Fields.Add(&core.NumberField{Name: "auto_segment_count"})
	c.Fields.Add(&core.NumberField{Name: "auto_segment_current_index"})
	c.Fields.Add(&core.NumberField{Name: "auto_segment_completed_count"})
	c.Fields.Add(&core.TextField{Name: "auto_segment_chapter_id", Max: 64})
	c.Fields.Add(&core.TextField{Name: "auto_segment_chapter_title", Max: 500})
	c.Fields.Add(&core.NumberField{Name: "new_chapters"})
	c.Fields.Add(&core.TextField{Name: "error_code", Max: 120})
	c.Fields.Add(&core.TextField{Name: "error_phase", Max: 64})
	c.Fields.Add(&core.TextField{Name: "failures_json", Max: 1000000})
	addSystemDateFields(c)
	c.AddIndex("idx_jobs_owner", false, "owner", "")
	c.AddIndex("idx_jobs_novel_status", false, "novel,status", "")
	c.AddIndex("idx_jobs_comic_status", false, "comic,status", "")
	c.AddIndex("idx_jobs_status_created", false, "status,created", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// epubFileMaxSize overrides PocketBase's 5MB default for the epubs "file"
// field, since exported epubs for long novels (1000+ chapters) can easily
// exceed that.
const epubFileMaxSize int64 = 200 << 20 // 200MB

func (s *Store) ensureEpubsCollection(novels *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(EpubsCollection); err == nil {
		c, err := s.migrateSystemDateFields(existing)
		if err != nil {
			return nil, err
		}
		return s.migrateEpubFileMaxSize(c)
	}
	c := core.NewBaseCollection(EpubsCollection)
	ownerOnly := "@request.auth.id != '' && novel.owner = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "novel", Required: true, CollectionId: novels.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.SelectField{Name: "file_kind", Values: []string{"original", "translated"}, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "source_variant", Max: 64})
	c.Fields.Add(&core.TextField{Name: "label", Max: 250})
	c.Fields.Add(&core.FileField{Name: "file", Required: true, MaxSelect: 1, MaxSize: epubFileMaxSize, Protected: true})
	addSystemDateFields(c)
	c.AddIndex("idx_epubs_unique_variant", true, "novel,file_kind,source_variant", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// novelImageMaxSize overrides PocketBase's 5MB default for the "file" field
// of novel_images, matching epubimport.MaxImageBytes.
const novelImageMaxSize int64 = 20 << 20 // 20MB

func (s *Store) ensureNovelImagesCollection(novels, chapters *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(NovelImagesCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(NovelImagesCollection)
	ownerOnly := "@request.auth.id != '' && novel.owner = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "novel", Required: true, CollectionId: novels.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.RelationField{Name: "chapter", Required: true, CollectionId: chapters.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.NumberField{Name: "num", Required: true})
	c.Fields.Add(&core.TextField{Name: "alt", Max: 2000})
	c.Fields.Add(&core.TextField{Name: "mime", Max: 64})
	c.Fields.Add(&core.FileField{Name: "file", Required: true, MaxSelect: 1, MaxSize: novelImageMaxSize, Protected: true})
	addSystemDateFields(c)
	c.AddIndex("idx_novel_images_unique_token", true, "chapter,num", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// migrateEpubFileMaxSize raises the max upload size of the "file" field on
// pre-existing epubs collections that were created before epubFileMaxSize
// was introduced (they default to PocketBase's 5MB limit). It also flips the
// field to Protected on pre-existing collections: epub files must only be
// reachable through the authenticated /api/v1/epubs/{id}/download handler,
// never through PocketBase's public /api/files route.
func (s *Store) migrateEpubFileMaxSize(c *core.Collection) (*core.Collection, error) {
	field, ok := c.Fields.GetByName("file").(*core.FileField)
	if !ok {
		return c, nil
	}
	changed := false
	if field.MaxSize < epubFileMaxSize {
		field.MaxSize = epubFileMaxSize
		changed = true
	}
	if !field.Protected {
		field.Protected = true
		changed = true
	}
	if changed {
		if err := s.App.Save(c); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (s *Store) ensureReadingProgressCollection(users, novels *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ReadingProgressCollection); err == nil {
		if err := s.ensureField(existing, &core.TextField{Name: "status", Max: 16}); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(ReadingProgressCollection)
	ownerOnly := "@request.auth.id != '' && user = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "user", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.RelationField{Name: "novel", Required: true, CollectionId: novels.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "chapter_id", Max: 64})
	c.Fields.Add(&core.NumberField{Name: "scroll_percent"})
	c.Fields.Add(&core.TextField{Name: "status", Max: 16})
	addSystemDateFields(c)
	c.AddIndex("idx_reading_progress_user_novel_unique", true, "user,novel", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureWorkerTokensCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(WorkerTokensCollection); err == nil {
		if err := s.ensureField(existing, &core.DateField{Name: "expires_at"}); err != nil {
			return nil, err
		}
		if err := s.migrateWorkerTokensOwnerHidden(existing); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(WorkerTokensCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = nil
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	// Hidden strips the field from native-API request payloads for
	// non-superusers, making the identity-anchoring owner immutable through
	// the record API even if the /api/collections block is ever relaxed; the
	// Go store layer (ValidateWorkerToken, CreateWorkerToken, Revoke,
	// Delete) is unaffected.
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, Hidden: true})
	c.Fields.Add(&core.TextField{Name: "extension_id", Required: true, Max: 128})
	c.Fields.Add(&core.TextField{Name: "token_hash", Required: true, Max: 128})
	c.Fields.Add(&core.TextField{Name: "label", Max: 250})
	c.Fields.Add(&core.DateField{Name: "last_used_at"})
	c.Fields.Add(&core.DateField{Name: "expires_at"})
	c.Fields.Add(&core.BoolField{Name: "revoked"})
	addSystemDateFields(c)
	c.AddIndex("idx_worker_tokens_hash", true, "token_hash", "")
	c.AddIndex("idx_worker_tokens_owner", false, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// ensureMcpTokensCollection mirrors ensureWorkerTokensCollection: the owner
// relation is Hidden so it stays immutable through the native record API,
// and the Go store layer (ValidateMcpToken, CreateMcpToken, Revoke) is the
// only path that reads or writes these rows.
func (s *Store) ensureMcpTokensCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(McpTokensCollection); err == nil {
		if err := s.ensureField(existing, &core.TextField{Name: "scopes", Required: true, Max: 16}); err != nil {
			return nil, err
		}
		if err := s.ensureField(existing, &core.DateField{Name: "expires_at"}); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(McpTokensCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = nil
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, Hidden: true})
	c.Fields.Add(&core.TextField{Name: "token_hash", Required: true, Max: 128})
	c.Fields.Add(&core.TextField{Name: "label", Max: 250})
	c.Fields.Add(&core.TextField{Name: "scopes", Required: true, Max: 16})
	c.Fields.Add(&core.DateField{Name: "last_used_at"})
	c.Fields.Add(&core.DateField{Name: "expires_at"})
	c.Fields.Add(&core.BoolField{Name: "revoked"})
	addSystemDateFields(c)
	c.AddIndex("idx_mcp_tokens_hash", true, "token_hash", "")
	c.AddIndex("idx_mcp_tokens_owner", false, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// migrateWorkerTokensOwnerHidden marks worker_tokens.owner as Hidden on
// pre-existing collections (same pattern as users.role/users.blocked), so a
// token's owner stays immutable through the record API on installs whose
// collection was created before Hidden was set in code.
func (s *Store) migrateWorkerTokensOwnerHidden(c *core.Collection) error {
	owner := c.Fields.GetByName("owner")
	if owner == nil || owner.GetHidden() {
		return nil
	}
	owner.SetHidden(true)
	return s.App.Save(c)
}

// adminOnlyRule is the PocketBase collection rule used for admin-managed
// collections (invitations, shared provider keys, prompt overrides). The Go
// layer already guards the /api/v1/admin routes; these rules protect the
// underlying data if PocketBase's own REST surface is ever hit directly.
var adminOnlyRule = "@request.auth.id != '' && @collection.users.id = @request.auth.id && @collection.users.role = 'admin'"

func (s *Store) ensureInvitationsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(InvitationsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(InvitationsCollection)
	c.ListRule = types.Pointer(adminOnlyRule)
	c.ViewRule = types.Pointer(adminOnlyRule)
	c.CreateRule = nil
	c.UpdateRule = nil
	c.DeleteRule = types.Pointer(adminOnlyRule)
	c.Fields.Add(&core.TextField{Name: "email", Required: true, Max: 254})
	c.Fields.Add(&core.TextField{Name: "token_hash", Required: true, Max: 128})
	c.Fields.Add(&core.SelectField{Name: "role", Values: []string{RoleAdmin, RoleUser}, Required: true, MaxSelect: 1})
	c.Fields.Add(&core.DateField{Name: "expires_at", Required: true})
	c.Fields.Add(&core.DateField{Name: "used_at"})
	c.Fields.Add(&core.RelationField{Name: "created_by", CollectionId: users.Id, MaxSelect: 1})
	addSystemDateFields(c)
	c.AddIndex("idx_invitations_token_hash", true, "token_hash", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureSharedProviderKeysCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(SharedProviderKeysCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(SharedProviderKeysCollection)
	c.ListRule = types.Pointer(adminOnlyRule)
	c.ViewRule = types.Pointer(adminOnlyRule)
	c.CreateRule = nil
	c.UpdateRule = nil
	c.DeleteRule = nil
	c.Fields.Add(&core.TextField{Name: "provider", Required: true, Max: 120})
	c.Fields.Add(&core.TextField{Name: "api_key_encrypted"})
	c.Fields.Add(&core.BoolField{Name: "api_key_configured"})
	c.Fields.Add(&core.BoolField{Name: "shared"})
	c.Fields.Add(&core.DateField{Name: "api_key_updated_at"})
	c.Fields.Add(&core.RelationField{Name: "updated_by", CollectionId: users.Id, MaxSelect: 1})
	c.AddIndex("idx_shared_provider_keys_provider", true, "provider", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensurePromptOverridesCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(PromptOverridesCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(PromptOverridesCollection)
	c.ListRule = types.Pointer(adminOnlyRule)
	c.ViewRule = types.Pointer(adminOnlyRule)
	c.CreateRule = nil
	c.UpdateRule = nil
	c.DeleteRule = nil
	c.Fields.Add(&core.TextField{Name: "key", Required: true, Max: 64})
	c.Fields.Add(&core.EditorField{Name: "system_prompt"})
	c.Fields.Add(&core.EditorField{Name: "user_prompt"})
	c.Fields.Add(&core.RelationField{Name: "updated_by", CollectionId: users.Id, MaxSelect: 1})
	addSystemDateFields(c)
	c.AddIndex("idx_prompt_overrides_key", true, "key", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensurePasswordResetsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(PasswordResetsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(PasswordResetsCollection)
	c.ListRule = types.Pointer(adminOnlyRule)
	c.ViewRule = types.Pointer(adminOnlyRule)
	c.CreateRule = nil
	c.UpdateRule = nil
	c.DeleteRule = nil
	c.Fields.Add(&core.RelationField{Name: "user", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "token_hash", Required: true, Max: 128})
	c.Fields.Add(&core.DateField{Name: "expires_at", Required: true})
	c.Fields.Add(&core.DateField{Name: "used_at"})
	c.Fields.Add(&core.RelationField{Name: "created_by", CollectionId: users.Id, MaxSelect: 1})
	addSystemDateFields(c)
	c.AddIndex("idx_password_resets_token_hash", true, "token_hash", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) seedProviders() error {
	collection, err := s.App.FindCollectionByNameOrId(ProvidersCollection)
	if err != nil {
		return err
	}
	supported := make(map[string]struct{}, len(ai.Providers()))
	for _, info := range ai.Providers() {
		supported[info.ID] = struct{}{}
		record, err := s.App.FindFirstRecordByFilter(ProvidersCollection, "key = {:key}", dbx.Params{"key": info.ID})
		if err != nil {
			record = core.NewRecord(collection)
		}
		modelsJSON, _ := json.Marshal(info.Models)
		record.Set("key", info.ID)
		record.Set("label", info.Name)
		record.Set("base_url", info.BaseURL)
		record.Set("default_model", info.DefaultModel)
		record.Set("kind", providerKind(info))
		record.Set("models_json", string(modelsJSON))
		record.Set("enabled", true)
		if err := s.App.Save(record); err != nil {
			return err
		}
	}
	existing, err := s.App.FindRecordsByFilter(ProvidersCollection, "", "", 200, 0)
	if err != nil {
		return err
	}
	for _, record := range existing {
		if _, ok := supported[record.GetString("key")]; ok {
			continue
		}
		record.Set("enabled", false)
		if err := s.App.Save(record); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Comics domain schema. A parallel media tree to novels/* — namespaced
// collections so the two trees never share state (see
// docs/ui-shell-and-comics-plan.md, decision D1).
// ---------------------------------------------------------------------------

func (s *Store) ensureComicsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ComicsCollection); err == nil {
		return s.migrateComicsCollection(existing)
	}
	c := core.NewBaseCollection(ComicsCollection)
	c.ListRule = types.Pointer("@request.auth.id != '' && (owner = @request.auth.id || is_public = true)")
	c.ViewRule = types.Pointer("@request.auth.id != '' && (owner = @request.auth.id || is_public = true)")
	c.CreateRule = types.Pointer("@request.auth.id != '' && owner = @request.auth.id")
	c.UpdateRule = types.Pointer("@request.auth.id != '' && owner = @request.auth.id")
	c.DeleteRule = types.Pointer("@request.auth.id != '' && owner = @request.auth.id")
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "source_language", Required: true, Max: 32})
	c.Fields.Add(&core.TextField{Name: "target_language", Required: true, Max: 32})
	c.Fields.Add(&core.TextField{Name: "source_title", Required: true, Max: 250})
	c.Fields.Add(&core.TextField{Name: "source_author", Max: 250})
	c.Fields.Add(&core.EditorField{Name: "source_description"})
	c.Fields.Add(&core.TextField{Name: "source_series", Max: 250})
	c.Fields.Add(&core.TextField{Name: "source_number", Max: 64})
	c.Fields.Add(&core.TextField{Name: "target_title", Max: 250})
	c.Fields.Add(&core.TextField{Name: "target_author", Max: 250})
	c.Fields.Add(&core.EditorField{Name: "target_description"})
	c.Fields.Add(&core.TextField{Name: "target_series", Max: 250})
	c.Fields.Add(&core.TextField{Name: "target_number", Max: 64})
	c.Fields.Add(&core.EditorField{Name: "notes"})
	c.Fields.Add(&core.TextField{Name: "url", Max: 1000})
	c.Fields.Add(&core.SelectField{Name: "status", Values: []string{"ongoing", "completed", "hiatus", "cancelled"}, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "tags"})
	c.Fields.Add(&core.FileField{Name: "cover", MaxSelect: 1, Protected: true})
	c.Fields.Add(&core.FileField{Name: "thumbnail", MaxSelect: 1, Protected: true})
	c.Fields.Add(&core.BoolField{Name: "is_public"})
	c.Fields.Add(&core.NumberField{Name: "chapter_count"})
	c.Fields.Add(&core.NumberField{Name: "downloaded_count"})
	c.Fields.Add(&core.NumberField{Name: "translated_count"})
	c.Fields.Add(&core.TextField{Name: "glossary", Max: 10000000})
	c.Fields.Add(&core.TextField{Name: "ai_options"})
	c.Fields.Add(&core.TextField{Name: "manga_options"})
	c.Fields.Add(&core.NumberField{Name: "max_chapter_order"})
	c.Fields.Add(&core.TextField{Name: "last_checked_at", Max: 30})
	c.Fields.Add(&core.NumberField{Name: "last_check_new_chapters"})
	addSystemDateFields(c)
	c.AddIndex("idx_comics_owner", false, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) migrateComicsCollection(c *core.Collection) (*core.Collection, error) {
	c, err := s.migrateSystemDateFields(c)
	if err != nil {
		return nil, err
	}
	for _, f := range []core.Field{
		&core.TextField{Name: "source_series", Max: 250},
		&core.TextField{Name: "source_number", Max: 64},
		&core.TextField{Name: "target_title", Max: 250},
		&core.TextField{Name: "target_author", Max: 250},
		&core.EditorField{Name: "target_description"},
		&core.TextField{Name: "target_series", Max: 250},
		&core.TextField{Name: "target_number", Max: 64},
		&core.EditorField{Name: "notes"},
		&core.SelectField{Name: "status", Values: []string{"ongoing", "completed", "hiatus", "cancelled"}, MaxSelect: 1},
		&core.TextField{Name: "tags"},
		&core.NumberField{Name: "downloaded_count"},
		&core.NumberField{Name: "translated_count"},
		&core.NumberField{Name: "max_chapter_order"},
		&core.TextField{Name: "last_checked_at", Max: 30},
		&core.NumberField{Name: "last_check_new_chapters"},
		&core.TextField{Name: "glossary", Max: 10000000},
		&core.TextField{Name: "ai_options"},
		&core.TextField{Name: "manga_options"},
	} {
		if err := s.ensureField(c, f); err != nil {
			return nil, err
		}
	}
	// ensureField is a no-op for fields that already exist, so installs created
	// before cover/thumbnail were protected need an explicit flip. Protected
	// files are only reachable through the authenticated
	// /api/v1/comics/{id}/cover handler.
	changed := false
	for _, name := range []string{"cover", "thumbnail"} {
		if f, ok := c.Fields.GetByName(name).(*core.FileField); ok && !f.Protected {
			f.Protected = true
			changed = true
		}
	}
	if changed {
		if err := s.App.Save(c); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (s *Store) ensureComicChaptersCollection(comics *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ComicChaptersCollection); err == nil {
		c, err := s.migrateSystemDateFields(existing)
		if err != nil {
			return nil, err
		}
		if err := s.ensureComicChaptersIndexes(c); err != nil {
			return nil, err
		}
		// Visual translation adds the `translated` chapter status; existing
		// installs need it appended to the select values (idempotent).
		if f, ok := c.Fields.GetByName("status").(*core.SelectField); ok {
			found := false
			for _, v := range f.Values {
				if v == ComicChapterTranslated {
					found = true
					break
				}
			}
			if !found {
				f.Values = append(f.Values, ComicChapterTranslated)
				if err := s.App.Save(c); err != nil {
					return nil, err
				}
			}
		}
		return c, nil
	}
	c := core.NewBaseCollection(ComicChaptersCollection)
	visible := "@request.auth.id != '' && (comic.owner = @request.auth.id || comic.is_public = true)"
	ownerOnly := "@request.auth.id != '' && comic.owner = @request.auth.id"
	c.ListRule = types.Pointer(visible)
	c.ViewRule = types.Pointer(visible)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "comic", Required: true, CollectionId: comics.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.NumberField{Name: "chapter_order", Required: true})
	// position is the user-controlled reading order; excluded is the logical
	// delete. Both ship from day one on this collection (unlike the novel tree,
	// which gained them through migrations).
	c.Fields.Add(&core.NumberField{Name: "position"})
	c.Fields.Add(&core.BoolField{Name: "excluded"})
	c.Fields.Add(&core.TextField{Name: "title", Max: 500})
	c.Fields.Add(&core.SelectField{Name: "status", Values: []string{ComicChapterPending, ComicChapterProcessing, ComicChapterDone, ComicChapterTranslated, ComicChapterFailed, ComicChapterPartial}, MaxSelect: 1})
	c.Fields.Add(&core.EditorField{Name: "error_message"})
	// source_key is the parser script's stable identity for a chapter
	// (chapterKey, defaulting to the chapter URL) and the primary input to the
	// new/missing diff against a parser TOC snapshot.
	c.Fields.Add(&core.TextField{Name: "source_key", Max: 1000})
	c.Fields.Add(&core.NumberField{Name: "page_count"})
	addSystemDateFields(c)
	c.AddIndex("idx_comic_chapters_comic_order_unique", true, "comic,chapter_order", "")
	c.AddIndex("idx_comic_chapters_comic_position_unique", true, "comic,position", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// ensureComicChaptersIndexes backfills the covering index that lets per-comic
// chapter aggregates run as index-only scans, mirroring ensureChaptersIndexes
// for the comics tree (metadata columns sit after no content columns here, but
// the index still keeps the aggregate off the row bodies).
func (s *Store) ensureComicChaptersIndexes(c *core.Collection) error {
	const name = "idx_comic_chapters_comic_stats"
	const columns = "comic,chapter_order,id,status,excluded,page_count,title,error_message,updated"
	for _, raw := range c.Indexes {
		if strings.EqualFold(dbutils.ParseIndex(raw).IndexName, name) {
			return nil
		}
	}
	c.AddIndex(name, false, columns, "")
	return s.App.Save(c)
}

// comicPageMaxSize caps one page image (matches tira's downloader budget).
const comicPageMaxSize int64 = 25 << 20 // 25MB

func (s *Store) ensureComicPagesCollection(comics, chapters *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ComicPagesCollection); err == nil {
		for _, f := range []core.Field{
			&core.TextField{Name: "blocks_json"},
			&core.FileField{Name: "cleaned_image", MaxSelect: 1, MaxSize: comicPageMaxSize, Protected: true},
			&core.FileField{Name: "translated_image", MaxSelect: 1, MaxSize: comicPageMaxSize, Protected: true},
			&core.SelectField{Name: "manga_status", Values: []string{ComicPageStatusPending, ComicPageStatusProcessing, ComicPageStatusDone, ComicPageStatusFailed}, MaxSelect: 1},
			&core.EditorField{Name: "manga_error"},
			&core.NumberField{Name: "block_count"},
			&core.BoolField{Name: "excluded"},
			&core.TextField{Name: "translated_at", Max: 30},
		} {
			if err := s.ensureField(existing, f); err != nil {
				return nil, err
			}
		}
		return existing, nil
	}
	c := core.NewBaseCollection(ComicPagesCollection)
	visible := "@request.auth.id != '' && (comic.owner = @request.auth.id || comic.is_public = true)"
	ownerOnly := "@request.auth.id != '' && comic.owner = @request.auth.id"
	c.ListRule = types.Pointer(visible)
	c.ViewRule = types.Pointer(visible)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "comic", Required: true, CollectionId: comics.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.RelationField{Name: "chapter", Required: true, CollectionId: chapters.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.NumberField{Name: "page_order", Required: true})
	c.Fields.Add(&core.TextField{Name: "source_url", Max: 1000})
	c.Fields.Add(&core.FileField{Name: "image", Required: true, MaxSelect: 1, MaxSize: comicPageMaxSize, Protected: true})
	c.Fields.Add(&core.TextField{Name: "blocks_json"})
	c.Fields.Add(&core.FileField{Name: "cleaned_image", MaxSelect: 1, MaxSize: comicPageMaxSize, Protected: true})
	c.Fields.Add(&core.FileField{Name: "translated_image", MaxSelect: 1, MaxSize: comicPageMaxSize, Protected: true})
	c.Fields.Add(&core.SelectField{Name: "manga_status", Values: []string{ComicPageStatusPending, ComicPageStatusProcessing, ComicPageStatusDone, ComicPageStatusFailed}, MaxSelect: 1})
	c.Fields.Add(&core.EditorField{Name: "manga_error"})
	c.Fields.Add(&core.NumberField{Name: "block_count"})
	c.Fields.Add(&core.BoolField{Name: "excluded"})
	c.Fields.Add(&core.TextField{Name: "translated_at", Max: 30})
	addSystemDateFields(c)
	c.AddIndex("idx_comic_pages_unique", true, "chapter,page_order", "")
	c.AddIndex("idx_comic_pages_chapter", false, "chapter", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureComicReadingProgressCollection(users, comics *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ComicReadingProgressCollection); err == nil {
		if err := s.ensureField(existing, &core.TextField{Name: "status", Max: 16}); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(ComicReadingProgressCollection)
	ownerOnly := "@request.auth.id != '' && user = @request.auth.id"
	c.ListRule = types.Pointer(ownerOnly)
	c.ViewRule = types.Pointer(ownerOnly)
	c.CreateRule = types.Pointer(ownerOnly)
	c.UpdateRule = types.Pointer(ownerOnly)
	c.DeleteRule = types.Pointer(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "user", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.RelationField{Name: "comic", Required: true, CollectionId: comics.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "chapter_id", Max: 64})
	c.Fields.Add(&core.NumberField{Name: "scroll_percent"})
	c.Fields.Add(&core.TextField{Name: "status", Max: 16})
	addSystemDateFields(c)
	c.AddIndex("idx_comic_reading_progress_user_comic_unique", true, "user,comic", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}
