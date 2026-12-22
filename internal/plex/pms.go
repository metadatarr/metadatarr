package plex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/metadatarr/metadatarr/internal/secret"
)

// Plex metadata type numbers used by /library/sections/{key}/all?type=N.
const (
	TypeMovie = 1
	TypeShow  = 2
	// TypeEpisode lists a show library's episodes, all seasons together.
	TypeEpisode = 4
)

// PMS is a client for one Plex Media Server.
type PMS struct {
	BaseURL  string
	Token    secret.String
	ClientID string
	HTTP     *http.Client
}

// NewPMS returns a client for the server at baseURL.
func NewPMS(baseURL string, token secret.String, clientID string) *PMS {
	return &PMS{BaseURL: baseURL, Token: token, ClientID: clientID, HTTP: &http.Client{Timeout: 60 * time.Second, Transport: Transport}}
}

// Section is a library.
type Section struct {
	Key      string `json:"key"`
	UUID     string `json:"uuid"`
	Type     string `json:"type"` // movie, show, artist, photo
	Title    string `json:"title"`
	Language string `json:"language"`
	Agent    string `json:"agent"`
	// Location are the folders the library reads, as the server sees them.
	Location []Location `json:"Location"`
}

// Location is a folder of a library.
type Location struct {
	Path string `json:"path"`
}

// Tag is a named tag (genre, ...).
type Tag struct {
	Tag string `json:"tag"`
}

// GUID is an external identifier such as "tmdb://603".
type GUID struct {
	ID string `json:"id"`
}

// Image is an artwork entry; Type is e.g. coverPoster, background, clearLogo.
type Image struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

// Stream is an audio (2) or subtitle (3) track; video is 1.
type Stream struct {
	ID              int    `json:"id"`
	StreamType      int    `json:"streamType"`
	Codec           string `json:"codec"`        // srt, ass, pgs, ...
	LanguageCode    string `json:"languageCode"` // ISO 639-2, e.g. "fra"
	LanguageTag     string `json:"languageTag"`  // BCP 47, e.g. "fr"
	Title           string `json:"title"`
	DisplayTitle    string `json:"displayTitle"`
	Forced          bool   `json:"forced"`
	HearingImpaired bool   `json:"hearingImpaired"`
	Selected        bool   `json:"selected"`
	// CanAutoSync: Plex can re-time this subtitle from voice activity (see AutoSyncedSubtitle).
	CanAutoSync bool `json:"canAutoSync"`
	// FrameRate is set on video streams (e.g. 23.976).
	FrameRate float64 `json:"frameRate"`
	// Key is set for sidecar and downloaded subtitles ("/library/streams/12"),
	// empty for tracks embedded in the media file.
	Key string `json:"key"`
	// Transient is "1" on a subtitle Plex downloaded from its own search: with
	// SubtitlesPersistIfAdmin off (the default) Plex deletes it once deselected.
	Transient string `json:"transient"`
	// Index is the track's position in the media file (0-based, as ffprobe numbers streams).
	Index int `json:"index"`
	// Channels is an audio track's channel count (#239).
	Channels int `json:"channels"`
}

// StreamSubtitle is the streamType of subtitle tracks.
const StreamSubtitle = 3

// Part is a media file.
type Part struct {
	ID int `json:"id"`
	// Key streams the file ("/library/parts/{id}/{changestamp}/file.mkv");
	// it answers HTTP Range requests with 206.
	Key       string   `json:"key"`
	File      string   `json:"file"` // path on the server, e.g. /movies/The.Matrix.1999.1080p.mkv
	Size      int64    `json:"size"`
	Container string   `json:"container"` // mkv, mp4, mov, avi, ...
	Stream    []Stream `json:"Stream"`
}

// Media is one version of an item.
type Media struct {
	ID int `json:"id"`
	// HasVoiceActivity is set once Plex has run voice-activity analysis
	// (needed by AutoSyncedSubtitle).
	HasVoiceActivity bool `json:"hasVoiceActivity"`
	Duration         int  `json:"duration"` // ms
	// VideoResolution is Plex's label for the file's resolution: "4k", "1080", "720", "sd".
	VideoResolution string `json:"videoResolution"`
	Part            []Part `json:"Part"`
}

