package subtitles

import "testing"

func TestSkipAudio(t *testing.T) {
	tests := []struct {
		name  string
		row   OverviewRow
		state string
	}{
		{"missing, audio in the language", OverviewRow{Lang: "fr", Audio: []string{"en", "fr"}, State: StateMissingAudio}, StateSkippedAudio},
		{"out of sync, audio in the language", OverviewRow{Lang: "fr", Audio: []string{"fr"}, State: StateDesync}, StateSkippedAudio},
		{"missing, audio in another language", OverviewRow{Lang: "fr", Audio: []string{"en"}, State: StateMissing}, StateMissing},
		{"no audio known", OverviewRow{Lang: "fr", State: StateMissing}, StateMissing},
		{"already in sync keeps its state", OverviewRow{Lang: "fr", Audio: []string{"fr"}, State: StateSynced}, StateSynced},
		{"validated keeps its state", OverviewRow{Lang: "fr", Audio: []string{"fr"}, State: StateValidated}, StateValidated},
		{"forced only keeps its state", OverviewRow{Lang: "fr", Audio: []string{"fr"}, State: StateForcedOnly}, StateForcedOnly},
		{"no subtitle and no reference", OverviewRow{Lang: "fr", Audio: []string{"fr"}, State: StateMissingNoRef}, StateSkippedAudio},
		{"a draft waits", OverviewRow{Lang: "fr", Audio: []string{"fr"}, State: StateReady}, StateReady},
		{"a job runs", OverviewRow{Lang: "fr", Audio: []string{"fr"}, State: StateInProgress}, StateInProgress},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.row.SkipAudio()
			if tt.row.State != tt.state {
				t.Errorf("state = %q, want %q", tt.row.State, tt.state)
			}
		})
	}
}
