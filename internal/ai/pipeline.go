package ai

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The subtitle translation pipeline (#40), as a human translator works: read
// the whole film and write a "bible" (prepare), translate it with the whole
// script in view (translate), check the rules in Go (checks), have a stronger
// model fix what is wrong (review), then rewrite what still breaks a rule
// (escalate). The model only ever sees cue texts by number: timing is never
// sent. Every request starts with the same prefix (rules, the work, the whole
// script) so providers serve it from their cache.

// Steps, in order.
const (
	StepPrepare   = "prepare"
	StepTranslate = "translate"
	StepChecks    = "checks"
	StepReview    = "review"
	StepEscalate  = "escalate"
	StepReady     = "ready"
)

// ModelSteps are the steps that call a model, each with its own setting.
var ModelSteps = []string{StepPrepare, StepTranslate, StepReview, StepEscalate}

const (
	// translateChunk is how many cues a translate request has: a model loses
	// its place in a long chunk (a real episode drifted at 300).
	translateChunk = 100
	reviewChunk    = 600 // cues per review request
	maxLineChars   = 42
	maxCPS         = 17 // reading speed, characters per second
	// A translation's reading speed is flagged only when it is also this much
	// faster than its source cue: fast dialogue is often fast in the source too.
	cpsOverSource = 1.2
	// shiftWindow cues whose lengths correlate below shiftCorr, twice in a
	// row, mean translations moved off their cue numbers (tuned on a real
	// episode: aligned windows ≥ 0.65, shifted ones < 0.3).
	shiftWindow = 20
	shiftCorr   = 0.4
	bibleTokens = 1500
)

// units returns the indexes of the texts sent to the model: those with a
// letter (a cue of "..." or "♪" is kept as it is).
func units(texts []string) []int {
	var out []int
	for i, t := range texts {
		if strings.IndexFunc(t, unicode.IsLetter) >= 0 {
			out = append(out, i)
		}
	}
	return out
}

// encodeLine writes a cue on one line: a line break becomes the two
// characters \n.
// Runs of spaces (caption positioning) are collapsed: tokens for nothing.
func encodeLine(t string) string {
	lines := strings.Split(strings.TrimSpace(t), "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.Join(lines, `\n`)
}

func decodeLine(t string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.TrimSpace(t), `\n`, "\n"))
}

var numbered = regexp.MustCompile(`^\s*(\d+)\s*\|(.*)$`)

// parseLines reads "n|text" lines (other lines are dropped; the last answer
// for a number wins), or a structured answer {"cues": [{n, text, reason?}]}
// turned into the same lines (a review's reason after a last "|").
func parseLines(answer string) map[int]string {
	out := map[int]string{}
	if a := strings.TrimSpace(answer); strings.HasPrefix(a, "{") {
		var cues struct {
			Cues []struct {
				N      int     `json:"n"`
				Text   string  `json:"text"`
				Reason *string `json:"reason"`
			} `json:"cues"`
		}
		if json.Unmarshal([]byte(a), &cues) == nil {
			for _, c := range cues.Cues {
				out[c.N] = encodeLine(c.Text)
				if c.Reason != nil {
					out[c.N] += "|" + encodeLine(*c.Reason)
				}
			}
			return out
		}
	}
	for _, l := range strings.Split(answer, "\n") {
		if m := numbered.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			out[n] = m[2]
		}
	}
	return out
}

// object is a strict JSON schema object: every property required, no other.
func object(props map[string]any) map[string]any {
	req := slices.Sorted(maps.Keys(props))
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}

func array(items map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": items}
}

var str = map[string]any{"type": "string"}

