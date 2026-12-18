package api

import "testing"

// Full runs get extra rounds; focused runs about findings do only their task.
func TestLaunchRounds(t *testing.T) {
	for purpose, want := range map[string]int{"": fullRunRounds, "retest": 0, "ask": 0, "disprove": 0} {
		if got := launchRounds(&LaunchRequest{Purpose: purpose}); got != want {
			t.Errorf("launchRounds(purpose %q) = %d, want %d", purpose, got, want)
		}
	}
}
