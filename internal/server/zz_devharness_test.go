package server

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/plex"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// TestDevHarness serves the built UI (web/build) and the API backed by a fake
// Plex with six movies, signed in, for trying the subtitle studio by hand:
//
//	make web && PORT=8788 DEV_HARNESS=1 go test -run DevHarness -timeout 0 ./internal/server
func TestDevHarness(t *testing.T) {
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
	movie := func(key, title string, year int, streams ...plex.Stream) plex.Metadata {
		return plex.Metadata{RatingKey: key, Type: "movie", Title: title, Year: year,
			Media: []plex.Media{{Part: []plex.Part{{ID: 500, Stream: streams}}}}}
	}
	// Alien has Plex's voice-activity analysis (#114): its French track can be re-timed.
	alien := movie("101", "Alien", 1979, st(11, "en", true), st(21, "fr", true))
	alien.Media[0].HasVoiceActivity = true
	alien.Media[0].Part[0].Stream[1].CanAutoSync = true
	e.pms.AddSection(plex.Section{Key: "1", Type: "movie", Title: "Films", Language: "fr-FR"})
	e.pms.SetItems("1",
		alien,
		movie("102", "Blade Runner", 1982, st(12, "en", true)),
		movie("103", "Casablanca", 1942, st(13, "en", true), st(23, "fr", false)),
		movie("104", "Dune", 2021, st(14, "en", true), st(24, "fr", true)),
		movie("105", "Heat", 1995, st(25, "fr", true)),
		movie("106", "Inception", 2010, st(16, "en", true), st(26, "fr", true)))
	ref := track(1, 300, 0, "Hello")
	for _, id := range []int{11, 12, 13, 14, 16} {
		e.pms.SetSubtitleText(id, string(subtitles.FormatSRT(ref)))
	}
	for id, off := range map[int]int{21: 4000, 24: 0, 25: 0, 26: 1200} {
		e.pms.SetSubtitleText(id, string(subtitles.FormatSRT(track(1, 300, off, "Bonjour"))))
	}
	e.pms.SetAutoSynced(21, string(subtitles.FormatSRT(track(1, 300, 0, "Bonjour"))))
	e.scanAll()

	u, _ := url.Parse(e.srv.URL)
	cookies := e.c.Jar.Cookies(u)
	ui := spaHandler(os.DirFS("../../web/build"))
	addr := "127.0.0.1:" + os.Getenv("PORT")
	t.Log("dev harness on http://" + addr)
	err := http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
