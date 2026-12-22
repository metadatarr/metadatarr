package checks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/metadatarr/metadatarr/internal/fanart"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/tmdb"
)

// CheckResult is one check's outcome for an item.
type CheckResult struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Weight   int    `json:"weight"`
	Result   Result `json:"result"`             // pass | fail | na
	Severity string `json:"severity,omitempty"` // "" or SeverityWarning
}

// TMDBSide is the TMDB half of the Plex-vs-TMDB comparison.
type TMDBSide struct {
	Kind             string                  `json:"kind"`
	ID               int64                   `json:"id"`
	SeasonNumber     int                     `json:"season_number"`
	URL              string                  `json:"url"`
	Title            string                  `json:"title"`
	OriginalTitle    string                  `json:"original_title"`
	OriginalLanguage string                  `json:"original_language"`
	Year             int                     `json:"year"`
	Target           *tmdb.Translation       `json:"target"` // translation in the target language, if any
	Languages        []string                `json:"languages"`
	Images           map[string][]tmdb.Image `json:"images"`       // poster, backdrop, logo: all, best first
	ImageCounts      map[string]int          `json:"image_counts"` // all images per type
	FetchedAt        string                  `json:"fetched_at"`
	// Translations are every cached translation (for AI drafts).
	Translations []tmdb.Translation `json:"-"`
}

// FanartSide is what fanart.tv has for the item (logos and square art).
type FanartSide struct {
	FanartRef
	Found     bool            `json:"found"`
	Logos     []LogoCandidate `json:"logos"`   // best first
	Squares   []LogoCandidate `json:"squares"` // best first
	FetchedAt string          `json:"fetched_at"`
}

// Ref is a link to another item.
type Ref struct {
	RatingKey string `json:"rating_key"`
	Title     string `json:"title"`
}

// ItemDetail is everything known about one item.
type ItemDetail struct {
	RatingKey           string   `json:"rating_key"`
	LibraryKey          string   `json:"library_key"`
	LibraryTitle        string   `json:"library_title"`
	Type                string   `json:"type"`
	Title               string   `json:"title"`
	OriginalTitle       string   `json:"original_title"`
	SortTitle           string   `json:"sort_title"`
	Summary             string   `json:"summary"`
	Tagline             string   `json:"tagline"`
	Year                int      `json:"year"`
	OriginallyAvailable string   `json:"originally_available"`
	ContentRating       string   `json:"content_rating"`
	Studio              string   `json:"studio"`
	SeasonIndex         int      `json:"season_index"`  // an episode's season number
	EpisodeIndex        int      `json:"episode_index"` // episodes only
	Genres              []string `json:"genres"`
	GUIDs               []string `json:"guids"`
	Images              []string `json:"images"`
	HasPoster           bool     `json:"has_poster"`
	HasBackground       bool     `json:"has_background"`
	HasLogo             bool     `json:"has_logo"`
	LogoPreview         bool     `json:"logo_preview"` // the image proxy can serve the logo
	HasSquareArt        bool     `json:"has_square_art"`
	// ImageSizes are the measured Plex image sizes (poster, background, logo).
	ImageSizes map[string]plex.Size `json:"image_sizes"`
	// Resolution compares them with the enabled resolution checks, with a
	// sharper image to suggest for each low-resolution one.
	Resolution        map[string]Resolution `json:"resolution"`
	AudioLanguages    []string              `json:"audio_languages"`
	SubtitleLanguages []string              `json:"subtitle_languages"`
	TargetLanguage    string                `json:"target_language"`
	ScannedAt         string                `json:"scanned_at"`
	Parent            *Ref                  `json:"parent,omitempty"`
	Show              *Ref                  `json:"show,omitempty"` // an episode's show (its parent is the season)
	Link              tmdb.LinkView         `json:"link"`
	TMDB              *TMDBSide             `json:"tmdb"`
	Fanart            *FanartSide           `json:"fanart"` // nil until a scan looked the item up on fanart.tv
	// PlexLogos are the logos Plex's agents offer (listed by the scan for
	// items without a logo), language and size unknown.
	PlexLogos []LogoCandidate `json:"plex_logos"`
	Score     *float64        `json:"score"`
	Checks    []CheckResult   `json:"checks"`
	Kept      []Kept          `json:"kept,omitempty"` // texts the user keeps (#285)
	Seasons   []ListItem      `json:"seasons,omitempty"`
	// Episodes are a season's episodes; MissingEpisodes those TMDB has and
	// Plex doesn't (aired, specials excluded): a season's list, a show's count.
	Episodes        []ListItem       `json:"episodes,omitempty"`
	MissingEpisodes []MissingEpisode `json:"missing_episodes,omitempty"`
	MissingCount    int              `json:"missing_count,omitempty"`
}

