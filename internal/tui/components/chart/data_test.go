package chart

import "testing"

func TestFormatDurationFromHours(t *testing.T) {
	t.Parallel()

	const msPerMinute = 60 * 1000

	// every whole minute must survive the round trip through fractional hours
	for minutes := range 24 * 60 {
		ms := minutes * msPerMinute
		want := formatDurationFromMs(ms)
		if got := FormatDurationFromHours(float64(ms) / (60 * msPerMinute)); got != want {
			t.Errorf("FormatDurationFromHours(%d min) = %q, want %q", minutes, got, want)
		}
	}

	// partial minutes are truncated
	if got := FormatDurationFromHours(float64(8*msPerMinute-1) / (60 * msPerMinute)); got != "0:07" {
		t.Errorf("FormatDurationFromHours(7m59.999s) = %q, want %q", got, "0:07")
	}
}
