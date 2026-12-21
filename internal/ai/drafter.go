package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// SetupError is a request the configuration or the item cannot serve (no
// model for a case, no target language). Its message is meant for the user.
type SetupError struct{ Msg string }

func (e *SetupError) Error() string { return e.Msg }

// AnswerError is a model answer that could not be used (e.g. invalid JSON
// twice). Its message is meant for the user.
type AnswerError struct{ Msg string }

func (e *AnswerError) Error() string { return e.Msg }

// Config is the AI configuration, read from settings on every call.
type Config struct {
	BaseURL string
	APIKey  secret.String
	// Models maps a case (CaseTranslate, ...) to its model ID. An empty
	// draft or subtitle model means "same as translation".
	Models map[string]string
	// Reasoning maps a subtitle step (StepTranslate, ...) to its reasoning
	// effort ("" = the model's default).
	Reasoning     map[string]string
	WebSearch     bool
	WebMaxResults int
	// ReviewScope of the subtitle review step: ReviewDoubtful, ReviewFlagged ("") or ReviewAll.
	ReviewScope string
	// Batch: a translation runs through the Batch API by default (ai_subtitle_batch).
	Batch bool
	// Saver maps a subtitle step's case to the model it uses when its own
	// setting is empty (the Saver mix, #90); nil: the subtitle model.
	Saver map[string]string
	// Defaults maps a case to the model it falls back to when its configured
	// model is no longer in the endpoint's model list ("" = the case's
	// parent, as for an empty setting).
	Defaults map[string]string
	// Replaced maps a case whose configured model is no longer listed to that
	// model; its entry in Models then holds the fallback (#81).
	Replaced map[string]string
}

// Model returns the model for a case.
func (c Config) Model(cs string) string {
	if c.Models[cs] == ModelOff {
		return ""
	}
	if m := c.Models[cs]; m != "" {
		return m
	}
	if cs == CaseDraft || cs == CaseSubtitle {
		return c.Models[CaseTranslate]
	}
	if strings.HasPrefix(cs, CaseSubtitle+"_") { // a subtitle step: the Saver mix's model, else the subtitle model
		if m := c.Saver[cs]; m != "" {
			return m
		}
		return c.Model(CaseSubtitle)
	}
	return ""
}

// ModelOff as a model setting turns its case off (an empty setting means
// its default).
const ModelOff = "off"

// ConfigFunc returns the current configuration.
type ConfigFunc func(ctx context.Context) (Config, error)

// Service lists models and drafts text, with SQLite caches for both.
type Service struct {
	db        *sql.DB
	presetsMu sync.Mutex // EnsurePresets: two first calls at once would make the presets twice
	config    ConfigFunc
	NewClient func(baseURL string, apiKey secret.String) *Client
	// ModelsMaxAge is how long the model list stays cached.
	ModelsMaxAge time.Duration
	now          func() time.Time
	// OnJobReady makes a draft of a finished translation job and returns its
	// id, with a note for the job's log ("" for none), such as what became of
	// a translation started to be written to Plex on its own (#138).
	OnJobReady func(ctx context.Context, j Job) (id, note string, err error)
	// PollInterval is how often the job worker polls OpenRouter batches.
	PollInterval time.Duration
	jobs         jobWorker
	// Audio reads a video's audio for a job made from it (#239); the server sets it.
	Audio  AudioReader
	listen listenModels
	warnMu sync.Mutex
	warned map[string]bool // case|model pairs already logged as replaced
}

// NewService returns a Service using the real API.
func NewService(db *sql.DB, config ConfigFunc) *Service {
	return &Service{db: db, config: config, NewClient: NewClient, ModelsMaxAge: 24 * time.Hour, now: time.Now,
		PollInterval: time.Minute, jobs: jobWorker{wake: make(chan struct{}, 1)}}
}

// Config returns the current configuration, with a model the endpoint no
// longer lists replaced by its fallback.
func (s *Service) Config(ctx context.Context) (Config, error) {
	cfg, err := s.config(ctx)
	if err != nil {
		return cfg, err
	}
	s.fallback(ctx, &cfg)
	return cfg, nil
}

