package subtitles

import (
	"slices"
	"testing"
)

func TestReleaseSimilarity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		a, b string
		want float64
	}{
		{"The.Matrix.1999.1080p.BluRay.x264-GROUP.mkv", "the matrix 1999 1080p bluray x264 group.srt", 1},
		{"The.Matrix.1999.1080p", "The.Matrix.1999.720p", 0.6},
		{"", "The.Matrix", 0},
		{"Alien", "Matrix", 0},
	} {
		if got := ReleaseSimilarity(tc.a, tc.b); got != tc.want {
			t.Errorf("ReleaseSimilarity(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestRank(t *testing.T) {
	t.Parallel()
	const movie = "The.Matrix.1999.1080p.BluRay.x264-GROUP.mkv"
	for _, tc := range []struct {
		name  string
		cands []Candidate
		fps   float64
		want  []string
	}{
		{"hash match first", []Candidate{
			{ID: "popular", Release: "The.Matrix.1999.1080p.BluRay.x264-GROUP", Downloads: 9000},
			{ID: "hash", Release: "Matrix", HashMatch: true},
		}, 0, []string{"hash", "popular"}},
		{"then release name", []Candidate{
			{ID: "dvd", Release: "The.Matrix.DVDRip", Downloads: 9000},
			{ID: "same", Release: "The.Matrix.1999.1080p.BluRay.x264-GROUP"},
		}, 0, []string{"same", "dvd"}},
		{"then frame rate", []Candidate{
			{ID: "pal", Release: "The.Matrix.1999.1080p.BluRay.x264-GROUP", FPS: 25, Downloads: 900},
			{ID: "unknown", Release: "The.Matrix.1999.1080p.BluRay.x264-GROUP", Downloads: 800},
			{ID: "film", Release: "The.Matrix.1999.1080p.BluRay.x264-GROUP", FPS: 23.976, Downloads: 10},
		}, 23.976, []string{"film", "unknown", "pal"}},
		{"then downloads", []Candidate{
			{ID: "few", Release: "x", Downloads: 3},
			{ID: "many", Release: "y", Downloads: 30},
		}, 0, []string{"many", "few"}},
	} {
		Rank(tc.cands, movie, tc.fps)
		var got []string
		for _, c := range tc.cands {
			got = append(got, c.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: order = %v, want %v", tc.name, got, tc.want)
		}
	}
}
