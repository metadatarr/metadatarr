// Package plextest provides fake plex.tv and Plex Media Server endpoints for
// tests. Nothing here talks to the real Plex services.
package plextest

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
)

// PlexTV is a fake plex.tv.
type PlexTV struct {
	*httptest.Server

	mu        sync.Mutex
	nextPin   int64
	pins      map[int64]string // pin id -> approved token ("" = pending)
	users     map[string]plex.User
	resources map[string][]plex.Resource
	// ClientIDs records the X-Plex-Client-Identifier of every request.
	ClientIDs []string
}

// NewPlexTV starts a fake plex.tv; it is closed when the test ends.
func NewPlexTV(t *testing.T) *PlexTV {
	t.Helper()
	f := &PlexTV{pins: map[int64]string{}, users: map[string]plex.User{}, resources: map[string][]plex.Resource{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v2/pins", f.createPin)
	mux.HandleFunc("GET /api/v2/pins/{id}", f.getPin)
	mux.HandleFunc("GET /api/v2/user", f.user)
	mux.HandleFunc("GET /api/v2/resources", f.listResources)
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

// Client returns a plex.Client pointed at this fake.
func (f *PlexTV) Client(clientID string) *plex.Client {
	c := plex.NewClient(clientID)
	c.BaseURL = f.URL
	c.AuthAppURL = f.URL + "/auth"
	return c
}

// AddUser registers an account reachable with token.
func (f *PlexTV) AddUser(token string, u plex.User, resources ...plex.Resource) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[token] = u
	f.resources[token] = resources
}

// ApproveLastPin simulates the user approving the most recent PIN with the
// account identified by token. It returns false if there is no PIN.
func (f *PlexTV) ApproveLastPin(token string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.nextPin == 0 {
		return false
	}
	f.pins[f.nextPin] = token
	return true
}

func (f *PlexTV) record(r *http.Request) {
	f.mu.Lock()
	f.ClientIDs = append(f.ClientIDs, r.Header.Get("X-Plex-Client-Identifier"))
	f.mu.Unlock()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *PlexTV) createPin(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	f.mu.Lock()
	f.nextPin++
	id := f.nextPin
	f.pins[id] = ""
	f.mu.Unlock()
	writeJSON(w, plex.Pin{ID: id, Code: "CODE" + strconv.FormatInt(id, 10)})
}

func (f *PlexTV) getPin(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f.mu.Lock()
	tok, ok := f.pins[id]
	f.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, plex.Pin{ID: id, Code: "CODE" + strconv.FormatInt(id, 10), AuthToken: tok})
}

func (f *PlexTV) tokenUser(r *http.Request) (string, bool) {
	tok := r.Header.Get("X-Plex-Token")
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.users[tok]
	return tok, ok
}

func (f *PlexTV) user(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	tok, ok := f.tokenUser(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	u := f.users[tok]
	f.mu.Unlock()
	writeJSON(w, u)
}

func (f *PlexTV) listResources(w http.ResponseWriter, r *http.Request) {
	f.record(r)
	tok, ok := f.tokenUser(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	res := f.resources[tok]
	f.mu.Unlock()
	if res == nil {
		res = []plex.Resource{}
	}
	writeJSON(w, res)
}

// NewServer starts a fake Plex Media Server that answers /identity with
// machineID when called with token.
func NewServer(t *testing.T, machineID, token string) *httptest.Server {
	t.Helper()
	return NewPMS(t, machineID, token).Server
}

// PMS is a fake Plex Media Server with an in-memory library.
type PMS struct {
	*httptest.Server
	MachineID string
	Token     string
	// SearchHangs makes the subtitle search answer only when the request is
	// cancelled, like a Plex whose subtitle quota is used up.
	SearchHangs bool

	mu           sync.Mutex
	sections     []plex.Section
	items        map[string][]plex.Metadata // section key -> full metadata of movies/shows
	collections  map[string][]plex.Metadata // section key -> full metadata of collections
	children     map[string][]plex.Metadata // show -> seasons, season -> episodes (full metadata)
	byKey        map[string]plex.Metadata   // rating key -> full metadata (items, collections, children)
	failItem     string
	deleteStatus int
	images       map[string]plex.Size            // image path -> size served
	photos       map[string][]byte               // image path -> bytes served by the photo transcoder
	options      map[string][]plex.ArtworkOption // "ratingKey/endpoint" -> listed artwork options
	subtitles    map[int][]byte                  // stream id -> text served by /library/streams/{id}.srt
	synced       map[int][]byte                  // stream id -> text served with autoAdjustSubtitle=1
	nextStream   int
	searchable   map[string][]SearchResult // "ratingKey/lang" -> what Plex's subtitle search lists
	pending      []pendingDownload
	fetching     map[int]*pendingFile // downloaded stream id -> its file, not served yet
	landed       map[int]bool         // downloaded stream ids not renumbered yet
	partData     map[int][]byte       // part id -> file bytes served (with Range) at the part key
	// DownloadReads is how many item reads a subtitle download takes to
	// appear (Plex downloads asynchronously); 0 = at once.
	DownloadReads int
	// RenumberDownloads gives a downloaded stream a new id on the next
	// selection change, as the real Plex does once a download has landed.
	RenumberDownloads bool
	// DownloadFileReads is how many more item reads a landed download's file
	// takes to be served (404 until then, as PMS 1.43 does). A result with no
	// Text never gets a file: its stream is removed instead (a failed download).
	DownloadFileReads int
	// PersistDownloads keeps downloads that are deselected, as a server with
	// SubtitlesPersistIfAdmin on does; by default they are transient (#71).
	PersistDownloads bool
	// Uploads are the images uploaded as a request body (posters, arts, clearLogos).
	Uploads []Upload
	// ImageRequests counts image requests (/library/metadata/{key}/{kind}/{id}).
	ImageRequests int
	// ItemRequests counts /library/metadata/{key} requests.
	ItemRequests int
	// Clips lists the offsets of the clip streams started (#125).
	Clips []string
	// ClipStops lists the clip sessions stopped (#148).
	ClipStops []string
	// AudioStreams lists the audioStreamID of each transcode started (#239), "" when none.
	AudioStreams []string
	// SegmentTS is what every segment of a transcode holds (default: a text stub);
	// Segments is how many segments the media playlist lists (default 2).
	SegmentTS []byte
	Segments  int
	// liveClips are the clip sessions started and not stopped: like a real
	// Plex (#148), a start while one is alive answers HTTP 400 until a
	// decision call is made for the new session.
	liveClips map[string]bool
	decided   map[string]bool
	writes    []string
}

// Upload is an image uploaded to the server.
type Upload struct {
	Path        string // e.g. /library/metadata/101/clearLogos
	ContentType string
	Body        []byte
}

// UploadsSoFar returns the uploads so far.
func (p *PMS) UploadsSoFar() []Upload {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Upload{}, p.Uploads...)
}

// SetPhoto makes the photo transcoder answer data (a real image) for path,
// whatever the size asked.
func (p *PMS) SetPhoto(path string, data []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.photos[path] = data
}

// Writes returns each write request so far as "METHOD path?query".
func (p *PMS) Writes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.writes...)
}