// responseFormat is the JSON schema of a step's answer, for models that take
// one: the same content as the text format the prompt asks for.
func responseFormat(step string) *ResponseFormat {
	var schema map[string]any
	switch step {
	case StepPrepare:
		schema = object(map[string]any{
			"characters": array(object(map[string]any{"name": str, "gender": map[string]any{"type": "string", "enum": []string{"m", "f", "?"}}, "note": str})),
			"address":    array(object(map[string]any{"from": str, "to": str, "form": str})),
			"glossary":   array(object(map[string]any{"source": str, "target": str})),
			"tone":       str,
			"notes":      array(str),
		})
	case StepTranslate, StepEscalate, StepReview:
		cue := map[string]any{"n": map[string]any{"type": "integer", "description": "the cue number"},
			"text": map[string]any{"type": "string", "description": "the cue's translation (a line break as a newline)"}}
		if step == StepReview { // corrections only: an empty list when nothing needs fixing
			cue["reason"] = map[string]any{"type": "string", "description": "short reason for the correction"}
		}
		schema = object(map[string]any{"cues": array(object(cue))})
	default:
		return nil
	}
	return &ResponseFormat{Type: "json_schema", JSONSchema: JSONSchema{Name: step, Strict: true, Schema: schema}}
}

// Bible is what the prepare step learns about the work.
type Bible struct {
	Characters []struct {
		Name   string `json:"name"`
		Gender string `json:"gender"`
		Note   string `json:"note,omitempty"`
	} `json:"characters"`
	Address []struct {
		From string `json:"from"`
		To   string `json:"to"`
		Form string `json:"form"`
	} `json:"address"`
	Glossary []struct {
		Source string `json:"source"`
		Target string `json:"target"`
	} `json:"glossary"`
	Tone  string   `json:"tone"`
	Notes []string `json:"notes"`
}

// parseBible reads the prepare step's JSON answer (a fence or a sentence
// around it is dropped).
func parseBible(answer string) (string, error) {
	if i, j := strings.Index(answer, "{"), strings.LastIndex(answer, "}"); i >= 0 && j > i {
		answer = answer[i : j+1]
	}
	var b Bible
	if err := json.Unmarshal([]byte(answer), &b); err != nil {
		return "", fmt.Errorf("the bible is not a JSON object")
	}
	return plainJSON(b), nil
}

// subtitleRules is the start of every prompt: the translator's rules and the work.
func subtitleRules(w SubtitleWork) string {
	var b strings.Builder
	b.WriteString("You are a professional subtitle translator, from the language with ISO 639-1 code " +
		strconv.Quote(w.SourceLang) + " into " + strconv.Quote(w.TargetLang) + ". Subtitle rules: at most 2 lines of at most " +
		"42 characters, at most about 17 characters per second (or no faster than the source cue), condensing when needed; natural, idiomatic dialogue; names as " +
		"they are known in that language; sound descriptions and music cues kept as such (e.g. [door slams]); <i> tags kept. " +
		"A sentence is often split over several cues: each cue keeps its own part. Cues are written number|text, a line " +
		"break inside a cue as \\n.")
	if c := conventions[w.TargetLang]; c != "" {
		b.WriteString(" " + c)
	}
	b.WriteString("\n\n" + describeWork(w))
	return b.String()
}

// subtitlePrefix is the shared, cached prefix: the rules, then the whole
// source script.
func subtitlePrefix(w SubtitleWork, texts []string, us []int) string {
	var b strings.Builder
	b.WriteString(subtitleRules(w))
	if allCaps(texts, us) { // only when Go couldn't rewrite it (see Job.uncapitalize)
		b.WriteString("The source is written in capital letters (broadcast captions): write the translation in normal " +
			"sentence case, with capitals only where the language needs them.\n")
	}
	b.WriteString("\nThe whole source subtitle, one cue per line:\n")
	for k, i := range us {
		fmt.Fprintf(&b, "%d|%s\n", k+1, encodeLine(texts[i]))
	}
	return b.String()
}

func bibleSection(bible string) string {
	if bible == "" {
		return ""
	}
	return "Translation bible (follow it: names, terms, how characters address each other):\n" + bible + "\n\n"
}

func prepareMessage(w SubtitleWork) string {
	return `Read the whole script, then write the translation bible into ` + strconv.Quote(w.TargetLang) +
		` as a JSON object only: {"characters": [{"name": "", "gender": "m|f|?", "note": ""}], ` +
		`"address": [{"from": "", "to": "", "form": ""}] (how each character addresses another in the target language, ` +
		`e.g. tu or vous in French; only pairs that talk), "glossary": [{"source": "", "target": ""}] (names, places, ` +
		`recurring terms and their fixed translation), "tone": "", "notes": [""] (running jokes, puns, wordplay)}. No other text.`
}

