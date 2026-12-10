package store

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func userFromRecord(record *core.Record) User {
	return User{
		ID:        record.Id,
		Email:     record.Email(),
		Name:      record.GetString("name"),
		Role:      userRoleFromRecord(record),
		Blocked:   record.GetBool("blocked"),
		Theme:     defaultString(record.GetString("theme"), "system"),
		CreatedAt: record.GetString("created"),
		UpdatedAt: record.GetString("updated"),
	}
}

func userRoleFromRecord(record *core.Record) string {
	if record.GetString("role") == RoleAdmin {
		return RoleAdmin
	}
	return RoleUser
}

func (s *Store) novelFromRecord(record *core.Record) Novel {
	coverFile := firstString(record.GetStringSlice("cover"))
	thumbFile := firstString(record.GetStringSlice("thumbnail"))
	return Novel{
		ID:                      record.Id,
		OwnerID:                 record.GetString("owner"),
		SourceLanguage:          record.GetString("source_language"),
		TargetLanguage:          record.GetString("target_language"),
		SourceTitle:             record.GetString("source_title"),
		SourceAuthor:            record.GetString("source_author"),
		SourceDescription:       record.GetString("source_description"),
		SourceSeries:            record.GetString("source_series"),
		SourceNumber:            record.GetString("source_number"),
		TargetTitle:             record.GetString("target_title"),
		TargetAuthor:            record.GetString("target_author"),
		TargetDescription:       record.GetString("target_description"),
		TargetSeries:            record.GetString("target_series"),
		TargetNumber:            record.GetString("target_number"),
		Glossary:                defaultString(record.GetString("glossary"), "[]"),
		TranslationSystemPrompt: record.GetString("translation_system_prompt"),
		TranslationUserPrompt:   record.GetString("translation_user_prompt"),
		TitleSystemPrompt:       record.GetString("title_system_prompt"),
		TitleUserPrompt:         record.GetString("title_user_prompt"),
		RefineSystemPrompt:      record.GetString("refine_system_prompt"),
		RefineUserPrompt:        record.GetString("refine_user_prompt"),
		CheckSystemPrompt:       record.GetString("check_system_prompt"),
		CheckUserPrompt:         record.GetString("check_user_prompt"),
		Notes:                   record.GetString("notes"),
		AIOptions:               defaultString(record.GetString("ai_options"), "{}"),
		TranslationOptions:      defaultString(record.GetString("translation_options"), "{}"),
		CleanupRules:            defaultString(record.GetString("cleanup_rules"), "[]"),
		URL:                     record.GetString("url"),
		CustomCommands:          record.GetString("custom_commands"),
		Status:                  normalizeNovelStatus(record.GetString("status")),
		Tags:                    jsonString(parseNovelTagsJSON(record.GetString("tags")), "[]"),
		CoverFile:               coverFile,
		CoverPath:               novelCoverURL(record.Id, coverFile),
		ThumbnailFile:           thumbFile,
		ThumbnailPath:           novelCoverURL(record.Id, thumbFile),
		IsPublic:                record.GetBool("is_public"),
		ChapterCount:            asInt(record.GetFloat("chapter_count"), 0),
		TranslatedCount:         asInt(record.GetFloat("translated_count"), 0),
		CompletedCount:          asInt(record.GetFloat("completed_count"), 0),
		OriginalCharCount:       asInt(record.GetFloat("original_char_count"), 0),
		TranslatedCharCount:     asInt(record.GetFloat("translated_char_count"), 0),
		RefinedCharCount:        asInt(record.GetFloat("refined_char_count"), 0),
		TotalCharCount:          asInt(record.GetFloat("total_char_count"), 0),
		MaxChapterOrder:         asInt(record.GetFloat("max_chapter_order"), 0),
		LastCheckedAt:           record.GetString("last_checked_at"),
		LastCheckNewChapters:    asInt(record.GetFloat("last_check_new_chapters"), 0),
		CreatedAt:               record.GetString("created"),
		UpdatedAt:               record.GetString("updated"),
	}
}