// MissingEpisode is an episode that TMDB has and Plex doesn't.
type MissingEpisode struct {
	Season  int    `json:"season"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	AirDate string `json:"air_date"`
}

func unmarshalList(raw string) []string {
	out := []string{}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// Detail returns one item with its Plex metadata, TMDB counterpart, check
// results and (for shows) seasons.
func (e *Engine) Detail(ctx context.Context, ratingKey string) (ItemDetail, error) {
	var d ItemDetail
	var genres, guids, images, imageURLs, audio, subs, libLang, target, cands string
	var parentKey, parentTitle, showKey, showTitle, thumb, art, sizes, plexLogos string
	var score sql.NullFloat64
	var eTitle, eOrigTitle, eLang, eImages, eTrans, eEpisodes, eFetched sql.NullString
	var eYear sql.NullInt64
	l := &d.Link
	err := e.db.QueryRowContext(ctx, `SELECT i.rating_key, i.library_key, lib.title, i.type, i.title, i.original_title,
			i.sort_title, i.summary, i.tagline, i.year, i.originally_available, i.content_rating, i.studio,
			i.season_index, i.episode_index, i.genres, i.guids, i.images, i.image_urls, i.image_sizes, i.thumb, i.art, i.audio_languages,
			i.subtitle_languages, i.scanned_at, lib.language, lib.target_language, i.parent_key, COALESCE(p.title, ''),
			COALESCE(gp.rating_key, ''), COALESCE(gp.title, ''),
			COALESCE(t.status, ''), COALESCE(t.source, ''), COALESCE(t.tmdb_kind, ''), COALESCE(t.tmdb_id, 0),
			COALESCE(t.season_number, -1), COALESCE(t.episode_number, 0), COALESCE(t.candidates, '[]'), h.score,
			en.title, en.original_title, en.original_language, en.year, en.images, en.translations, en.episodes,
			en.fetched_at, i.plex_logos
		FROM items i
		JOIN libraries lib ON lib.key = i.library_key
		LEFT JOIN items p ON p.rating_key = i.parent_key
		LEFT JOIN items gp ON i.type = 'episode' AND gp.rating_key = p.parent_key
		LEFT JOIN tmdb_links t ON t.rating_key = i.rating_key
		LEFT JOIN item_health h ON h.rating_key = i.rating_key
		`+entityJoin+`
		WHERE i.rating_key = ?`, ratingKey).Scan(
		&d.RatingKey, &d.LibraryKey, &d.LibraryTitle, &d.Type, &d.Title, &d.OriginalTitle, &d.SortTitle,
		&d.Summary, &d.Tagline, &d.Year, &d.OriginallyAvailable, &d.ContentRating, &d.Studio, &d.SeasonIndex,
		&d.EpisodeIndex, &genres, &guids, &images, &imageURLs, &sizes, &thumb, &art, &audio, &subs, &d.ScannedAt, &libLang, &target,
		&parentKey, &parentTitle, &showKey, &showTitle, &l.Status, &l.Source, &l.Kind, &l.ID, &l.SeasonNumber, &l.EpisodeNumber, &cands, &score,
		&eTitle, &eOrigTitle, &eLang, &eYear, &eImages, &eTrans, &eEpisodes, &eFetched, &plexLogos)
	if errors.Is(err, sql.ErrNoRows) {
		return ItemDetail{}, ErrItemNotFound
	}
	if err != nil {
		return ItemDetail{}, err
	}

	d.Genres, d.GUIDs, d.Images = unmarshalList(genres), unmarshalList(guids), unmarshalList(images)
	d.AudioLanguages, d.SubtitleLanguages = normLangs(audio), normLangs(subs)
	urls := map[string]string{}
	_ = json.Unmarshal([]byte(imageURLs), &urls)
	d.HasPoster = slices.Contains(d.Images, "coverPoster") || thumb != ""
	d.HasBackground = slices.Contains(d.Images, "background") || art != ""
	d.HasLogo = slices.Contains(d.Images, "clearLogo") // same rule as the has_logo check
	// Items scanned before image URLs were stored have a logo but no URL until the next scan.
	d.LogoPreview = urls["clearLogo"] != ""
	d.HasSquareArt = urls["backgroundSquare"] != ""
	d.ImageSizes = parseSizes(sizes)
	d.PlexLogos = plexCandidates(d.RatingKey, plexLogos)
	var region string
	d.TargetLanguage, region = targetOf(target, libLang)
	if parentKey != "" {
		d.Parent = &Ref{RatingKey: parentKey, Title: parentTitle}
	}
	if showKey != "" {
		d.Show = &Ref{RatingKey: showKey, Title: showTitle}
	}
	if score.Valid {
		s := score.Float64
		d.Score = &s
	}

	if l.Status == "" {
		l.Status = tmdb.StatusPending
	}
	if l.Status == tmdb.StatusSuggested {
		_ = json.Unmarshal([]byte(cands), &l.Candidates)
	}
	if l.Status == tmdb.StatusLinked {
		l.URL = tmdb.URL(l.Kind, l.ID, l.SeasonNumber, l.EpisodeNumber)
		switch {
		case eFetched.Valid && d.Type == "episode":
			// The season's images are not the episode's: only its text.
			trs := episodeTranslations(eEpisodes.String, l.EpisodeNumber)
			raw, _ := json.Marshal(trs)
			d.TMDB = tmdbSide(l, episodeTitle(trs, d.TargetLanguage), "", "", 0, "[]", string(raw),
				eFetched.String, d.TargetLanguage, region)
		case eFetched.Valid:
			d.TMDB = tmdbSide(l, eTitle.String, eOrigTitle.String, eLang.String, int(eYear.Int64),
				eImages.String, eTrans.String, eFetched.String, d.TargetLanguage, region)
		}
	}

	if d.Fanart, err = e.fanartSide(ctx, ratingKey, d.TargetLanguage); err != nil {
		return ItemDetail{}, err
	}
	views, err := e.Checks(ctx)
	if err != nil {
		return ItemDetail{}, err
	}
	if d.Checks, err = e.itemChecks(ctx, ratingKey, views); err != nil {
		return ItemDetail{}, err
	}
	if d.Kept, err = e.keptOf(ctx, ratingKey); err != nil {
		return ItemDetail{}, err
	}
	var tmdbImgs []tmdb.Image
	if d.TMDB != nil {
		for _, list := range d.TMDB.Images {
			tmdbImgs = append(tmdbImgs, list...)
		}
	}
	var fanartLogos []LogoCandidate
	if d.Fanart != nil {
		fanartLogos = d.Fanart.Logos
	}
	d.Resolution = resolutions(d.ImageSizes, applicableMinSizes(views, d.Type), tmdbImgs, fanartLogos, d.TargetLanguage)
	switch d.Type {
	case "show":
		if d.Seasons, err = e.children(ctx, ratingKey); err != nil {
			return ItemDetail{}, err
		}
		missing, err := e.missingEpisodes(ctx, `s.parent_key = ?`, ratingKey, d.TargetLanguage)
		if err != nil {
			return ItemDetail{}, err
		}
		for i := range d.Seasons {
			d.Seasons[i].Missing = len(missing[d.Seasons[i].RatingKey])
			d.MissingCount += d.Seasons[i].Missing
		}
	case "season":
		if d.Episodes, err = e.children(ctx, ratingKey); err != nil {
			return ItemDetail{}, err
		}
		missing, err := e.missingEpisodes(ctx, `s.rating_key = ?`, ratingKey, d.TargetLanguage)
		if err != nil {
			return ItemDetail{}, err
		}
		d.MissingEpisodes = missing[ratingKey]
		d.MissingCount = len(d.MissingEpisodes)
	}
	return d, nil
}

// episodeTitle is an episode's TMDB title in the target language, else in
// English, else in any language.
func episodeTitle(trs []tmdb.Translation, target string) string {
	best, rank := "", 3
	for _, t := range trs {
		r := 2
		switch NormLang(t.Language) {
		case target:
			r = 0
		case "en":
			r = 1
		}
		if t.Title != "" && r < rank {
			best, rank = t.Title, r
		}
	}
	return best
}

// missingEpisodes lists, per season rating key, the episodes that the linked
// seasons matching where (on items s) have on TMDB but not in Plex. Specials
// (season 0) and episodes not aired yet (or without an air date) are left out.
func (e *Engine) missingEpisodes(ctx context.Context, where string, arg any, target string) (map[string][]MissingEpisode, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT s.rating_key, s.season_index, en.episodes,
			(SELECT json_group_array(x.episode_index) FROM items x WHERE x.parent_key = s.rating_key AND x.type = 'episode')
		FROM items s
		JOIN tmdb_links t ON t.rating_key = s.rating_key AND t.status = 'linked' AND t.tmdb_kind = 'season'
		JOIN tmdb_entities en ON en.kind = 'season' AND en.tmdb_id = t.tmdb_id AND en.season_number = t.season_number
		WHERE s.type = 'season' AND s.season_index > 0 AND `+where, arg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	today := e.now().UTC().Format("2006-01-02")
	out := map[string][]MissingEpisode{}
	for rows.Next() {
		var key, episodes, have string
		var season int
		if err := rows.Scan(&key, &season, &episodes, &have); err != nil {
			return nil, err
		}
		var eps []tmdb.Episode
		var inPlex []int
		_ = json.Unmarshal([]byte(episodes), &eps)
		_ = json.Unmarshal([]byte(have), &inPlex)
		for _, ep := range eps {
			if ep.Number > 0 && ep.AirDate != "" && ep.AirDate <= today && !slices.Contains(inPlex, ep.Number) {
				out[key] = append(out[key], MissingEpisode{Season: season, Number: ep.Number,
					Title: episodeTitle(ep.Translations, target), AirDate: ep.AirDate})
			}
		}
	}
	return out, rows.Err()
}

