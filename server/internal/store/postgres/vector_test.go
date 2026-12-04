package postgres

import "testing"

func TestFormatVectorLiteral(t *testing.T) {
	if got := FormatVectorLiteral(nil); got != "" {
		t.Fatalf("FormatVectorLiteral(nil) = %q, want empty", got)
	}
	if got := FormatVectorLiteral([]float64{0.5, -1.25, 0}); got != "[0.5,-1.25,0]" {
		t.Fatalf("FormatVectorLiteral = %q, want [0.5,-1.25,0]", got)
	}
}
