package geo

// RationalToFloat converts a rational number (numerator/denominator) to float64.
// Returns 0 if denom is 0.
func RationalToFloat(num, denom uint32) float64 {
	if denom == 0 {
		return 0
	}
	return float64(num) / float64(denom)
}

// DMSToDecimal converts GPS degrees/minutes/seconds and a hemisphere reference
// to decimal degrees. ref should be one of "N", "S", "E", "W".
// S and W produce negative values.
func DMSToDecimal(deg, min, sec float64, ref string) float64 {
	decimal := deg + min/60 + sec/3600
	if ref == "S" || ref == "W" {
		decimal = -decimal
	}
	return decimal
}
