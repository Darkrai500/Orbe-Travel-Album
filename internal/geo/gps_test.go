package geo

import (
	"math"
	"testing"
)

func TestDMSToDecimal(t *testing.T) {
	const tolerance = 0.0001

	tests := []struct {
		name     string
		deg      float64
		min      float64
		sec      float64
		ref      string
		expected float64
	}{
		{
			name:     "Madrid latitude N",
			deg:      40,
			min:      25,
			sec:      0.48,
			ref:      "N",
			expected: 40.4168,
		},
		{
			name:     "Madrid longitude W",
			deg:      3,
			min:      41,
			sec:      54.48,
			ref:      "W",
			expected: -3.6985,
		},
		{
			name:     "Equator N",
			deg:      0,
			min:      0,
			sec:      0,
			ref:      "N",
			expected: 0,
		},
		{
			name:     "Equator E",
			deg:      0,
			min:      0,
			sec:      0,
			ref:      "E",
			expected: 0,
		},
		{
			name:     "Southern hemisphere S",
			deg:      33,
			min:      52,
			sec:      10,
			ref:      "S",
			expected: -33.8694,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := DMSToDecimal(tc.deg, tc.min, tc.sec, tc.ref)
			if math.Abs(got-tc.expected) > tolerance {
				t.Errorf("DMSToDecimal(%v, %v, %v, %q) = %v, want %v (tolerance ±%v)",
					tc.deg, tc.min, tc.sec, tc.ref, got, tc.expected, tolerance)
			}
		})
	}
}
