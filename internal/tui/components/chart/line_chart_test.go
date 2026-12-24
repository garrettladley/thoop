package chart

import "testing"

func TestNewLineChart_Scale(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		values  []float64
		wantMin float64
		wantMax float64
	}{
		{"non-zero values", []float64{52, 48, 60}, 48, 60},
		{"leading zero", []float64{0, 50, 60}, 0, 60},
		{"zero in the middle", []float64{50, 0, 55, 60}, 0, 60},
		{"single value", []float64{50}, 0, 50},
		{"flat values", []float64{50, 50}, 0, 50},
		{"all zero", []float64{0, 0}, 0, 100},
		{"no data", nil, 0, 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			data := make([]DataPoint, len(tt.values))
			for i, v := range tt.values {
				data[i].Value = v
			}
			lc := NewLineChart(data)
			if lc.minValue != tt.wantMin || lc.maxValue != tt.wantMax {
				t.Errorf("scale = [%v, %v], want [%v, %v]", lc.minValue, lc.maxValue, tt.wantMin, tt.wantMax)
			}
		})
	}
}