// Metadata is a Plex item (movie, show, season, collection).
type Metadata struct {
	RatingKey             string  `json:"ratingKey"`
	ParentRatingKey       string  `json:"parentRatingKey"`
	GUID                  string  `json:"guid"`
	Type                  string  `json:"type"`
	Title                 string  `json:"title"`
	TitleSort             string  `json:"titleSort"`
	OriginalTitle         string  `json:"originalTitle"`
	Summary               string  `json:"summary"`
	Tagline               string  `json:"tagline"`
	Year                  int     `json:"year"`
	OriginallyAvailableAt string  `json:"originallyAvailableAt"`
	ContentRating         string  `json:"contentRating"`
	Studio                string  `json:"studio"`
	Thumb                 string  `json:"thumb"`
	Art                   string  `json:"art"`
	Index                 int     `json:"index"`       // season or episode number
	ParentIndex           int     `json:"parentIndex"` // an episode's season number
	AddedAt               int64   `json:"addedAt"`
	UpdatedAt             int64   `json:"updatedAt"`
	Genre                 []Tag   `json:"Genre"`
	Guids                 []GUID  `json:"Guid"`
	Image                 []Image `json:"Image"`
	Media                 []Media `json:"Media"`
}

type mediaContainer struct {
	MediaContainer struct {
		Size      int        `json:"size"`
		TotalSize int        `json:"totalSize"`
		Directory []Section  `json:"Directory"`
		Metadata  []Metadata `json:"Metadata"`
	} `json:"MediaContainer"`
}

func (p *PMS) get(ctx context.Context, path string, q url.Values) (*mediaContainer, error) {
	var mc mediaContainer
	if err := p.getInto(ctx, path, q, &mc); err != nil {
		return nil, err
	}
	return &mc, nil
}

