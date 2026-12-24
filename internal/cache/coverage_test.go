package cache

import (
	"testing"
	"time"

	"github.com/garrettladley/thoop/internal/repository"
)

func TestCovers(t *testing.T) {
	t.Parallel()

	now := time.Date(2024, 2, 1, 12, 0, 0, 0, time.UTC)
	daysAgo := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	fetched := func(start, end time.Time, ago time.Duration) repository.FetchedRange {
		return repository.FetchedRange{Start: start, End: end, FetchedAt: now.Add(-ago)}
	}

	tests := []struct {
		name       string
		ranges     []repository.FetchedRange
		start, end time.Time
		want       bool
	}{
		{name: "nothing fetched", start: daysAgo(10), end: daysAgo(5)},
		{name: "exact", ranges: []repository.FetchedRange{fetched(daysAgo(10), daysAgo(5), time.Hour)}, start: daysAgo(10), end: daysAgo(5), want: true},
		{name: "starts too late", ranges: []repository.FetchedRange{fetched(daysAgo(9), daysAgo(5), time.Hour)}, start: daysAgo(10), end: daysAgo(5)},
		{name: "ends too early", ranges: []repository.FetchedRange{fetched(daysAgo(10), daysAgo(6), time.Hour)}, start: daysAgo(10), end: daysAgo(5)},
		{
			name:   "adjoining",
			ranges: []repository.FetchedRange{fetched(daysAgo(10), daysAgo(7), time.Hour), fetched(daysAgo(7), daysAgo(5), time.Hour)},
			start:  daysAgo(10), end: daysAgo(5), want: true,
		},
		{
			name:   "gap",
			ranges: []repository.FetchedRange{fetched(daysAgo(10), daysAgo(8), time.Hour), fetched(daysAgo(7), daysAgo(5), time.Hour)},
			start:  daysAgo(10), end: daysAgo(5),
		},
		{name: "too old", ranges: []repository.FetchedRange{fetched(daysAgo(10), daysAgo(5), 25*time.Hour)}, start: daysAgo(10), end: daysAgo(5)},
		{name: "recent dates just fetched", ranges: []repository.FetchedRange{fetched(daysAgo(10), daysAgo(-1), 10*time.Minute)}, start: daysAgo(10), end: daysAgo(-1), want: true},
		{name: "recent dates fetched a while ago", ranges: []repository.FetchedRange{fetched(daysAgo(10), daysAgo(-1), time.Hour)}, start: daysAgo(10), end: daysAgo(-1)},
		{
			name:   "only recent dates fetched again",
			ranges: []repository.FetchedRange{fetched(daysAgo(10), daysAgo(-1), 10*time.Hour), fetched(daysAgo(3), daysAgo(-1), time.Minute)},
			start:  daysAgo(10), end: daysAgo(-1), want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := covers(tt.ranges, tt.start, tt.end, now); got != tt.want {
				t.Errorf("covers() = %t, want %t", got, tt.want)
			}
		})
	}
}
