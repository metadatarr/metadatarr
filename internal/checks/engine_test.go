package checks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/metadatarr/metadatarr/internal/store/storetest"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

type env struct {
	ctx context.Context
	db  *sql.DB
	e   *Engine
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db := storetest.Open(t)
	env := &env{ctx: ctx, db: db, e: NewEngine(db)}
	env.exec(t, `INSERT INTO libraries (key, title, type, language) VALUES ('1', 'Films', 'movie', 'fr-FR'), ('2', 'Séries', 'show', 'en-US')`)
	return env
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func js(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

type row struct {
	key, lib, parent, typ, title, summary string
	images, audio                         []string
	season                                int
}

func (e *env) item(t *testing.T, r row) {
	t.Helper()
	e.exec(t, `INSERT INTO items (rating_key, library_key, parent_key, type, title, summary, images, audio_languages,
		season_index, scan_id, scanned_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 'now')`,
		r.key, r.lib, r.parent, r.typ, r.title, r.summary, js(append([]string{}, r.images...)),
		js(append([]string{}, r.audio...)), r.season)
}

func (e *env) link(t *testing.T, key, kind string, id int64, season int, ent *tmdb.Entity) {
	t.Helper()
	e.exec(t, `INSERT INTO tmdb_links (rating_key, status, source, tmdb_kind, tmdb_id, season_number, updated_at)
		VALUES (?, 'linked', 'guid', ?, ?, ?, 'now')`, key, kind, id, season)
	if ent != nil {
		e.exec(t, `INSERT OR REPLACE INTO tmdb_entities (kind, tmdb_id, season_number, original_title, original_language,
			translations, fetched_at) VALUES (?, ?, ?, ?, ?, ?, 'now')`,
			kind, id, season, ent.OriginalTitle, ent.OriginalLanguage, js(ent.Translations))
	}
}

func (e *env) results(t *testing.T, key string) map[string]string {
	t.Helper()
	rows, err := e.db.Query(`SELECT check_id, result FROM item_checks WHERE rating_key = ?`, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var id, r string
		_ = rows.Scan(&id, &r)
		out[id] = r
	}
	return out
}

func (e *env) score(t *testing.T, key string) *float64 {
	t.Helper()
	var s sql.NullFloat64
	if err := e.db.QueryRow(`SELECT score FROM item_health WHERE rating_key = ?`, key).Scan(&s); err != nil {
		t.Fatalf("health of %s: %v", key, err)
	}
	if !s.Valid {
		return nil
	}
	return &s.Float64
}

// seed: a French movie library and an English show library.
func (e *env) seed(t *testing.T) {
	t.Helper()
	full := []string{"coverPoster", "background", "clearLogo"}
	e.item(t, row{key: "101", lib: "1", typ: "movie", title: "Matrix", summary: "Un pirate découvre la vérité.", images: full, audio: []string{"fra", "eng"}})
	e.item(t, row{key: "102", lib: "1", typ: "movie", title: "The Matrix", summary: "A hacker learns the truth.", images: []string{"coverPoster"}, audio: []string{"eng"}})
	e.item(t, row{key: "103", lib: "1", typ: "movie", title: "100%_Weird"})
	e.link(t, "101", "movie", 603, -1, matrix)
	e.link(t, "102", "movie", 603, -1, nil) // shares the cached entity
	e.item(t, row{key: "201", lib: "2", typ: "show", title: "Dark", summary: "x", images: []string{"coverPoster"}})
	e.item(t, row{key: "2011", lib: "2", parent: "201", typ: "season", title: "Season 1", season: 1})
}

func TestRecomputeAndScores(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	if err := e.e.Recompute(e.ctx, nil); err != nil {
		t.Fatal(err)
	}

	if r := e.results(t, "101"); r["title_in_target_lang"] != "pass" || r["has_logo"] != "pass" || r["audio_target_lang"] != "pass" {
		t.Errorf("101 = %v", r)
	}
	r102 := e.results(t, "102")
	for _, id := range []string{"has_logo", "has_background", "title_in_target_lang", "summary_in_target_lang", "audio_target_lang"} {
		if r102[id] != "fail" {
			t.Errorf("102 %s = %q, want fail (all: %v)", id, r102[id], r102)
		}
	}
	if _, ok := r102["subtitle_target_lang"]; ok {
		t.Error("disabled-by-default check was stored")
	}
	// 101 fails only has_tagline (weight 1) out of 19 applicable weight: 18/19.
	if s := e.score(t, "101"); s == nil || *s != 94.7 {
		t.Errorf("101 score = %v, want 94.7", *s)
	}
	if s := e.score(t, "102"); s == nil || *s >= 50 {
		t.Errorf("102 score = %v, want < 50", s)
	}
	if r := e.results(t, "2011"); !reflect.DeepEqual(r, map[string]string{"tmdb_linked": "fail", "has_poster": "fail"}) {
		t.Errorf("season = %v", r)
	}
}

func TestConfigureRecomputes(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	off, five := false, 5
	if err := e.e.Configure(e.ctx, map[string]Update{"has_logo": {Enabled: &off}, "has_tagline": {Weight: &five}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.results(t, "102")["has_logo"]; ok {
		t.Error("disabled check still stored")
	}
	views, _ := e.e.Checks(e.ctx)
	for _, v := range views {
		if v.ID == "has_logo" && v.Enabled || v.ID == "has_tagline" && v.Weight != 5 {
			t.Errorf("config not saved: %+v", v)
		}
	}

	bad := 11
	for _, ch := range []map[string]Update{
		{"nope": {Enabled: &off}},
		{"has_poster": {Enabled: &off}, "has_summary": {Weight: &bad}},
	} {
		if err := e.e.Configure(e.ctx, ch); err == nil {
			t.Errorf("Configure(%v) accepted", ch)
		}
	}
	views, _ = e.e.Checks(e.ctx)
	for _, v := range views {
		if v.ID == "has_poster" && !v.Enabled {
			t.Error("rejected batch was partially applied")
		}
	}
}

func TestTargetLanguageOverride(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	if err := e.e.Recompute(e.ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.e.SetTargetLanguage(e.ctx, "1", "eng"); err != nil {
		t.Fatal(err)
	}
	if r := e.results(t, "102"); r["title_in_target_lang"] != "pass" || r["audio_target_lang"] != "pass" {
		t.Errorf("after override to en: %v", r)
	}
	s, err := e.e.LibrarySummary(e.ctx, "1")
	if err != nil || s.TargetLanguage != "en" || s.EffectiveLanguage != "en" {
		t.Errorf("summary = %+v, %v", s, err)
	}
	if err := e.e.SetTargetLanguage(e.ctx, "1", ""); err != nil {
		t.Fatal(err)
	}
	if r := e.results(t, "102"); r["title_in_target_lang"] != "fail" {
		t.Errorf("after reset: %v", r)
	}
	if err := e.e.SetTargetLanguage(e.ctx, "1", "klingon"); !errors.Is(err, ErrInvalidLanguage) {
		t.Errorf("invalid language err = %v", err)
	}
	if err := e.e.SetTargetLanguage(e.ctx, "9", "fr"); !errors.Is(err, ErrLibraryNotFound) {
		t.Errorf("unknown library err = %v", err)
	}
}

func TestListAndSummary(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	e.exec(t, `UPDATE items SET plex_added_at = 50, plex_updated_at = 60, original_title = 'Matrix' WHERE rating_key = '102'`)
	e.exec(t, `UPDATE items SET original_title = title WHERE rating_key = '101'`)
	if err := e.e.Recompute(e.ctx, nil); err != nil {
		t.Fatal(err)
	}
	items, err := e.e.List(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]ListItem{}
	for _, it := range items {
		byKey[it.RatingKey] = it
	}
	if len(items) != 5 || items[0].RatingKey != "102" {
		t.Fatalf("list = %+v, want 5 items, the newest first", items)
	}
	if it := byKey["102"]; it.AddedAt != 50 || it.UpdatedAt != 60 || it.OriginalTitle != "Matrix" || it.Link != "linked" ||
		it.Score == nil || len(it.Failing) == 0 || it.Failing[0] != "has_background" {
		t.Errorf("102 = %+v (failing in catalog order)", it)
	}
	if it := byKey["101"]; it.OriginalTitle != "" || !reflect.DeepEqual(it.Failing, []string{"has_tagline"}) || it.Logo != "" {
		t.Errorf("101 = %+v", it)
	}
	if it := byKey["103"]; it.Link != "pending" {
		t.Errorf("103 = %+v", it)
	}
	if it := byKey["2011"]; it.ParentKey != "201" || it.SeasonIndex != 1 || it.Type != "season" {
		t.Errorf("season = %+v", it)
	}

	s, err := e.e.LibrarySummary(e.ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	if s.EffectiveLanguage != "fr" || s.AverageScore == nil || s.Failing["has_logo"] != 2 {
		t.Errorf("summary = %+v", s)
	}
	if _, err := e.e.LibrarySummary(e.ctx, "9"); !errors.Is(err, ErrLibraryNotFound) {
		t.Errorf("unknown library err = %v", err)
	}
}

func TestRecomputeItemsAndCascade(t *testing.T) {
	e := newEnv(t)
	e.seed(t)
	if err := e.e.Recompute(e.ctx, nil); err != nil {
		t.Fatal(err)
	}
	// Linking the show (as a manual match would) and recomputing it also
	// recomputes its season.
	e.link(t, "201", "tv", 1, -1, nil)
	e.link(t, "2011", "season", 1, 1, nil)
	if err := e.e.RecomputeItems(e.ctx, []string{"201"}); err != nil {
		t.Fatal(err)
	}
	if r := e.results(t, "2011"); r["tmdb_linked"] != "pass" {
		t.Errorf("season after RecomputeItems = %v", r)
	}
	e.exec(t, `DELETE FROM items WHERE rating_key = '101'`)
	var n int
	_ = e.db.QueryRow(`SELECT (SELECT COUNT(*) FROM item_checks WHERE rating_key = '101') +
		(SELECT COUNT(*) FROM item_health WHERE rating_key = '101')`).Scan(&n)
	if n != 0 {
		t.Error("results not deleted with the item")
	}
}

func TestEpisodes(t *testing.T) {
	e := newEnv(t)
	e.exec(t, `UPDATE libraries SET target_language = 'fr' WHERE key = '2'`)
	e.item(t, row{key: "201", lib: "2", typ: "show", title: "Dark"})
	e.item(t, row{key: "2011", lib: "2", parent: "201", typ: "season", title: "Season 1", season: 1})
	e.item(t, row{key: "2010", lib: "2", parent: "201", typ: "season", title: "Specials", season: 0})
	ep := func(key, parent, title string, season, n int) {
		e.exec(t, `INSERT INTO items (rating_key, library_key, parent_key, type, title, season_index, episode_index,
			scan_id, scanned_at) VALUES (?, '2', ?, 'episode', ?, ?, ?, 1, 'now')`, key, parent, title, season, n)
	}
	ep("20112", "2011", "Lies", 1, 2)
	ep("20111", "2011", "Épisode 1", 1, 1)
	ep("20101", "2010", "Making of", 0, 1)
	tr := func(en, fr string) []tmdb.Translation {
		return []tmdb.Translation{{Language: "en", Title: en}, {Language: "fr", Title: fr}}
	}
	e.link(t, "2011", "season", 70523, 1, nil)
	e.exec(t, `INSERT INTO tmdb_entities (kind, tmdb_id, season_number, episodes, fetched_at) VALUES ('season', 70523, 1, ?, 'now')`,
		js([]tmdb.Episode{
			{Number: 1, AirDate: "2017-12-01", Translations: tr("Secrets", "Secrets")},
			{Number: 2, AirDate: "2017-12-01", Translations: tr("Lies", "Mensonges")},
			{Number: 3, AirDate: "2017-12-01", Translations: tr("Past and Present", "Passé et présent")}, // missing
			{Number: 4, AirDate: "2999-01-01"},                                                           // not aired
			{Number: 5},                                                                                  // no air date
		}))
	for key, n := range map[string]int{"20111": 1, "20112": 2} {
		e.exec(t, `INSERT INTO tmdb_links (rating_key, status, source, tmdb_kind, tmdb_id, season_number, episode_number,
			updated_at) VALUES (?, 'linked', 'parent', 'episode', 70523, 1, ?, 'now')`, key, n)
	}
	if err := e.e.RecomputeItems(e.ctx, []string{"201"}); err != nil {
		t.Fatal(err)
	}
	// Checks reach the show's grandchildren, with the TMDB episode's text.
	if r := e.results(t, "20111"); r["generic_title"] != "fail" || r["tmdb_linked"] != "pass" || r["has_thumb"] != "fail" {
		t.Errorf("episode 1 results = %v", r)
	}
	if r := e.results(t, "20112"); r["title_in_target_lang"] != "fail" || r["generic_title"] != "pass" {
		t.Errorf("episode 2 results = %v", r)
	}

	d, err := e.e.Detail(e.ctx, "2011")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Episodes) != 2 || d.Episodes[0].RatingKey != "20111" ||
		!slices.Contains(d.Episodes[0].Failing, "generic_title") || d.MissingCount != 1 || len(d.MissingEpisodes) != 1 ||
		d.MissingEpisodes[0] != (MissingEpisode{Season: 1, Number: 3, Title: "Passé et présent", AirDate: "2017-12-01"}) {
		t.Errorf("season: %d episodes, missing %+v", len(d.Episodes), d.MissingEpisodes)
	}
	show, err := e.e.Detail(e.ctx, "201")
	if err != nil {
		t.Fatal(err)
	}
	if show.MissingCount != 1 {
		t.Errorf("show missing = %d, want 1 (specials excluded)", show.MissingCount)
	}
	epd, err := e.e.Detail(e.ctx, "20112")
	if err != nil {
		t.Fatal(err)
	}
	if epd.Parent == nil || epd.Parent.RatingKey != "2011" || epd.EpisodeIndex != 2 || epd.TMDB == nil ||
		epd.TMDB.Title != "Mensonges" || epd.TMDB.ImageCounts["poster"] != 0 ||
		epd.Link.URL != "https://www.themoviedb.org/tv/70523/season/1/episode/2" {
		t.Errorf("episode detail = parent %+v, E%d, tmdb %+v, link %+v", epd.Parent, epd.EpisodeIndex, epd.TMDB, epd.Link)
	}
}
