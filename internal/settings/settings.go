// Package settings provides typed, validated application settings.
//
// A setting's effective value comes from, in order of precedence:
//  1. its environment variable (if defined and set) — read-only in the UI,
//  2. the value saved in SQLite from the UI,
//  3. its default.
//
// Secret settings are write-only through the API: their value is never
// returned, logged or included in errors.
package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// Source tells where a setting's effective value comes from.
type Source string

// Possible setting sources.
const (
	SourceDefault Source = "default"
	SourceDB      Source = "db"
	SourceEnv     Source = "env"
)

// Definition describes one known setting.
type Definition struct {
	Key         string
	Env         string // environment variable that overrides the stored value ("" for none)
	Secret      bool
	Default     string
	Description string
	Validate    func(string) error // optional; called on non-empty values
	// Options names where the UI gets the setting's choices from, e.g.
	// OptionsAIModels for a model dropdown ("" = free text).
	Options string
}

// OptionsAIModels marks a setting picked from the AI provider's model list.
const OptionsAIModels = "ai_models"

// Key names, for use by other packages.
const (
	KeyTMDBToken       = "tmdb_token"
	KeyFanartAPIKey    = "fanart_api_key"
	KeyFanartClientKey = "fanart_client_key"
	KeyLogLevel        = "log_level"

	KeyOpenRouterAPIKey  = "openrouter_api_key"
	KeyOpenRouterBaseURL = "openrouter_base_url"
	KeyAIModelTranslate  = "ai_model_translate"
	KeyAIModelWeb        = "ai_model_web"
	KeyAIModelDraft      = "ai_model_draft"
	KeyAIModelLogo       = "ai_model_logo"
	KeyAIModelSubtitle   = "ai_model_subtitle"
	KeyAIModelImageText  = "ai_model_image_text"
	// Subtitle translation steps (#40): a model and a reasoning effort each.
	KeyAIModelSubtitlePrepare       = "ai_model_subtitle_prepare"
	KeyAIModelSubtitleTranslate     = "ai_model_subtitle_translate"
	KeyAIModelSubtitleReview        = "ai_model_subtitle_review"
	KeyAIModelSubtitleEscalate      = "ai_model_subtitle_escalate"
	KeyAIReasoningSubtitlePrepare   = "ai_reasoning_subtitle_prepare"
	KeyAIReasoningSubtitleTranslate = "ai_reasoning_subtitle_translate"
	KeyAIReasoningSubtitleReview    = "ai_reasoning_subtitle_review"
	KeyAIReasoningSubtitleEscalate  = "ai_reasoning_subtitle_escalate"
	KeyAISubtitleReviewScope        = "ai_subtitle_review_scope"
	KeyAISubtitleMix                = "ai_subtitle_mix"
	KeyAISubtitleBatch              = "ai_subtitle_batch"
	KeyAIWebSearch                  = "ai_web_search"
	KeyAIWebMaxResults              = "ai_web_max_results"

	KeySubtitleReferenceLangs = "subtitle_reference_langs"
	KeySubtitleSyncThreshold  = "subtitle_sync_threshold"
	KeySubtitleAIChecksMin    = "subtitle_ai_checks_min"
	KeySubtitleSkipAudio      = "subtitle_skip_audio"

	KeyOpenSubtitlesAPIKey   = "opensubtitles_api_key"
	KeyOpenSubtitlesUsername = "opensubtitles_username"
	KeyOpenSubtitlesPassword = "opensubtitles_password"

	KeyArtLangsPoster     = "art_langs_poster"
	KeyArtLangsBackground = "art_langs_background"
	KeyArtLangsLogo       = "art_langs_logo"
	KeyArtLangsSquare     = "art_langs_square"
)

// DefaultOpenRouterBaseURL is the OpenRouter API root.
const DefaultOpenRouterBaseURL = "https://openrouter.ai/api/v1"

