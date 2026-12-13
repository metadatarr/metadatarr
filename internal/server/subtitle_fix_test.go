package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/metadatarr/metadatarr/internal/ai"
	"github.com/metadatarr/metadatarr/internal/ai/aitest"
	"github.com/metadatarr/metadatarr/internal/subtitles"
)

// fakeFixModel answers the AI fix (#155): the merged line is re-timed to the
// two reference lines it says, a missing line is written, the rest is fine.
func fakeFixModel(req ai.ChatRequest) aitest.Answer {
	p := req.Messages[0].Content
	if !strings.HasPrefix(p, "Subtitle fix.") {
		return aitest.Answer{Text: "?"}
	}
	var fixes []map[string]any
	for _, l := range strings.Split(p, "\n") {
		m := regexp.MustCompile(`^\*([RF])(\d+) `).FindStringSubmatch(l)
		switch {
		case m == nil:
		case strings.Contains(l, "Qui dirige"):
			fixes = append(fixes, map[string]any{"f": []string{"F" + m[2]}, "r": []string{"R10", "R11"}, "do": "retime", "why": "two lines in one"})
		case m[1] == "R":
			fixes = append(fixes, map[string]any{"f": []string{}, "r": []string{"R" + m[2]}, "do": "add", "text": "Ligne écrite", "why": "missing"})
		default:
			fixes = append(fixes, map[string]any{"f": []string{"F" + m[2]}, "do": "ok", "why": "fine"})
		}
	}
	b, _ := json.Marshal(map[string]any{"fixes": fixes})
	return aitest.Answer{Text: string(b), Cost: 0.001, PromptTokens: len(p) / 4, CompletionTokens: 40 * len(fixes)}
}

type fixView struct {
	draftResponse
	Rows []subtitles.Row `json:"rows"`
	Fix  struct {
		Fixed, OK, Wrong, Failed int
		Cost                     float64
	} `json:"fix"`
}

func (v fixView) doubtful() int {
	n := 0
	for _, r := range v.Rows {
		if r.Doubt && r.FixKind != subtitles.FixRetime && r.FixKind != subtitles.FixAdd && r.FixKind != subtitles.FixRewrite {
			n++
		}
	}
	return n
}

func TestSubtitleAIFix(t *testing.T) {
	t.Parallel()
	e := configured(t)
	seedSubtitles(e)
	ref, fr := fixTrack(40)
	e.pms.SetSubtitleText(11, string(subtitles.FormatSRT(ref)))
	e.do(http.MethodPut, "/api/settings", `{"openrouter_api_key":"sk-or-key","ai_subtitle_mix":"custom"}`)
	e.scanAll()
	e.ai.Reply = fakeFixModel

	var up fixView
	e.uploadDraft(subtitles.FormatSRT(fr), map[string]string{"lang": "fr", "reference_id": "11"}).decode(t, &up)
	if up.Draft.ID == "" {
		t.Fatal("upload made no draft")
	}
	if up.doubtful() != 3 { // too fast (10), no line (11), no line (20)
		t.Fatalf("doubtful before = %d: %+v", up.doubtful(), up.Rows)
	}
	base := "/api/items/101/subtitles/drafts/" + up.Draft.ID + "/fix"

	// The estimate: no model call.
	var est struct {
		Offered        bool
		Rows, Requests int
		Model          string
		Cost           float64
	}
	r := e.do(http.MethodGet, base, "")
	r.decode(t, &est)
	if r.Code != http.StatusOK || !est.Offered || est.Rows != 3 || est.Requests != 1 || est.Cost <= 0 || len(e.ai.Chats()) != 0 {
		t.Fatalf("estimate = %d %+v, chats %d", r.Code, est, len(e.ai.Chats()))
	}

	var fixed fixView
	r = e.do(http.MethodPost, base, "")
	r.decode(t, &fixed)
	if r.Code != http.StatusOK || fixed.Fix.Fixed != 2 || fixed.Fix.Cost <= 0 || fixed.Draft.AIFixModel == "" {
		t.Fatalf("fix = %d %+v %s", r.Code, fixed.Fix, r.Body)
	}
	if fixed.doubtful() != 0 || len(fixed.Draft.Cues) != len(up.Draft.Cues)+1 {
		t.Errorf("after: %d doubtful, %d cues: %+v", fixed.doubtful(), len(fixed.Draft.Cues), fixed.Rows)
	}
	merged := slices.IndexFunc(fixed.Draft.Cues, func(c subtitles.Cue) bool { return strings.HasPrefix(c.Text, "- Qui") })
	if c := fixed.Draft.Cues[merged]; c.Start != 41000 || c.End != 44500 {
		t.Errorf("merged line = %+v", c)
	}
	// Nothing is left to fix: not offered again.
	e.do(http.MethodGet, base, "").decode(t, &est)
	if est.Offered {
		t.Errorf("offered again: %+v", est)
	}
	if r := e.do(http.MethodPost, base, ""); r.Code != http.StatusConflict {
		t.Errorf("second fix = %d", r.Code)
	}

	// Undo one fix, then all.
	var undone fixView
	id := fixed.Draft.AIFixes[0].ID
	e.do(http.MethodPost, base+"/undo", fmt.Sprintf(`{"id":%d}`, id)).decode(t, &undone)
	if len(undone.Draft.AIFixes) != len(fixed.Draft.AIFixes)-1 || undone.Draft.Cues[merged].End != 42500 {
		t.Errorf("undo one: %+v", undone.Draft.Cues[merged])
	}
	e.do(http.MethodPost, base+"/undo", `{"id":0}`).decode(t, &undone)
	if len(undone.Draft.AIFixes) != 0 || len(undone.Draft.Cues) != len(up.Draft.Cues) {
		t.Errorf("undo all: %d fixes, %d cues", len(undone.Draft.AIFixes), len(undone.Draft.Cues))
	}
	if r := e.do(http.MethodPost, base+"/undo", `{"id":99}`); r.Code != http.StatusNotFound {
		t.Errorf("unknown fix = %d", r.Code)
	}
}

// fixTrack is a reference of n lines (one every 4 s, lines 10 and 11 close
// together) and a French file with line 11 merged into line 10 (too fast to
// read), line 5 split in two and nothing for line 20.
func fixTrack(n int) (ref, fr []subtitles.Cue) {
	for k := range n {
		c := subtitles.Cue{Start: 1000 + 4000*k, End: 3000 + 4000*k, Text: fmt.Sprintf("Line number %d", k)}
		if k == 11 {
			c.Start, c.End = 43000, 44500
		}
		ref = append(ref, c)
		switch k {
		case 11, 20: // 11 merged into 10; nothing for 20
		case 5: // split in two
			fr = append(fr, subtitles.Cue{Start: 21000, End: 21900, Text: "Il déraille,"}, subtitles.Cue{Start: 22000, End: 23000, Text: "c'est ça, la vérité."})
		case 10:
			fr = append(fr, subtitles.Cue{Start: 41000, End: 42500, Text: "- Qui dirige cette foire ?\n- Un certain Marston, il paraît."})
		default:
			fr = append(fr, subtitles.Cue{Start: c.Start, End: c.End, Text: fmt.Sprintf("Ligne numéro %d", k)})
		}
	}
	return ref, fr
}