// translateMessage asks for cues lo..hi of src (numbers from 1), repeating
// their text: with only their numbers, a model loses its place in the script.
func translateMessage(w SubtitleWork, bible string, src []string, lo, hi int) string {
	var b strings.Builder
	b.WriteString(bibleSection(bible))
	fmt.Fprintf(&b, "Translate these cues of the script into %q (the whole script above is their context):\n", w.TargetLang)
	for n := lo; n <= hi; n++ {
		fmt.Fprintf(&b, "%d|%s\n", n, encodeLine(src[n-1]))
	}
	fmt.Fprintf(&b, "\nAnswer only with number|translation lines, one for every cue from %d to %d, in order, each number "+
		"with the translation of that same cue, nothing else.", lo, hi)
	return b.String()
}

// stopAfter is the stop sequence of a translate request for cues up to hi:
// the next cue's number, so a model that runs on past its cues is cut there.
func stopAfter(hi int) string { return fmt.Sprintf("\n%d|", hi+1) }

func reviewMessage(bible string, nums []int, draft []string, flags []Flag) string {
	var b strings.Builder
	b.WriteString(bibleSection(bible))
	if len(nums) > 0 && nums[len(nums)-1]-nums[0] == len(nums)-1 {
		fmt.Fprintf(&b, "Draft translation of cues %d to %d:\n", nums[0], nums[len(nums)-1])
	} else {
		b.WriteString("Draft translation of the cues to review (the others are not shown):\n")
	}
	in := map[int]bool{}
	for _, n := range nums {
		in[n] = true
		fmt.Fprintf(&b, "%d|%s\n", n, encodeLine(draft[n-1]))
	}
	var flagged []string
	for _, f := range flags {
		if in[f.N] {
			flagged = append(flagged, fmt.Sprintf("%d (%s)", f.N, strings.Join(f.Issues, ", ")))
		}
	}
	if len(flagged) > 0 {
		b.WriteString("\nAutomatic checks flagged: " + strings.Join(flagged, "; ") + ".\n")
	}
	b.WriteString("\nReview the draft against the script as a senior subtitle editor: wrong meaning, wrong address (tu/vous) " +
		"or gender, names or terms not as in the bible, unnatural wording, and the flagged cues. Answer only with " +
		"corrections, one per line: number|corrected translation|short reason. Answer NONE when nothing needs fixing.")
	return b.String()
}

// reviewPairsHeader starts the list of a review without the script (#90):
// chatRequest sends such a request without the script prefix.
const reviewPairsHeader = "Cues to review (number|source|draft translation|what the checks flagged):\n"

// reviewPairsMessage is a whole prompt with no script prefix, for a review of
// some cues only (ReviewFlagged): the script would cost more than the cues
// (on Claude Sonnet 5.5, $0.03 of a $0.035 review of a 650-cue episode).
// Each cue comes with its source line and the line before it, for context.
// With ReviewDoubtful the model fixes errors only, not wording (#181): a
// correct line rewritten for style costs output and changes nothing a viewer needs.
func reviewPairsMessage(w SubtitleWork, bible string, nums []int, src, draft []string, flags []Flag, scope string) string {
	issues := map[int]string{}
	for _, f := range flags {
		issues[f.N] = strings.Join(f.Issues, ", ")
	}
	var b strings.Builder
	b.WriteString(subtitleRules(w) + "\n" + bibleSection(bible) + reviewPairsHeader)
	for _, n := range nums {
		if n > 1 {
			fmt.Fprintf(&b, "(before: %s)\n", encodeLine(src[n-2]))
		}
		fmt.Fprintf(&b, "%d|%s|%s|%s\n", n, encodeLine(src[n-1]), encodeLine(draft[n-1]), cmp.Or(issues[n], "-"))
	}
	if scope == ReviewDoubtful {
		b.WriteString("\nCheck these translations as a senior subtitle editor and fix only real errors: what the checks flagged " +
			"(a missing or untranslated cue, a bible term not used, a cue too fast to read: shorten it just enough), wrong " +
			"meaning, wrong address (tu/vous) or gender. Leave a correct translation as it is: no rewording or condensing for " +
			"style. Answer only with corrections, one per line: number|corrected translation|short reason. Answer NONE when " +
			"nothing needs fixing.")
		return b.String()
	}
	b.WriteString("\nReview these translations as a senior subtitle editor: wrong meaning, wrong address (tu/vous) " +
		"or gender, names or terms not as in the bible, unnatural wording, and what the checks flagged. Answer only with " +
		"corrections, one per line: number|corrected translation|short reason. Answer NONE when nothing needs fixing.")
	return b.String()
}