// Default AI models. A configured model that OpenRouter no longer lists falls
// back to these (#81).
const (
	DefaultAIModelTranslate = "google/gemini-3.1-flash-lite"
	DefaultAIModelWeb       = "openai/gpt-4.1-mini"
	DefaultAIModelLogo      = "google/gemini-2.5-flash-image"
	// DefaultAIModelImageText reads PGS subtitle pictures (#104): cheap, and it takes images.
	DefaultAIModelImageText = "google/gemini-3.1-flash-lite"
	// The Saver mix of the subtitle translation steps (#90, as metadatarr-ios#59),
	// used by a step whose model is empty while ai_subtitle_mix is saver: a
	// strong model where the output is small (bible, review), a cheap one for
	// the translation itself.
	DefaultAIModelSubtitleStrong = "anthropic/claude-sonnet-5.5"
	DefaultAIModelSubtitleCheap  = "anthropic/claude-haiku-5.5"
)

// Definitions is the registry of every setting the application knows about.
var Definitions = []Definition{
	{
		Key:         KeyTMDBToken,
		Env:         "TMDB_TOKEN",
		Secret:      true,
		Description: "TMDB API Read Access Token (v4 bearer token).",
	},
	{
		Key:         KeyFanartAPIKey,
		Env:         "METADATARR_FANART_API_KEY",
		Secret:      true,
		Description: "fanart.tv project API key. Leave empty to use TMDB only.",
	},
	{
		Key:         KeyFanartClientKey,
		Env:         "METADATARR_FANART_CLIENT_KEY",
		Secret:      true,
		Description: "Optional fanart.tv personal API key: new artwork reaches you sooner.",
	},
	{
		Key:         KeyLogLevel,
		Env:         "METADATARR_LOG_LEVEL",
		Default:     "info",
		Description: "Log verbosity: debug, info, warn or error.",
		Validate:    oneOf("debug", "info", "warn", "error"),
	},
	{
		Key:         KeyOpenRouterAPIKey,
		Env:         "METADATARR_OPENROUTER_API_KEY",
		Secret:      true,
		Description: "OpenRouter API key, for AI drafts of missing text and sharper logos. Leave empty to turn AI assist off.",
	},
	{
		Key:         KeyOpenRouterBaseURL,
		Env:         "METADATARR_OPENROUTER_BASE_URL",
		Default:     DefaultOpenRouterBaseURL,
		Description: "OpenRouter-compatible API root (an OpenAI-compatible gateway also works).",
		Validate:    httpURL,
	},
	{
		Key:         KeyAIModelTranslate,
		Env:         "METADATARR_AI_MODEL_TRANSLATE",
		Default:     DefaultAIModelTranslate,
		Description: "Model that translates TMDB's text into the target language.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIModelWeb,
		Env:         "METADATARR_AI_MODEL_WEB",
		Default:     DefaultAIModelWeb,
		Description: "Model that writes a description from a web search.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIModelDraft,
		Env:         "METADATARR_AI_MODEL_DRAFT",
		Description: "Model that drafts text from the metadata only (web search off). Empty = same as the translation model.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIModelLogo,
		Env:         "METADATARR_AI_MODEL_LOGO",
		Default:     DefaultAIModelLogo,
		Description: "Image model for AI logos: redraws a logo larger or in another language, or from the poster (takes and returns an image). off turns AI logos off.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIModelImageText,
		Env:         "METADATARR_AI_MODEL_IMAGE_TEXT",
		Default:     DefaultAIModelImageText,
		Description: "Model that reads the text of image subtitles (PGS) from their pictures, on a click (#104); it must take images. off turns it off.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIModelSubtitle,
		Env:         "METADATARR_AI_MODEL_SUBTITLE",
		Description: "Subtitle studio: model that translates a reference subtitle and checks that a subtitle matches the film. Empty = same as the translation model.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIModelSubtitlePrepare,
		Env:         "METADATARR_AI_MODEL_SUBTITLE_PREPARE",
		Description: "Subtitle translation, prepare step: reads the whole script once and writes the translation bible (characters, tu/vous, glossary), reused by every episode of a show's season. Empty = the Saver mix's model (ai_subtitle_mix saver) or the subtitle model (custom); off skips the step.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIReasoningSubtitlePrepare,
		Env:         "METADATARR_AI_REASONING_SUBTITLE_PREPARE",
		Default:     "low",
		Description: "Subtitle translation, prepare step: reasoning effort (default = the model's own, none, low, medium or high). Reasoning tokens are billed as output.",
		Validate:    oneOf("default", "none", "low", "medium", "high"),
	},
	{
		Key:         KeyAIModelSubtitleTranslate,
		Env:         "METADATARR_AI_MODEL_SUBTITLE_TRANSLATE",
		Description: "Subtitle translation, translate step: translates the script in chunks of 100 cues; most of the output tokens, so most of the cost. Empty = the Saver mix's model (ai_subtitle_mix saver) or the subtitle model (custom); off skips the step.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIReasoningSubtitleTranslate,
		Env:         "METADATARR_AI_REASONING_SUBTITLE_TRANSLATE",
		Default:     "none",
		Description: "Subtitle translation, translate step: reasoning effort (default = the model's own, none, low, medium or high). Reasoning tokens are billed as output.",
		Validate:    oneOf("default", "none", "low", "medium", "high"),
	},
	{
		Key:         KeyAIModelSubtitleReview,
		Env:         "METADATARR_AI_MODEL_SUBTITLE_REVIEW",
		Description: "Subtitle translation, review step: reviews the draft against the script and returns corrections only, on the doubtful cues by default (ai_subtitle_review_scope). Empty = the Saver mix's model (ai_subtitle_mix saver) or the subtitle model (custom); off skips the step.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIReasoningSubtitleReview,
		Env:         "METADATARR_AI_REASONING_SUBTITLE_REVIEW",
		Default:     "none",
		Description: "Subtitle translation, review step: reasoning effort (default = the model's own, none, low, medium or high). Reasoning tokens are billed as output.",
		Validate:    oneOf("default", "none", "low", "medium", "high"),
	},
	{
		Key:         KeyAIModelSubtitleEscalate,
		Env:         "METADATARR_AI_MODEL_SUBTITLE_ESCALATE",
		Description: "Subtitle translation, escalate step: rewrites the cues that still break a subtitle rule after the review. Empty = the Saver mix's model (ai_subtitle_mix saver) or the subtitle model (custom); off skips the step.",
		Options:     OptionsAIModels,
	},
	{
		Key:         KeyAIReasoningSubtitleEscalate,
		Env:         "METADATARR_AI_REASONING_SUBTITLE_ESCALATE",
		Default:     "none",
		Description: "Subtitle translation, escalate step: reasoning effort (default = the model's own, none, low, medium or high). Reasoning tokens are billed as output.",
		Validate:    oneOf("default", "none", "low", "medium", "high"),
	},
	{
		Key:         KeyAISubtitleMix,
		Env:         "METADATARR_AI_SUBTITLE_MIX",
		Default:     "saver",
		Description: "Subtitle translation: saver = a step with no model of its own uses the Saver mix (Claude Sonnet 5.5 prepares, reviews and escalates, Claude Haiku 5.5 translates); custom = it uses the subtitle model.",
		Validate:    oneOf("saver", "custom"),
	},
	{
		Key:         KeyAISubtitleBatch,
		Env:         "METADATARR_AI_SUBTITLE_BATCH",
		Default:     "on",
		Description: "Subtitle translation: on = a translation runs through OpenRouter's Batch API by default (about half the price, usually minutes, up to 24 h); off = at once. The studio can still pick the other for one job.",
		Validate:    oneOf("on", "off"),
	},
	{
		Key:         KeyAISubtitleReviewScope,
		Env:         "METADATARR_AI_SUBTITLE_REVIEW_SCOPE",
		Default:     "doubtful",
		Description: "Subtitle translation, review step: doubtful = only the cues a check flagged as missing, untranslated, a glossary term not used or over 20 characters per second, errors fixed but no rewording (cheapest); flagged = every flagged cue plus 1 in 20; all = every cue.",
		Validate:    oneOf("doubtful", "flagged", "all"),
	},
	{
		Key:         KeyAIWebSearch,
		Env:         "METADATARR_AI_WEB_SEARCH",
		Default:     "on",
		Description: "Let AI drafts search the web when TMDB has no text: on or off.",
		Validate:    oneOf("on", "off"),
	},
	{
		Key:         KeyAIWebMaxResults,
		Env:         "METADATARR_AI_WEB_MAX_RESULTS",
		Default:     "5",
		Description: "Web results passed to the model (1-10); each one adds cost.",
		Validate:    intBetween(1, 10),
	},
	{
		Key:         KeySubtitleReferenceLangs,
		Env:         "METADATARR_SUBTITLE_REFERENCE_LANGS",
		Default:     "en",
		Description: "Subtitle studio: languages of the subtitle track used as the timing reference, in order of preference, e.g. en,es.",
		Validate:    langList,
	},
	{
		Key:         KeySubtitleSyncThreshold,
		Env:         "METADATARR_SUBTITLE_SYNC_THRESHOLD",
		Default:     "80",
		Description: "Subtitle studio: sync quality (0–100) below which a subtitle is shown as poor and needs an explicit override to be saved to Plex.",
		Validate:    intBetween(0, 100),
	},
	{
		Key:         KeySubtitleAIChecksMin,
		Env:         "METADATARR_SUBTITLE_AI_CHECKS_MIN",
		Default:     "85",
		Description: "AI checks: the score from which a subtitle is written to Plex without a review (70–100): a download from Find subtitles or an AI translation started from the list, scored the same way: its sync and the AI's confidence that its lines are the same as the reference. Below it, the file waits for review.",
		Validate:    intBetween(70, 100),
	},
	{
		Key:         KeySubtitleSkipAudio,
		Env:         "METADATARR_SUBTITLE_SKIP_AUDIO",
		Default:     "off",
		Description: "Subtitle studio: on = a video with an audio track in its library's language is skipped (no need for subtitles): it leaves the list's Needs attention filter and Find subtitles, and stays in the list under Ignored.",
		Validate:    oneOf("on", "off"),
	},
	{
		Key:         KeyOpenSubtitlesAPIKey,
		Env:         "METADATARR_OPENSUBTITLES_API_KEY",
		Secret:      true,
		Description: "Subtitle studio: OpenSubtitles.com API key, to search it as a subtitle source. Leave empty to use Plex's own search only.",
	},
	{
		Key:         KeyOpenSubtitlesUsername,
		Env:         "METADATARR_OPENSUBTITLES_USERNAME",
		Secret:      true,
		Description: "Subtitle studio: OpenSubtitles.com username. With the password, downloads count against your account's daily quota (shown in the studio).",
	},
	{
		Key:         KeyOpenSubtitlesPassword,
		Env:         "METADATARR_OPENSUBTITLES_PASSWORD",
		Secret:      true,
		Description: "Subtitle studio: OpenSubtitles.com password.",
	},
	artLangs(KeyArtLangsPoster, "METADATARR_ART_LANGS_POSTER", "posters"),
	artLangs(KeyArtLangsBackground, "METADATARR_ART_LANGS_BACKGROUND", "backgrounds"),
	artLangs(KeyArtLangsLogo, "METADATARR_ART_LANGS_LOGO", "logos"),
	artLangs(KeyArtLangsSquare, "METADATARR_ART_LANGS_SQUARE", "square art"),
}

