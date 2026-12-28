package timetracking

import (
	"math"
	"testing"
)

// An infinity is no amount: pgtype scans one without error, so the conversion
// refuses it itself.
func TestNumericFromFloatPtr_RefusesAnInfinity(t *testing.T) {
	t.Parallel()
	for _, v := range []float64{math.Inf(1), math.Inf(-1)} {
		if _, err := numericFromFloatPtr(&v); err == nil {
			t.Errorf("numericFromFloatPtr(%v) returned no error", v)
		}
	}
	v := 1.5
	if n, err := numericFromFloatPtr(&v); err != nil || !n.Valid {
		t.Errorf("numericFromFloatPtr(1.5) = %+v, %v; want a valid number", n, err)
	}
}