func chapterFromRecord(record *core.Record) Chapter {
	return Chapter{
		ID:                record.Id,
		NovelID:           record.GetString("novel"),
		ChapterOrder:      asInt(record.GetFloat("chapter_order"), 0),
		Position:          asInt(record.GetFloat("position"), 0),
		Excluded:          record.GetBool("excluded"),
		Title:             record.GetString("title"),
		SourceKey:         record.GetString("source_key"),
		TranslatedTitle:   record.GetString("translated_title"),
		OriginalContent:   record.GetString("original_content"),
		TranslatedContent: record.GetString("translated_content"),
		RefinedContent:    record.GetString("refined_content"),
		Status:            defaultString(record.GetString("status"), "pending"),
		ErrorMessage:      record.GetString("error_message"),
		CreatedAt:         record.GetString("created"),
		UpdatedAt:         record.GetString("updated"),
	}
}

func jobFromRecord(record *core.Record) Job {
	return Job{
		ID:                        record.Id,
		OwnerID:                   record.GetString("owner"),
		NovelID:                   record.GetString("novel"),
		ComicID:                   record.GetString("comic"),
		Status:                    defaultString(record.GetString("status"), "pending"),
		Operation:                 defaultString(record.GetString("operation"), "translate"),
		Provider:                  record.GetString("provider"),
		Model:                     record.GetString("model"),
		ChapterIDs:                defaultString(record.GetString("chapter_ids"), "[]"),
		OptionsJSON:               defaultString(record.GetString("options_json"), "{}"),
		ErrorMessage:              record.GetString("error_message"),
		ErrorCode:                 record.GetString("error_code"),
		ErrorPhase:                record.GetString("error_phase"),
		FailuresJSON:              record.GetString("failures_json"),
		TotalChapters:             asInt(record.GetFloat("total_chapters"), 0),
		CompletedChapters:         asInt(record.GetFloat("completed_chapters"), 0),
		FailedChapters:            asInt(record.GetFloat("failed_chapters"), 0),
		AutoSegmentEnabled:        record.GetBool("auto_segment_enabled"),
		AutoSegmentActive:         record.GetBool("auto_segment_active"),
		AutoSegmentCount:          asInt(record.GetFloat("auto_segment_count"), 0),
		AutoSegmentCurrentIndex:   asInt(record.GetFloat("auto_segment_current_index"), 0),
		AutoSegmentCompletedCount: asInt(record.GetFloat("auto_segment_completed_count"), 0),
		AutoSegmentChapterID:      record.GetString("auto_segment_chapter_id"),
		AutoSegmentChapterTitle:   record.GetString("auto_segment_chapter_title"),
		NewChapters:               asInt(record.GetFloat("new_chapters"), 0),
		CreatedAt:                 record.GetString("created"),
		UpdatedAt:                 record.GetString("updated"),
	}
}

func epubFromRecord(record *core.Record) Epub {
	file := firstString(record.GetStringSlice("file"))
	return Epub{
		ID:            record.Id,
		NovelID:       record.GetString("novel"),
		FileKind:      record.GetString("file_kind"),
		SourceVariant: record.GetString("source_variant"),
		Label:         record.GetString("label"),
		FileName:      file,
		URL:           "/api/epubs/" + record.Id + "/download",
		CreatedAt:     record.GetString("created"),
		UpdatedAt:     record.GetString("updated"),
	}
}

func readingProgressFromRecord(record *core.Record) ReadingProgress {
	return ReadingProgress{
		ID:            record.Id,
		UserID:        record.GetString("user"),
		NovelID:       record.GetString("novel"),
		ChapterID:     record.GetString("chapter_id"),
		ScrollPercent: record.GetFloat("scroll_percent"),
		Status:        record.GetString("status"),
		CreatedAt:     record.GetString("created"),
		UpdatedAt:     record.GetString("updated"),
	}
}