// artLangs is the item page's language filter for one kind of provider artwork.
func artLangs(key, env, what string) Definition {
	return Definition{
		Key:         key,
		Env:         env,
		Description: "Languages of the TMDB / fanart.tv " + what + " shown on the item page, e.g. fr,en,none (none = no text). Empty = all.",
		Validate:    langList,
	}
}

var langCode = regexp.MustCompile(`^[a-z]{2,3}$`)

// langList accepts a comma-separated list of language codes and "none".
func langList(v string) error {
	for _, l := range strings.Split(v, ",") {
		if l != "none" && !langCode.MatchString(l) {
			return errors.New("must be comma-separated language codes (e.g. fr,en) or none")
		}
	}
	return nil
}

func httpURL(v string) error {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("must be an http(s) URL")
	}
	return nil
}

func intBetween(lo, hi int) func(string) error {
	return func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < lo || n > hi {
			return fmt.Errorf("must be a number from %d to %d", lo, hi)
		}
		return nil
	}
}

func oneOf(allowed ...string) func(string) error {
	return func(v string) error {
		if !slices.Contains(allowed, v) {
			return fmt.Errorf("must be one of %v", allowed)
		}
		return nil
	}
}

// Errors returned by Update.
var (
	ErrUnknownKey = errors.New("unknown setting")
	ErrReadOnly   = errors.New("setting is set by an environment variable and cannot be changed")
)

