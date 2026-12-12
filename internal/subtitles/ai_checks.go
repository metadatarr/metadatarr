package subtitles

import "math"

// AutoWriteScore is the AI checks score at which Find subtitles (writing good matches)
// writes a file to Plex with no review (spec §8 "AI checks score", #84).
const AutoWriteScore = 85

// AIChecksScore is the mean of the sync score (0–100) and the AI check's
// confidence (0–1) as a percentage, rounded half away from zero; a "partial"
// verdict caps it at AutoWriteScore−1 and "wrong_file" gives 0.
func AIChecksScore(sync int, verdict string, confidence float64) int {
	switch verdict {
	case "wrong_file":
		return 0
	case "match", "partial":
	default:
		return 0
	}
	mean := (float64(min(100, max(0, sync))) + min(1, max(0, confidence))*100) / 2
	s := int(math.Round(mean)) // math.Round rounds half away from zero
	if verdict == "partial" {
		s = min(s, AutoWriteScore-1)
	}
	return s
}
