package store

import (
	"errors"
	"fmt"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"translator-server/internal/secure"
)

const (
	UsersCollection                = "users"
	ProvidersCollection            = "providers"
	UserProviderSettingsCollection = "user_provider_settings"
	UserPromptSettingsCollection   = "user_prompt_settings"
	UserTranslationCollection      = "user_translation_settings"
	NovelsCollection               = "novels"
	ChaptersCollection             = "chapters"
	// Comics domain — a parallel media tree to novels/*, namespaced so the
	// two never share a collection (see docs/ui-shell-and-comics-plan.md).
	ComicsCollection               = "comics"
	ComicChaptersCollection        = "comic_chapters"
	ComicPagesCollection           = "comic_pages"
	ComicImagesCollection          = "comic_images"
	ComicReadingProgressCollection = "comic_reading_progress"
	MangaSettingsCollection        = "user_manga_settings"
	JobsCollection                 = "translation_jobs"
	EpubsCollection                = "epubs"
	NovelImagesCollection          = "novel_images"
	ReadingProgressCollection      = "reading_progress"
	WorkerTokensCollection         = "worker_tokens"
	McpTokensCollection            = "mcp_tokens"
	InvitationsCollection          = "invitations"
	SharedProviderKeysCollection   = "shared_provider_keys"
	PromptOverridesCollection      = "prompt_overrides"
	PasswordResetsCollection       = "password_resets"
	AgentSessionsCollection        = "agent_sessions"
)

// ErrEmailTaken is returned when creating a user or invitation for an email
// that is already registered.
var ErrEmailTaken = errors.New("email already registered")

// ErrInvitationUsed is returned when redeeming an invitation that was
// already used. Handlers must NOT distinguish it from ErrNotFound when
// responding to clients, to avoid leaking invitation state.
var ErrInvitationUsed = errors.New("invitation already used")

// ErrInvitationExpired is returned when redeeming an expired invitation.
// Same client-masking rule as ErrInvitationUsed applies.
var ErrInvitationExpired = errors.New("invitation expired")

var ErrNotFound = errors.New("not found")
var ErrForbidden = errors.New("forbidden")

// ErrActiveJobs is returned when an operation (excluding or reordering
// chapters) is rejected because the novel or comic has pending/running jobs
// that are actively downloading or processing chapters.
var ErrActiveJobs = errors.New("active jobs on novel or comic")

// ErrInvalidReorder is returned when a chapter reorder payload is rejected:
// empty, duplicate, foreign, or partial (missing chapters of the work).
var ErrInvalidReorder = errors.New("invalid chapter order list")

type Store struct {
	App       core.App
	Encryptor *secure.Encryptor
}

func New(app core.App, encryptor *secure.Encryptor) *Store {
	return &Store{App: app, Encryptor: encryptor}
}

func (s *Store) EnsureSchema() error {
	users, err := s.ensureUsersCollection()
	if err != nil {
		return err
	}
	providers, err := s.ensureProvidersCollection(users)
	if err != nil {
		return err
	}
	if _, err := s.ensureUserProviderSettingsCollection(users, providers); err != nil {
		return err
	}
	if _, err := s.ensureUserPromptSettingsCollection(users); err != nil {
		return err
	}
	if _, err := s.ensureUserTranslationSettingsCollection(users); err != nil {
		return err
	}
	if _, err := s.ensureMangaSettingsCollection(users); err != nil {
		return err
	}
	novels, err := s.ensureNovelsCollection(users)
	if err != nil {
		return err
	}
	chapters, err := s.ensureChaptersCollection(novels)
	if err != nil {
		return err
	}
	if err := s.migrateChapterCascadeDelete(chapters); err != nil {
		return err
	}
	comics, err := s.ensureComicsCollection(users)
	if err != nil {
		return err
	}
	comicChapters, err := s.ensureComicChaptersCollection(comics)
	if err != nil {
		return err
	}
	if err := s.migrateComicChapterCascadeDelete(comicChapters); err != nil {
		return err
	}
	comicPages, err := s.ensureComicPagesCollection(comics, comicChapters)
	if err != nil {
		return err
	}
	if err := s.migrateComicPagesCascadeDelete(comicPages); err != nil {
		return err
	}
	comicReadingProgress, err := s.ensureComicReadingProgressCollection(users, comics)
	if err != nil {
		return err
	}
	if err := s.migrateComicReadingProgressCascadeDelete(comicReadingProgress); err != nil {
		return err
	}
	jobs, err := s.ensureJobsCollection(users, novels, comics)
	if err != nil {
		return err
	}
	if err := s.migrateJobCascadeDelete(jobs); err != nil {
		return err
	}
	epubs, err := s.ensureEpubsCollection(novels)
	if err != nil {
		return err
	}
	if err := s.migrateEpubCascadeDelete(epubs); err != nil {
		return err
	}
	if _, err := s.ensureNovelImagesCollection(novels, chapters); err != nil {
		return err
	}
	if _, err := s.ensureReadingProgressCollection(users, novels); err != nil {
		return err
	}
	if _, err := s.ensureWorkerTokensCollection(users); err != nil {
		return err
	}
	if _, err := s.ensureMcpTokensCollection(users); err != nil {
		return err
	}
	if _, err := s.ensureInvitationsCollection(users); err != nil {
		return err
	}
	if _, err := s.ensureSharedProviderKeysCollection(users); err != nil {
		return err
	}
	if _, err := s.ensurePromptOverridesCollection(users); err != nil {
		return err
	}
	if _, err := s.ensurePasswordResetsCollection(users); err != nil {
		return err
	}
	if _, err := s.ensureAgentSessionsCollection(users); err != nil {
		return err
	}
	if err := s.seedProviders(); err != nil {
		return err
	}
	return nil
}

