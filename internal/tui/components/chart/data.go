package chart

import (
	"fmt"
	"math"
)

// DataPoint represents a single data point with a label and value.
type DataPoint struct {
	Label string
	Value float64
}

// StackedDataPoint represents a data point with multiple stacked values.
type StackedDataPoint struct {
	Label  string
	Values []float64 // values for each segment
}

// ValueFormatter formats a float64 value for display.
type ValueFormatter func(value float64) string

// FormatPercentage formats a value as a percentage with proper rounding.
func FormatPercentage(v float64) string {
	return fmt.Sprintf("%.0f%%", math.Round(v))
}

// FormatInt formats a value as an integer with proper rounding.
func FormatInt(v float64) string {
	return fmt.Sprintf("%.0f", math.Round(v))
}

// FormatIntWithCommas formats a value as an integer with comma separators.
func FormatIntWithCommas(v float64) string {
	n := int64(v)
	if n < 0 {
		return "-" + formatWithCommas(-n)
	}
	return formatWithCommas(n)
}

func formatWithCommas(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	return formatWithCommas(n/1000) + fmt.Sprintf(",%03d", n%1000)
}

// FormatDurationFromHours formats hours as "H:MM".
func FormatDurationFromHours(hours float64) string {
	// recover whole milliseconds first: truncating the fractional hours directly
	// drops a minute for values like 7.1h, where 0.1*60 is just below 6
	return formatDurationFromMs(int(math.Round(hours * 60 * 60 * 1000)))
}

// FormatFloat1 formats a value with one decimal place.
func FormatFloat1(v float64) string {
	return fmt.Sprintf("%.1f", v)
}