// FieldError wraps a validation failure for one key. Its message never
// contains the submitted value.
type FieldError struct {
	Key string
	Err error
}

func (e *FieldError) Error() string { return fmt.Sprintf("setting %q: %v", e.Key, e.Err) }
func (e *FieldError) Unwrap() error { return e.Err }

// View is the API representation of a setting. Value is nil for secrets.
type View struct {
	Key         string  `json:"key"`
	Description string  `json:"description"`
	Secret      bool    `json:"secret"`
	Value       *string `json:"value"`
	IsSet       bool    `json:"is_set"`
	Source      Source  `json:"source"`
	ReadOnly    bool    `json:"read_only"`
	Env         string  `json:"env,omitempty"`
	Default     string  `json:"default,omitempty"`
	Options     string  `json:"options,omitempty"`
}

// Service reads and writes settings.
type Service struct {
	db        *sql.DB
	lookupEnv func(string) (string, bool)
}

// New returns a Service backed by db that reads overrides from the process
// environment.
func New(db *sql.DB) *Service {
	return &Service{db: db, lookupEnv: os.LookupEnv}
}

// NewWithEnv is like New but with an injectable environment, for tests.
func NewWithEnv(db *sql.DB, lookupEnv func(string) (string, bool)) *Service {
	return &Service{db: db, lookupEnv: lookupEnv}
}