// fallback replaces each configured model missing from the cached model list
// (whatever its age; no request is made) by the case's default when that one
// is listed, else by the model the case inherits (a subtitle step: the
// subtitle model). Without a cached list nothing changes.
func (s *Service) fallback(ctx context.Context, cfg *Config) {
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT models FROM ai_models WHERE base_url = ?`, cfg.BaseURL).Scan(&raw); err != nil {
		return
	}
	var models []Model
	if err := json.Unmarshal([]byte(raw), &models); err != nil || len(models) == 0 {
		return
	}
	listed := map[string]bool{}
	for _, m := range models {
		listed[strings.TrimSuffix(m.ID, ":batch")] = true
	}
	for cs, m := range cfg.Saver {
		if !listed[m] && cfg.Models[cs] == "" { // the Saver mix's model left the list: the subtitle model
			if cfg.Replaced == nil {
				cfg.Models, cfg.Replaced = maps.Clone(cfg.Models), map[string]string{}
			}
			cfg.Saver = maps.Clone(cfg.Saver)
			delete(cfg.Saver, cs)
			cfg.Replaced[cs] = m
		}
	}
	for _, cs := range Cases {
		m := cfg.Models[cs]
		if m == "" || m == ModelOff || listed[m] {
			continue
		}
		to := cfg.Defaults[cs]
		if to == m || (to != "" && !listed[to]) {
			if !inherits(cs) {
				continue // nothing better to use: the call fails as before
			}
			to = "" // the model the case inherits
		}
		if cfg.Replaced == nil { // the first change: don't touch the caller's map
			cfg.Models = maps.Clone(cfg.Models)
			cfg.Replaced = map[string]string{}
		}
		cfg.Models[cs] = to
		cfg.Replaced[cs] = m
		s.warnMu.Lock()
		if !s.warned[cs+"|"+m] {
			if s.warned == nil {
				s.warned = map[string]bool{}
			}
			s.warned[cs+"|"+m] = true
			slog.Warn("ai model no longer listed, using the fallback", "case", cs, "model", m, "fallback", cfg.Model(cs))
		}
		s.warnMu.Unlock()
	}
}

// inherits reports whether an empty model setting of the case means another
// case's model.
func inherits(cs string) bool {
	return cs == CaseDraft || cs == CaseSubtitle || strings.HasPrefix(cs, CaseSubtitle+"_")
}

// Client returns a client with the configured key, or ErrNoKey.
func (s *Service) Client(ctx context.Context) (*Client, Config, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return nil, cfg, err
	}
	if !cfg.APIKey.IsSet() {
		return nil, cfg, ErrNoKey
	}
	return s.NewClient(cfg.BaseURL, cfg.APIKey), cfg, nil
}

// Models returns the endpoint's model list, from the cache unless it is
// older than ModelsMaxAge or refresh is set. fetchedAt is RFC 3339.
func (s *Service) Models(ctx context.Context, refresh bool) (models []Model, fetchedAt string, err error) {
	c, cfg, err := s.Client(ctx)
	if err != nil {
		return nil, "", err
	}
	var raw string
	err = s.db.QueryRowContext(ctx, `SELECT models, fetched_at FROM ai_models WHERE base_url = ?`, cfg.BaseURL).
		Scan(&raw, &fetchedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", err
	}
	if err == nil && !refresh {
		if at, perr := time.Parse(time.RFC3339, fetchedAt); perr == nil && s.now().Sub(at) < s.ModelsMaxAge {
			if jerr := json.Unmarshal([]byte(raw), &models); jerr == nil {
				return foldBatch(models), fetchedAt, nil // a list cached before batch prices were folded
			}
		}
	}
	if models, err = c.Models(ctx); err != nil {
		return nil, "", err
	}
	b, err := json.Marshal(models)
	if err != nil {
		return nil, "", err
	}
	fetchedAt = s.now().UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_models (base_url, models, fetched_at) VALUES (?, ?, ?)
		ON CONFLICT(base_url) DO UPDATE SET models = excluded.models, fetched_at = excluded.fetched_at`,
		cfg.BaseURL, string(b), fetchedAt); err != nil {
		return nil, "", err
	}
	return models, fetchedAt, nil
}

// Draftable text fields.
const (
	FieldSummary = "summary"
	FieldTagline = "tagline"
	FieldTitle   = "title"
)

// IsField reports whether f can be drafted.
func IsField(f string) bool { return f == FieldSummary || f == FieldTagline || f == FieldTitle }

