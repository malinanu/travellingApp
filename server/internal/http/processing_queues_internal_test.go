package httpapi

import (
	"net/http/httptest"
	"testing"
)

func TestProcessingQueueLimit(t *testing.T) {
	cases := []struct {
		env, query string
		want       int
	}{
		{"", "", processingQueueDefaultLimit},
		{"40", "", 40},
		{"40", "?limit=7", 7},
		{"", "?limit=0", processingQueueDefaultLimit},
		{"", "?limit=abc", processingQueueDefaultLimit},
		{"", "?limit=100000", processingQueueMaxLimit},
		{"-3", "", processingQueueDefaultLimit},
	}
	for _, c := range cases {
		t.Setenv("PROCESSING_QUEUE_LIMIT", c.env)
		r := httptest.NewRequest("GET", "/admin/system/processing"+c.query, nil)
		if got := processingQueueLimit(r); got != c.want {
			t.Errorf("env=%q query=%q: got %d, want %d", c.env, c.query, got, c.want)
		}
	}
}

func TestValidTranscriptFilter(t *testing.T) {
	for _, s := range []string{"", "queued", "working", "done", "failed", "none"} {
		if !validTranscriptFilter(s) {
			t.Errorf("%q rejected", s)
		}
	}
	if validTranscriptFilter("FAILED") || validTranscriptFilter("x") {
		t.Error("unknown status accepted")
	}
}