func workerTokenFromRecord(record *core.Record) WorkerToken {
	return WorkerToken{
		ID:          record.Id,
		UserID:      record.GetString("owner"),
		ExtensionID: record.GetString("extension_id"),
		Label:       record.GetString("label"),
		LastUsedAt:  record.GetString("last_used_at"),
		CreatedAt:   record.GetString("created"),
		Revoked:     record.GetBool("revoked"),
	}
}

func applyNovelToRecord(record *core.Record, novel *Novel) {
	record.Set("source_language", normalizeLanguageCode(novel.SourceLanguage))
	record.Set("target_language", normalizeLanguageCode(novel.TargetLanguage))
	record.Set("source_title", novel.SourceTitle)
	record.Set("source_author", novel.SourceAuthor)
	record.Set("source_description", novel.SourceDescription)
	record.Set("source_series", novel.SourceSeries)
	record.Set("source_number", novel.SourceNumber)
	record.Set("target_title", novel.TargetTitle)
	record.Set("target_author", novel.TargetAuthor)
	record.Set("target_description", novel.TargetDescription)
	record.Set("target_series", novel.TargetSeries)
	record.Set("target_number", novel.TargetNumber)
	record.Set("glossary", defaultString(novel.Glossary, "[]"))
	record.Set("translation_system_prompt", novel.TranslationSystemPrompt)
	record.Set("translation_user_prompt", novel.TranslationUserPrompt)
	record.Set("title_system_prompt", novel.TitleSystemPrompt)
	record.Set("title_user_prompt", novel.TitleUserPrompt)
	record.Set("refine_system_prompt", novel.RefineSystemPrompt)
	record.Set("refine_user_prompt", novel.RefineUserPrompt)
	record.Set("check_system_prompt", novel.CheckSystemPrompt)
	record.Set("check_user_prompt", novel.CheckUserPrompt)
	record.Set("notes", novel.Notes)
	record.Set("ai_options", defaultString(novel.AIOptions, "{}"))
	record.Set("translation_options", defaultString(novel.TranslationOptions, "{}"))
	record.Set("cleanup_rules", defaultString(novel.CleanupRules, "[]"))
	record.Set("url", novel.URL)
	record.Set("custom_commands", novel.CustomCommands)
	record.Set("status", normalizeNovelStatus(novel.Status))
	record.Set("tags", jsonString(parseNovelTagsJSON(novel.Tags), "[]"))
	record.Set("is_public", novel.IsPublic)
	record.Set("chapter_count", novel.ChapterCount)
	record.Set("translated_count", novel.TranslatedCount)
	record.Set("completed_count", novel.CompletedCount)
	record.Set("original_char_count", novel.OriginalCharCount)
	record.Set("translated_char_count", novel.TranslatedCharCount)
	record.Set("refined_char_count", novel.RefinedCharCount)
	record.Set("total_char_count", novel.TotalCharCount)
	record.Set("max_chapter_order", novel.MaxChapterOrder)
	record.Set("last_checked_at", novel.LastCheckedAt)
	record.Set("last_check_new_chapters", novel.LastCheckNewChapters)
}

// ---------------------------------------------------------------------------
// Comics mapping (mirror of the novel mapping for the comics media tree).
// ---------------------------------------------------------------------------

