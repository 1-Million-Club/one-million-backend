package leaderboard

import "testing"

func TestBadge(t *testing.T) {
	for _, c := range []struct {
		rank, pace int
		want       string
	}{{1, 12000, "winged"}, {7, 1, "winged"}, {8, 1, "grey"}, {40, 1, "grey"}, {1, 0, ""}, {8, 0, ""}} {
		if got := badge(c.rank, c.pace); got != c.want {
			t.Errorf("rank %d at %d bp: %q, want %q", c.rank, c.pace, got, c.want)
		}
	}
}