// targetTranslation is the translation in the target language, the library's
// region first; nil if there is none.
func targetTranslation(trs []tmdb.Translation, target, region string) *tmdb.Translation {
	var first *tmdb.Translation
	for i := range trs {
		if target == "" || NormLang(trs[i].Language) != target {
			continue
		}
		if region != "" && strings.EqualFold(trs[i].Region, region) {
			return &trs[i]
		}
		if first == nil {
			first = &trs[i]
		}
	}
	return first
}

func tmdbSide(l *tmdb.LinkView, title, origTitle, origLang string, year int, imagesJSON, transJSON, fetched, target, region string) *TMDBSide {
	side := &TMDBSide{Kind: l.Kind, ID: l.ID, SeasonNumber: l.SeasonNumber, URL: l.URL, Title: title,
		OriginalTitle: origTitle, OriginalLanguage: origLang, Year: year, FetchedAt: fetched,
		Images: map[string][]tmdb.Image{}, ImageCounts: map[string]int{}, Languages: []string{}}

	var trs []tmdb.Translation
	_ = json.Unmarshal([]byte(transJSON), &trs)
	side.Translations = trs
	seen := map[string]bool{}
	for i := range trs {
		lang := NormLang(trs[i].Language)
		if lang != "" && !seen[lang] {
			seen[lang] = true
			side.Languages = append(side.Languages, lang)
		}
	}
	side.Target = targetTranslation(trs, target, region)
	// TMDB leaves the title out when it is the original one: a French film has
	// no French title of its own. A collection has no original language.
	noTitle := side.Target == nil || side.Target.Title == ""
	untitled := l.Kind == "collection" && origLang == "" && side.Target != nil
	if target != "" && noTitle && (NormLang(origLang) == target || untitled) {
		t := tmdb.Translation{Language: target}
		if side.Target != nil {
			t = *side.Target
		}
		t.Title = origTitle
		side.Target = &t
	}
	slices.Sort(side.Languages)

	var imgs []tmdb.Image
	_ = json.Unmarshal([]byte(imagesJSON), &imgs)
	byType := map[string][]tmdb.Image{}
	for _, im := range imgs {
		byType[im.Type] = append(byType[im.Type], im)
	}
	for _, typ := range []string{"poster", "backdrop", "logo"} {
		list := byType[typ]
		side.ImageCounts[typ] = len(list)
		rankImages(list, target) // same ranking for every type: target, textless, others
		side.Images[typ] = append([]tmdb.Image{}, list...)
	}
	return side
}