// escalateMessage is a whole prompt with no script prefix: a few cues don't
// pay for the whole script (a real one cost $0.029 for 6 cues with it).
// Each cue comes with its source line.
func escalateMessage(w SubtitleWork, bible string, src, draft []string, flags []Flag) string {
	var b strings.Builder
	b.WriteString(subtitleRules(w) + "\n" + bibleSection(bible) +
		"These translated cues still break the subtitle rules (number|source|translation|what is wrong):\n")
	for _, f := range flags {
		fmt.Fprintf(&b, "%d|%s|%s|%s\n", f.N, encodeLine(src[f.N-1]), encodeLine(draft[f.N-1]), strings.Join(f.Issues, ", "))
	}
	b.WriteString("\nRewrite each translation so it follows the rules and says what its source says. Answer only with " +
		"number|translation lines, one per cue above, nothing else.")
	return b.String()
}

// Flag is what the Go checks found in one cue (N numbers the cues sent).
type Flag struct {
	N      int      `json:"n"`
	Issues []string `json:"issues"`
}

// Issue names (the reading-speed issue adds its value).
const (
	IssueMissing      = "missing"
	IssueUntranslated = "untranslated"
	IssueLongLine     = "line over 42 characters"
	IssueLines        = "more than 2 lines"
	IssueTags         = "unbalanced <i> tags"
	issueSpeed        = "reading speed"
	issueGlossary     = "glossary"
)

var tags = regexp.MustCompile(`<[^>]*>|\{\\[^}]*\}`)

func visible(t string) string { return tags.ReplaceAllString(t, "") }

// checkCues runs the subtitle rules on a translation: src and out are the
// cues sent and their translations, dur their durations (ms).
func checkCues(src, out []string, dur []int, bible string) []Flag {
	var b Bible
	_ = json.Unmarshal([]byte(bible), &b)
	flags := []Flag{} // JSON [] when nothing is flagged
	for k := range src {
		var is []string
		t := strings.TrimSpace(out[k])
		switch {
		case t == "":
			is = append(is, IssueMissing)
		case t == strings.TrimSpace(src[k]) && strings.Contains(t, " ") && !onlyNames(t):
			is = append(is, IssueUntranslated)
		}
		lines := strings.Split(visible(t), "\n")
		if len(lines) > 2 {
			is = append(is, IssueLines)
		}
		if slices.ContainsFunc(lines, func(l string) bool { return utf8.RuneCountInString(strings.TrimSpace(l)) > maxLineChars }) {
			is = append(is, IssueLongLine)
		}
		if strings.Count(t, "<i>") != strings.Count(t, "</i>") {
			is = append(is, IssueTags)
		}
		if k < len(dur) && dur[k] > 0 && t != "" {
			cps, srcCPS := visibleLen(t)*1000/dur[k], visibleLen(src[k])*1000/dur[k]
			if cps > maxCPS && float64(cps) > float64(srcCPS)*cpsOverSource {
				is = append(is, fmt.Sprintf("%s %d chars/s (source %d)", issueSpeed, cps, srcCPS))
			}
		}
		for _, g := range b.Glossary {
			if g.Source != "" && g.Target != "" && t != "" && strings.Contains(strings.ToLower(src[k]), strings.ToLower(g.Source)) &&
				!strings.Contains(strings.ToLower(t), strings.ToLower(g.Target)) {
				is = append(is, fmt.Sprintf("%s: %s → %s", issueGlossary, g.Source, g.Target))
			}
		}
		if len(is) > 0 {
			flags = append(flags, Flag{N: k + 1, Issues: is})
		}
	}
	return flags
}

