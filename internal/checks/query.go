package checks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// ErrInvalidFilter is returned for unknown filter values.
var ErrInvalidFilter = errors.New("invalid filter")

// Item is an item with its TMDB link and health.
type Item struct {
	RatingKey   string `json:"rating_key"`
	LibraryKey  string `json:"library_key"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Year        int    `json:"year"`
	ScannedAt   string `json:"scanned_at"`             // busts the cached thumbnail after an edit
	ParentTitle string `json:"parent_title,omitempty"` // show title, for seasons and episodes
	SeasonIndex int    `json:"season_index,omitempty"` // an episode's season number
	// EpisodeIndex is an episode's number; Missing counts a season's episodes
	// that TMDB has and Plex doesn't (aired, specials excluded), in show details.
	EpisodeIndex int               `json:"episode_index,omitempty"`
	Missing      int               `json:"missing_episodes,omitempty"`
	Link         tmdb.LinkView     `json:"link"`
	Score        *float64          `json:"score"` // nil: not computed or no applicable check
	Failing      []string          `json:"failing"`
	Results      map[string]Result `json:"results"` // pass | fail per enabled check; absent: n/a
	// Resolution describes the low-resolution images (failing resolution
	// checks), per kind: poster, background, logo.
	Resolution map[string]Resolution `json:"resolution,omitempty"`
}

// lowResImages selects the provider images of items failing a resolution
// check (to count sharper alternatives); '[]' for the others.
var lowResImages = func() string {
	ids := []string{}
	for _, c := range Catalog {
		if c.ImageKind != "" {
			ids = append(ids, "'"+c.ID+"'")
		}
	}
	failing := `EXISTS (SELECT 1 FROM item_checks c WHERE c.rating_key = i.rating_key AND c.result = 'fail'
		AND c.check_id IN (` + strings.Join(ids, ", ") + `))`
	return `CASE WHEN ` + failing + ` THEN COALESCE((SELECT en.images FROM tmdb_entities en
			WHERE t.status = 'linked' AND en.kind = t.tmdb_kind AND en.tmdb_id = t.tmdb_id
			AND en.season_number = t.season_number), '[]') ELSE '[]' END,
		CASE WHEN ` + failing + ` THEN COALESCE((SELECT fe.images FROM fanart_links fl
			JOIN fanart_entities fe ON fe.kind = fl.kind AND fe.fanart_id = fl.fanart_id
			WHERE fl.rating_key = i.rating_key), '[]') ELSE '[]' END`
}()

// ScoreBuckets are the completion ranges lists can be filtered by.
var ScoreBuckets = []string{"full", "high", "mid", "low", "none"}

// scoreBucket maps h.score to a ScoreBuckets entry.
const scoreBucket = `CASE WHEN h.score IS NULL THEN 'none' WHEN h.score >= 100 THEN 'full'
	WHEN h.score >= 80 THEN 'high' WHEN h.score >= 50 THEN 'mid' ELSE 'low' END`

// Filter selects items. Empty fields do not filter. Type "" means movies,
// shows and collections (not seasons or episodes). Failing lists check IDs that must all
// fail. Score is a ScoreBuckets entry. Sort is "title" (default), "score"
// (worst first), "added" (Plex added date, newest first), or any prefixed
// with "-" to reverse it.
type Filter struct {
	Library string
	Parent  string // a show's rating key: its seasons; a season's: its episodes
	Type    string
	Link    string
	Failing []string
	Query   string
	Score   string
	Sort    string
	Limit   int
	Offset  int
}

func (f Filter) where() (string, []any, error) {
	conds := []string{}
	args := []any{}
	if f.Parent != "" {
		conds = append(conds, `i.parent_key = ?`)
		args = append(args, f.Parent)
	}
	if f.Library != "" {
		conds = append(conds, `i.library_key = ?`)
		args = append(args, f.Library)
	}
	switch f.Type {
	case "":
		conds = append(conds, `i.type IN ('movie', 'show', 'collection')`)
	case "movie", "show", "season", "collection", "episode":
		conds = append(conds, `i.type = ?`)
		args = append(args, f.Type)
	default:
		return "", nil, fmt.Errorf("%w: type %q", ErrInvalidFilter, f.Type)
	}
	switch f.Link {
	case "":
	case tmdb.StatusPending:
		conds = append(conds, `t.rating_key IS NULL`)
	case tmdb.StatusLinked, tmdb.StatusSuggested, tmdb.StatusUnmatched:
		conds = append(conds, `t.status = ?`)
		args = append(args, f.Link)
	default:
		return "", nil, fmt.Errorf("%w: link %q", ErrInvalidFilter, f.Link)
	}
	for _, id := range f.Failing {
		if _, ok := ByID(id); !ok {
			return "", nil, fmt.Errorf("%w: check %q", ErrInvalidFilter, id)
		}
		conds = append(conds, `EXISTS (SELECT 1 FROM item_checks c WHERE c.rating_key = i.rating_key
			AND c.check_id = ? AND c.result = 'fail')`)
		args = append(args, id)
	}
	if f.Score != "" {
		if !slices.Contains(ScoreBuckets, f.Score) {
			return "", nil, fmt.Errorf("%w: score %q", ErrInvalidFilter, f.Score)
		}
		conds = append(conds, scoreBucket+` = ?`)
		args = append(args, f.Score)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		conds = append(conds, `(i.title LIKE ? ESCAPE '\' OR i.original_title LIKE ? ESCAPE '\' OR p.title LIKE ? ESCAPE '\'
			OR gp.title LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like)
	}
	return strings.Join(conds, " AND "), args, nil
}