// getInto decodes a JSON answer into v.
func (p *PMS) getInto(ctx context.Context, path string, q url.Values, v any) error {
	u := strings.TrimRight(p.BaseURL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	setPlexHeaders(req, p.ClientID, p.Token)
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("plex server request %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return &HTTPError{Path: path, Status: resp.StatusCode}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(v); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

// HTTPError is a Plex Media Server answer other than 200 (and 401/403).
type HTTPError struct {
	Path   string
	Status int
	Body   string // the start of Plex's answer, for the logs (it says why, sometimes)
}

func (e *HTTPError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("plex server %s: HTTP %d: %s", e.Path, e.Status, e.Body)
	}
	return fmt.Sprintf("plex server %s: HTTP %d", e.Path, e.Status)
}

// Sections lists the server's libraries.
func (p *PMS) Sections(ctx context.Context) ([]Section, error) {
	mc, err := p.get(ctx, "/library/sections", nil)
	if err != nil {
		return nil, err
	}
	return mc.MediaContainer.Directory, nil
}

func page(start, size int) url.Values {
	q := url.Values{}
	q.Set("X-Plex-Container-Start", strconv.Itoa(start))
	q.Set("X-Plex-Container-Size", strconv.Itoa(size))
	return q
}

// Items returns one page of a library's top-level items of the given type
// and the total number of items.
func (p *PMS) Items(ctx context.Context, sectionKey string, typ, start, size int) ([]Metadata, int, error) {
	q := page(start, size)
	q.Set("type", strconv.Itoa(typ))
	mc, err := p.get(ctx, "/library/sections/"+url.PathEscape(sectionKey)+"/all", q)
	if err != nil {
		return nil, 0, err
	}
	return mc.MediaContainer.Metadata, mc.MediaContainer.TotalSize, nil
}

// Collections returns one page of a library's collections and their total.
func (p *PMS) Collections(ctx context.Context, sectionKey string, start, size int) ([]Metadata, int, error) {
	mc, err := p.get(ctx, "/library/sections/"+url.PathEscape(sectionKey)+"/collections", page(start, size))
	if err != nil {
		return nil, 0, err
	}
	return mc.MediaContainer.Metadata, mc.MediaContainer.TotalSize, nil
}

// Item returns the full metadata of one item (GUIDs, images, streams).
func (p *PMS) Item(ctx context.Context, ratingKey string) (Metadata, error) {
	q := url.Values{}
	q.Set("includeGuids", "1")
	mc, err := p.get(ctx, "/library/metadata/"+url.PathEscape(ratingKey), q)
	if err != nil {
		return Metadata{}, err
	}
	if len(mc.MediaContainer.Metadata) == 0 {
		return Metadata{}, fmt.Errorf("plex server: item %s not found", ratingKey)
	}
	return mc.MediaContainer.Metadata[0], nil
}

// Children returns the children of an item (a show's seasons, a season's episodes).
func (p *PMS) Children(ctx context.Context, ratingKey string) ([]Metadata, error) {
	mc, err := p.get(ctx, "/library/metadata/"+url.PathEscape(ratingKey)+"/children", nil)
	if err != nil {
		return nil, err
	}
	return mc.MediaContainer.Metadata, nil
}

// AllLeaves returns every episode of a show, with its files.
func (p *PMS) AllLeaves(ctx context.Context, ratingKey string) ([]Metadata, error) {
	mc, err := p.get(ctx, "/library/metadata/"+url.PathEscape(ratingKey)+"/allLeaves", nil)
	if err != nil {
		return nil, err
	}
	return mc.MediaContainer.Metadata, nil
}

// Photo returns a resized image from the server's photo transcoder. path is
// an item's image path (e.g. "/library/metadata/1/thumb/1700000000").
// format is "" (server default, JPEG) or "png" (keeps transparency, for
// logos). The caller must close the body.
func (p *PMS) Photo(ctx context.Context, path string, width, height int, format string) (io.ReadCloser, string, error) {
	q := url.Values{}
	q.Set("url", path)
	if format != "" {
		q.Set("format", format)
	}
	q.Set("width", strconv.Itoa(width))
	q.Set("height", strconv.Itoa(height))
	q.Set("minSize", "1")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(p.BaseURL, "/")+"/photo/:/transcode?"+q.Encode(), nil)
	if err != nil {
		return nil, "", err
	}
	setPlexHeaders(req, p.ClientID, p.Token)
	req.Header.Set("Accept", "image/*")
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("plex server photo: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, "", ErrUnauthorized
		}
		return nil, "", fmt.Errorf("plex server photo: HTTP %d", resp.StatusCode)
	}
	return resp.Body, resp.Header.Get("Content-Type"), nil
}

// send makes a write request; Plex answers with an empty body.
func (p *PMS) send(ctx context.Context, method, path string, q url.Values) error {
	return p.sendBody(ctx, method, path, q, nil, "")
}

