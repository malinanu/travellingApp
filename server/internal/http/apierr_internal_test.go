package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spotto/server/internal/store/postgres"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

func handlerThatFails(w http.ResponseWriter) {
	writeInternalErr(w, errors.New("insert booking: connection refused"), "create booking")
}

func TestWriteInternalErrLogsHandlerAndHidesDetail(t *testing.T) {
	buf := captureLog(t)
	rec := httptest.NewRecorder()
	rec.Header().Set(requestIDHeader, "host/abc-000042")
	handlerThatFails(rec)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	var body apiError
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "internal" || body.RequestID != "host/abc-000042" || strings.Contains(body.Error, "connection refused") {
		t.Fatalf("body = %+v", body)
	}
	line := buf.String()
	for _, want := range []string{"api_error status=500", "req_id=host/abc-000042", "(handlerThatFails)", `op="create booking"`, "connection refused"} {
		if !strings.Contains(line, want) {
			t.Fatalf("log %q missing %q", line, want)
		}
	}
}

func TestStoreErrNotFoundIsQuietAndOthersAreLogged(t *testing.T) {
	buf := captureLog(t)
	rec := httptest.NewRecorder()
	storeErr(rec, postgres.ErrNotFound)
	if rec.Code != http.StatusNotFound || strings.Contains(buf.String(), "api_error") {
		t.Fatalf("not found: status %d, log %q", rec.Code, buf.String())
	}
	rec = httptest.NewRecorder()
	storeErr(rec, errors.New("timeout"))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(buf.String(), "TestStoreErrNotFoundIsQuietAndOthersAreLogged") {
		t.Fatalf("status %d, log %q", rec.Code, buf.String())
	}
}

func TestReadJSONMessages(t *testing.T) {
	var v struct {
		Price int `json:"price"`
	}
	cases := map[string]string{
		``:              "empty",
		`{"price":`:     "valid JSON",
		`{"price":"x"}`: "has the wrong type (expected a number)",
	}
	for in, want := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(in))
		if readJSON(rec, req, &v) {
			t.Fatalf("%q: decoded", in)
		}
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("%q: %d %s", in, rec.Code, rec.Body.String())
		}
	}
}

func TestRequestIDHeaderAndAccessLogSkipQueryValues(t *testing.T) {
	buf := captureLog(t)
	h := requestIDResponseHeader(accessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "That spot couldn't be found.")
	})))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/media/raw/x?token=secretvalue123", nil)
	req.Header.Set("X-Request-Id", "bad id\nINJECT")
	h.ServeHTTP(rec, req)
	id := rec.Header().Get(requestIDHeader)
	if id == "" || strings.Contains(id, "INJECT") || !strings.Contains(rec.Body.String(), id) {
		t.Fatalf("id %q body %s", id, rec.Body.String())
	}
	if strings.Contains(buf.String(), "secretvalue123") || !strings.Contains(buf.String(), "query_keys=token") {
		t.Fatalf("access log %q", buf.String())
	}
}

func TestRecoverPanicsWritesGenericJSON(t *testing.T) {
	buf := captureLog(t)
	h := recoverPanics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"code":"internal"`) || !strings.Contains(buf.String(), "api_panic") {
		t.Fatalf("%d %s / %s", rec.Code, rec.Body.String(), buf.String())
	}
}
