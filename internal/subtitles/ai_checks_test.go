package subtitles

import "testing"

func TestAIChecksScore(t *testing.T) {
	for _, c := range []struct {
		sync    int
		verdict string
		conf    float64
		want    int
	}{
		{90, "match", 0.8, 85},
		{89, "match", 0.8, 85}, // 84.5 rounds away from zero
		{88, "match", 0.8, 84},
		{100, "partial", 1, 84},
		{60, "partial", 0.5, 55},
		{100, "wrong_file", 1, 0},
		{120, "match", 2, 100},
		{90, "", 1, 0},
	} {
		if got := AIChecksScore(c.sync, c.verdict, c.conf); got != c.want {
			t.Errorf("AIChecksScore(%d, %q, %v) = %d, want %d", c.sync, c.verdict, c.conf, got, c.want)
		}
	}
}