// How a draft was made.
const (
	BasisTranslation = "translation" // TMDB's text in another language, translated
	BasisWeb         = "web"         // written from web search results
	BasisMetadata    = "metadata"    // from the title, year and genres only
)

// Source is TMDB's text of the field in one language.
type Source struct {
	Lang string
	Text string
}

// Item is what the model is told about the item. It never holds tokens,
// Plex URLs or file paths.
type Item struct {
	RatingKey        string
	Type             string // movie | show | season | collection
	Title            string
	OriginalTitle    string
	Year             int
	SeasonIndex      int
	ParentTitle      string // the show of a season
	Genres           []string
	GUIDs            []string // imdb://, tmdb://, tvdb:// (others are dropped)
	OriginalLanguage string
	TargetLanguage   string
	// Sources are TMDB's texts of the field in languages other than the target.
	Sources []Source
}

// Options tune one draft request.
type Options struct {
	Web        *bool // nil: the setting
	Regenerate bool  // ignore the cache
}

// Draft is a proposed value for one field. It is never written to Plex by
// this package: the user saves it through the normal edit route.
type Draft struct {
	Field      string     `json:"field"`
	Lang       string     `json:"lang"`
	Text       string     `json:"text"`
	NotFound   bool       `json:"not_found"`
	Basis      string     `json:"basis"`
	SourceLang string     `json:"source_lang,omitempty"`
	Model      string     `json:"model"`
	Citations  []Citation `json:"citations"`
	// Unverified: written from the web, but the model cited no source.
	Unverified bool    `json:"unverified"`
	Cost       float64 `json:"cost"`
	Cached     bool    `json:"cached"`
	CreatedAt  string  `json:"created_at"`
}

// notFound is the answer the model gives when it has nothing reliable.
const notFound = "NOT_FOUND"

// pickSource returns the best source text to translate: TMDB's original
// language first, then English, then the others by language code.
func pickSource(sources []Source, original, target string) (Source, bool) {
	var list []Source
	for _, s := range sources {
		if strings.TrimSpace(s.Text) != "" && s.Lang != target {
			list = append(list, s)
		}
	}
	if len(list) == 0 {
		return Source{}, false
	}
	rank := func(s Source) int {
		switch s.Lang {
		case original:
			return 0
		case "en":
			return 1
		}
		return 2
	}
	slices.SortStableFunc(list, func(a, b Source) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a.Lang, b.Lang)
	})
	return list[0], true
}

// Plan is how a draft will be made: its basis, model and (for a
// translation) the source text.
type Plan struct {
	Basis  string
	Model  string
	Source Source
}

// plan chooses how to draft: translate TMDB's text when there is any, else
// search the web when allowed, else use the metadata only.
func plan(cfg Config, it Item, web bool) Plan {
	if src, ok := pickSource(it.Sources, it.OriginalLanguage, it.TargetLanguage); ok {
		return Plan{Basis: BasisTranslation, Model: cfg.Model(CaseTranslate), Source: src}
	}
	if web {
		return Plan{Basis: BasisWeb, Model: cfg.Model(CaseWeb)}
	}
	return Plan{Basis: BasisMetadata, Model: cfg.Model(CaseDraft)}
}

// Draft proposes a value for field in the item's target language.
func (s *Service) Draft(ctx context.Context, field string, it Item, opt Options) (Draft, error) {
	if !IsField(field) {
		return Draft{}, fmt.Errorf("field %q cannot be drafted", field)
	}
	if it.TargetLanguage == "" {
		return Draft{}, &SetupError{"the library has no target language"}
	}
	c, cfg, err := s.Client(ctx)
	if err != nil {
		return Draft{}, err
	}
	web := cfg.WebSearch
	if opt.Web != nil {
		web = *opt.Web && cfg.WebSearch // a request can turn web search off, not on
	}
	p := plan(cfg, it, web)
	if p.Model == "" {
		return Draft{}, &SetupError{fmt.Sprintf("no AI model is set for %s drafts: pick one in Settings", p.Basis)}
	}
	if !opt.Regenerate {
		if d, ok, err := s.cached(ctx, it.RatingKey, field, it.TargetLanguage, p.Basis); err != nil || ok {
			return d, err
		}
	}

	req := ChatRequest{Model: p.Model, Messages: prompt(field, it, p), Temperature: ptr(0.3), MaxTokens: 1200}
	if p.Basis == BasisWeb {
		n := cfg.WebMaxResults
		if n < 1 || n > 10 {
			n = 5
		}
		req.Plugins = []Plugin{{ID: "web", MaxResults: n}}
	}
	res, err := c.Chat(ctx, req)
	if err != nil {
		return Draft{}, err
	}
	d := Draft{Field: field, Lang: it.TargetLanguage, Basis: p.Basis, SourceLang: p.Source.Lang, Model: res.Model,
		Citations: res.Citations, Cost: res.Cost, CreatedAt: s.now().UTC().Format(time.RFC3339)}
	d.Text = clean(res.Text, field)
	if d.Text == "" || strings.Contains(d.Text, notFound) {
		d.Text, d.NotFound = "", true
	}
	if p.Basis != BasisWeb {
		d.Citations = []Citation{} // only web drafts have sources
	}
	d.Unverified = p.Basis == BasisWeb && !d.NotFound && len(d.Citations) == 0
	return d, s.save(ctx, it.RatingKey, d)
}

