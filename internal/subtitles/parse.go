// Package subtitles parses, aligns and checks text subtitles for the subtitle
// studio (#105). It is pure Go and never talks to Plex itself.
package subtitles

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Cue is one subtitle: its time on screen in milliseconds and its text
// (lines separated by "\n", <i>/<b>/<u> tags kept).
type Cue struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Text  string `json:"text"`
}

// MaxTime is the latest time (ms) a cue may end: 48 h. Later cues are dropped
// (a huge timestamp would make alignment allocate without bound).
const MaxTime = 48 * 3600 * 1000

// ErrNoCues is returned when a file holds no subtitle cue.
var ErrNoCues = errors.New("no subtitle cues found (expected SRT, WebVTT or ASS/SSA)")

// Decode returns the text of a subtitle file as UTF-8: it honours UTF-8 and
// UTF-16 byte order marks, keeps valid UTF-8, and otherwise reads
// Windows-1252 (a superset of ISO-8859-1's printable characters, common for
// French files).
func Decode(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return string(data[3:])
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}), bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		le := data[0] == 0xFF
		data = data[2:]
		u := make([]uint16, len(data)/2)
		for i := range u {
			if le {
				u[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
			} else {
				u[i] = uint16(data[2*i])<<8 | uint16(data[2*i+1])
			}
		}
		return string(utf16.Decode(u))
	case utf8.Valid(data):
		return string(data)
	}
	var b strings.Builder
	for _, c := range data {
		if c >= 0x80 && c < 0xA0 {
			b.WriteRune(cp1252[c-0x80])
		} else {
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

// cp1252 maps Windows-1252 bytes 0x80–0x9F (the rest equals Latin-1).
var cp1252 = [32]rune{
	'€', '\u0081', '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', '\u008D', 'Ž', '\u008F',
	'\u0090', '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', '\u009D', 'ž', 'Ÿ',
}

// Parse reads an SRT, WebVTT or ASS/SSA file (any encoding Decode handles)
// into cues sorted by start time.
func Parse(data []byte) ([]Cue, error) {
	text := strings.ReplaceAll(strings.ReplaceAll(Decode(data), "\r\n", "\n"), "\r", "\n")
	var cues []Cue
	if strings.Contains(text, "[Events]") {
		cues = parseASS(text)
	} else {
		cues = parseSRT(text)
	}
	cues = slices.DeleteFunc(cues, func(c Cue) bool { return c.End > MaxTime || c.End < c.Start })
	if len(cues) == 0 {
		return nil, ErrNoCues
	}
	slices.SortStableFunc(cues, func(a, b Cue) int { return a.Start - b.Start })
	return cues, nil
}

// srtTime matches SRT (00:01:02,345) and WebVTT (00:01:02.345, 01:02.345) times.
var srtTime = regexp.MustCompile(`^(?:(\d+):)?(\d{1,2}):(\d{2})[,.](\d{1,3})$`)

func parseTime(s string) (int, bool) {
	m := srtTime.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	sec, _ := strconv.Atoi(m[3])
	ms, _ := strconv.Atoi((m[4] + "00")[:3])
	return ((h*60+mi)*60+sec)*1000 + ms, true
}

// parseSRT reads SRT and WebVTT: a "start --> end" line, then text lines up
// to a blank line. Numbers, the WEBVTT header, NOTE and STYLE blocks are skipped.
func parseSRT(text string) []Cue {
	var cues []Cue
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		start, end, ok := strings.Cut(lines[i], "-->")
		if !ok {
			continue
		}
		s, ok1 := parseTime(start)
		e, ok2 := parseTime(strings.Fields(end + " x")[0]) // drop WebVTT cue settings
		if !ok1 || !ok2 {
			continue
		}
		var body []string
		for i++; i < len(lines) && strings.TrimSpace(lines[i]) != ""; i++ {
			body = append(body, strings.TrimRight(lines[i], " \t"))
		}
		cues = append(cues, Cue{Start: s, End: e, Text: strings.Join(body, "\n")})
	}
	return cues
}

var assOverride = regexp.MustCompile(`\{[^}]*\}`)

// parseASS reads the Dialogue lines of an ASS/SSA [Events] section, using its
// Format line. Italic and bold overrides become <i>/<b>; others are dropped.
func parseASS(text string) []Cue {
	var cues []Cue
	format := []string{"layer", "start", "end", "style", "name", "marginl", "marginr", "marginv", "effect", "text"}
	inEvents := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inEvents = strings.EqualFold(line, "[Events]")
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !inEvents || !ok {
			continue
		}
		switch strings.ToLower(key) {
		case "format":
			format = nil
			for _, f := range strings.Split(val, ",") {
				format = append(format, strings.ToLower(strings.TrimSpace(f)))
			}
		case "dialogue":
			fields := strings.SplitN(strings.TrimSpace(val), ",", len(format))
			if len(fields) != len(format) {
				continue
			}
			var c Cue
			var ok1, ok2 bool
			for i, f := range format {
				switch f {
				case "start":
					c.Start, ok1 = parseASSTime(fields[i])
				case "end":
					c.End, ok2 = parseASSTime(fields[i])
				case "text":
					c.Text = assText(fields[i])
				}
			}
			if ok1 && ok2 {
				cues = append(cues, c)
			}
		}
	}
	return cues
}

// parseASSTime reads h:mm:ss.cc.
func parseASSTime(s string) (int, bool) {
	var h, m, sec, cs int
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d:%d:%d.%d", &h, &m, &sec, &cs); err != nil {
		return 0, false
	}
	return ((h*60+m)*60+sec)*1000 + cs*10, true
}

func assText(s string) string {
	s = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ").Replace(s)
	s = assOverride.ReplaceAllStringFunc(s, func(tag string) string {
		var out strings.Builder
		for _, t := range strings.Split(strings.Trim(tag, "{}"), `\`) {
			switch t {
			case "i1":
				out.WriteString("<i>")
			case "i0":
				out.WriteString("</i>")
			case "b1":
				out.WriteString("<b>")
			case "b0":
				out.WriteString("</b>")
			}
		}
		return out.String()
	})
	return strings.TrimSpace(s)
}

// FormatSRT writes cues as an SRT file (UTF-8, CRLF line ends as most players expect).
func FormatSRT(cues []Cue) []byte {
	var b bytes.Buffer
	n := 0
	for _, c := range cues {
		if strings.TrimSpace(c.Text) == "" {
			continue // an empty SRT entry breaks players (e.g. a line not written yet in a hand-made draft)
		}
		n++
		fmt.Fprintf(&b, "%d\r\n%s --> %s\r\n%s\r\n\r\n", n, srtStamp(c.Start), srtStamp(c.End),
			strings.ReplaceAll(c.Text, "\n", "\r\n"))
	}
	return b.Bytes()
}

func srtStamp(ms int) string {
	ms = max(ms, 0)
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}