func (s *Store) comicFromRecord(record *core.Record) Comic {
	coverFile := firstString(record.GetStringSlice("cover"))
	thumbFile := firstString(record.GetStringSlice("thumbnail"))
	return Comic{
		ID:                   record.Id,
		OwnerID:              record.GetString("owner"),
		SourceLanguage:       record.GetString("source_language"),
		TargetLanguage:       record.GetString("target_language"),
		SourceTitle:          record.GetString("source_title"),
		SourceAuthor:         record.GetString("source_author"),
		SourceDescription:    record.GetString("source_description"),
		SourceSeries:         record.GetString("source_series"),
		SourceNumber:         record.GetString("source_number"),
		TargetTitle:          record.GetString("target_title"),
		TargetAuthor:         record.GetString("target_author"),
		TargetDescription:    record.GetString("target_description"),
		TargetSeries:         record.GetString("target_series"),
		TargetNumber:         record.GetString("target_number"),
		Notes:                record.GetString("notes"),
		URL:                  record.GetString("url"),
		Status:               normalizeComicStatus(record.GetString("status")),
		Tags:                 jsonString(parseComicTagsJSON(record.GetString("tags")), "[]"),
		CoverFile:            coverFile,
		CoverPath:            comicCoverURL(record.Id, coverFile),
		ThumbnailFile:        thumbFile,
		ThumbnailPath:        comicCoverURL(record.Id, thumbFile),
		IsPublic:             record.GetBool("is_public"),
		ChapterCount:         asInt(record.GetFloat("chapter_count"), 0),
		DownloadedCount:      asInt(record.GetFloat("downloaded_count"), 0),
		TranslatedCount:      asInt(record.GetFloat("translated_count"), 0),
		Glossary:             defaultString(record.GetString("glossary"), "[]"),
		AIOptions:            record.GetString("ai_options"),
		MangaOptions:         record.GetString("manga_options"),
		MaxChapterOrder:      asInt(record.GetFloat("max_chapter_order"), 0),
		LastCheckedAt:        record.GetString("last_checked_at"),
		LastCheckNewChapters: asInt(record.GetFloat("last_check_new_chapters"), 0),
		CreatedAt:            record.GetString("created"),
		UpdatedAt:            record.GetString("updated"),
	}
}

func applyComicToRecord(record *core.Record, comic *Comic) {
	record.Set("source_language", comic.SourceLanguage)
	record.Set("target_language", comic.TargetLanguage)
	record.Set("source_title", comic.SourceTitle)
	record.Set("source_author", comic.SourceAuthor)
	record.Set("source_description", comic.SourceDescription)
	record.Set("source_series", comic.SourceSeries)
	record.Set("source_number", comic.SourceNumber)
	record.Set("target_title", comic.TargetTitle)
	record.Set("target_author", comic.TargetAuthor)
	record.Set("target_description", comic.TargetDescription)
	record.Set("target_series", comic.TargetSeries)
	record.Set("target_number", comic.TargetNumber)
	record.Set("notes", comic.Notes)
	record.Set("url", comic.URL)
	record.Set("status", normalizeComicStatus(comic.Status))
	record.Set("tags", jsonString(parseComicTagsJSON(comic.Tags), "[]"))
	record.Set("is_public", comic.IsPublic)
	if comic.Glossary != "" {
		record.Set("glossary", comic.Glossary)
	}
	if comic.AIOptions != "" {
		record.Set("ai_options", comic.AIOptions)
	}
	if comic.MangaOptions != "" {
		record.Set("manga_options", comic.MangaOptions)
	}
}

func comicChapterFromRecord(record *core.Record) ComicChapter {
	pageCount := asInt(record.GetFloat("page_count"), 0)
	return ComicChapter{
		ID:           record.Id,
		ComicID:      record.GetString("comic"),
		ChapterOrder: asInt(record.GetFloat("chapter_order"), 0),
		Position:     asInt(record.GetFloat("position"), 0),
		Excluded:     record.GetBool("excluded"),
		Title:        record.GetString("title"),
		SourceKey:    record.GetString("source_key"),
		PageCount:    pageCount,
		HasPages:     pageCount > 0,
		Status:       defaultString(record.GetString("status"), ComicChapterPending),
		ErrorMessage: record.GetString("error_message"),
		CreatedAt:    record.GetString("created"),
		UpdatedAt:    record.GetString("updated"),
	}
}