// showTitle is the show of a season (its parent) or of an episode (its
// grandparent), ” for other items.
const showTitle = `COALESCE(CASE WHEN i.type = 'episode' THEN gp.title ELSE p.title END, '')`

const fromItems = ` FROM items i
	LEFT JOIN items p ON p.rating_key = i.parent_key
	LEFT JOIN items gp ON i.type = 'episode' AND gp.rating_key = p.parent_key
	LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
	LEFT JOIN item_health h ON h.rating_key = i.rating_key`

// Items lists items matching the filter and returns the total match count.
func (e *Engine) Items(ctx context.Context, f Filter) ([]Item, int, error) {
	where, args, err := f.where()
	if err != nil {
		return nil, 0, err
	}
	var total int
	if err := e.db.QueryRowContext(ctx, `SELECT COUNT(*)`+fromItems+` WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	byTitle := showTitle + ` COLLATE NOCASE %[1]s, i.season_index %[1]s, i.episode_index %[1]s,
		COALESCE(NULLIF(i.sort_title, ''), i.title) COLLATE NOCASE %[1]s, i.rating_key %[1]s`
	order := fmt.Sprintf(byTitle, "ASC")
	switch f.Sort {
	case "", "title":
	case "-title":
		order = fmt.Sprintf(byTitle, "DESC")
	case "score":
		order = `h.score IS NULL, h.score ASC, ` + order
	case "-score":
		order = `h.score IS NULL, h.score DESC, ` + order
	case "added":
		order = `i.plex_added_at IS NULL, i.plex_added_at DESC, ` + order
	case "-added":
		order = `i.plex_added_at IS NULL, i.plex_added_at ASC, ` + order
	default:
		return nil, 0, fmt.Errorf("%w: sort %q", ErrInvalidFilter, f.Sort)
	}
	views, err := e.Checks(ctx)
	if err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := e.db.QueryContext(ctx, `SELECT i.rating_key, i.library_key, i.type, i.title, i.year, i.scanned_at,
			`+showTitle+`, i.season_index, i.episode_index,
			COALESCE(t.status, ''), COALESCE(t.source, ''), COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0),
			COALESCE(t.season_number, -1), COALESCE(t.episode_number, 0), COALESCE(t.candidates, '[]'), h.score,
			(SELECT COALESCE(group_concat(c.check_id || ':' || c.result), '') FROM item_checks c
				WHERE c.rating_key = i.rating_key),
			i.image_sizes, COALESCE(NULLIF(l.target_language, ''), l.language), `+lowResImages+
		fromItems+` JOIN libraries l ON l.key = i.library_key WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, limit, max(0, f.Offset))...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []Item{}
	for rows.Next() {
		var it Item
		var cands, results, sizes, lang, tmdbJSON, fanartJSON string
		var score sql.NullFloat64
		l := &it.Link
		if err := rows.Scan(&it.RatingKey, &it.LibraryKey, &it.Type, &it.Title, &it.Year, &it.ScannedAt, &it.ParentTitle,
			&it.SeasonIndex, &it.EpisodeIndex, &l.Status, &l.Source, &l.Kind, &l.ID, &l.SeasonNumber, &l.EpisodeNumber,
			&cands, &score, &results,
			&sizes, &lang, &tmdbJSON, &fanartJSON); err != nil {
			return nil, 0, err
		}
		if l.Status == "" {
			l.Status = tmdb.StatusPending
		}
		if l.Status == tmdb.StatusSuggested {
			_ = json.Unmarshal([]byte(cands), &l.Candidates)
		}
		if l.Status == tmdb.StatusLinked {
			l.URL = tmdb.URL(l.Kind, l.ID, l.SeasonNumber, l.EpisodeNumber)
		}
		if score.Valid {
			s := score.Float64
			it.Score = &s
		}
		it.Results, it.Failing = parseResults(results)
		it.Resolution = lowResolution(it, views, sizes, NormLang(lang), tmdbJSON, fanartJSON)
		out = append(out, it)
	}
	return out, total, rows.Err()
}

