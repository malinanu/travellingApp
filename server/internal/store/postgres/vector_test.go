package postgres

import (
	"math"
	"testing"
)

func TestFormatVectorLiteral(t *testing.T) {
	if got := FormatVectorLiteral(nil); got != "" {
		t.Fatalf("FormatVectorLiteral(nil) = %q, want empty", got)
	}
	if got := FormatVectorLiteral([]float64{0.5, -1.25, 0}); got != "[0.5,-1.25,0]" {
		t.Fatalf("FormatVectorLiteral = %q, want [0.5,-1.25,0]", got)
	}
	if got := FormatVectorLiteral([]float64{0.5, math.NaN()}); got != "" {
		t.Fatalf("FormatVectorLiteral(NaN) = %q, want empty", got)
	}
	if got := FormatVectorLiteral([]float64{math.Inf(1)}); got != "" {
		t.Fatalf("FormatVectorLiteral(+Inf) = %q, want empty", got)
	}
}