// sendBody is send with a request body (an uploaded image).
func (p *PMS) sendBody(ctx context.Context, method, path string, q url.Values, body []byte, contentType string) error {
	u := strings.TrimRight(p.BaseURL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	setPlexHeaders(req, p.ClientID, p.Token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("plex server request %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	head, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrUnauthorized
	case resp.StatusCode >= 300:
		return &HTTPError{Path: path, Status: resp.StatusCode, Body: strings.Join(strings.Fields(string(head)), " ")}
	}
	return nil
}

// Artwork kinds: the list/upload endpoint, the selection endpoint and the
// field to lock for each.
var artwork = map[string]struct{ endpoint, selectEndpoint, field string }{
	"poster":     {"posters", "poster", "thumb"},
	"background": {"arts", "art", "art"},
	"logo":       {"clearLogos", "clearLogo", "clearLogo"},
	"square":     {"squareArts", "squareArt", "squareArt"},
}

// ArtworkOption is an image Plex can use for an item, as listed by
// GET /library/metadata/{key}/posters|arts|clearLogos|squareArts: one its
// metadata agents found, an uploaded one, or a local asset. Plex gives no
// language and no size.
type ArtworkOption struct {
	// Key is where Plex serves the image: an absolute provider URL, or a
	// server path ("/library/metadata/1/file?url=upload://...").
	Key string `json:"key"`
	// RatingKey identifies the option; it is what selecting it takes
	// (e.g. "metadata://clearLogos/tv.plex.agents.movie_abc", "upload://...",
	// or the provider URL itself).
	RatingKey string `json:"ratingKey"`
	// Thumb is a smaller copy (absolute URL or server path), may be empty.
	Thumb string `json:"thumb"`
	// Provider is "local" for a local asset (next to the media); python-plexapi
	// documents it as empty for uploaded and agent-supplied images, though
	// servers may name the agent.
	Provider string `json:"provider"`
	// Selected marks the image the item uses.
	Selected bool `json:"selected"`
}

// ArtworkOptions lists the images of one kind (poster, background, logo,
// square) Plex can use for an item. It only reads.
func (p *PMS) ArtworkOptions(ctx context.Context, ratingKey, kind string) ([]ArtworkOption, error) {
	a, ok := artwork[kind]
	if !ok {
		return nil, fmt.Errorf("unknown artwork kind %q", kind)
	}
	var mc struct {
		MediaContainer struct {
			Metadata []ArtworkOption `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := p.getInto(ctx, "/library/metadata/"+url.PathEscape(ratingKey)+"/"+a.endpoint, nil, &mc); err != nil {
		return nil, err
	}
	out := make([]ArtworkOption, 0, len(mc.MediaContainer.Metadata))
	for _, o := range mc.MediaContainer.Metadata {
		if o.RatingKey == "" {
			o.RatingKey = o.Key
		}
		if o.RatingKey != "" {
			out = append(out, o)
		}
	}
	return out, nil
}

// SelectArtwork makes the item use one of its listed options (its RatingKey),
// like choosing an image in Plex Web, then locks the field.
func (p *PMS) SelectArtwork(ctx context.Context, ratingKey, kind, option string) error {
	a, ok := artwork[kind]
	if !ok {
		return fmt.Errorf("unknown artwork kind %q", kind)
	}
	if option == "" {
		return errors.New("no artwork option")
	}
	base := "/library/metadata/" + url.PathEscape(ratingKey)
	if err := p.send(ctx, http.MethodPut, base+"/"+a.selectEndpoint, url.Values{"url": {option}}); err != nil {
		return err
	}
	return p.send(ctx, http.MethodPut, base, url.Values{a.field + ".locked": {"1"}})
}

// SetArtwork makes Plex download imageURL as the item's poster, background or
// logo, then locks the field so a metadata refresh keeps it.
func (p *PMS) SetArtwork(ctx context.Context, ratingKey, kind, imageURL string) error {
	a, ok := artwork[kind]
	if !ok {
		return fmt.Errorf("unknown artwork kind %q", kind)
	}
	base := "/library/metadata/" + url.PathEscape(ratingKey)
	if err := p.send(ctx, http.MethodPost, base+"/"+a.endpoint, url.Values{"url": {imageURL}}); err != nil {
		return err
	}
	return p.send(ctx, http.MethodPut, base, url.Values{a.field + ".locked": {"1"}})
}

// UploadArtwork uploads an image (the request body) as the item's poster,
// background or logo, like Plex Web's upload, then locks the field.
func (p *PMS) UploadArtwork(ctx context.Context, ratingKey, kind string, data []byte, contentType string) error {
	a, ok := artwork[kind]
	if !ok {
		return fmt.Errorf("unknown artwork kind %q", kind)
	}
	if len(data) == 0 {
		return errors.New("empty image")
	}
	base := "/library/metadata/" + url.PathEscape(ratingKey)
	if err := p.sendBody(ctx, http.MethodPost, base+"/"+a.endpoint, nil, data, contentType); err != nil {
		return err
	}
	return p.send(ctx, http.MethodPut, base, url.Values{a.field + ".locked": {"1"}})
}

// EditFields sets text fields by their Plex names (title, originalTitle,
// titleSort, summary, tagline, year) and locks them.
func (p *PMS) EditFields(ctx context.Context, ratingKey string, fields map[string]string) error {
	q := url.Values{}
	for k, v := range fields {
		q.Set(k+".value", v)
		q.Set(k+".locked", "1")
	}
	return p.send(ctx, http.MethodPut, "/library/metadata/"+url.PathEscape(ratingKey), q)
}

// AnalyseVoiceActivity asks Plex to run its voice-activity analysis on an
// item (PUT …/voiceActivity?manual=1). Plex answers at once and analyses in
// the background; Media.HasVoiceActivity appears when it is done. A write.
func (p *PMS) AnalyseVoiceActivity(ctx context.Context, ratingKey string) error {
	return p.send(ctx, http.MethodPut, "/library/metadata/"+url.PathEscape(ratingKey)+"/voiceActivity", url.Values{"manual": {"1"}})
}

// SubtitleText reads a sidecar or downloaded subtitle stream as UTF-8 SRT
// (Plex converts ASS/VTT and the encoding). Embedded tracks are refused by
// Plex (501). It only reads.
func (p *PMS) SubtitleText(ctx context.Context, streamID int) ([]byte, error) {
	return p.subtitleText(ctx, streamID, false)
}

// AutoSyncedSubtitle is SubtitleText re-timed by Plex from its voice-activity
// data (autoAdjustSubtitle=1, needs Media.HasVoiceActivity; without it Plex
// returns the track unchanged). It only reads.
func (p *PMS) AutoSyncedSubtitle(ctx context.Context, streamID int) ([]byte, error) {
	return p.subtitleText(ctx, streamID, true)
}

func (p *PMS) subtitleText(ctx context.Context, streamID int, autoAdjust bool) ([]byte, error) {
	q := url.Values{"format": {"srt"}, "encoding": {"utf-8"}}
	if autoAdjust {
		q.Set("autoAdjustSubtitle", "1")
	}
	resp, err := p.open(ctx, "/library/streams/"+strconv.Itoa(streamID)+".srt", q, "text/plain, */*") // Plex sends it as text/html anyway
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

// ClipPlaylist opens Plex's HLS stream of an item's version (mediaIndex)
// from offset seconds, transcoded to 720p H.264 and AAC so a browser plays it
// (#125, as the iOS app's clip). It changes nothing in the library; Plex ends
// the session on its own. The caller closes the body.
func (p *PMS) ClipPlaylist(ctx context.Context, ratingKey string, mediaIndex, offset int, session string) (*http.Response, error) {
	q := clipQuery(ratingKey, mediaIndex, offset, session)
	return p.open(ctx, "/video/:/transcode/universal/start.m3u8", q, "*/*")
}

// ClipDecision asks Plex's transcoder how it would play the clip (#148): Plex
// Web makes this call before start.m3u8, and a Plex that refused a start
// (HTTP 400) for a new session usually takes it after the decision.
func (p *PMS) ClipDecision(ctx context.Context, ratingKey string, mediaIndex, offset int, session string) error {
	resp, err := p.open(ctx, "/video/:/transcode/universal/decision", clipQuery(ratingKey, mediaIndex, offset, session), "application/json")
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.Body.Close()
}

// ClipStop ends a clip's transcode session (#148), so the next clip does not
// run into the one still alive. It changes nothing in the library.
func (p *PMS) ClipStop(ctx context.Context, session string) error {
	resp, err := p.open(ctx, "/video/:/transcode/universal/stop", url.Values{"session": {session}}, "*/*")
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// AudioPlaylist opens Plex's HLS stream of an item's version from its start,
// for its audio only (#239): the video at the smallest size Plex takes, and
// the audio stream audioStreamID (0: the one Plex would play). The stream is
// asked for in the request, so the user's own audio selection does not change.
// It writes nothing to the library. The caller closes the body.
func (p *PMS) AudioPlaylist(ctx context.Context, ratingKey string, mediaIndex, audioStreamID int, session string) (*http.Response, error) {
	q := clipQuery(ratingKey, mediaIndex, 0, session)
	q.Set("videoResolution", "320x180")
	q.Set("maxVideoBitrate", "200")
	q.Set("fastSeek", "0")
	if audioStreamID > 0 {
		q.Set("audioStreamID", strconv.Itoa(audioStreamID))
	}
	return p.open(ctx, "/video/:/transcode/universal/start.m3u8", q, "*/*")
}

// TranscodeFile opens a playlist or segment of a transcode session by its
// path under /video/:/transcode/universal/ (a query, the token included, is
// dropped: the client adds its own). The caller closes the body.
func (p *PMS) TranscodeFile(ctx context.Context, rel string) (*http.Response, error) {
	rel, _, _ = strings.Cut(rel, "?")
	return p.open(ctx, "/video/:/transcode/universal/"+strings.TrimPrefix(rel, "/"), url.Values{}, "*/*")
}

func clipQuery(ratingKey string, mediaIndex, offset int, session string) url.Values {
	q := url.Values{}
	for k, v := range map[string]string{
		"path": "/library/metadata/" + ratingKey, "mediaIndex": strconv.Itoa(mediaIndex), "partIndex": "0",
		"protocol": "hls", "offset": strconv.Itoa(offset), "fastSeek": "1", "directPlay": "0", "directStream": "0",
		"directStreamAudio": "0", "audioCodec": "aac", "videoCodec": "h264", "videoResolution": "1280x720",
		"maxVideoBitrate": "3000", "subtitles": "none", "session": session, "X-Plex-Session-Identifier": session,
		"X-Plex-Platform": "Chrome", "X-Plex-Device": "Web",
	} {
		q.Set(k, v)
	}
	return q
}

// ClipFile opens a file of a clip's HLS session (a playlist or a segment),
// rest being its path under /video/:/transcode/universal/session/.
func (p *PMS) ClipFile(ctx context.Context, rest string) (*http.Response, error) {
	return p.open(ctx, "/video/:/transcode/universal/session/"+rest, url.Values{}, "*/*")
}

// open makes a GET request and returns the 200 answer; the caller closes its body.
func (p *PMS) open(ctx context.Context, path string, q url.Values, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(p.BaseURL, "/")+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	setPlexHeaders(req, p.ClientID, p.Token)
	req.Header.Set("Accept", accept)
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("plex server request %s: %w", path, err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrUnauthorized
	}
	return nil, &HTTPError{Path: path, Status: resp.StatusCode}
}

// UploadSubtitle uploads an SRT file (the request body) to an item, the way
// python-plexapi does: Plex guesses the language from a ".fr" in name (e.g.
// "Movie.fr.srt") and keeps name as the stream title. Sending the other
// documented parameters makes PMS 1.43 answer 500. Plex then selects the new
// stream; see SelectSubtitle.
func (p *PMS) UploadSubtitle(ctx context.Context, ratingKey, name string, srt []byte) error {
	if len(srt) == 0 {
		return errors.New("empty subtitle")
	}
	return p.sendBody(ctx, http.MethodPost, "/library/metadata/"+url.PathEscape(ratingKey)+"/subtitles",
		url.Values{"title": {name}, "format": {"srt"}}, srt, "text/plain")
}

// SelectSubtitle sets the selected subtitle of a media part (streamID 0: none).
func (p *PMS) SelectSubtitle(ctx context.Context, partID, streamID int) error {
	return p.send(ctx, http.MethodPut, "/library/parts/"+strconv.Itoa(partID),
		url.Values{"subtitleStreamID": {strconv.Itoa(streamID)}, "allParts": {"1"}})
}

// DeleteStream removes an external subtitle stream (uploaded or downloaded by
// Plex) from its item. Embedded streams are part of the media file: callers
// must not send them. A sidecar file next to the media may only be hidden.
func (p *PMS) DeleteStream(ctx context.Context, streamID int) error {
	return p.send(ctx, http.MethodDelete, "/library/streams/"+strconv.Itoa(streamID), nil)
}

// SubtitleResult is a subtitle Plex's own search found for an item (Plex
// asks OpenSubtitles through its servers). PMS 1.43.5 sends no perfectMatch.
type SubtitleResult struct {
	Key             string  `json:"key"`
	SourceKey       string  `json:"sourceKey"`
	ProviderTitle   string  `json:"providerTitle"`
	Title           string  `json:"title"`
	DisplayTitle    string  `json:"displayTitle"`
	Codec           string  `json:"codec"`
	LanguageCode    string  `json:"languageCode"`
	Score           float64 `json:"score"`
	HearingImpaired bool    `json:"hearingImpaired"`
	Forced          bool    `json:"forced"`
}

// UnmarshalJSON accepts each field as a string, a number or a boolean: Plex
// sends some attributes of on-demand search results as strings ("score":
// "12", "hearingImpaired": "0"), and one strict field would fail the whole
// list (#118).
func (r *SubtitleResult) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*r = SubtitleResult{
		Key: flexString(raw["key"]), SourceKey: flexString(raw["sourceKey"]),
		ProviderTitle: flexString(raw["providerTitle"]), Title: flexString(raw["title"]),
		DisplayTitle: flexString(raw["displayTitle"]), Codec: flexString(raw["codec"]),
		LanguageCode: flexString(raw["languageCode"]), Score: flexFloat(raw["score"]),
		HearingImpaired: flexBool(raw["hearingImpaired"]), Forced: flexBool(raw["forced"]),
	}
	return nil
}

// flexScalar reads a JSON string, number or boolean as text ("" otherwise).
func flexScalar(m json.RawMessage) string {
	var v any
	if len(m) == 0 || json.Unmarshal(m, &v) != nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func flexString(m json.RawMessage) string { return flexScalar(m) }

func flexFloat(m json.RawMessage) float64 {
	f, _ := strconv.ParseFloat(flexScalar(m), 64)
	return f
}

func flexBool(m json.RawMessage) bool {
	switch strings.ToLower(flexScalar(m)) {
	case "1", "true":
		return true
	}
	return false
}

// SearchSubtitles lists the subtitles Plex can download for an item in a
// language (ISO 639-1), not forced, not SDH. It only reads.
func (p *PMS) SearchSubtitles(ctx context.Context, ratingKey, lang string) ([]SubtitleResult, error) {
	var mc struct {
		MediaContainer struct {
			Stream []SubtitleResult `json:"Stream"`
		} `json:"MediaContainer"`
	}
	q := url.Values{"language": {lang}, "hearingImpaired": {"0"}, "forced": {"0"}}
	if err := p.getInto(ctx, "/library/metadata/"+url.PathEscape(ratingKey)+"/subtitles", q, &mc); err != nil {
		return nil, err
	}
	return mc.MediaContainer.Stream, nil
}

// DownloadSubtitle makes Plex download one of SearchSubtitles' results (its
// Key, as python-plexapi sends it) onto the item. Plex answers before the new
// stream exists: re-read the item until it appears.
func (p *PMS) DownloadSubtitle(ctx context.Context, ratingKey, key string) error {
	if key == "" {
		return errors.New("no subtitle key")
	}
	return p.send(ctx, http.MethodPut, "/library/metadata/"+url.PathEscape(ratingKey)+"/subtitles", url.Values{"key": {key}})
}

// ReadRange reads n bytes at offset off of a media part (its Key) with an
// HTTP Range request. Anything but 206 is an error, so a server ignoring
// Range never streams a whole movie. It only reads.
func (p *PMS) ReadRange(ctx context.Context, partKey string, off, n int64) ([]byte, error) {
	if !strings.HasPrefix(partKey, "/library/parts/") {
		return nil, fmt.Errorf("not a part key: %q", partKey)
	}
	// A track is demuxed with many small reads: one hiccup from a busy Plex
	// (several reads at once) must not lose the whole track.
	var b []byte
	var err error
	for attempt := range rangeTries {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * RangeRetryWait):
			}
		}
		var transient bool
		if b, transient, err = p.readRangeOnce(ctx, partKey, off, n); err == nil || !transient {
			return b, err
		}
	}
	return nil, err
}

const rangeTries = 4

// RangeRetryWait is the pause before a part read is retried (times the attempt).
var RangeRetryWait = 400 * time.Millisecond

// readRangeOnce is one ranged read; transient tells a failure worth retrying
// (network, 429, 5xx, short body).
func (p *PMS) readRangeOnce(ctx context.Context, partKey string, off, n int64) (b []byte, transient bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(p.BaseURL, "/")+partKey, nil)
	if err != nil {
		return nil, false, err
	}
	setPlexHeaders(req, p.ClientID, p.Token)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+n-1))
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return nil, ctx.Err() == nil, fmt.Errorf("plex server part range: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, false, ErrUnauthorized
	case resp.StatusCode != http.StatusPartialContent:
		return nil, resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500,
			fmt.Errorf("plex server part range: HTTP %d", resp.StatusCode)
	}
	b, err = io.ReadAll(io.LimitReader(resp.Body, n))
	if err == nil && int64(len(b)) != n {
		err = fmt.Errorf("plex server part range: got %d bytes, want %d", len(b), n)
	}
	return b, err != nil && ctx.Err() == nil, err
}

// PartReader reads a media part (its Key, of the given size) with HTTP Range
// requests, 64 KB at a time with the last chunks kept: demuxing does many
// small reads near each other. It is safe for concurrent use. It only reads.
func (p *PMS) PartReader(ctx context.Context, partKey string, size int64) io.ReaderAt {
	return &partReader{ctx: ctx, pms: p, key: partKey, size: size, chunks: map[int64][]byte{}}
}

const partChunk = 64 << 10

type partReader struct {
	ctx    context.Context
	pms    *PMS
	key    string
	size   int64
	mu     sync.Mutex
	chunks map[int64][]byte // chunk index -> bytes
}

func (r *partReader) chunk(i int64) ([]byte, error) {
	r.mu.Lock()
	b, ok := r.chunks[i]
	r.mu.Unlock()
	if ok {
		return b, nil
	}
	n := min(int64(partChunk), r.size-i*partChunk)
	b, err := r.pms.ReadRange(r.ctx, r.key, i*partChunk, n)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if len(r.chunks) >= 256 { // 16 MB
		clear(r.chunks)
	}
	r.chunks[i] = b
	r.mu.Unlock()
	return b, nil
}

// ReadRangeAt reads exactly len(b) bytes at off in one request, without the
// 64 KB read-ahead of ReadAt: the demuxer's one small block per cue (#243).
func (r *partReader) ReadRangeAt(b []byte, off int64) (int, error) {
	if off >= r.size {
		return 0, io.EOF
	}
	n := min(int64(len(b)), r.size-off)
	got, err := r.pms.ReadRange(r.ctx, r.key, off, n)
	if err != nil {
		return 0, err
	}
	m := copy(b, got)
	if int64(m) < int64(len(b)) {
		return m, io.EOF
	}
	return m, nil
}

func (r *partReader) ReadAt(b []byte, off int64) (int, error) {
	n := 0
	for n < len(b) {
		if off >= r.size {
			return n, io.EOF
		}
		c, err := r.chunk(off / partChunk)
		if err != nil {
			return n, err
		}
		m := copy(b[n:], c[off%partChunk:])
		n += m
		off += int64(m)
	}
	return n, nil
}

// OpenPart streams a whole media part with download=1, which Plex serves at
// a lower priority than playback. There is no timeout: close it, or cancel
// ctx, to stop. It only reads.
func (p *PMS) OpenPart(ctx context.Context, partKey string) (io.ReadCloser, error) {
	if !strings.HasPrefix(partKey, "/library/parts/") {
		return nil, fmt.Errorf("not a part key: %q", partKey)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(p.BaseURL, "/")+partKey+"?download=1", nil)
	if err != nil {
		return nil, err
	}
	setPlexHeaders(req, p.ClientID, p.Token)
	client := *p.HTTP
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("plex server part download: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, ErrUnauthorized
		}
		return nil, fmt.Errorf("plex server part download: HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}