func (s *Store) ListPrompts(userID string) ([]Prompt, error) {
	defaults := []Prompt{
		{Key: "translation", Label: "Traducción", Description: "Prompt global para traducción de capítulos.", SystemPrompt: DefaultTranslationSystemPrompt, UserPrompt: DefaultTranslationUserPrompt, Active: 1},
		{Key: "title", Label: "Traducción de Título", Description: "Prompt global para traducción de títulos de capítulo.", SystemPrompt: DefaultTitleTranslationSystemPrompt, UserPrompt: DefaultTitleTranslationUserPrompt, Active: 1},
		{Key: "refine", Label: "Refinamiento", Description: "Prompt global para mejorar traducciones generadas.", SystemPrompt: DefaultRefineSystemPrompt, UserPrompt: DefaultRefineUserPrompt, Active: 1},
		{Key: "check", Label: "Verificación", Description: "Prompt del check con modelo de chat (se omite si hay un modelo de decisión).", SystemPrompt: DefaultCheckSystemPrompt, UserPrompt: DefaultCheckUserPrompt, Active: 1},
		{Key: "glossary", Label: "Glosario", Description: "Prompt global para generar glosario de traducción.", SystemPrompt: DefaultGlossaryPrompt, UserPrompt: "", Active: 1},
	}
	// Admin global overrides form the layer between the embedded defaults and
	// the user's own settings: embedded < admin global < user.
	overrides, err := s.ListPromptOverrides()
	if err != nil {
		return nil, err
	}
	byOverrideKey := map[string]Prompt{}
	for _, item := range overrides {
		byOverrideKey[item.Key] = item
	}
	for i := range defaults {
		if override := byOverrideKey[defaults[i].Key]; override.Key != "" {
			defaults[i].SystemPrompt = defaultString(override.SystemPrompt, defaults[i].SystemPrompt)
			defaults[i].UserPrompt = defaultString(override.UserPrompt, defaults[i].UserPrompt)
		}
	}
	records, err := s.App.FindRecordsByFilter(UserPromptSettingsCollection, "owner = {:owner}", "", 20, 0, dbx.Params{"owner": userID})
	if err != nil {
		return nil, err
	}
	byKey := map[string]*core.Record{}
	for _, record := range records {
		byKey[record.GetString("key")] = record
	}
	out := make([]Prompt, 0, len(defaults))
	for _, item := range defaults {
		if record := byKey[item.Key]; record != nil {
			item.Label = defaultString(record.GetString("label"), item.Label)
			item.Description = defaultString(record.GetString("description"), item.Description)
			item.SystemPrompt = defaultString(record.GetString("system_prompt"), item.SystemPrompt)
			item.UserPrompt = defaultString(record.GetString("user_prompt"), item.UserPrompt)
			if !record.GetBool("active") {
				item.Active = 0
			}
			item.UpdatedAt = record.GetString("updated")
		}
		out = append(out, item)
	}
	return out, nil
}

// DeleteUserPrompt removes the user's override for a prompt key so the admin
// global (or the embedded default when no global exists) applies again.
func (s *Store) DeleteUserPrompt(userID, key string) error {
	record, err := s.App.FindFirstRecordByFilter(UserPromptSettingsCollection, "owner = {:owner} && key = {:key}", dbx.Params{"owner": userID, "key": key})
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(record)
}

func (s *Store) UpsertPrompt(userID string, prompt Prompt) (Prompt, error) {
	record, err := s.App.FindFirstRecordByFilter(UserPromptSettingsCollection, "owner = {:owner} && key = {:key}", dbx.Params{"owner": userID, "key": prompt.Key})
	if err != nil {
		collection, cErr := s.App.FindCollectionByNameOrId(UserPromptSettingsCollection)
		if cErr != nil {
			return Prompt{}, cErr
		}
		record = core.NewRecord(collection)
		record.Set("owner", userID)
		record.Set("key", prompt.Key)
	}
	record.Set("label", prompt.Label)
	record.Set("description", prompt.Description)
	record.Set("system_prompt", prompt.SystemPrompt)
	record.Set("user_prompt", prompt.UserPrompt)
	record.Set("active", prompt.Active != 0)
	if err := s.App.Save(record); err != nil {
		return Prompt{}, err
	}
	list, err := s.ListPrompts(userID)
	if err != nil {
		return Prompt{}, err
	}
	for _, item := range list {
		if item.Key == prompt.Key {
			return item, nil
		}
	}
	return Prompt{}, fmt.Errorf("prompt not found after update")
}
