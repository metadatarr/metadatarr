package subtitles

import (
	"strings"
	"unicode"
)

// A small language detector for imported files (#253): common words counted
// per language, no dependency. It only tells the languages Metadatarr names.
var stopWords = map[string]string{
	"en": "the and you that for with this have not are was but what they your all can there will would about from just know get like one out its don't i'm it's what's",
	"fr": "les des est une que pas pour vous nous dans qui sur avec tout mais plus ça c'est je suis ce cette elle ils sont bien comme être fait très",
	"es": "los las que por una con para esto pero como más está estoy usted muy bien todo qué yo tú es el la de no",
	"de": "der die das und nicht ich ist sie ein eine den mit für auf wir ja aber auch noch wie du er es zu",
	"it": "che non per una con sono come più questo anche ma tutto già io tu è il la di un lo gli",
	"pt": "que não uma com para você está mais como mas isso muito bem tudo eu é o a de um os as",
	"nl": "het een van dat niet ik je dat ze maar met voor ook zijn heb dit wat nog wel hij we dan",
	"ja": "",
}

var stopSets = func() map[string]map[string]bool {
	m := map[string]map[string]bool{}
	for l, w := range stopWords {
		m[l] = map[string]bool{}
		for _, x := range strings.Fields(w) {
			m[l][x] = true
		}
	}
	return m
}()

// DetectLanguage reads the words of the cues. ok is false when no language
// stands out (too few words, or two close ones such as es and pt).
func DetectLanguage(cues []Cue) (lang string, ok bool) {
	score := map[string]int{}
	words, kana := 0, 0
	for _, c := range cues {
		for _, w := range strings.FieldsFunc(strings.ToLower(c.Text), func(r rune) bool {
			return !unicode.IsLetter(r) && r != '\'' && r != '’'
		}) {
			w = strings.ReplaceAll(w, "’", "'")
			words++
			for l, set := range stopSets {
				if set[w] {
					score[l]++
				}
			}
		}
		for _, r := range c.Text {
			if unicode.In(r, unicode.Hiragana, unicode.Katakana) {
				kana++
			}
		}
	}
	if kana > 20 {
		return "ja", true
	}
	if words < 30 {
		return "", false
	}
	best, second := "", 0
	bestN := 0
	for l, n := range score {
		if n > bestN {
			second, best, bestN = bestN, l, n
		} else if n > second {
			second = n
		}
	}
	if bestN*100 < words*4 || bestN < second*13/10 {
		return "", false
	}
	return best, true
}