// NewPMS starts a fake Plex Media Server; it is closed when the test ends.
func NewPMS(t *testing.T, machineID, token string) *PMS {
	t.Helper()
	p := &PMS{MachineID: machineID, Token: token,
		items: map[string][]plex.Metadata{}, collections: map[string][]plex.Metadata{}, children: map[string][]plex.Metadata{},
		byKey: map[string]plex.Metadata{}, images: map[string]plex.Size{}, photos: map[string][]byte{},
		options: map[string][]plex.ArtworkOption{}, subtitles: map[int][]byte{}, synced: map[int][]byte{}, landed: map[int]bool{}, nextStream: 9000,
		searchable: map[string][]SearchResult{}, partData: map[int][]byte{}, fetching: map[int]*pendingFile{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /identity", p.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"MediaContainer": map[string]any{
			"machineIdentifier": p.MachineID, "version": "1.41.0",
		}})
	}))
	mux.HandleFunc("GET /library/sections", p.auth(p.listSections))
	mux.HandleFunc("GET /library/sections/{key}/all", p.auth(p.listItems))
	mux.HandleFunc("GET /library/sections/{key}/collections", p.auth(p.listCollections))
	mux.HandleFunc("GET /library/metadata/{key}", p.auth(p.item))
	mux.HandleFunc("GET /library/metadata/{key}/children", p.auth(p.listChildren))
	mux.HandleFunc("GET /library/metadata/{key}/allLeaves", p.auth(p.listLeaves))
	mux.HandleFunc("PUT /library/metadata/{key}", p.auth(p.editItem))
	mux.HandleFunc("POST /library/metadata/{key}/{kind}", p.auth(p.uploadArtwork))
	mux.HandleFunc("POST /library/metadata/{key}/subtitles", p.auth(p.uploadSubtitle))
	mux.HandleFunc("GET /library/streams/{file}", p.auth(p.streamText))
	mux.HandleFunc("DELETE /library/streams/{id}", p.auth(p.deleteStream))
	mux.HandleFunc("GET /library/metadata/{key}/subtitles", p.auth(p.searchSubtitles))
	mux.HandleFunc("PUT /library/metadata/{key}/subtitles", p.auth(p.downloadSubtitle))
	mux.HandleFunc("PUT /library/metadata/{key}/voiceActivity", p.auth(p.analyseVoice))
	mux.HandleFunc("GET /library/parts/{id}/{stamp}/{file}", p.auth(p.partFile))
	// A clip's HLS stream (#125): a master playlist, its media playlist and one segment.
	mux.HandleFunc("GET /video/:/transcode/universal/start.m3u8", p.auth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		p.mu.Lock()
		_, ok := p.byKey[strings.TrimPrefix(q.Get("path"), "/library/metadata/")]
		if ok {
			p.Clips = append(p.Clips, q.Get("offset"))
			p.AudioStreams = append(p.AudioStreams, q.Get("audioStreamID"))
		}
		p.mu.Unlock()
		if !ok || q.Get("session") == "" {
			http.NotFound(w, r)
			return
		}
		p.mu.Lock()
		busy := len(p.liveClips) > 0 && !p.decided[q.Get("session")]
		if !busy {
			if p.liveClips == nil {
				p.liveClips = map[string]bool{}
			}
			p.liveClips[q.Get("session")] = true
		}
		p.mu.Unlock()
		if busy {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = fmt.Fprintf(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=3000000\nsession/%s/base/index.m3u8\n", q.Get("session"))
	}))
	mux.HandleFunc("GET /video/:/transcode/universal/decision", p.auth(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		if p.decided == nil {
			p.decided = map[string]bool{}
		}
		p.decided[r.URL.Query().Get("session")] = true
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"MediaContainer":{"generalDecisionCode":1000}}`))
	}))
	mux.HandleFunc("GET /video/:/transcode/universal/stop", p.auth(func(w http.ResponseWriter, r *http.Request) {
		session := r.URL.Query().Get("session")
		p.mu.Lock()
		live := p.liveClips[session]
		delete(p.liveClips, session)
		if live {
			p.ClipStops = append(p.ClipStops, session)
		}
		p.mu.Unlock()
		if !live {
			http.NotFound(w, r)
		}
	}))
	mux.HandleFunc("GET /video/:/transcode/universal/session/{session}/base/{file}", p.auth(func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		p.mu.Lock()
		n, data := cmp.Or(p.Segments, 2), p.SegmentTS
		p.mu.Unlock()
		switch {
		case file == "index.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\n00000.ts\n")
			for i := 1; i < n; i++ {
				_, _ = fmt.Fprintf(w, "#EXTINF:4,\n/video/:/transcode/universal/session/%s/base/%05d.ts?X-Plex-Token=%s\n", r.PathValue("session"), i, p.Token)
			}
			_, _ = fmt.Fprint(w, "#EXT-X-ENDLIST\n")
		case strings.HasSuffix(file, ".ts"):
			w.Header().Set("Content-Type", "video/mp2t")
			if data == nil {
				data = []byte("TS segment")
			}
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	mux.HandleFunc("PUT /library/parts/{id}", p.auth(p.selectSubtitle))
	mux.HandleFunc("GET /library/metadata/{key}/{kind}", p.auth(p.listArtworkOptions))
	mux.HandleFunc("PUT /library/metadata/{key}/{kind}", p.auth(p.selectArtwork))
	mux.HandleFunc("GET /library/metadata/{key}/{kind}/{id}", p.auth(p.serveImage))
	mux.HandleFunc("GET /photo/:/transcode", p.auth(func(w http.ResponseWriter, r *http.Request) {
		if u := r.URL.Query().Get("url"); !strings.HasPrefix(u, "/library/metadata/") && !strings.HasPrefix(u, "https://") {
			http.NotFound(w, r)
			return
		}
		p.mu.Lock()
		data, ok := p.photos[r.URL.Query().Get("url")]
		p.mu.Unlock()
		if ok {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(data)
			return
		}
		if r.URL.Query().Get("format") == "png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("fake-png:" + r.URL.Query().Get("url") + ":" + r.URL.Query().Get("width")))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg:" + r.URL.Query().Get("url") + ":" + r.URL.Query().Get("width")))
	}))
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

func (p *PMS) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != p.Token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h(w, r)
	}
}

// ClipsSoFar returns Clips, safe to call while the server runs.
func (p *PMS) ClipsSoFar() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.Clips)
}

// ClipStopsSoFar returns ClipStops, safe to call while the server runs.
func (p *PMS) ClipStopsSoFar() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.ClipStops)
}

// AddLiveClip adds a clip session Metadatarr did not start (one from before
// its restart), which makes the next start answer HTTP 400 (#148).
func (p *PMS) AddLiveClip(session string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.liveClips == nil {
		p.liveClips = map[string]bool{}
	}
	p.liveClips[session] = true
}

// LiveClips counts the clip sessions started and not stopped.
func (p *PMS) LiveClips() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.liveClips)
}

// ItemRequestsSoFar returns ItemRequests, safe to call while the server runs.
func (p *PMS) ItemRequestsSoFar() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ItemRequests
}

// AddSection adds a library.
func (p *PMS) AddSection(s plex.Section) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sections = append(p.sections, s)
}

// SetLocations sets the folders a library reads.
func (p *PMS) SetLocations(sectionKey string, paths ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.sections {
		if p.sections[i].Key != sectionKey {
			continue
		}
		p.sections[i].Location = nil
		for _, path := range paths {
			p.sections[i].Location = append(p.sections[i].Location, plex.Location{Path: path})
		}
	}
}

// EditItem changes one item's metadata.
func (p *PMS) EditItem(ratingKey string, edit func(*plex.Metadata)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, group := range []map[string][]plex.Metadata{p.items, p.collections, p.children} {
		for _, list := range group {
			for i := range list {
				if list[i].RatingKey == ratingKey {
					edit(&list[i])
				}
			}
		}
	}
	p.reindexLocked()
}

// SetItems replaces the movies/shows of a section (full metadata).
func (p *PMS) SetItems(sectionKey string, items ...plex.Metadata) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.items[sectionKey] = items
	p.reindexLocked()
}

// reindexLocked rebuilds byKey; callers hold p.mu.
func (p *PMS) reindexLocked() {
	p.byKey = map[string]plex.Metadata{}
	for _, group := range []map[string][]plex.Metadata{p.items, p.collections, p.children} {
		for _, list := range group {
			for _, m := range list {
				p.byKey[m.RatingKey] = m
			}
		}
	}
}

// SetCollections replaces the collections of a section (full metadata).
func (p *PMS) SetCollections(sectionKey string, items ...plex.Metadata) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.collections[sectionKey] = items
	p.reindexLocked()
}

// SetChildren sets the seasons of a show, or the episodes of a season.
func (p *PMS) SetChildren(parentKey string, children ...plex.Metadata) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.children[parentKey] = children
	p.reindexLocked()
}

// SetImage makes the server serve a PNG of the given size at path (e.g.
// "/library/metadata/1/thumb/1"). Other image paths answer 404.
func (p *PMS) SetImage(path string, width, height int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.images[path] = plex.Size{Width: width, Height: height}
}

func (p *PMS) serveImage(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.ImageRequests++
	size, ok := p.images[r.URL.Path]
	p.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(PNGHeader(size.Width, size.Height))
}

// PNGHeader returns the start of a PNG file of the given size: enough for
// its dimensions to be read, not a whole image.
func PNGHeader(width, height int) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 17)
	copy(ihdr, "IHDR")
	binary.BigEndian.PutUint32(ihdr[4:], uint32(width))
	binary.BigEndian.PutUint32(ihdr[8:], uint32(height))
	ihdr[12], ihdr[13] = 8, 6 // 8-bit RGBA
	_ = binary.Write(&b, binary.BigEndian, uint32(13))
	b.Write(ihdr)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(ihdr))
	return b.Bytes()
}

// SetDeleteStatus makes DELETE /library/streams/{id} answer status (0 = normal):
// 403 when "Allow media deletion" is off, 500 when Plex can't remove the file.
func (p *PMS) SetDeleteStatus(status int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deleteStatus = status
}

// FailItem makes /library/metadata/{ratingKey} answer HTTP 500.
func (p *PMS) FailItem(ratingKey string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failItem = ratingKey
}

func container(metadata []plex.Metadata, total int) map[string]any {
	if metadata == nil {
		metadata = []plex.Metadata{}
	}
	return map[string]any{"MediaContainer": map[string]any{
		"size": len(metadata), "totalSize": total, "Metadata": metadata,
	}}
}

// pageOf applies X-Plex-Container-Start/Size and strips what list views do
// not include (images, GUIDs, streams), so callers must fetch details. The
// files are listed, as Plex does.
func pageOf(r *http.Request, all []plex.Metadata) ([]plex.Metadata, int) {
	start, _ := strconv.Atoi(r.URL.Query().Get("X-Plex-Container-Start"))
	size, err := strconv.Atoi(r.URL.Query().Get("X-Plex-Container-Size"))
	if err != nil {
		size = len(all)
	}
	start = min(start, len(all))
	end := min(start+size, len(all))
	out := make([]plex.Metadata, 0, end-start)
	for _, m := range all[start:end] {
		m.Image, m.Guids, m.Media = nil, nil, withoutStreams(m.Media)
		out = append(out, m)
	}
	return out, len(all)
}

func withoutStreams(media []plex.Media) []plex.Media {
	out := slices.Clone(media)
	for i := range out {
		out[i].Part = slices.Clone(out[i].Part)
		for j := range out[i].Part {
			out[i].Part[j].Stream = nil
		}
	}
	return out
}

// episodesLocked are the episodes of a show's seasons; callers hold p.mu.
func (p *PMS) episodesLocked(showKey string) []plex.Metadata {
	var out []plex.Metadata
	for _, season := range p.children[showKey] {
		out = append(out, p.children[season.RatingKey]...)
	}
	return out
}

func (p *PMS) listLeaves(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	eps := p.episodesLocked(r.PathValue("key"))
	writeJSON(w, container(eps, len(eps)))
}

func (p *PMS) listSections(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	writeJSON(w, map[string]any{"MediaContainer": map[string]any{"Directory": p.sections}})
}

func (p *PMS) listItems(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	want := map[string]string{"1": "movie", "2": "show"}[r.URL.Query().Get("type")]
	var all []plex.Metadata
	for _, m := range p.items[r.PathValue("key")] {
		if r.URL.Query().Get("type") == "4" {
			all = append(all, p.episodesLocked(m.RatingKey)...)
		} else if want == "" || m.Type == want {
			all = append(all, m)
		}
	}
	page, total := pageOf(r, all)
	writeJSON(w, container(page, total))
}

func (p *PMS) listCollections(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	page, total := pageOf(r, p.collections[r.PathValue("key")])
	writeJSON(w, container(page, total))
}

func (p *PMS) item(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ItemRequests++
	key := r.PathValue("key")
	if key == p.failItem {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	p.landDownloadsLocked()
	m, ok := p.byKey[key]
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, container([]plex.Metadata{m}, 1))
}

func (p *PMS) listChildren(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	kids := p.children[r.PathValue("key")]
	writeJSON(w, container(kids, len(kids)))
}

// ServerResource builds an owned server resource with the given connections.
func ServerResource(name, machineID, token string, uris ...string) plex.Resource {
	r := plex.Resource{
		Name: name, Product: "Plex Media Server", ProductVersion: "1.41.0",
		ClientIdentifier: machineID, Provides: "server", Owned: true, Presence: true,
		AccessToken: token,
	}
	for _, u := range uris {
		r.Connections = append(r.Connections, plex.Connection{
			Protocol: strings.SplitN(u, ":", 2)[0], URI: u, Local: true,
		})
	}
	return r
}

// edit applies fn to the stored item; callers hold p.mu.
func (p *PMS) edit(w http.ResponseWriter, r *http.Request, fn func(m *plex.Metadata)) {
	p.writes = append(p.writes, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	key := r.PathValue("key")
	if _, ok := p.byKey[key]; !ok {
		http.NotFound(w, r)
		return
	}
	for _, group := range []map[string][]plex.Metadata{p.items, p.collections, p.children} {
		for _, list := range group {
			for i := range list {
				if list[i].RatingKey == key {
					fn(&list[i])
				}
			}
		}
	}
	p.reindexLocked()
}

// editItem applies field.value parameters (field.locked is only logged).
func (p *PMS) editItem(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	q := r.URL.Query()
	p.edit(w, r, func(m *plex.Metadata) {
		for field, dst := range map[string]*string{"title": &m.Title, "originalTitle": &m.OriginalTitle,
			"titleSort": &m.TitleSort, "summary": &m.Summary, "tagline": &m.Tagline} {
			if q.Has(field + ".value") {
				*dst = q.Get(field + ".value")
			}
		}
		if q.Has("year.value") {
			m.Year, _ = strconv.Atoi(q.Get("year.value"))
		}
	})
}

// uploadArtwork adds a poster (posters), background (arts), logo (clearLogos) or square art (squareArts).
// With ?url= Plex downloads the image; without, the body is the image.
func (p *PMS) uploadArtwork(w http.ResponseWriter, r *http.Request) {
	typ, ok := map[string]string{"posters": "coverPoster", "arts": "background", "clearLogos": "clearLogo", "squareArts": "backgroundSquare"}[r.PathValue("kind")]
	body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if !ok || (r.URL.Query().Get("url") == "" && len(body) == 0) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(body) > 0 {
		p.Uploads = append(p.Uploads, Upload{Path: r.URL.Path, ContentType: r.Header.Get("Content-Type"), Body: body})
	}
	p.edit(w, r, func(m *plex.Metadata) {
		m.Image = append(m.Image, plex.Image{Type: typ, URL: "/library/metadata/" + m.RatingKey + "/" + typ + "/1"})
	})
}

// Artwork endpoints: list (GET) and upload (POST) / select (PUT), with the
// Plex image type each one sets.
var (
	listEndpoints   = map[string]string{"posters": "coverPoster", "arts": "background", "clearLogos": "clearLogo", "squareArts": "backgroundSquare"}
	selectEndpoints = map[string]string{"poster": "posters", "art": "arts", "clearLogo": "clearLogos", "squareArt": "squareArts"}
)

// SetArtworkOptions sets what GET /library/metadata/{key}/{endpoint} lists
// (endpoint: posters, arts, clearLogos, squareArts).
func (p *PMS) SetArtworkOptions(ratingKey, endpoint string, opts ...plex.ArtworkOption) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.options[ratingKey+"/"+endpoint] = opts
}

// listArtworkOptions answers like PMS: a MediaContainer of Metadata entries
// with key, ratingKey, thumb, provider and selected (no language, no size).
func (p *PMS) listArtworkOptions(w http.ResponseWriter, r *http.Request) {
	if _, ok := listEndpoints[r.PathValue("kind")]; !ok {
		http.NotFound(w, r)
		return
	}
	p.mu.Lock()
	_, known := p.byKey[r.PathValue("key")]
	opts := append([]plex.ArtworkOption{}, p.options[r.PathValue("key")+"/"+r.PathValue("kind")]...)
	p.mu.Unlock()
	if !known {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, map[string]any{"MediaContainer": map[string]any{
		"size": len(opts), "identifier": "com.plexapp.plugins.library", "Metadata": opts,
	}})
}

// selectArtwork makes the item use one of its listed options
// (PUT /library/metadata/{key}/poster|art|clearLogo|squareArt?url=<ratingKey>).
func (p *PMS) selectArtwork(w http.ResponseWriter, r *http.Request) {
	endpoint, ok := selectEndpoints[r.PathValue("kind")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key, want := r.PathValue("key"), r.URL.Query().Get("url")
	opts := p.options[key+"/"+endpoint]
	found := false
	for i := range opts {
		opts[i].Selected = opts[i].RatingKey == want
		found = found || opts[i].Selected
	}
	if !found {
		p.writes = append(p.writes, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		http.Error(w, "no such option", http.StatusNotFound)
		return
	}
	typ := listEndpoints[endpoint]
	p.edit(w, r, func(m *plex.Metadata) {
		m.Image = slices.DeleteFunc(m.Image, func(im plex.Image) bool { return im.Type == typ })
		m.Image = append(m.Image, plex.Image{Type: typ, URL: "/library/metadata/" + m.RatingKey + "/" + typ + "/2"})
	})
}

// SetSubtitleText makes GET /library/streams/{id}.srt serve text for a
// stream that has a key (sidecar); embedded streams (no key) answer 501 as
// PMS 1.43 does.
func (p *PMS) SetSubtitleText(streamID int, text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.subtitles[streamID] = []byte(text)
}

// SubtitleText returns what a stream serves (an uploaded subtitle's body).
func (p *PMS) SubtitleText(streamID int) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.subtitles[streamID])
}

// SetAutoSynced makes a sidecar stream serve text when asked with
// autoAdjustSubtitle=1 (Plex's voice-activity re-timing); without it, the
// stream serves its usual text, as PMS does before the analysis.
func (p *PMS) SetAutoSynced(streamID int, text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.synced[streamID] = []byte(text)
}

// streams calls fn on every stream of every item.
func (p *PMS) eachStream(fn func(m *plex.Metadata, part *plex.Part, st *plex.Stream)) {
	for _, group := range []map[string][]plex.Metadata{p.items, p.collections, p.children} {
		for _, list := range group {
			for i := range list {
				for mi := range list[i].Media {
					for pi := range list[i].Media[mi].Part {
						part := &list[i].Media[mi].Part[pi]
						for si := range part.Stream {
							fn(&list[i], part, &part.Stream[si])
						}
					}
				}
			}
		}
	}
}

func (p *PMS) streamText(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(strings.TrimSuffix(r.PathValue("file"), ".srt"))
	p.mu.Lock()
	defer p.mu.Unlock()
	sidecar := false
	p.eachStream(func(_ *plex.Metadata, _ *plex.Part, st *plex.Stream) {
		sidecar = sidecar || (st.ID == id && st.Key != "")
	})
	text, ok := p.subtitles[id]
	if t, synced := p.synced[id]; synced && r.URL.Query().Get("autoAdjustSubtitle") == "1" {
		text = t
	}
	switch {
	case err != nil || r.URL.Query().Get("format") != "srt":
		http.Error(w, "bad request", http.StatusBadRequest)
	case !sidecar:
		http.Error(w, "not implemented", http.StatusNotImplemented)
	case !ok:
		http.NotFound(w, r)
	default:
		w.Header().Set("Content-Type", "text/html") // as PMS 1.43 does
		_, _ = w.Write(text)
	}
}

// uploadSubtitle accepts only python-plexapi's parameters (title, format), as
// PMS 1.43 does, guesses the language from ".xx." in the title, adds the
// stream to the item's first part and selects it.
func (p *PMS) uploadSubtitle(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if q.Has("language") || q.Has("forced") || q.Has("hearingImpaired") || q.Has("mediaItemID") {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if q.Get("title") == "" || q.Get("format") != "srt" || len(body) == 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// PMS 1.43 takes the last tag before the extension as the language, even
	// "forced" or "sdh" ("sdh" is Southern Kurdish), and sets no flag from them.
	lang := ""
	if parts := strings.Split(q.Get("title"), "."); len(parts) >= 3 {
		lang = parts[len(parts)-2]
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextStream++
	id := p.nextStream
	p.subtitles[id] = body
	p.edit(w, r, func(m *plex.Metadata) {
		if len(m.Media) == 0 || len(m.Media[0].Part) == 0 {
			return
		}
		part := &m.Media[0].Part[0]
		for i := range part.Stream {
			if part.Stream[i].StreamType == plex.StreamSubtitle {
				part.Stream[i].Selected = false
			}
		}
		part.Stream = append(part.Stream, plex.Stream{ID: id, StreamType: plex.StreamSubtitle, Codec: "srt",
			LanguageTag: lang, Title: q.Get("title"), Key: "/library/streams/" + strconv.Itoa(id), Selected: true})
	})
	p.dropTransientLocked()
}

func (p *PMS) selectSubtitle(w http.ResponseWriter, r *http.Request) {
	partID, err1 := strconv.Atoi(r.PathValue("id"))
	streamID, err2 := strconv.Atoi(r.URL.Query().Get("subtitleStreamID"))
	if err1 != nil || err2 != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.writes = append(p.writes, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	p.eachStream(func(_ *plex.Metadata, part *plex.Part, st *plex.Stream) {
		if part.ID == partID && st.StreamType == plex.StreamSubtitle {
			st.Selected = st.ID == streamID
		}
	})
	p.dropTransientLocked()
	for old := range p.landed {
		if !p.RenumberDownloads {
			break
		}
		delete(p.landed, old)
		p.nextStream++
		id := p.nextStream
		p.eachStream(func(_ *plex.Metadata, _ *plex.Part, st *plex.Stream) {
			if st.ID == old {
				st.ID, st.Key = id, "/library/streams/"+strconv.Itoa(id)
			}
		})
		if text, ok := p.subtitles[old]; ok {
			p.subtitles[id] = text
			delete(p.subtitles, old)
		}
	}
	p.reindexLocked()
}

// SearchResult is a result of Plex's subtitle search, with the text Plex
// downloads when it is picked.
type SearchResult struct {
	plex.SubtitleResult
	Text string
}

// SetSearchResults sets what GET /library/metadata/{key}/subtitles?language=lang lists.
func (p *PMS) SetSearchResults(ratingKey, lang string, results ...SearchResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.searchable[ratingKey+"/"+lang] = results
}

func (p *PMS) searchSubtitles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("language") == "" || q.Get("hearingImpaired") != "0" || q.Get("forced") != "0" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	res, hangs := p.searchable[r.PathValue("key")+"/"+q.Get("language")], p.SearchHangs
	p.mu.Unlock()
	if hangs {
		<-r.Context().Done()
		return
	}
	list := []plex.SubtitleResult{}
	for _, x := range res {
		list = append(list, x.SubtitleResult)
	}
	writeJSON(w, map[string]any{"MediaContainer": map[string]any{"size": len(list), "Stream": list}})
}

type pendingFile struct {
	text  string
	reads int
}

type pendingDownload struct {
	ratingKey, lang string
	result          SearchResult
	reads           int
}

// downloadSubtitle queues the picked result; it lands on the item's first
// part, selected, after DownloadReads item reads.
func (p *PMS) downloadSubtitle(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.writes = append(p.writes, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	key, want := r.PathValue("key"), r.URL.Query().Get("key")
	for k, list := range p.searchable {
		for _, x := range list {
			if strings.HasPrefix(k, key+"/") && x.Key == want {
				p.pending = append(p.pending, pendingDownload{key, strings.TrimPrefix(k, key+"/"), x, p.DownloadReads})
				p.landDownloadsLocked()
				return
			}
		}
	}
	http.Error(w, "no such subtitle", http.StatusNotFound)
}

// landDownloadsLocked adds the downloads that are due, then serves (or, when
// the download failed, removes) the files that are due; callers hold p.mu.
func (p *PMS) landDownloadsLocked() {
	defer p.fetchFilesLocked()
	keep := p.pending[:0]
	for _, d := range p.pending {
		if d.reads > 0 {
			d.reads--
			keep = append(keep, d)
			continue
		}
		p.nextStream++
		id := p.nextStream
		p.fetching[id] = &pendingFile{d.result.Text, p.DownloadFileReads}
		p.landed[id] = true
		transient := "1"
		if p.PersistDownloads {
			transient = ""
		}
		for _, group := range []map[string][]plex.Metadata{p.items, p.collections, p.children} {
			for _, list := range group {
				for i := range list {
					if list[i].RatingKey != d.ratingKey || len(list[i].Media) == 0 || len(list[i].Media[0].Part) == 0 {
						continue
					}
					part := &list[i].Media[0].Part[0]
					for j := range part.Stream {
						if part.Stream[j].StreamType == plex.StreamSubtitle {
							part.Stream[j].Selected = false
						}
					}
					part.Stream = append(part.Stream, plex.Stream{ID: id, StreamType: plex.StreamSubtitle, Codec: "srt",
						LanguageTag: d.lang, Title: d.result.Title, Key: "/library/streams/" + strconv.Itoa(id), Selected: true, Transient: transient})
				}
			}
		}
	}
	p.pending = keep
	p.dropTransientLocked()
	p.reindexLocked()
}

// dropTransientLocked deletes the downloaded (transient) subtitles that are
// not selected, as PMS 1.43.5 does with SubtitlesPersistIfAdmin off (#71).
func (p *PMS) dropTransientLocked() {
	var gone []int
	p.eachStream(func(_ *plex.Metadata, _ *plex.Part, st *plex.Stream) {
		if st.Transient == "1" && !st.Selected {
			gone = append(gone, st.ID)
		}
	})
	for _, id := range gone {
		p.removeStreamLocked(id)
		delete(p.subtitles, id)
		delete(p.fetching, id)
		delete(p.landed, id)
	}
	p.reindexLocked()
}

func (p *PMS) fetchFilesLocked() {
	for id, f := range p.fetching {
		if f.reads > 0 {
			f.reads--
			continue
		}
		delete(p.fetching, id)
		if f.text != "" {
			p.subtitles[id] = []byte(f.text)
			continue
		}
		p.removeStreamLocked(id)
	}
	p.reindexLocked()
}

// removeStreamLocked drops a stream from every item.
func (p *PMS) removeStreamLocked(id int) {
	for _, group := range []map[string][]plex.Metadata{p.items, p.collections, p.children} {
		for _, list := range group {
			for i := range list {
				for j := range list[i].Media {
					for k := range list[i].Media[j].Part {
						part := &list[i].Media[j].Part[k]
						part.Stream = slices.DeleteFunc(part.Stream, func(st plex.Stream) bool { return st.ID == id })
					}
				}
			}
		}
	}
}

// deleteStream removes an external (keyed) stream; an embedded one answers
// 400 (it is part of the file), an unknown id 404.
// analyseVoice runs the voice-activity analysis at once: the item's media get
// HasVoiceActivity and its external text tracks CanAutoSync.
func (p *PMS) analyseVoice(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.writes = append(p.writes, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	key := r.PathValue("key")
	if _, ok := p.byKey[key]; !ok {
		http.NotFound(w, r)
		return
	}
	for _, group := range []map[string][]plex.Metadata{p.items, p.children} {
		for _, list := range group {
			for i := range list {
				if list[i].RatingKey != key {
					continue
				}
				for mi := range list[i].Media {
					list[i].Media[mi].HasVoiceActivity = true
					for _, part := range list[i].Media[mi].Part {
						for si := range part.Stream {
							st := &part.Stream[si]
							st.CanAutoSync = st.CanAutoSync || (st.StreamType == 3 && st.Key != "" && st.Codec != "pgs")
						}
					}
				}
			}
		}
	}
	p.reindexLocked()
}

func (p *PMS) deleteStream(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.writes = append(p.writes, r.Method+" "+r.URL.Path)
	found, external := false, false
	p.eachStream(func(_ *plex.Metadata, _ *plex.Part, st *plex.Stream) {
		if st.ID == id {
			found, external = true, st.Key != ""
		}
	})
	switch {
	case p.deleteStatus != 0:
		http.Error(w, http.StatusText(p.deleteStatus), p.deleteStatus)
	case err != nil || (found && !external):
		http.Error(w, "bad request", http.StatusBadRequest)
	case !found:
		http.NotFound(w, r)
	default:
		p.removeStreamLocked(id)
		delete(p.subtitles, id)
		p.reindexLocked()
	}
}

// SetPartData makes the part's key serve data (with HTTP Range, as PMS does).
func (p *PMS) SetPartData(partID int, data []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.partData[partID] = data
}

func (p *PMS) partFile(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	p.mu.Lock()
	data, ok := p.partData[id]
	p.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, r.PathValue("file"), time.Time{}, bytes.NewReader(data))
}

// AudioTS wraps audio in an MPEG-TS segment as Plex's transcoder writes one
// (a PAT, a PMT with one MP3 stream, and the audio in PES packets), for
// PMS.SegmentTS (#239).
func AudioTS(audio []byte) []byte {
	packet := func(pid int, pusi bool, payload []byte) []byte {
		b := bytes.Repeat([]byte{0xFF}, 188)
		b[0], b[1], b[2] = 0x47, byte(pid>>8)&0x1F, byte(pid)
		if pusi {
			b[1] |= 0x40
		}
		if pad := 184 - len(payload); pad > 0 { // stuffing in an adaptation field
			b[3], b[4] = 0x30, byte(pad-1)
			if pad > 1 {
				b[5] = 0
			}
			copy(b[4+pad:], payload)
			return b
		}
		b[3] = 0x10
		copy(b[4:], payload)
		return b
	}
	pat := []byte{0, 0, 0xB0, 13, 0, 1, 0xC1, 0, 0, 0, 1, 0xE1, 0x00, 0, 0, 0, 0}
	pmt := []byte{0, 2, 0xB0, 18, 0, 1, 0xC1, 0, 0, 0xE1, 0x01, 0xF0, 0, 0x03, 0xE1, 0x01, 0xF0, 0, 0, 0, 0, 0}
	out := append(packet(0, true, pat), packet(0x100, true, pmt)...)
	pes := append([]byte{0, 0, 1, 0xC0, 0, 0, 0x80, 0, 0}, audio...)
	for first := true; len(pes) > 0; first = false {
		n := min(len(pes), 184)
		out = append(out, packet(0x101, first, pes[:n])...)
		pes = pes[n:]
	}
	return out
}
