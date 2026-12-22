package server

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/plex"
)

// "▶ Watch this moment" (#125, storyboard 03e): the video from a moment on,
// with both subtitles, as in the iOS app. The browser plays Plex's HLS
// transcode streamed through Metadatarr: the Plex token never reaches it.
// Only the sessions this server started are proxied, and only under Plex's
// transcode session path. Nothing in the library changes.

const clipTTL = 30 * time.Minute // since its last file

// clipSessions are the HLS sessions started for the page, by id.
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

// take removes and returns the live sessions of key ("" for every item), to
// be stopped in Plex (#148).
func (c *clipSessions) take(key string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var ids []string
	for id, v := range c.byID {
		if key == "" || v.key == key {
			ids = append(ids, id)
			delete(c.byID, id)
		}
	}
	return ids
}

func (c *clipSessions) valid(id, key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.byID[id]
	if !ok || v.key != key || time.Now().After(v.expires) {
		return false
	}
	v.expires = time.Now().Add(clipTTL) // a long edit keeps its video
	c.byID[id] = v
	return true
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
	// One clip plays at a time (#148, #168): the sessions still alive are
	// stopped first, or Plex may refuse the next start with HTTP 400.
	stopClips(r.Context(), st.pms, s.clips.take(""))
	session := s.clips.add(key)
	resp, err := st.pms.ClipPlaylist(r.Context(), key, version, at, session)
	if he := (*plex.HTTPError)(nil); errors.As(err, &he) && he.Status == http.StatusBadRequest {
		// As Plex Web does: ask for the decision, then start again once.
		slog.Debug("clip: start refused, retrying after the decision", "item", key)
		if derr := st.pms.ClipDecision(r.Context(), key, version, at, session); derr == nil {
			resp, err = st.pms.ClipPlaylist(r.Context(), key, version, at, session)
		}
	}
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

// clipStopper ends Plex transcode sessions; *plex.PMS is one.
type clipStopper interface {
	ClipStop(ctx context.Context, session string) error
}

// stopClips ends sessions in Plex, best effort: a session Plex already ended
// answers 404, which is fine.
func stopClips(ctx context.Context, pms clipStopper, ids []string) {
	for _, id := range ids {
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := pms.ClipStop(sctx, id); err != nil {
			slog.Debug("clip: stop", "session", id, "err", err)
		}
		cancel()
	}
}

// handleClipStop ends the item's clip sessions when its dialog closes or
// moves to another moment (#148): DELETE …/clip. Nothing in the library changes.
func (s *Server) handleClipStop(w http.ResponseWriter, r *http.Request) {
	ids := s.clips.take(r.PathValue("key"))
	if len(ids) > 0 {
		pms, err := s.auth.ServerClient(r.Context())
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		stopClips(r.Context(), pms, ids)
	}
	w.WriteHeader(http.StatusNoContent)
}
