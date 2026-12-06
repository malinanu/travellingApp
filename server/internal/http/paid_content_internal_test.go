package httpapi

import (
	"strings"
	"testing"
)

func TestPreviewRanges(t *testing.T) {
	for _, tc := range []struct {
		h           string
		start, end  int64
		partial, ok bool
	}{
		{"", 0, 999, false, true},
		{"bytes=0-", 0, 999, true, true},
		{"bytes=100-199", 100, 199, true, true},
		{"bytes=900-5000", 900, 999, true, true},
		{"bytes=-100", 900, 999, true, true},
		{"bytes=1000-", 0, 0, false, false},
		{"bytes=5-2", 0, 0, false, false},
	} {
		s, e, p, ok := clampRange(tc.h, 1000)
		if ok != tc.ok || (ok && (s != tc.start || e != tc.end || p != tc.partial)) {
			t.Errorf("%q: got %d-%d partial=%v ok=%v", tc.h, s, e, p, ok)
		}
	}
}

func TestParseSearchAndPreviewBody(t *testing.T) {
	terms, types := parseSearch("Sigiriya audio guide")
	if strings.Join(terms, ",") != "sigiriya" || strings.Join(types, ",") != "audio,guide" {
		t.Fatalf("terms %v types %v", terms, types)
	}
	terms, types = parseSearch("stories about the Galle Fort")
	if strings.Join(terms, ",") != "galle,fort" || strings.Join(types, ",") != "audio,blog" {
		t.Fatalf("terms %v types %v", terms, types)
	}
	if got := previewBody("one"); got != "one" {
		t.Fatalf("single paragraph: %q", got)
	}
	if got := previewBody("a\n\nb"); got != "a" {
		t.Fatalf("two paragraphs keep one: %q", got)
	}
	if got := previewBytes(1200, 1200, 60); got != 60 {
		t.Fatalf("preview bytes: %d", got)
	}
	if got := previewBytes(1200, 30, 60); got != 400 {
		t.Fatalf("short audio preview capped at a third: %d", got)
	}
}
