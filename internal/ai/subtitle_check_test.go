package ai

import (
	"strings"
	"testing"
)

func TestCheckRequestAndVerdict(t *testing.T) {
	req := checkRequest([]CheckPair{
		{Reference: "Hello\nthere", Line: "Bonjour", GapMS: -1200, HasLine: true},
		{Reference: "Bye"},
	}, "en", "fr", "m")
	text := req.Messages[0].Content
	if len(req.Messages) != 1 || req.Messages[0].Role != "user" || req.MaxTokens != 150 || req.Reasoning == nil || req.Reasoning.Effort != "none" ||
		!strings.HasSuffix(text, "\n0|Hello there|Bonjour|-1.2s\n1|Bye|-|none") || !strings.HasPrefix(text, "Subtitle check. Each line: index|en line|fr line") {
		t.Errorf("request = %+v", req)
	}
	for _, c := range []struct {
		in   string
		ok   bool
		want Verdict
	}{
		{"```json\n{\"verdict\":\"match\",\"confidence\":1.4,\"reason\":\"ok\",\"bad\":[1,9,-1]}\n```", true, Verdict{Kind: "match", Confidence: 1, Reason: "ok", Bad: []int{1}}},
		{`{"verdict":"partial"}`, true, Verdict{Kind: "partial", Bad: []int{}}},
		{`{"verdict":"maybe","confidence":0.5}`, false, Verdict{}},
		{`no json`, false, Verdict{}},
	} {
		v, ok := parseVerdict(c.in, 2)
		if ok != c.ok || v.Kind != c.want.Kind || v.Confidence != c.want.Confidence || v.Reason != c.want.Reason || len(v.Bad) != len(c.want.Bad) {
			t.Errorf("parseVerdict(%q) = %+v, %v", c.in, v, ok)
		}
	}
}
