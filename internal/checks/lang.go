package checks

import (
	"strings"
	"unicode"
)

// iso6392 maps ISO 639-2 codes (both B and T forms) used by Plex streams to
// ISO 639-1 codes used by TMDB and BCP 47 tags.
var iso6392 = map[string]string{
	"afr": "af", "ara": "ar", "baq": "eu", "eus": "eu", "ben": "bn", "bul": "bg", "cat": "ca",
	"ces": "cs", "cze": "cs", "chi": "zh", "zho": "zh", "cym": "cy", "wel": "cy", "dan": "da",
	"deu": "de", "ger": "de", "dut": "nl", "nld": "nl", "ell": "el", "gre": "el", "eng": "en",
	"est": "et", "fas": "fa", "per": "fa", "fin": "fi", "fra": "fr", "fre": "fr", "gle": "ga",
	"glg": "gl", "heb": "he", "hin": "hi", "hrv": "hr", "hun": "hu", "ice": "is", "isl": "is",
	"ind": "id", "ita": "it", "jpn": "ja", "kor": "ko", "lav": "lv", "lit": "lt", "may": "ms",
	"msa": "ms", "nob": "nb", "nno": "nn", "nor": "no", "pol": "pl", "por": "pt", "ron": "ro",
	"rum": "ro", "rus": "ru", "slk": "sk", "slo": "sk", "slv": "sl", "spa": "es", "srp": "sr",
	"swe": "sv", "tam": "ta", "tel": "te", "tgl": "tl", "fil": "tl", "tha": "th", "tur": "tr",
	"ukr": "uk", "urd": "ur", "vie": "vi",
}

// NormLang reduces a language tag or code ("fr-FR", "fra", "FR") to its
// ISO 639-1 code ("fr"). Unknown or undefined values return "".
func NormLang(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.IndexAny(s, "-_"); i >= 0 {
		s = s[:i]
	}
	switch len(s) {
	case 2:
		if s == "xx" || s == "xn" {
			return ""
		}
		return s
	case 3:
		return iso6392[s]
	}
	return ""
}

// targetOf returns the language and region a library is checked in: the
// override when set, else its Plex language. An override has no region of its
// own; it takes Plex's when both are the same language.
func targetOf(override, libLang string) (lang, region string) {
	plexLang := NormLang(libLang)
	if lang = NormLang(override); lang == "" {
		lang = plexLang
	}
	if i := strings.IndexAny(libLang, "-_"); i >= 0 && lang == plexLang && len(libLang)-i == 3 {
		region = strings.ToUpper(libLang[i+1:])
	}
	return lang, region
}

// normText makes titles and summaries comparable: lower case, letters and
// digits only, single spaces.
func normText(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		default:
			space = true
		}
	}
	return b.String()
}