// onlyNames tells whether every word of t starts with a capital letter, as
// in a person's name kept as is ("Jay Poots."): not an untranslated line (#111).
func onlyNames(t string) bool {
	words := strings.FieldsFunc(visible(t), func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' && r != '-' })
	for _, w := range words {
		if r, _ := utf8.DecodeRuneInString(w); !unicode.IsUpper(r) {
			return false
		}
	}
	return len(words) > 0
}

func visibleLen(t string) int {
	return utf8.RuneCountInString(strings.ReplaceAll(visible(t), "\n", ""))
}

// allCaps tells whether the cues sent are written in capital letters (more
// than 80 % of their letters).
func allCaps(texts []string, us []int) bool {
	upper, letters := 0, 0
	for _, i := range us {
		for _, r := range visible(texts[i]) {
			if unicode.IsLetter(r) {
				letters++
				if unicode.IsUpper(r) {
					upper++
				}
			}
		}
	}
	return letters > 0 && upper*5 > letters*4
}

var (
	sentenceEnd = regexp.MustCompile(`[.!?…]["»)]*\s*$`)
)

// sentenceCase writes captions in capital letters in normal case: lower case,
// a capital where a sentence starts (a cue continues the previous one unless
// it ended a sentence), "I" in English, each word of names ("Leo", "McGarry")
// and whole terms ("White House", not every "house") as they are written.
func sentenceCase(texts []string, lang string, names, terms []string) []string {
	proper := map[string]string{}
	add := func(w string) {
		if utf8.RuneCountInString(w) >= 2 && strings.IndexFunc(w, unicode.IsUpper) >= 0 {
			proper[strings.ToLower(w)] = w
		}
	}
	for _, n := range names {
		for _, w := range strings.FieldsFunc(n, func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' }) {
			add(w)
		}
	}
	for _, t := range terms {
		add(strings.TrimSpace(t))
	}
	keys := slices.SortedFunc(maps.Keys(proper), func(a, b string) int { return len(b) - len(a) }) // longest first
	for i, k := range keys {
		keys[i] = regexp.QuoteMeta(k)
	}
	var nameRE *regexp.Regexp
	if len(keys) > 0 {
		nameRE = regexp.MustCompile(`\b(` + strings.Join(keys, "|") + `)\b`)
	}
	out := make([]string, len(texts))
	start := true
	for i, t := range texts {
		r := []rune(strings.ToLower(t))
		inTag := false
		for k := 0; k < len(r); k++ {
			switch {
			case r[k] == '<' || r[k] == '{':
				inTag = true
			case r[k] == '>' || r[k] == '}':
				inTag = false
			case inTag:
			case unicode.IsLetter(r[k]):
				alone := (k == 0 || !unicode.IsLetter(r[k-1])) && (k+1 == len(r) || !unicode.IsLetter(r[k+1]))
				if start || lang == "en" && r[k] == 'i' && alone { // "I", "I'm"
					r[k] = unicode.ToUpper(r[k])
				}
				start = false
			case r[k] == '.' || r[k] == '!' || r[k] == '?' || r[k] == '…':
				start = true
			case r[k] == '-' && (k == 0 || r[k-1] == '\n'): // a speaker dash starts a line
				start = true
			}
		}
		t = string(r)
		if nameRE != nil {
			t = nameRE.ReplaceAllStringFunc(t, func(w string) string { return proper[w] })
		}
		out[i] = t
		start = strings.IndexFunc(t, unicode.IsLetter) < 0 && start || sentenceEnd.MatchString(visible(t))
	}
	return out
}

// shifted returns the first and last cue numbers of translations that moved
// off their cue numbers (0, 0 when none): over windows of shiftWindow of the
// cues nums (numbers into src and out), the lengths of source and
// translation stop correlating twice in a row.
func shifted(src, out []string, nums []int) (int, int) {
	lo, hi, run := 0, 0, 0
	for w := 0; w+shiftWindow <= len(nums); w += shiftWindow {
		a, b := make([]float64, shiftWindow), make([]float64, shiftWindow)
		for k, n := range nums[w : w+shiftWindow] {
			a[k], b[k] = float64(visibleLen(src[n-1])), float64(visibleLen(out[n-1]))
		}
		if stdDev(a) < 3 || correlation(a, b) >= shiftCorr { // cues of about one length can't tell
			run = 0
			continue
		}
		if run++; run == 2 && lo == 0 {
			lo = nums[w-shiftWindow]
		}
		if run >= 2 {
			hi = nums[w+shiftWindow-1]
		}
	}
	return lo, hi
}

func stdDev(a []float64) float64 {
	var m, v float64
	for _, x := range a {
		m += x
	}
	m /= float64(len(a))
	for _, x := range a {
		v += (x - m) * (x - m)
	}
	return math.Sqrt(v / float64(len(a)))
}

// correlation is Pearson's r of a and b (0 when either is constant).
func correlation(a, b []float64) float64 {
	var ma, mb float64
	for i := range a {
		ma, mb = ma+a[i], mb+b[i]
	}
	ma, mb = ma/float64(len(a)), mb/float64(len(b))
	var cov, va, vb float64
	for i := range a {
		cov += (a[i] - ma) * (b[i] - mb)
		va += (a[i] - ma) * (a[i] - ma)
		vb += (b[i] - mb) * (b[i] - mb)
	}
	if va == 0 || vb == 0 {
		return 0
	}
	return cov / math.Sqrt(va*vb)
}

// hardFlags keeps the flags the escalate step rewrites: a broken rule, not a
// reading speed or a glossary hint (often unavoidable or a judgement call).
func hardFlags(flags []Flag) []Flag {
	var out []Flag
	for _, f := range flags {
		var is []string
		for _, i := range f.Issues {
			if !strings.HasPrefix(i, issueSpeed) && !strings.HasPrefix(i, issueGlossary) {
				is = append(is, i)
			}
		}
		if len(is) > 0 {
			out = append(out, Flag{N: f.N, Issues: is})
		}
	}
	return out
}

// maxLeftOut is how many lines of a translate request may still be missing
// on its last try: kept empty (the checks and the review see them) rather
// than failing the job. A sentence split over two cues is often answered on one.
func maxLeftOut(n int) int { return max(2, n/10) }

// tokens estimates a text's token count (about 3.5 characters a token).
func tokens(s string) int { return (utf8.RuneCountInString(s)*2 + 6) / 7 }

// StepConfig is a step's model and reasoning effort ("" = the model's default).
type StepConfig struct {
	Model     string `json:"model"`
	Reasoning string `json:"reasoning"`
	// Scope of the review step (#90, #181): ReviewDoubtful, ReviewFlagged
	// (also "", a job from before #181) or ReviewAll.
	Scope string `json:"scope,omitempty"`
}

// Review scopes.
const (
	// ReviewDoubtful (#181, the default) reads only the cues whose flags need
	// judgement: missing, untranslated, a glossary term, or a reading speed
	// over reviewMaxCPS. A line too long or with too many lines is left to
	// escalate; a cue slightly fast is not condensed for style.
	ReviewDoubtful = "doubtful"
	ReviewFlagged  = "flagged" // every cue the checks flagged, and 1 in reviewSample
	ReviewAll      = "all"     // every cue
)

// reviewSample: with ReviewFlagged, 1 cue in this many is reviewed even when
// no check flagged it, so a meaning error the checks can't see may be caught.
const reviewSample = 20

// reviewMaxCPS: with ReviewDoubtful, a reading-speed flag is reviewed only
// above this speed (characters per second), where a viewer can't keep up;
// below it, condensing the line is cosmetic.
const reviewMaxCPS = 20

// doubtfulShare is the percentage of cues the estimate expects ReviewDoubtful
// to read (flags aren't known before the job; calibration corrects it).
const doubtfulShare = 5

// doubtful tells whether a cue's issues need the review with ReviewDoubtful.
func doubtful(issues []string) bool {
	for _, i := range issues {
		switch {
		case i == IssueMissing, i == IssueUntranslated, strings.HasPrefix(i, issueGlossary):
			return true
		case strings.HasPrefix(i, issueSpeed):
			var cps int
			if _, err := fmt.Sscanf(strings.TrimPrefix(i, issueSpeed), "%d", &cps); err == nil && cps > reviewMaxCPS {
				return true
			}
		}
	}
	return false
}

// reviewNums lists the cues (1-based, of n) the review reads.
func reviewNums(n int, flags []Flag, scope string) []int {
	if scope == ReviewAll {
		return span(1, n)
	}
	flagged := map[int]bool{}
	for _, f := range flags {
		flagged[f.N] = scope != ReviewDoubtful || doubtful(f.Issues)
	}
	var out []int
	for i := 1; i <= n; i++ {
		if flagged[i] || scope != ReviewDoubtful && i%reviewSample == reviewSample/2 {
			out = append(out, i)
		}
	}
	return out
}

// reviewedCues is how many cues of sent the estimate expects the review to read.
func reviewedCues(sent int, scope string) int {
	switch scope {
	case ReviewAll:
		return sent
	case ReviewDoubtful:
		return (sent*doubtfulShare + 99) / 100
	}
	return (sent*(100/6+100/reviewSample) + 99) / 100 // about 1 cue in 6 flagged, plus the sample
}

// StepEstimate is the expected size and cost of one step. Costs are -1 when
// the model's price is unknown.
type StepEstimate struct {
	Step         string `json:"step"`
	Model        string `json:"model"`
	Reasoning    string `json:"reasoning"`
	Requests     int    `json:"requests"`
	InputTokens  int    `json:"input_tokens"`
	CachedTokens int    `json:"cached_tokens"`
	OutputTokens int    `json:"output_tokens"`
	// ReasoningTokens is the part of OutputTokens expected to be reasoning.
	ReasoningTokens int     `json:"reasoning_tokens"`
	Cost            float64 `json:"cost"`
	BatchCost       float64 `json:"batch_cost"`
	// HasBatch: the model has a batch variant (else batch costs the same).
	HasBatch bool `json:"has_batch"`
	// Reused: a bible made earlier (another episode of the show) is reused.
	Reused bool `json:"reused,omitempty"`
	// Calibrated is how many finished jobs of this step and model corrected
	// the token counts (0: the raw estimate).
	Calibrated int `json:"calibrated"`
}

// calibration is how far a step and model's real token counts were from the
// estimate, over finished jobs: factors on input and output (reasoning included).
type calibration struct {
	In, Out float64
	Jobs    int
}

// JobEstimate is the expected size and cost of a translation job.
type JobEstimate struct {
	Cues      int            `json:"cues"`     // texts given
	Sent      int            `json:"sent"`     // with a letter: sent to the model
	Wordless  int            `json:"wordless"` // kept as they are
	Steps     []StepEstimate `json:"steps"`
	Cost      float64        `json:"cost"`
	BatchCost float64        `json:"batch_cost"`
	// Cached: the same translation was made before and costs nothing.
	Cached bool `json:"cached"`
}

// reasoningTokens is what one request of step is expected to spend
// reasoning at effort, for cues sent (reasoning tokens are billed as
// output). Measured on real jobs: a review at "low" spent 130 to 170 a cue
// (DeepSeek V4.1 Flash, 184 cues), a translate retry at "low" about 120.
// It stops at the request's room (16k answer + 16k reasoning).
func reasoningTokens(step, effort string, cues int) int {
	if effort == "none" {
		return 0
	}
	perCue, flat := 150, 6000 // medium, or the model's default
	switch effort {
	case "low":
		perCue, flat = 120, 3000
	case "high":
		perCue, flat = 250, 12000
	}
	if step == StepPrepare {
		return flat
	}
	return min(perCue*cues, 16000+reasoningRoom)
}

// estimate sizes a job; prices come from the model list (nil: unknown).
// cal (step/model → factors, may be nil) corrects the token counts.
func estimate(in JobInput, steps map[string]StepConfig, reusedBible string, models []Model, cal map[string]calibration) JobEstimate {
	us := units(in.Texts)
	e := JobEstimate{Cues: len(in.Texts), Sent: len(us), Wordless: len(in.Texts) - len(us)}
	prefix := tokens(subtitlePrefix(in.Work, in.Texts, us))
	out, sent := 0, 0
	for _, i := range us {
		out += tokens(in.Texts[i])*6/5 + 3 // a translation runs ~20 % longer, plus "12|"
		sent += tokens(in.Texts[i]) + 3
	}
	bible := bibleTokens
	if reusedBible != "" {
		bible = tokens(reusedBible)
	}
	chunks := func(n int) int { return (len(us) + n - 1) / n }
	for _, st := range ModelSteps {
		c := steps[st]
		if c.Model == "" || len(us) == 0 {
			continue
		}
		se := StepEstimate{Step: st, Model: c.Model, Reasoning: c.Reasoning}
		switch st {
		case StepPrepare:
			if reusedBible != "" {
				se.Reused = true
				break
			}
			se.Requests, se.InputTokens, se.OutputTokens = 1, prefix+200, bibleTokens
		case StepTranslate:
			se.Requests = chunks(translateChunk)
			se.InputTokens = se.Requests*(prefix+bible+80) + sent // each chunk's cues are sent again
			se.OutputTokens = out
		case StepReview:
			reviewed := reviewedCues(len(us), c.Scope) // flags aren't known yet
			reviewOut := out * reviewed / max(1, len(us))
			se.Requests = (reviewed + reviewChunk - 1) / reviewChunk
			se.InputTokens = se.Requests*(prefix+bible+250) + reviewOut
			if c.Scope != ReviewAll { // no script: the rules, and each cue with its source and the line before
				se.InputTokens = se.Requests*(tokens(subtitleRules(in.Work))+bible+250) + reviewOut + 2*sent*reviewed/max(1, len(us))
			}
			fixed := 15 // % of the reviewed cues corrected
			if c.Scope == ReviewDoubtful {
				fixed = 50 // each of them was flagged for a reason
			}
			se.OutputTokens = reviewed*fixed/100*25 + 50*se.Requests
		case StepEscalate:
			se.Requests = 1 // at most: only when cues still break a rule; no script prefix
			se.InputTokens = tokens(subtitleRules(in.Work)) + bible + len(us)*2/100*60
			se.OutputTokens = len(us) * 2 / 100 * 20
		}
		if se.Requests > 1 {
			se.CachedTokens = (se.Requests - 1) * prefix // the first request writes the cache
		}
		if se.Requests > 0 {
			cues := 0 // cues sent per request
			switch st {
			case StepTranslate:
				cues = min(len(us), translateChunk)
			case StepReview:
				cues = min(reviewedCues(len(us), c.Scope), reviewChunk)
			case StepEscalate:
				cues = len(us) * 2 / 100
			}
			se.ReasoningTokens = se.Requests * reasoningTokens(st, c.Reasoning, cues)
			se.OutputTokens += se.ReasoningTokens
		}
		if k, ok := cal[st+"/"+c.Model]; ok {
			se.InputTokens, se.CachedTokens = int(float64(se.InputTokens)*k.In), int(float64(se.CachedTokens)*k.In)
			se.OutputTokens, se.Calibrated = int(float64(se.OutputTokens)*k.Out), k.Jobs
			se.ReasoningTokens = int(float64(se.ReasoningTokens) * k.Out)
		}
		se.Cost, se.BatchCost = -1, -1
		for _, m := range models {
			if m.ID != c.Model {
				continue
			}
			u := Usage{PromptTokens: se.InputTokens, CachedTokens: se.CachedTokens, CompletionTokens: se.OutputTokens}
			per := se.InputTokens / max(1, se.Requests) // a price override applies per request, not to the step's sum
			se.Cost, se.BatchCost = m.Pricing.At(per).Cost(u), m.Pricing.At(per).Cost(u)
			if m.Batch != nil && st != StepPrepare { // the bible is never batched (#197)
				se.HasBatch, se.BatchCost = true, m.Batch.At(per).Cost(u)
			}
		}
		e.Steps = append(e.Steps, se)
	}
	for _, se := range e.Steps {
		if se.Cost < 0 || e.Cost < 0 {
			e.Cost, e.BatchCost = -1, -1
			continue
		}
		e.Cost += se.Cost
		e.BatchCost += se.BatchCost
	}
	return e
}
