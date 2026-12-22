package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/opensubtitles/opensubtitlestest"
	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/plex/plextest"
	"github.com/metadatarr/metadatarr/internal/subtitles"
	"github.com/metadatarr/metadatarr/internal/tmdb"
	"github.com/metadatarr/metadatarr/internal/tmdb/tmdbtest"
)

// TestDevHarness serves the built UI (web/build) and the API backed by a fake
// Plex with six movies (for trying subtitles by hand) and a TV show
// with episodes linked to a fake TMDB, signed in:
//
//	make web && PORT=8788 DEV_HARNESS=1 go test -run DevHarness -timeout 0 ./internal/server
func TestDevHarness(t *testing.T) {
	t.Parallel()
	if os.Getenv("DEV_HARNESS") == "" {
		t.Skip("set DEV_HARNESS=1 (and PORT) to run")
	}
	e := configured(t)
	st := func(id int, lang string, external bool) plex.Stream {
		s := plex.Stream{ID: id, StreamType: 3, Codec: "srt", LanguageTag: lang, Title: strings.ToUpper(lang) + " SRT"}
		if external {
			s.Key = "/library/streams/x"
		}
		return s
	}
	// Added over the last ten days, the first ones today (#262: "New this week").
	added := func(key string) int64 {
		n, _ := strconv.Atoi(key[len(key)-2:])
		return time.Now().Add(-time.Duration(n) * 22 * time.Hour).Unix()
	}
	movie := func(key, title string, year int, streams ...plex.Stream) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "movie", Title: title, Year: year, AddedAt: added(key),
			Media: []plex.Media{{Part: []plex.Part{{ID: 500, Stream: streams}}}}}
	}
	// Alien has Plex's voice-activity analysis (#114): its French track can be re-timed.
	alien := movie("101", "Alien", 1979, st(11, "en", true), st(21, "fr", true))
	alien.Media[0].HasVoiceActivity = true
	alien.Media[0].Part[0].Stream[1].CanAutoSync = true
	// #73: no reference, but Plex can re-time the French track. Heat's names its
	// characters and Plex shifts it by 0.5 s (validated); Ronin's Plex leaves unchanged.
	heat := movie("105", "Heat", 1995, st(25, "fr", true),
		plex.Stream{ID: 26, StreamType: 2, LanguageCode: "eng", Codec: "ac3", Channels: 6, Selected: true},
		plex.Stream{ID: 27, StreamType: 2, LanguageCode: "fra", Codec: "ac3", Channels: 2})
	ronin := movie("110", "Ronin", 1998, st(30, "fr", true))
	for _, m := range []*plex.Metadata{&heat, &ronin} {
		m.Media[0].HasVoiceActivity, m.Media[0].Part[0].Stream[0].CanAutoSync = true, true
		m.Media[0].Duration = track(1, 300, 0, "")[299].End + 300_000
	}
	heat.Guids = []plex.GUID{{ID: "tmdb://949"}}
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 949, Title: "Heat", Year: 1995, Language: "en",
		Characters: []string{"Lt. Vincent Hanna", "Neil McCauley", "Chris Shiherlis"},
		// #267: images to choose from, and French texts to use.
		Translations: []tmdb.Translation{{Language: "fr", Region: "FR", Title: "Heat", Tagline: "Un titre d'essai."}, {Language: "en", Region: "US", Overview: "A made-up summary."}},
		Images: []tmdb.Image{
			{Type: "poster", FilePath: "/p-fr.jpg", Language: "fr", Width: 2000, Height: 3000, Vote: 6},
			{Type: "poster", FilePath: "/p-fr2.jpg", Language: "fr", Width: 500, Height: 750, Vote: 5},
			{Type: "poster", FilePath: "/p-none.jpg", Width: 2000, Height: 3000, Vote: 5},
			{Type: "poster", FilePath: "/p-en.jpg", Language: "en", Width: 2000, Height: 3000, Vote: 7},
			{Type: "backdrop", FilePath: "/b-1.jpg", Width: 3840, Height: 2160, Vote: 6},
			{Type: "backdrop", FilePath: "/b-2.jpg", Language: "en", Width: 1920, Height: 1080, Vote: 5},
			{Type: "logo", FilePath: "/l-fr.png", Language: "fr", Width: 1920, Height: 640, Vote: 5},
			{Type: "logo", FilePath: "/l-fr2.png", Language: "fr", Width: 420, Height: 160, Vote: 4},
			{Type: "logo", FilePath: "/l-en.png", Language: "en", Width: 2400, Height: 800, Vote: 6}}})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 9001, Title: "Casablanca", Year: 1943, Language: "en"})
	e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: 9002, Title: "Casablanca", Year: 2009, Language: "en"})
	white := color.NRGBA{255, 255, 255, 255}
	for _, f := range []string{"/l-fr.png", "/l-fr2.png", "/l-en.png"} {
		e.images[tmdb.ImageURL(f, "original")] = aitest.LogoPNG(420, 160, white, color.NRGBA{})
	}
	heat.Media[0].Part[0].File = "/films/Heat.1995.1080p.mkv"
	heat.Image = []plex.Image{{Type: "coverPoster", URL: "/library/metadata/105/thumb/1"}, {Type: "background", URL: "/library/metadata/105/art/1"}}
	e.pms.SetImage("/library/metadata/105/thumb/1", 400, 600)
	e.pms.SetPhoto("/library/metadata/105/thumb/1", aitest.LogoPNG(400, 600, white, color.NRGBA{58, 124, 140, 255}))
	e.pms.SetImage("/library/metadata/105/art/1", 3840, 2160)
	e.pms.SetPhoto("/library/metadata/105/art/1", aitest.LogoPNG(960, 540, color.NRGBA{40, 90, 100, 255}, color.NRGBA{30, 70, 80, 255}))
	// #104: Metropolis's MKV holds an English PGS track of 12 made-up captions
	// (testdata/make_harness_pgs.py); the fake model "reads" them back.
	pgsMKV, err := os.ReadFile("testdata/harness_pgs.mkv")
	if err != nil {
		t.Fatal(err)
	}
	metropolis := movie("108", "Metropolis", 1927)
	metropolis.Media[0].Part[0] = plex.Part{ID: 508, Key: "/library/parts/508/1/Metropolis.mkv", Container: "mkv", Size: int64(len(pgsMKV)),
		Stream: []plex.Stream{{ID: 18, StreamType: 3, Codec: "pgs", LanguageTag: "en", Index: 0}}}
	e.pms.SetPartData(508, pgsMKV)
	// #285: titles and summaries left in English, on TMDB in French (Copper
	// Hill's summary only in Canadian French: AI writes that one).
	english := func(key string, id int, title, summary string, year int, fr ...tmdb.Translation) plex.Metadata {
		m := movie(key, title, year)
		m.Summary, m.Guids = summary, []plex.GUID{{ID: fmt.Sprintf("tmdb://%d", id)}}
		e.tmdb.Add(tmdbtest.Entry{Kind: "movie", ID: int64(id), Title: title, Year: year, Language: "en",
			Translations: append([]tmdb.Translation{{Language: "en", Region: "US", Title: title, Overview: summary}}, fr...)})
		return m
	}
	harbour := english("120", 9120, "The Quiet Harbour", "A harbour master finds a boat nobody reported missing.", 2019,
		tmdb.Translation{Language: "fr", Region: "FR", Title: "Le Port tranquille", Overview: "Une capitaine de port trouve un bateau que personne n'a déclaré disparu."})
	copper := english("121", 9121, "Copper Hill", "A mine closes and a town looks for a new name.", 2011,
		tmdb.Translation{Language: "fr", Region: "FR", Title: "La Colline de cuivre"},
		tmdb.Translation{Language: "fr", Region: "CA", Overview: "Une mine ferme."})
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		alien, harbour, copper,
		movie("102", "Blade Runner", 1982, st(12, "en", true)),
		movie("103", "Casablanca", 1942, st(13, "en", true), st(23, "fr", false)),
		movie("104", "Dune", 2021, st(14, "en", true), st(24, "fr", true)),
		heat, ronin,
		movie("106", "Inception", 2010, st(16, "en", true), st(26, "fr", true)),
		eldorado(st(17, "en", true), st(27, "fr", true), st(28, "fr", true)),
		// #37: no text reference, only a PGS track in the MKV; #104: its text can be read with AI.
		metropolis,
		// #42: a French "human" track close to what the fake model answers, for the translation lab's chrF.
		movie("109", "Fargo", 1996, st(19, "en", true), st(29, "fr", true)),
		// #155: a download with split and merged lines, for the AI fix of its doubtful lines.
		movie("111", "Northern Lights", 2024, st(31, "en", true)))
	ref := track(1, 300, 0, "Hello")
	e.pms.SetSubtitleText(27, string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour"))))
	e.pms.SetSubtitleText(28, string(subtitles.FormatSRT(track(7, 300, 0, "Salut"))))
	for _, id := range []int{11, 12, 13, 14, 16, 17} {
		e.pms.SetSubtitleText(id, string(subtitles.FormatSRT(ref)))
	}
	e.pms.SetSubtitleText(25, string(subtitles.FormatSRT(track(1, 300, 500, "Bonjour Neil, c'est Vincent"))))
	e.pms.SetAutoSynced(25, string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour Neil, c'est Vincent"))))
	e.pms.SetSubtitleText(30, string(subtitles.FormatSRT(track(2, 300, 0, "Bonjour"))))
	e.pms.SetAutoSynced(30, string(subtitles.FormatSRT(track(2, 300, 0, "Bonjour"))))
	for id, off := range map[int]int{21: 4000, 26: 1200} {
		e.pms.SetSubtitleText(id, string(subtitles.FormatSRT(track(1, 300, off, "Bonjour"))))
	}
	// #92: Dune's French slips on five lines (a short cut the alignment keeps), for the drift graph.
	dune := track(1, 300, 0, "")
	for i := range dune {
		dune[i].Text = fmt.Sprintf("Ligne %d", i+1)
		if i >= 120 && i < 125 {
			dune[i].Start, dune[i].End = dune[i].Start+1800, dune[i].End+1800
		}
	}
	e.pms.SetSubtitleText(24, string(subtitles.FormatSRT(dune)))
	lines := []string{"Where were you?", "I waited all night.", "It's snowing again.", "Nobody saw anything.", "We should call the chief."}
	fargo, human := track(3, 300, 0, ""), track(3, 300, 0, "")
	for i := range fargo {
		fargo[i].Text = fmt.Sprintf("%s (%d)", lines[i%len(lines)], i)
		human[i].Text = "FR " + fargo[i].Text
		if i%7 == 0 {
			human[i].Text = fmt.Sprintf("Une autre traduction (%d)", i)
		}
	}
	e.pms.SetSubtitleText(19, string(subtitles.FormatSRT(fargo)))
	e.pms.SetSubtitleText(29, string(subtitles.FormatSRT(human)))
	e.pms.SetAutoSynced(21, string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour"))))

	// A French TV library (#7): Dark, linked to the fake TMDB, whose episodes
	// fail the episode checks in different ways and miss a few TMDB episodes.
	e.pms.AddSection(plex.Section{Key: "2", Type: "show", Title: "Séries", Language: "fr-FR"})
	e.pms.SetItems("2", plex.Metadata{RatingKey: "201", Type: "show", Title: "Dark", Year: 2017,
		Summary: "Un enfant disparaît à Winden.", Guids: []plex.GUID{{ID: "tmdb://70523"}}})
	e.pms.SetChildren("201",
		plex.Metadata{RatingKey: "2010", Type: "season", Title: "Specials", Index: 0},
		plex.Metadata{RatingKey: "2011", Type: "season", Title: "Saison 1", Index: 1},
		plex.Metadata{RatingKey: "2012", Type: "season", Title: "Saison 2", Index: 2})
	episode := func(key string, season, n int, title, summary string, thumb bool, audio ...string) plex.Metadata {
		m := plex.Metadata{RatingKey: key, Type: "episode", Title: title, Summary: summary, Index: n, ParentIndex: season, AddedAt: time.Now().Add(-time.Duration(3-season) * 60 * time.Hour).Unix()}
		if thumb {
			m.Thumb = "/library/metadata/" + key + "/thumb/1"
		}
		// An English reference on every episode (#21); French on all but S01E02.
		streams := []plex.Stream{st(40000+n+10*season, "en", true)}
		if season != 1 || n != 2 {
			streams = append(streams, st(30000+n+10*season, "fr", true))
		}
		for _, a := range audio {
			streams = append(streams, plex.Stream{StreamType: 2, LanguageTag: a})
		}
		m.Media = []plex.Media{{VideoResolution: "4k", Part: []plex.Part{{ID: 600, Stream: streams}}}}
		if key == "20111" { // two versions (#117): a 1080p copy with two French tracks of its own
			m.Media = append(m.Media, plex.Media{VideoResolution: "1080", Part: []plex.Part{{ID: 601, Stream: []plex.Stream{
				st(40100, "en", true), st(30100, "fr", true), st(30101, "fr", true)}}}})
		}
		return m
	}
	e.pms.SetChildren("2010", episode("20101", 0, 1, "Making of", "", false, "de"))
	e.pms.SetChildren("2011",
		episode("20111", 1, 1, "Secrets", "A boy vanishes in Winden.", true, "de", "fr"), // English text
		episode("20112", 1, 2, "Épisode 2", "", true, "de"),                              // placeholder, no summary, no French audio
		episode("20113", 1, 3, "Passé et présent", "Ulrich enquête.", false, "de", "fr")) // no thumbnail
	e.pms.SetChildren("2012",
		episode("20121", 2, 1, "Débuts et fins", "Six mois plus tard.", true, "de", "fr"),
		episode("20122", 2, 2, "Les Sombres", "Jonas voyage.", true, "de", "fr"))

	e.tmdb.Add(tmdbtest.Entry{Kind: "tv", ID: 70523, Title: "Dark", Year: 2017, Language: "de",
		Characters:   []string{"Jonas Kahnwald", "Martha Nielsen", "Ulrich Nielsen"},
		Translations: []tmdb.Translation{{Language: "fr", Region: "FR", Title: "Dark", Overview: "Un enfant disparaît à Winden."}}})
	tr := func(en, enOverview, fr, frOverview string) []tmdb.Translation {
		return []tmdb.Translation{{Language: "en", Title: en, Overview: enOverview}, {Language: "fr", Title: fr, Overview: frOverview}}
	}
	e.tmdb.AddSeason(70523, 1)
	e.tmdb.AddEpisodes(70523, 1,
		tmdb.Episode{Number: 1, AirDate: "2017-12-01", Translations: tr("Secrets", "A boy vanishes in Winden.", "Les Secrets", "Un garçon disparaît à Winden.")},
		tmdb.Episode{Number: 2, AirDate: "2017-12-01", Translations: tr("Lies", "", "Mensonges", "Jonas ment.")},
		tmdb.Episode{Number: 3, AirDate: "2017-12-01", Translations: tr("Past and Present", "", "Passé et présent", "Ulrich enquête.")},
		tmdb.Episode{Number: 4, AirDate: "2017-12-01", Translations: tr("Double Lives", "", "Doubles vies", "")}, // missing from Plex
		tmdb.Episode{Number: 5, AirDate: "2017-12-01", Translations: tr("Truths", "", "Vérités", "")},            // missing from Plex
		tmdb.Episode{Number: 6, AirDate: "2999-01-01", Translations: tr("Sic Mundus", "", "Sic Mundus", "")})     // not aired: not missing
	e.tmdb.AddSeason(70523, 2)
	e.tmdb.AddEpisodes(70523, 2,
		tmdb.Episode{Number: 1, AirDate: "2019-06-21", Translations: tr("Beginnings and Endings", "", "Débuts et fins", "")},
		tmdb.Episode{Number: 2, AirDate: "2019-06-21", Translations: tr("Dark Matter", "", "Les Sombres", "")},
		tmdb.Episode{Number: 3, AirDate: "2019-06-21", Translations: tr("Ghosts", "", "Fantômes", "")}) // missing from Plex
	// Episode subtitles (#21): S01E01 4 s late, S02E01 in sync, the rest 1.5 s late.
	for _, k := range []int{1, 11, 12, 13, 21, 22} {
		e.pms.SetSubtitleText(40000+k, string(subtitles.FormatSRT(ref)))
		off := map[int]int{11: 4000, 21: 0}[k]
		if k != 11 && k != 21 {
			off = 1500
		}
		e.pms.SetSubtitleText(30000+k, string(subtitles.FormatSRT(track(1, 300, off, "Bonjour"))))
	}
	fixRef, fixFR := fixTrack(300)
	e.pms.SetSubtitleText(31, string(subtitles.FormatSRT(fixRef)))
	// AI (#20): a fake OpenRouter that translates ("FR …") and runs match checks; #155: the AI fix.
	e.ai.Reply = fakeSubtitleModel
	if caps, err := subtitles.ReadPGSCaptions(t.Context(), bytes.NewReader(pgsMKV), 0); err == nil {
		read := harnessCaptions(caps)
		e.ai.Reply = func(req ai.ChatRequest) aitest.Answer {
			if strings.HasPrefix(req.Messages[0].Content, "Subtitle pictures.") {
				return read(req)
			}
			if strings.HasPrefix(req.Messages[0].Content, "Subtitle fix.") {
				return fakeFixModel(req)
			}
			return fakeSubtitleModel(req)
		}
	}
	// Subtitles from the audio (#239): Heat has two audio tracks and a fake transcoder and
	// speech-to-text model, so "✦ From the audio…" can be tried end to end.
	{
		prev := e.ai.Reply
		e.ai.Reply = func(req ai.ChatRequest) aitest.Answer {
			if len(req.Modalities) > 0 { // #267: an AI logo
				return aitest.Upscaler(4, 0.04)(req)
			}
			if u := req.Messages[len(req.Messages)-1].Content; strings.Contains(u, "made by speech recognition") || strings.Contains(u, "misheard names") {
				return audioModel(req)
			}
			return prev(req)
		}
		e.pms.Segments = 40
		e.pms.SegmentTS = plextest.AudioTS([]byte("audio"))
		e.ai.STTModels = []ai.Model{{ID: ai.DefaultListenModel, Name: "OpenAI: Whisper Large V3", Pricing: ai.Pricing{Prompt: "0.0000075", Completion: "0"}}}
		e.ai.Transcribe = func(_, _, _ string, _ []byte) ai.Transcription {
			var tr ai.Transcription
			tr.Usage.Cost = 0.0004
			for k := range 40 {
				for i, w := range strings.Fields(fmt.Sprintf("Where is Numbr %d going?", k)) {
					at := float64(k)*4 + 0.5 + float64(i)*0.3
					tr.Words = append(tr.Words, ai.Word{Word: w, Start: at, End: at + 0.25})
				}
			}
			return tr
		}
	}
	// Translation jobs (#40): a model per step, two with an OpenRouter batch
	// variant; batches are answered on the next poll (every 5 s here).
	text := ai.Architecture{InputModalities: []string{"text"}, OutputModalities: []string{"text"}}
	e.ai.Models = append(e.ai.Models,
		ai.Model{ID: "anthropic/claude-haiku-5.5", Name: "Anthropic: Claude Haiku 5.5", Architecture: text,
			Pricing: ai.Pricing{Prompt: "0.0000001", Completion: "0.0000005", InputCacheRead: "0.00000001", InputCacheWrite: "0.000000125"}},
		ai.Model{ID: "anthropic/claude-haiku-5.5:batch", Name: "Anthropic: Claude Haiku 5.5 (batch)", Architecture: text,
			Pricing: ai.Pricing{Prompt: "0.00000005", Completion: "0.00000025", InputCacheRead: "0.000000005", InputCacheWrite: "0.0000000625"}},
		// The Saver mix's strong model (#90).
		ai.Model{ID: "anthropic/claude-sonnet-5.5", Name: "Anthropic: Claude Sonnet 5.5", Architecture: text,
			Pricing: ai.Pricing{Prompt: "0.000002", Completion: "0.00001", InputCacheRead: "0.0000002", InputCacheWrite: "0.0000025"}},
		ai.Model{ID: "deepseek/deepseek-v4.1-flash", Name: "DeepSeek: V4.1 Flash", Architecture: text,
			Pricing: ai.Pricing{Prompt: "0.000000051", Completion: "0.000000567", InputCacheRead: "0.000000018"}},
		ai.Model{ID: "deepseek/deepseek-v4.1-flash:batch", Name: "DeepSeek: V4.1 Flash (batch)", Architecture: text,
			Pricing: ai.Pricing{Prompt: "0.00000005", Completion: "0.00000015", InputCacheRead: "0.000000004"}})
	e.deps.AI.PollInterval = 5 * time.Second
	e.do(http.MethodPut, "/api/settings", `{"ai_model_subtitle_prepare":"anthropic/claude-haiku-5.5",`+
		`"ai_model_subtitle_translate":"deepseek/deepseek-v4.1-flash","ai_model_subtitle_review":"anthropic/claude-haiku-5.5",`+
		`"ai_model_subtitle_escalate":"anthropic/claude-haiku-5.5"}`)
	// Batch fix (#38): OpenSubtitles candidates for Blade Runner and S01E02,
	// with one download left, so the batch pauses on the second.
	e.opensubs.Add(
		opensubtitlestest.Sub{FileID: 1, FileName: "br.fr.srt", Release: "Blade Runner 1982 Final Cut", Language: "fr",
			Text: string(subtitles.FormatSRT(track(1, 300, -900, "Bonjour")))},
		// #88: the 2017 sequel's file, which the release-name check never downloads.
		opensubtitlestest.Sub{FileID: 3, FileName: "Blade.Runner.2049.2017.fr.srt", Release: "Blade Runner 2049 2017 Final Cut", Language: "fr",
			Downloads: 5000, Text: string(subtitles.FormatSRT(track(1, 300, 0, "Autre film")))},
		opensubtitlestest.Sub{FileID: 2, FileName: "dark.s01e02.fr.srt", Release: "Dark Épisode 2 WEB", Language: "fr",
			Text: string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour")))},
		// #174: other shows' S01E02 that a search on the words finds too, never downloaded.
		opensubtitlestest.Sub{FileID: 4, FileName: "The.Pitt.S01E02.fr.srt", Release: "The.Pitt.S01E02 Épisode 2", Language: "fr", Downloads: 900},
		opensubtitlestest.Sub{FileID: 5, FileName: "This.City.Is.Ours.S01E02.srt", Release: "This.City.Is.Ours.S01E02 Épisode 2", Language: "fr", Downloads: 300})
	e.opensubs.SetQuota(1, "2099-01-01T06:30:00.000Z")
	e.do(http.MethodPut, "/api/settings", `{"tmdb_token":"tmdb-token","openrouter_api_key":"sk-or-key",`+
		`"opensubtitles_api_key":"os-key","opensubtitles_username":"neo","opensubtitles_password":"zion"}`)
	harnessFiles(t, e)
	e.scanAll()
	// #150: three batch translations refused for a too-low balance, to retry
	// together from the Jobs list once the "credits" are back.
	e.ai.RefuseBatches = true
	var refused []int64
	for key, ref := range map[string]int{"102": 12, "104": 14, "106": 16} {
		var got struct {
			Job ai.Job `json:"job"`
		}
		e.do(http.MethodPost, "/api/items/"+key+"/subtitles/translate", fmt.Sprintf(`{"lang":"fr","reference":%d,"mode":"batch"}`, ref)).decode(t, &got)
		refused = append(refused, got.Job.ID)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		n := 0
		for _, id := range refused {
			if j, _ := e.deps.AI.GetJob(context.Background(), id); j.State == ai.JobFailed {
				n++
			}
		}
		if n == len(refused) {
			break
		}
	}
	e.ai.RefuseBatches = false
	// #199: one plan's translations held at a slow provider (45 min without an
	// answer), for the OpenRouter calls panel and the Jobs list line.
	e.ai.HoldBatches = true
	for key, ref := range map[string]int{"102": 12, "104": 14, "106": 16} {
		e.do(http.MethodPost, "/api/items/"+key+"/subtitles/translate", fmt.Sprintf(`{"lang":"fr","reference":%d,"mode":"batch","regenerate":true,"batch":"harness-plan"}`, ref))
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var n int
		_ = e.db.QueryRow(`SELECT COUNT(*) FROM ai_batches`).Scan(&n)
		if n > 0 {
			break
		}
	}
	if _, err := e.db.Exec(`UPDATE ai_batches SET submitted_at = ?`, time.Now().Add(-45*time.Minute).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	// #155: Northern Lights' download waits in Review, as if Find subtitles had found it.
	var fixDraft draftResponse
	e.uploadDraftTo("111", subtitles.FormatSRT(fixFR), map[string]string{"lang": "fr", "reference_id": "31"}).decode(t, &fixDraft)
	ctx := context.Background()
	if err := e.deps.Subtitles.StartBatch(ctx, []subtitles.BatchItem{{RatingKey: "111", Lang: "fr"}}, subtitles.BatchFromPlex, subtitles.BatchManual, false); err != nil {
		t.Fatal(err)
	}
	_ = e.deps.Subtitles.UpdateBatchItem(ctx, subtitles.BatchItem{RatingKey: "111", Lang: "fr", Status: subtitles.BatchReady, DraftID: fixDraft.Draft.ID,
		Release: "Northern.Lights.2024.WEB", Score: fixDraft.Analysis.Score, Tried: 1, AIScore: -1})
	_ = e.deps.Subtitles.SetBatchState(ctx, subtitles.BatchDone, "")
	// Background sync measure (#57): a server that measures the rows never measured.
	bg := e.deps
	bg.SyncMeasureIdle = 30 * time.Second
	e.srv = httptest.NewServer(New(testUI(), bg))
	t.Cleanup(e.srv.Close)

	u, _ := url.Parse(e.srv.URL)
	cookies := e.c.Jar.Cookies(u)
	ui := spaHandler(os.DirFS("../../web/build"))
	addr := "127.0.0.1:" + os.Getenv("PORT")
	t.Log("dev harness on http://" + addr)
	err = http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			ui.ServeHTTP(w, r)
			return
		}
		req, _ := http.NewRequest(r.Method, e.srv.URL+r.URL.RequestURI(), r.Body)
		req.Header = r.Header.Clone()
		req.Header.Del("Cookie") // the browser may hold another localhost session
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Fatal(err)
}

// eldorado (#37): two French sidecars (one in sync, one from another release),
// an English one, and French PGS tracks in the file, full and forced.
func eldorado(streams ...plex.Stream) plex.Metadata {
	streams = append(streams,
		plex.Stream{ID: 37, StreamType: 3, Codec: "pgs", LanguageTag: "fr"},
		plex.Stream{ID: 38, StreamType: 3, Codec: "pgs", LanguageTag: "fr", Forced: true},
		plex.Stream{StreamType: 2, LanguageTag: "fr"}, plex.Stream{StreamType: 2, LanguageTag: "en"})
	return plex.Metadata{RatingKey: "107", Type: "movie", Title: "La Route d'El Dorado", Year: 2000,
		Media: []plex.Media{{Part: []plex.Part{{ID: 507, File: "/movies/La Route d'El Dorado (2000)/La.Route.d.El.Dorado.2000.1080p.mkv", Stream: streams}}}}}
}

// harnessCaptions answers the PGS pictures of testdata/harness_pgs.mkv with
// their text (make_harness_pgs.py's), the 4th one as unsure.
func harnessCaptions(caps []subtitles.PGSCaption) func(ai.ChatRequest) aitest.Answer {
	texts := []string{"Nobody leaves the harbour\nbefore the bell.", "Then ring it.", "The tide charts are wrong again.",
		"Mr. Alcane? The keeper wants you.", "Tell him I'm on my way.", "♪ Over the grey water ♪", "We have until the lamps go out.",
		"Is that a promise or a warning?", "Both, I'm afraid.", "LIGHTHOUSE KEEPER'S LOG - 1962", "Keep the light burning.\nWhatever happens.", "I will."}
	byURL := map[string]int{}
	for i, c := range caps {
		byURL["data:image/png;base64,"+base64.StdEncoding.EncodeToString(c.PNG)] = i
	}
	return func(req ai.ChatRequest) aitest.Answer {
		type entry struct {
			I    int    `json:"i"`
			Text string `json:"text"`
			Sure bool   `json:"sure"`
		}
		var out []entry
		for i, u := range req.Messages[0].Images {
			if n, ok := byURL[u]; ok && n < len(texts) {
				out = append(out, entry{i, texts[n], n != 3})
			}
		}
		b, _ := json.Marshal(out)
		return aitest.Answer{Text: string(b), Cost: 0.0004 * float64(len(out)), PromptTokens: 300 * len(out), CompletionTokens: 20 * len(out)}
	}
}

// harnessFiles gives the films files on disk, some hard linked, and the
// libraries their folders (#287); the Animation folder stays absent.
func harnessFiles(t *testing.T, e *testEnv) {
	t.Helper()
	root := t.TempDir()
	films, torrents := filepath.Join(root, "films"), filepath.Join(root, "torrents")
	for _, d := range []string{films, torrents} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	file := func(name string, size int64, linked bool) plex.Media {
		path := filepath.Join(films, name)
		f, err := os.Create(path)
		if err == nil {
			err = errors.Join(f.Truncate(size), f.Close()) // sparse: nothing is written
		}
		if err == nil && linked {
			err = os.Link(path, filepath.Join(torrents, name))
		}
		if err != nil {
			t.Fatal(err)
		}
		return plex.Media{Part: []plex.Part{{ID: 500, File: path, Size: size}}}
	}
	add := func(key string, media ...plex.Media) {
		e.pms.EditItem(key, func(m *plex.Metadata) {
			for i, x := range media {
				if i < len(m.Media) && len(m.Media[i].Part) > 0 {
					m.Media[i].Part[0].File, m.Media[i].Part[0].Size = x.Part[0].File, x.Part[0].Size
				} else {
					m.Media = append(m.Media, x)
				}
			}
		})
	}
	add("120", file("The.Quiet.Harbour.2019.2160p.mkv", 58_200_000_000, false))
	add("121", file("Copper.Hill.2011.2160p.mkv", 41_700_000_000, false))
	add("105", file("Heat.1995.2160p.mkv", 31_000_000_000, false), file("Heat.1995.1080p.mkv", 9_200_000_000, true))
	add("102", file("Blade.Runner.1982.mkv", 24_900_000_000, false))
	add("104", file("Dune.2021.mkv", 18_000_000_000, true))
	gone := filepath.Join(films, "Casablanca.1942.mkv")
	add("103", plex.Media{Part: []plex.Part{{ID: 500, File: gone, Size: 5_400_000_000}}})
	add("110", plex.Media{Part: []plex.Part{{ID: 500, File: filepath.Join(root, "animation", "Ronin.mkv"), Size: 12_300_000_000}}})
	for i, key := range []string{"20111", "20112", "20113"} {
		add(key, file(fmt.Sprintf("Dark.S01E0%d.mkv", i+1), 6_100_000_000, false))
	}
	e.pms.SetLocations("1", films, filepath.Join(root, "animation"))
	e.pms.SetLocations("2", films)
}