// lowResolution describes the item's images that fail their resolution check.
func lowResolution(it Item, views []CheckView, sizes, target, tmdbJSON, fanartJSON string) map[string]Resolution {
	minSizes := map[string]plex.Size{}
	for _, v := range views {
		if v.ImageKind != "" && v.MinSize != nil && it.Results[v.ID] == Fail {
			minSizes[v.ImageKind] = *v.MinSize
		}
	}
	if len(minSizes) == 0 {
		return nil
	}
	var tmdbImgs []tmdb.Image
	var fanartImgs []fanart.Image
	_ = json.Unmarshal([]byte(tmdbJSON), &tmdbImgs)
	_ = json.Unmarshal([]byte(fanartJSON), &fanartImgs)
	return resolutions(parseSizes(sizes), minSizes, tmdbImgs, fanartCandidates(fanartImgs, "logo"), target, false)
}

// parseResults reads "id:result,..." into a result map and the failing check
// IDs in catalog order.
func parseResults(csv string) (map[string]Result, []string) {
	results := map[string]Result{}
	failing := []string{}
	if csv == "" {
		return results, failing
	}
	for _, pair := range strings.Split(csv, ",") {
		id, r, _ := strings.Cut(pair, ":")
		results[id] = Result(r)
		if Result(r) == Fail {
			failing = append(failing, id)
		}
	}
	pos := map[string]int{}
	for i, c := range Catalog {
		pos[c.ID] = i
	}
	sort.Slice(failing, func(i, j int) bool { return pos[failing[i]] < pos[failing[j]] })
	return results, failing
}

// Summary describes the health of one library.
type Summary struct {
	LibraryLanguage   string                `json:"library_language"`
	TargetLanguage    string                `json:"target_language"`    // override, "" if none
	EffectiveLanguage string                `json:"effective_language"` // what checks use
	Links             map[string]int        `json:"links"`              // top-level items per link status
	AverageScore      *float64              `json:"average_score"`      // over scored top-level items
	Scored            int                   `json:"scored"`
	Failing           map[string]int        `json:"failing"` // items (seasons and episodes included) failing each check
	Types             map[string]TypeCounts `json:"types"`   // per item type, seasons and episodes included
}

// TypeCounts counts one item type's items, per link status and score bucket.
type TypeCounts struct {
	Count  int            `json:"count"`
	Links  map[string]int `json:"links"`
	Scores map[string]int `json:"scores"`
}

// LibrarySummary returns a library's health summary.
func (e *Engine) LibrarySummary(ctx context.Context, libraryKey string) (Summary, error) {
	s := Summary{Links: map[string]int{}, Failing: map[string]int{}, Types: map[string]TypeCounts{}}
	err := e.db.QueryRowContext(ctx, `SELECT language, target_language FROM libraries WHERE key = ?`, libraryKey).
		Scan(&s.LibraryLanguage, &s.TargetLanguage)
	if errors.Is(err, sql.ErrNoRows) {
		return Summary{}, ErrLibraryNotFound
	}
	if err != nil {
		return Summary{}, err
	}
	s.EffectiveLanguage = s.TargetLanguage
	if s.EffectiveLanguage == "" {
		s.EffectiveLanguage = NormLang(s.LibraryLanguage)
	}

	rows, err := e.db.QueryContext(ctx, `SELECT i.type, COALESCE(t.status, 'pending'), `+scoreBucket+`, COUNT(*)
		FROM items i LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		LEFT JOIN item_health h ON h.rating_key = i.rating_key
		WHERE i.library_key = ? GROUP BY 1, 2, 3`, libraryKey)
	if err != nil {
		return Summary{}, err
	}
	for rows.Next() {
		var typ, st, bucket string
		var n int
		if err := rows.Scan(&typ, &st, &bucket, &n); err != nil {
			_ = rows.Close()
			return Summary{}, err
		}
		tc, ok := s.Types[typ]
		if !ok {
			tc = TypeCounts{Links: map[string]int{}, Scores: map[string]int{}}
		}
		tc.Count += n
		tc.Links[st] += n
		tc.Scores[bucket] += n
		s.Types[typ] = tc
		if typ != "season" && typ != "episode" {
			s.Links[st] += n
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return Summary{}, err
	}

	var avg sql.NullFloat64
	if err := e.db.QueryRowContext(ctx, `SELECT AVG(h.score), COUNT(h.score) FROM items i
		JOIN item_health h ON h.rating_key = i.rating_key
		WHERE i.library_key = ? AND i.type IN ('movie', 'show', 'collection')`, libraryKey).Scan(&avg, &s.Scored); err != nil {
		return Summary{}, err
	}
	if avg.Valid {
		a := float64(int(avg.Float64*10+0.5)) / 10
		s.AverageScore = &a
	}

	rows, err = e.db.QueryContext(ctx, `SELECT c.check_id, COUNT(*) FROM item_checks c
		JOIN items i ON i.rating_key = c.rating_key
		WHERE i.library_key = ? AND c.result = 'fail' GROUP BY c.check_id`, libraryKey)
	if err != nil {
		return Summary{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return Summary{}, err
		}
		s.Failing[id] = n
	}
	return s, rows.Err()
}