// fanartSide returns the item's cached fanart.tv entity, or nil.
func (e *Engine) fanartSide(ctx context.Context, ratingKey, target string) (*FanartSide, error) {
	var side FanartSide
	var images string
	err := e.db.QueryRowContext(ctx, `SELECT fl.kind, fl.fanart_id, fe.found, fe.images, fe.fetched_at
		FROM fanart_links fl JOIN fanart_entities fe ON fe.kind = fl.kind AND fe.fanart_id = fl.fanart_id
		WHERE fl.rating_key = ?`, ratingKey).Scan(&side.Kind, &side.ID, &side.Found, &images, &side.FetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	side.URL = fanart.PageURL(side.Kind, side.ID)
	var imgs []fanart.Image
	_ = json.Unmarshal([]byte(images), &imgs)
	side.Logos, side.Squares = fanartCandidates(imgs, "logo"), fanartCandidates(imgs, "square")
	rankLogos(side.Logos, target)
	rankLogos(side.Squares, target)
	return &side, nil
}

// itemChecks returns every enabled check with its result for the item (n/a
// when it did not apply).
func (e *Engine) itemChecks(ctx context.Context, ratingKey string, views []CheckView) ([]CheckResult, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT check_id, result FROM item_checks WHERE rating_key = ?`, ratingKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	results := map[string]Result{}
	for rows.Next() {
		var id, r string
		if err := rows.Scan(&id, &r); err != nil {
			return nil, err
		}
		results[id] = Result(r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []CheckResult{}
	for _, v := range views {
		if !v.Enabled {
			continue
		}
		r, ok := results[v.ID]
		if !ok {
			r = NA
		}
		out = append(out, CheckResult{ID: v.ID, Name: v.Name, Weight: v.Weight, Result: r, Severity: v.Severity})
	}
	return out, nil
}