func ptr[T any](v T) *T { return &v }

func (s *Service) cached(ctx context.Context, ratingKey, field, lang, basis string) (Draft, bool, error) {
	d := Draft{Field: field, Lang: lang, Basis: basis, Cached: true}
	var cites string
	err := s.db.QueryRowContext(ctx, `SELECT text, not_found, source_lang, model, citations, cost, created_at
		FROM ai_drafts WHERE rating_key = ? AND field = ? AND lang = ? AND basis = ?`, ratingKey, field, lang, basis).
		Scan(&d.Text, &d.NotFound, &d.SourceLang, &d.Model, &cites, &d.Cost, &d.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, false, nil
	}
	if err != nil {
		return Draft{}, false, err
	}
	d.Citations = []Citation{}
	_ = json.Unmarshal([]byte(cites), &d.Citations)
	d.Unverified = basis == BasisWeb && !d.NotFound && len(d.Citations) == 0
	return d, true, nil
}

// DraftsOfItem lists the texts drafted for an item, newest first (no citations).
func (s *Service) DraftsOfItem(ctx context.Context, ratingKey string) ([]Draft, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT field, lang, basis, text, not_found, source_lang, model, cost, created_at
		FROM ai_drafts WHERE rating_key = ? ORDER BY created_at DESC`, ratingKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Draft{}
	for rows.Next() {
		var d Draft
		if err := rows.Scan(&d.Field, &d.Lang, &d.Basis, &d.Text, &d.NotFound, &d.SourceLang, &d.Model, &d.Cost, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TypicalCosts is what one draft per basis, and one logo ("logo"), cost on
// average over the last 20 (USD). A kind never made is absent.
func (s *Service) TypicalCosts(ctx context.Context) (map[string]float64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, AVG(cost) FROM (
			SELECT basis AS kind, cost, ROW_NUMBER() OVER (PARTITION BY basis ORDER BY created_at DESC) AS n FROM ai_drafts WHERE cost > 0
			UNION ALL
			SELECT 'logo', cost, ROW_NUMBER() OVER (ORDER BY created_at DESC) FROM ai_logos WHERE cost > 0
		) WHERE n <= 20 GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]float64{}
	for rows.Next() {
		var kind string
		var cost float64
		if err := rows.Scan(&kind, &cost); err != nil {
			return nil, err
		}
		out[kind] = cost
	}
	return out, rows.Err()
}

func (s *Service) save(ctx context.Context, ratingKey string, d Draft) error {
	cites, err := json.Marshal(d.Citations)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO ai_drafts
			(rating_key, field, lang, basis, text, not_found, source_lang, model, citations, cost, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(rating_key, field, lang, basis) DO UPDATE SET text = excluded.text,
			not_found = excluded.not_found, source_lang = excluded.source_lang, model = excluded.model,
			citations = excluded.citations, cost = excluded.cost, created_at = excluded.created_at`,
		ratingKey, d.Field, d.Lang, d.Basis, d.Text, d.NotFound, d.SourceLang, d.Model, string(cites), d.Cost, d.CreatedAt)
	return err
}

