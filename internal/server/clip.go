package server

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// "▶ Watch this moment" (#125, storyboard 03e): a short stretch of the video
// with both subtitles, as in the iOS app. The browser plays Plex's HLS
// transcode streamed through Metadatarr: the Plex token never reaches it.
// Only the sessions this server started are proxied, and only under Plex's
// transcode session path. Nothing in the library changes.

const clipTTL = 30 * time.Minute

// clipSessions are the HLS sessions started for the studio, by id.
type clipSessions struct {
	mu   sync.Mutex
	byID map[string]clipSession
}

type clipSession struct {
	key     string
	expires time.Time
}

func (c *clipSessions) add(key string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	id := "mdr-" + hex.EncodeToString(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byID == nil {
		c.byID = map[string]clipSession{}
	}
	now := time.Now()
	for k, v := range c.byID {
		if now.After(v.expires) {
			delete(c.byID, k)
		}
	}
	c.byID[id] = clipSession{key: key, expires: now.Add(clipTTL)}
	return id
}

func (c *clipSessions) valid(id, key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.byID[id]
	return ok && v.key == key && time.Now().Before(v.expires)
}

// Plex may write a playlist URI as an absolute path, with its token: they
// become paths under the item's clip route, without it.
var (
	plexTranscodePath = regexp.MustCompile(`^/video/:/transcode/universal/`)
	plexTokenParam    = regexp.MustCompile(`([?&])X-Plex-Token=[^&]*&?`)
	clipRest          = regexp.MustCompile(`^(mdr-[0-9a-f]{24})/[A-Za-z0-9_./-]+$`)
)

func rewritePlaylist(data []byte, key string) []byte {
	var out bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if line != "" && !strings.HasPrefix(line, "#") {
			line = plexTranscodePath.ReplaceAllString(line, "/api/items/"+key+"/clip/")
			line = strings.TrimRight(plexTokenParam.ReplaceAllString(line, "$1"), "?&")
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	return out.Bytes()
}

// handleClipStart starts Plex's HLS stream of the item from at seconds
// (version: the media index, for an item Plex holds more than once) and
// answers its master playlist. GET …/clip/start.m3u8?at=1260&version=0.
func (s *Server) handleClipStart(w http.ResponseWriter, r *http.Request) {
	at, err1 := strconv.Atoi(r.URL.Query().Get("at"))
	version, err2 := strconv.Atoi(cmp.Or(r.URL.Query().Get("version"), "0"))
	if err1 != nil || err2 != nil || at < 0 || version < 0 || version > 20 {
		writeError(w, http.StatusBadRequest, "at (seconds) and version (a media index) must be whole numbers")
		return
	}
	st, ok := s.openStudio(w, r)
	if !ok {
		return
	}
	if st.item.Type != "movie" && st.item.Type != "episode" {
		writeError(w, http.StatusBadRequest, "only movies and episodes have a video")
		return
	}
	key := st.item.RatingKey
	session := s.clips.add(key)
	resp, err := st.pms.ClipPlaylist(r.Context(), key, version, at, session)
	if err != nil {
		slog.Warn("clip: start", "item", key, "err", err)
		writeError(w, http.StatusFailedDependency, "Plex could not stream this video: "+err.Error())
		return
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusFailedDependency, "Plex's stream stopped")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(rewritePlaylist(data, key))
}

// handleClipFile proxies a playlist or a segment of a session this server
// started: GET …/clip/session/{session}/{path}.
func (s *Server) handleClipFile(w http.ResponseWriter, r *http.Request) {
	key, rest := r.PathValue("key"), r.PathValue("rest")
	m := clipRest.FindStringSubmatch(rest)
	if m == nil || strings.Contains(rest, "..") || !s.clips.valid(m[1], key) {
		writeError(w, http.StatusNotFound, "no such clip")
		return
	}
	pms, err := s.auth.ServerClient(r.Context())
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	resp, err := pms.ClipFile(r.Context(), rest)
	if err != nil {
		slog.Debug("clip: file", "item", key, "err", err)
		writeError(w, http.StatusFailedDependency, "Plex's stream is not ready")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasSuffix(rest, ".m3u8") {
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			writeError(w, http.StatusFailedDependency, "Plex's stream stopped")
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = w.Write(rewritePlaylist(data, key))
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	_, _ = io.Copy(w, resp.Body)
}
