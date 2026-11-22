package checks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/vince5678/metadatarr/internal/tmdb"
)

// ErrInvalidFilter is returned for unknown filter values.
var ErrInvalidFilter = errors.New("invalid filter")

// Item is an item with its TMDB link and health.
type Item struct {
	RatingKey   string        `json:"rating_key"`
	LibraryKey  string        `json:"library_key"`
	Type        string        `json:"type"`
	Title       string        `json:"title"`
	Year        int           `json:"year"`
	ParentTitle string        `json:"parent_title,omitempty"` // show title, for seasons
	SeasonIndex int           `json:"season_index,omitempty"`
	Link        tmdb.LinkView `json:"link"`
	Score       *float64      `json:"score"` // nil: not computed or no applicable check
	Failing     []string      `json:"failing"`
}

// Filter selects items. Empty fields do not filter. Type "" means movies,
// shows and collections (not seasons). Failing lists check IDs that must all
// fail. Sort is "title" (default) or "score" (worst first).
type Filter struct {
	Library string
	Parent  string // a show's rating key: its seasons
	Type    string
	Link    string
	Failing []string
	Query   string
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
	case "movie", "show", "season", "collection":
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
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		conds = append(conds, `(i.title LIKE ? ESCAPE '\' OR i.original_title LIKE ? ESCAPE '\' OR p.title LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like)
	}
	return strings.Join(conds, " AND "), args, nil
}

const fromItems = ` FROM items i
	LEFT JOIN items p ON p.rating_key = i.parent_key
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

	order := `COALESCE(p.title, ''), COALESCE(NULLIF(i.sort_title, ''), i.title) COLLATE NOCASE, i.season_index, i.rating_key`
	switch f.Sort {
	case "", "title":
	case "score":
		order = `h.score IS NULL, h.score, ` + order
	default:
		return nil, 0, fmt.Errorf("%w: sort %q", ErrInvalidFilter, f.Sort)
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := e.db.QueryContext(ctx, `SELECT i.rating_key, i.library_key, i.type, i.title, i.year,
			COALESCE(p.title, ''), i.season_index,
			COALESCE(t.status, ''), COALESCE(t.source, ''), COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0),
			COALESCE(t.season_number, -1), COALESCE(t.candidates, '[]'), h.score,
			(SELECT COALESCE(group_concat(c.check_id), '') FROM item_checks c
				WHERE c.rating_key = i.rating_key AND c.result = 'fail')`+
		fromItems+` WHERE `+where+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, limit, max(0, f.Offset))...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []Item{}
	for rows.Next() {
		var it Item
		var cands, failing string
		var score sql.NullFloat64
		l := &it.Link
		if err := rows.Scan(&it.RatingKey, &it.LibraryKey, &it.Type, &it.Title, &it.Year, &it.ParentTitle,
			&it.SeasonIndex, &l.Status, &l.Source, &l.Kind, &l.ID, &l.SeasonNumber, &cands, &score, &failing); err != nil {
			return nil, 0, err
		}
		if l.Status == "" {
			l.Status = tmdb.StatusPending
		}
		if l.Status == tmdb.StatusSuggested {
			_ = json.Unmarshal([]byte(cands), &l.Candidates)
		}
		if l.Status == tmdb.StatusLinked {
			l.URL = tmdb.URL(l.Kind, l.ID, l.SeasonNumber)
		}
		if score.Valid {
			s := score.Float64
			it.Score = &s
		}
		it.Failing = orderedFailing(failing)
		out = append(out, it)
	}
	return out, total, rows.Err()
}

// orderedFailing sorts check IDs in catalog order.
func orderedFailing(csv string) []string {
	out := []string{}
	if csv == "" {
		return out
	}
	pos := map[string]int{}
	for i, c := range Catalog {
		pos[c.ID] = i
	}
	out = strings.Split(csv, ",")
	sort.Slice(out, func(i, j int) bool { return pos[out[i]] < pos[out[j]] })
	return out
}

// Summary describes the health of one library.
type Summary struct {
	LibraryLanguage   string         `json:"library_language"`
	TargetLanguage    string         `json:"target_language"`    // override, "" if none
	EffectiveLanguage string         `json:"effective_language"` // what checks use
	Links             map[string]int `json:"links"`              // top-level items per link status
	AverageScore      *float64       `json:"average_score"`      // over scored top-level items
	Scored            int            `json:"scored"`
	Failing           map[string]int `json:"failing"` // items (seasons included) failing each check
}

// LibrarySummary returns a library's health summary.
func (e *Engine) LibrarySummary(ctx context.Context, libraryKey string) (Summary, error) {
	s := Summary{Links: map[string]int{}, Failing: map[string]int{}}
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

	rows, err := e.db.QueryContext(ctx, `SELECT COALESCE(t.status, 'pending'), COUNT(*)
		FROM items i LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		WHERE i.library_key = ? AND i.type IN ('movie', 'show', 'collection') GROUP BY 1`, libraryKey)
	if err != nil {
		return Summary{}, err
	}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			_ = rows.Close()
			return Summary{}, err
		}
		s.Links[st] = n
	}
	_ = rows.Close()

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