func lookup(key string) (Definition, bool) {
	for _, d := range Definitions {
		if d.Key == key {
			return d, true
		}
	}
	return Definition{}, false
}

func (s *Service) envValue(d Definition) (string, bool) {
	if d.Env == "" {
		return "", false
	}
	v, ok := s.lookupEnv(d.Env)
	if !ok || v == "" {
		return "", false
	}
	return v, true
}

func (s *Service) stored(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Service) resolve(d Definition, stored map[string]string) (string, Source) {
	if v, ok := s.envValue(d); ok {
		return v, SourceEnv
	}
	if v, ok := stored[d.Key]; ok {
		return v, SourceDB
	}
	return d.Default, SourceDefault
}

// Get returns the effective value of a non-secret setting.
func (s *Service) Get(ctx context.Context, key string) (string, error) {
	d, ok := lookup(key)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrUnknownKey, key)
	}
	if d.Secret {
		return "", fmt.Errorf("setting %q is secret: use GetSecret", key)
	}
	stored, err := s.stored(ctx)
	if err != nil {
		return "", err
	}
	v, _ := s.resolve(d, stored)
	return v, nil
}

// GetSecret returns the effective value of a secret setting, wrapped so that
// it cannot be logged or serialised by accident.
func (s *Service) GetSecret(ctx context.Context, key string) (secret.String, error) {
	d, ok := lookup(key)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrUnknownKey, key)
	}
	if !d.Secret {
		return "", fmt.Errorf("setting %q is not secret: use Get", key)
	}
	stored, err := s.stored(ctx)
	if err != nil {
		return "", err
	}
	v, _ := s.resolve(d, stored)
	return secret.String(v), nil
}

// List returns every known setting, with secret values redacted.
func (s *Service) List(ctx context.Context) ([]View, error) {
	stored, err := s.stored(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]View, 0, len(Definitions))
	for _, d := range Definitions {
		v, src := s.resolve(d, stored)
		view := View{
			Key:         d.Key,
			Description: d.Description,
			Secret:      d.Secret,
			IsSet:       v != "",
			Source:      src,
			ReadOnly:    src == SourceEnv,
			Env:         d.Env,
			Default:     d.Default,
			Options:     d.Options,
		}
		if !d.Secret {
			val := v
			view.Value = &val
		}
		views = append(views, view)
	}
	return views, nil
}

// Update saves the given settings atomically. A nil or empty value removes the
// stored value so the setting falls back to its default. Either every change
// is applied or none is.
func (s *Service) Update(ctx context.Context, changes map[string]*string) error {
	// Validate everything first.
	for key, val := range changes {
		d, ok := lookup(key)
		if !ok {
			return &FieldError{Key: key, Err: ErrUnknownKey}
		}
		if _, env := s.envValue(d); env {
			return &FieldError{Key: key, Err: ErrReadOnly}
		}
		if val != nil && *val != "" && d.Validate != nil {
			if err := d.Validate(*val); err != nil {
				return &FieldError{Key: key, Err: err}
			}
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for key, val := range changes {
		if val == nil || *val == "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
				return fmt.Errorf("clear setting %q: %w", key, err)
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value,
				updated_at = strftime('%Y-%m-%dT%H:%M:%SZ','now')`, key, *val); err != nil {
			return fmt.Errorf("save setting %q: %w", key, err)
		}
	}
	return tx.Commit()
}
