package aitest

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/metadatarr/metadatarr/internal/ai"
)

// Translator is a Reply that plays every step of the subtitle translation
// pipeline (#40), reading its prompts as a model would:
//   - prepare: a bible with the glossary term "Matrix" → "Matrice";
//   - translate: "FR <source text>" for each cue asked;
//   - review: corrects "Matrix" into "Matrice" (reason "glossary");
//   - escalate: "Court." for each cue listed.
//
// Drop lists cue numbers the first translate answer leaves out (a retry
// then has them). Each answer costs Cost.
type Translator struct {
	Drop []int
	Cost float64

	mu      sync.Mutex
	dropped map[int]bool
}

var (
	askTranslate = regexp.MustCompile(`(?s)Translate these cues of the script.*one for every cue from (\d+) to (\d+),`)
	askReview    = regexp.MustCompile(`Draft translation of cues (\d+) to (\d+):`)
	scriptLine   = regexp.MustCompile(`(?m)^(\d+)\|(.*)$`)
)

// Reply answers req.
func (tr *Translator) Reply(req ai.ChatRequest) Answer {
	sys, user := req.Messages[0].Content, req.Messages[len(req.Messages)-1].Content
	script := map[int]string{}
	for _, m := range scriptLine.FindAllStringSubmatch(sys, -1) {
		n, _ := strconv.Atoi(m[1])
		script[n] = m[2]
	}
	a := Answer{Cost: tr.Cost, PromptTokens: len(sys+user) / 4, CompletionTokens: 50}
	if !strings.Contains(user, "write the translation bible") {
		a.CachedTokens = len(sys) / 4 // the prepare request wrote the prefix to the cache
	}
	switch {
	case strings.Contains(user, "write the translation bible"):
		a.Text = "```json\n" + `{"characters": [{"name": "Neo", "gender": "m"}], "address": [{"from": "Neo", "to": "Morpheus", "form": "vous"}], ` +
			`"glossary": [{"source": "Matrix", "target": "Matrice"}], "tone": "dry", "notes": []}` + "\n```"
	case askTranslate.MatchString(user):
		m := askTranslate.FindStringSubmatch(user)
		lo, _ := strconv.Atoi(m[1])
		hi, _ := strconv.Atoi(m[2])
		var b strings.Builder
		tr.mu.Lock()
		for n := lo; n <= hi; n++ {
			if slices.Contains(tr.Drop, n) && !tr.dropped[n] { // only the first answer leaves it out
				if tr.dropped == nil {
					tr.dropped = map[int]bool{}
				}
				tr.dropped[n] = true
				continue
			}
			fmt.Fprintf(&b, "%d|FR %s\n", n, script[n])
		}
		tr.mu.Unlock()
		a.Text = b.String()
	case askReview.MatchString(user):
		var b strings.Builder
		for _, m := range scriptLine.FindAllStringSubmatch(user[strings.Index(user, "Draft translation"):], -1) {
			if strings.Contains(m[2], "Matrix") {
				fmt.Fprintf(&b, "%s|%s|glossary\n", m[1], strings.ReplaceAll(m[2], "Matrix", "Matrice"))
			}
		}
		a.Text = b.String()
		if a.Text == "" {
			a.Text = "NONE"
		}
	case strings.Contains(user, "still break the subtitle rules"):
		var b strings.Builder
		for _, m := range scriptLine.FindAllStringSubmatch(user, -1) {
			fmt.Fprintf(&b, "%s|Court.\n", m[1])
		}
		a.Text = b.String()
	default:
		a.Text = "draft"
	}
	return a
}