// clean strips what models add around the answer: quotes, a "Summary:"
// label, Markdown emphasis, and (for one-line fields) extra lines.
func clean(s, field string) string {
	s = strings.Trim(strings.TrimSpace(s), "*_")
	for _, label := range []string{"summary:", "tagline:", "title:", "résumé :", "résumé:"} {
		if len(s) > len(label) && strings.EqualFold(s[:len(label)], label) {
			s = strings.TrimSpace(strings.TrimLeft(s[len(label):], "*_"))
		}
	}
	s = strings.Trim(s, "*_")
	if field != FieldSummary {
		s, _, _ = strings.Cut(s, "\n")
	}
	s = strings.TrimSpace(s)
	for _, q := range [][2]string{{`"`, `"`}, {"“", "”"}, {"«", "»"}, {"'", "'"}} {
		if strings.HasPrefix(s, q[0]) && strings.HasSuffix(s, q[1]) && len(s) > len(q[0])+len(q[1]) {
			s = strings.TrimSpace(s[len(q[0]) : len(s)-len(q[1])])
		}
	}
	return s
}

var fieldText = map[string]string{
	FieldSummary: "summary (plot synopsis, 3 to 6 sentences, under 900 characters, no spoilers of the ending)",
	FieldTagline: "tagline (one short catchy line, under 100 characters)",
	FieldTitle:   "title (the official title used in that language; keep the original title if it was released under it)",
}

var typeText = map[string]string{"movie": "film", "show": "TV series", "season": "TV series season", "collection": "film collection"}

// describe identifies the item for the model (and the web search).
func describe(it Item) string {
	var b strings.Builder
	kind := typeText[it.Type]
	if kind == "" {
		kind = it.Type
	}
	if it.Type == "season" && it.ParentTitle != "" {
		fmt.Fprintf(&b, "Season %d of the TV series %q", it.SeasonIndex, it.ParentTitle)
	} else {
		fmt.Fprintf(&b, "The %s %q", kind, it.Title)
	}
	if it.Year > 0 {
		fmt.Fprintf(&b, " (%d)", it.Year)
	}
	b.WriteString(".\n")
	if it.OriginalTitle != "" && it.OriginalTitle != it.Title {
		fmt.Fprintf(&b, "Original title: %s\n", it.OriginalTitle)
	}
	if it.OriginalLanguage != "" {
		fmt.Fprintf(&b, "Original language: %s\n", it.OriginalLanguage)
	}
	if len(it.Genres) > 0 {
		fmt.Fprintf(&b, "Genres: %s\n", strings.Join(it.Genres, ", "))
	}
	for _, g := range it.GUIDs {
		scheme, id, ok := strings.Cut(g, "://")
		if !ok || id == "" {
			continue
		}
		switch scheme {
		case "imdb":
			fmt.Fprintf(&b, "IMDb ID: %s\n", id)
		case "tmdb":
			fmt.Fprintf(&b, "TMDB ID: %s\n", id)
		case "tvdb":
			fmt.Fprintf(&b, "TVDB ID: %s\n", id)
		}
	}
	return b.String()
}

func prompt(field string, it Item, p Plan) []Message {
	lang := strconv.Quote(it.TargetLanguage)
	sys := "You write metadata for a media library. Answer with the requested text only: no label, no quotes, " +
		"no Markdown, no comment. Write in the language with ISO 639-1 code " + lang + "."
	var user strings.Builder
	user.WriteString(describe(it))
	switch p.Basis {
	case BasisTranslation:
		sys += " Translate faithfully; keep names as they are known in that language."
		fmt.Fprintf(&user, "\nTranslate this %s from %q into %s:\n\n%s", fieldText[field], p.Source.Lang, lang, p.Source.Text)
	case BasisWeb:
		sys += " Use the web search results to identify this exact work (check the year and the IDs). " +
			"Write the text in your own words: never copy a source verbatim. If the results don't clearly match " +
			"this work, or say nothing useful, answer exactly " + notFound + "."
		fmt.Fprintf(&user, "\nWrite its %s in %s.", fieldText[field], lang)
	default:
		sys += " Use only facts you are sure of about this exact work. If you don't know it well enough, " +
			"answer exactly " + notFound + "."
		fmt.Fprintf(&user, "\nWrite its %s in %s.", fieldText[field], lang)
	}
	return []Message{{Role: "system", Content: sys}, {Role: "user", Content: user.String()}}
}
