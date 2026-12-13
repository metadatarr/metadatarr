package ai

import (
	"strings"
	"testing"
)

func TestParseFix(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		okay bool
	}{
		{"```json\n{\"fixes\":[{\"f\":[\"F1\"],\"r\":[\"R1\",\"R2\"],\"do\":\"retime\",\"why\":\"merged\"}]}\n```", 1, true},
		{`{"fixes":[]}`, 0, true},
		{`{"verdict":"match"}`, 0, false},
		{"no json", 0, false},
	} {
		got, ok := parseFix(tc.in)
		if ok != tc.okay || len(got) != tc.n {
			t.Errorf("parseFix(%q) = %+v %v", tc.in, got, ok)
		}
	}
	p := fixPrompt("English", "French", [][]string{{"R1 1.0-2.0 Hi", "*F1 1.0-1.5 Salut [too fast to read]"}})
	for _, s := range []string{"English reference lines", "French subtitle lines", "---\nR1 1.0-2.0 Hi\n*F1", "Write texts in French"} {
		if !strings.Contains(p, s) {
			t.Errorf("prompt lacks %q", s)
		}
	}
	if FixRowsIn([][]string{{"R1 x", "*F1 y", "*R2 z"}}) != 2 {
		t.Error("FixRowsIn")
	}
}
