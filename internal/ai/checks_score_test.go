package ai

import "testing"

// #119: the AI checks score of a translation is the share of its lines the
// checks leave unflagged.
func TestJobChecksScore(t *testing.T) {
	src := []string{"Where are you going?", "I don't know what to say.", "We need to leave now.", "Close the door behind you."}
	j := Job{Input: JobInput{Texts: src}, Texts: []string{"Où vas-tu ?", "Je ne sais pas quoi dire.", "Nous devons partir maintenant.", "Close the door behind you."}}
	if s := j.ChecksScore(); s != 75 {
		t.Errorf("one line left in English: score = %d, want 75", s)
	}
	j.Texts[3] = "Ferme la porte derrière toi."
	if s := j.ChecksScore(); s != 100 {
		t.Errorf("all translated: score = %d, want 100", s)
	}
	if s := (Job{}).ChecksScore(); s != 0 {
		t.Errorf("empty job = %d", s)
	}
}
