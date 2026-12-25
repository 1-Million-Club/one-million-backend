package progress_test

import (
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/progress"
)

func TestMonthlyShare(t *testing.T) {
	month := func(y int, m time.Month) time.Time { return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC) }
	tests := []struct {
		name   string
		basis  int64
		target time.Time
		want   int64
	}{
		{"ten full years", 0, month(2036, 12), 833_334}, // 100,000,000 / 120, rounded up
		{"what's already approved comes off first", 40_000_000, month(2031, 12), 1_000_000},
		{"the target month falls in this year", 94_000_000, month(2027, 6), 1_000_000},
		{"January counts", 0, month(2027, 1), 100_000_000},
		{"the target has passed", 0, month(2026, 12), 0},
		{"the million is reached", 100_000_000, month(2030, 1), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := progress.MonthlyShare(tt.basis, 2027, tt.target); got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}
