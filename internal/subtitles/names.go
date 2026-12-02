package subtitles

import (
	"slices"
	"strings"
	"unicode"
)

// Right-film check (#73): without a reference track, a subtitle is told from
// one of another film by how often it says the main characters' names (TMDB).

// Name check verdicts.
const (
	FilmRight   = "right"
	FilmWrong   = "wrong"
	FilmUnknown = "unknown" // no usable names (documentaries, concerts), or too few mentions to tell
)

// Name check thresholds. Measured on two Korean films' French subtitles: the
// right film's names come up 62 and 39 times, the other film's 0 times.
const (
	rightMentions = 10 // at least this many mentions: the right film
	wrongMentions = 2  // at most this many, with 2+ usable names: another film
)

// NameMatch is the result of the right-film check.
type NameMatch struct {
	Verdict  string   `json:"verdict"`
	Names    []string `json:"names"` // the usable names (normalised)
	Found    []string `json:"found"` // those the subtitle says
	Mentions int      `json:"mentions"`
}

// genericWords are title, kinship and role words of TMDB character names, not names.
var genericWords = map[string]bool{}

func init() {
	for w := range strings.FieldsSeq(`lady lord uncle aunt maid young old older younger little mother father count countess
		mrs miss sir madam madame mister monsieur doctor professor captain detective officer agent nurse guard police
		king queen prince princess master servant butler driver soldier teacher student chief boss baby child kid
		man woman girl boy wife husband son daughter brother sister grandmother grandfather grandma grandpa friend
		the and his her himself herself themselves self narrator voice voices additional uncredited cameo`) {
		genericWords[w] = true
	}
}

// accents folds the accented Latin letters subtitles and TMDB names use.
var accents = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "ā", "a", "ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e", "ē", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ī", "i", "ñ", "n", "ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "ō", "o",
	"ù", "u", "ú", "u", "û", "u", "ü", "u", "ū", "u", "ý", "y", "ÿ", "y", "ß", "ss", "œ", "oe", "æ", "ae")

// nameWords lowercases s, folds accents and splits it into words of letters;
// a hyphenated word ("Woo-jin") becomes its parts joined by spaces ("woo jin").
func nameWords(s string) []string {
	s = accents.Replace(strings.ToLower(s))
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && r != '-' })
}

// CheckNames counts whole-word mentions of the character names in the cues.
// A hyphenated name matches written with a hyphen, a space or neither.
func CheckNames(characters []string, cues []Cue) NameMatch {
	var names [][]string // each name's parts ("woo-jin": woo, jin)
	m := NameMatch{Names: []string{}, Found: []string{}}
	for _, c := range characters {
		for _, w := range nameWords(c) {
			parts := strings.FieldsFunc(w, func(r rune) bool { return r == '-' })
			key := strings.Join(parts, "")
			if len([]rune(key)) < 3 || genericWords[key] || slices.Contains(m.Names, key) {
				continue
			}
			m.Names, names = append(m.Names, key), append(names, parts)
		}
	}
	var words []string // the text's words, hyphens split ("Woo-jin" is woo, jin)
	for _, c := range cues {
		for _, w := range nameWords(c.Text) {
			words = append(words, strings.FieldsFunc(w, func(r rune) bool { return r == '-' })...)
		}
	}
	for i, parts := range names {
		n := 0
		for j, w := range words {
			if w == m.Names[i] || (len(parts) > 1 && j+len(parts) <= len(words) && slices.Equal(words[j:j+len(parts)], parts)) {
				n++
			}
		}
		if n > 0 {
			m.Found = append(m.Found, m.Names[i])
			m.Mentions += n
		}
	}
	switch {
	case len(m.Names) == 0:
		m.Verdict = FilmUnknown
	case m.Mentions >= rightMentions:
		m.Verdict = FilmRight
	case m.Mentions <= wrongMentions && len(m.Names) >= 2:
		m.Verdict = FilmWrong
	default:
		m.Verdict = FilmUnknown
	}
	return m
}
