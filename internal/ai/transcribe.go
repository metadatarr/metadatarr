package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Speech to text (#239): the audio of a video sent, in chunks, to a
// transcription model of OpenRouter (POST /audio/transcriptions) and built
// into subtitle lines. Nothing here reads Plex: the server hands the chunks.

// DefaultListenModel is the speech-to-text model the starting presets use.
const DefaultListenModel = "openai/whisper-large-v3"

// Word is a word heard, in seconds from the start of its audio.
type Word struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// SpeechSegment is a stretch of speech with the model's confidence in it
// (Whisper-style models give the three numbers; others leave them 0).
type SpeechSegment struct {
	Start            float64 `json:"start"`
	End              float64 `json:"end"`
	Text             string  `json:"text"`
	AvgLogprob       float64 `json:"avg_logprob"`
	NoSpeechProb     float64 `json:"no_speech_prob"`
	CompressionRatio float64 `json:"compression_ratio"`
}

// Transcription is a speech-to-text answer.
type Transcription struct {
	Text     string          `json:"text"`
	Duration float64         `json:"duration"`
	Segments []SpeechSegment `json:"segments"`
	Words    []Word          `json:"words"`
	Usage    struct {
		Seconds float64 `json:"seconds"`
		Cost    float64 `json:"cost"`
	} `json:"usage"`
	Model string `json:"-"`
}

// Transcribe sends audio (an MP3 or AAC stream, format "mp3" or "aac") to a
// speech-to-text model with word and segment timestamps. language is the
// audio's ISO 639-1 code ("" lets the model detect it). A model that refuses
// word timestamps is asked again for segments only.
func (c *Client) Transcribe(ctx context.Context, model, format, language string, audio []byte) (Transcription, error) {
	body := map[string]any{"model": model, "input_audio": map[string]string{"data": base64.StdEncoding.EncodeToString(audio), "format": format},
		"response_format": "verbose_json", "timestamp_granularities": []string{"segment", "word"}, "temperature": 0}
	if language != "" {
		body["language"] = language
	}
	var out Transcription
	err := c.do(ctx, http.MethodPost, "/audio/transcriptions", body, &out)
	if err != nil && strings.Contains(err.Error(), "HTTP 400") {
		body["timestamp_granularities"] = []string{"segment"}
		out = Transcription{}
		err = c.do(ctx, http.MethodPost, "/audio/transcriptions", body, &out)
	}
	out.Model = model
	return out, err
}

// HeardCue is a subtitle line made from speech.
type HeardCue struct {
	Start int    `json:"start"` // ms
	End   int    `json:"end"`
	Text  string `json:"text"`
	// Heard is what the model heard when the Correct step changed the line.
	Heard string `json:"heard,omitempty"`
	// Why is the Correct step's reason for the change.
	Why string `json:"why,omitempty"`
	// Changed: the Correct step fixed the line beyond a name (a name fixed
	// everywhere does not count against the timing score, spec FR-008).
	Changed bool `json:"changed,omitempty"`
	// Flags are the speech checks that doubted the line.
	Flags []string `json:"flags,omitempty"`
}

// Speech checks (spec FR-007), as shown in the review.
const (
	FlagUnsure  = "Not sure what is said"
	FlagNoise   = "Maybe noise, not speech"
	FlagLooping = "Repeated"
	FlagTooFast = "Too fast to read"
)

// Limits of a line made from speech (spec FR-005).
const (
	lineChars   = 42
	pauseBreak  = 0.7
	maxLineSec  = 7.0
	minLineSec  = 1.0
	lineTail    = 0.2
	speechCPS   = 20.0
	noSpeechMax = 0.6
	logprobMin  = -1.0
	compressMax = 2.4
)

// fillers are what a speech model invents over silence and noise.
var fillers = map[string]bool{
	"thank you": true, "thanks for watching": true, "thank you for watching": true, "you": true, "bye": true,
	"bye bye": true, "subtitles by": true, "amara org": true, "merci": true, "merci d avoir regardé cette vidéo": true,
	"sous titres": true, "sous titrage": true, "subtítulos": true,
}

var nonWord = regexp.MustCompile(`[^\p{L}\p{N}\s]+`)

func fillerText(t string) bool {
	t = strings.ToLower(strings.Join(strings.Fields(nonWord.ReplaceAllString(strings.ReplaceAll(t, "'", " "), " ")), " "))
	if fillers[t] {
		return true
	}
	return strings.HasPrefix(t, "subtitles by") || strings.HasPrefix(t, "sous titres") || strings.HasPrefix(t, "sous titrage")
}

// ChunkSpeech is what a chunk's transcription adds to a movie's: its words
// and segments, moved to the video's time and cut to the chunk's own stretch
// [from, to) so the overlap is heard once.
func ChunkSpeech(t Transcription, offset, from, to float64) ([]Word, []SpeechSegment) {
	var words []Word
	for _, w := range t.Words {
		w.Start, w.End = w.Start+offset, w.End+offset
		if w.Start >= from && w.Start < to {
			words = append(words, w)
		}
	}
	var segs []SpeechSegment
	for _, sg := range t.Segments {
		sg.Start, sg.End = sg.Start+offset, sg.End+offset
		if sg.Start >= from && sg.Start < to {
			segs = append(segs, sg)
		}
	}
	if len(t.Words) == 0 { // segments only: their words, spread over their time
		for _, sg := range segs {
			words = append(words, spreadWords(sg)...)
		}
	}
	return words, segs
}

// spreadWords splits a segment's text into words timed in proportion to their length.
func spreadWords(sg SpeechSegment) []Word {
	fields := strings.Fields(sg.Text)
	total := 0
	for _, f := range fields {
		total += utf8.RuneCountInString(f) + 1
	}
	var out []Word
	at := sg.Start
	for _, f := range fields {
		d := (sg.End - sg.Start) * float64(utf8.RuneCountInString(f)+1) / float64(max(1, total))
		out = append(out, Word{Word: f, Start: at, End: at + d})
		at += d
	}
	return out
}

// BuildLines makes subtitle lines from the words of a whole movie: a line
// breaks at a sentence end, a pause over 0.7 s or 7 s on screen, holds at most
// two lines of 42 characters, ends 0.2 s after its last word (never over the
// next line) and stays at least a second. The speech checks flag the doubtful.
func BuildLines(words []Word, segs []SpeechSegment) []HeardCue {
	var cues []HeardCue
	var cur []Word
	flush := func() {
		if len(cur) == 0 {
			return
		}
		var parts []string
		for _, w := range cur {
			parts = append(parts, strings.TrimSpace(w.Word))
		}
		text := wrapLines(strings.Join(parts, " "))
		if strings.TrimSpace(text) != "" {
			cues = append(cues, HeardCue{Start: int(cur[0].Start * 1000), End: int((cur[len(cur)-1].End + lineTail) * 1000), Text: text})
		}
		cur = nil
	}
	chars := 0
	for i, w := range words {
		if len(cur) > 0 {
			gap := w.Start - cur[len(cur)-1].End
			dur := w.End - cur[0].Start
			if gap > pauseBreak || dur > maxLineSec || chars+utf8.RuneCountInString(w.Word)+1 > 2*lineChars {
				flush()
				chars = 0
			}
		}
		cur = append(cur, w)
		chars += utf8.RuneCountInString(strings.TrimSpace(w.Word)) + 1
		if endsSentence(w.Word) && i+1 < len(words) {
			flush()
			chars = 0
		}
	}
	flush()
	for i := range cues {
		next := 1 << 30
		if i+1 < len(cues) {
			next = cues[i+1].Start - 40
		}
		cues[i].End = min(cues[i].End, next)
		if cues[i].End-cues[i].Start < int(minLineSec*1000) {
			cues[i].End = min(cues[i].Start+int(minLineSec*1000), next)
		}
		if cues[i].End <= cues[i].Start {
			cues[i].End = cues[i].Start + 100
		}
	}
	flagSpeech(cues, segs)
	return cues
}

func endsSentence(w string) bool {
	w = strings.TrimSpace(w)
	r, _ := utf8.DecodeLastRuneInString(w)
	return r == '.' || r == '?' || r == '!' || r == '…'
}

// wrapLines breaks a line longer than 42 characters in two, near its middle.
func wrapLines(t string) string {
	if utf8.RuneCountInString(t) <= lineChars {
		return t
	}
	fields := strings.Fields(t)
	best, bestDiff := -1, 1<<30
	for i := 1; i < len(fields); i++ {
		a, b := strings.Join(fields[:i], " "), strings.Join(fields[i:], " ")
		d := utf8.RuneCountInString(a) - utf8.RuneCountInString(b)
		if d < 0 {
			d = -d
		}
		if d < bestDiff {
			best, bestDiff = i, d
		}
	}
	if best < 0 {
		return t
	}
	return strings.Join(fields[:best], " ") + "\n" + strings.Join(fields[best:], " ")
}

// flagSpeech applies the speech checks (spec FR-007) to the lines: the doubt
// of the segment a line starts in, a filler alone, a loop, a reading speed over 20.
func flagSpeech(cues []HeardCue, segs []SpeechSegment) {
	add := func(c *HeardCue, f string) {
		for _, x := range c.Flags {
			if x == f {
				return
			}
		}
		c.Flags = append(c.Flags, f)
	}
	for i := range cues {
		c := &cues[i]
		at := float64(c.Start) / 1000
		for _, sg := range segs {
			if at < sg.Start-0.01 || at >= sg.End+0.01 {
				continue
			}
			switch {
			case sg.NoSpeechProb > noSpeechMax:
				add(c, FlagNoise)
			case sg.AvgLogprob < logprobMin && sg.AvgLogprob != 0:
				add(c, FlagUnsure)
			}
			if sg.CompressionRatio > compressMax {
				add(c, FlagLooping)
			}
			break
		}
		if fillerText(c.Text) {
			add(c, FlagNoise)
		}
		if secs := float64(c.End-c.Start) / 1000; secs > 0 && float64(utf8.RuneCountInString(strings.ReplaceAll(c.Text, "\n", " ")))/secs > speechCPS {
			add(c, FlagTooFast)
		}
		if i >= 2 && sameText(c.Text, cues[i-1].Text) && sameText(c.Text, cues[i-2].Text) {
			for _, k := range []int{i, i - 1, i - 2} {
				add(&cues[k], FlagLooping)
			}
		}
	}
}

func sameText(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) && strings.IndexFunc(a, unicode.IsLetter) >= 0
}

// Doubtful returns the lines (0-based) a speech check flagged.
func Doubtful(cues []HeardCue) []int {
	var out []int
	for i, c := range cues {
		if len(c.Flags) > 0 {
			out = append(out, i)
		}
	}
	return out
}

// TimingShare is the share of lines, in %, that no speech check flagged and
// the Correct step did not have to fix beyond a name (spec FR-008).
func TimingShare(cues []HeardCue) int {
	if len(cues) == 0 {
		return 0
	}
	ok := 0
	for _, c := range cues {
		if len(c.Flags) == 0 && !c.Changed {
			ok++
		}
	}
	return (ok*100 + len(cues)/2) / len(cues)
}

// compact is what a chunk's row keeps of its transcription.
func (t Transcription) compact() string {
	b, _ := json.Marshal(struct {
		Segments []SpeechSegment `json:"segments"`
		Words    []Word          `json:"words"`
		Duration float64         `json:"duration"`
	}{t.Segments, t.Words, t.Duration})
	return string(b)
}

func parseCompact(s string) (Transcription, error) {
	var t Transcription
	if err := json.Unmarshal([]byte(s), &t); err != nil {
		return t, fmt.Errorf("stored transcription: %w", err)
	}
	return t, nil
}
