package httpapi

// Error responses and request logging.
//
// Every error the API returns has the same JSON shape:
//
//	{"error": "Plain sentence the app can show.", "code": "not_found", "requestId": "abc/xyz-000042"}
//
//   - error: written for the person using the app or panel. It never holds a
//     stack trace, SQL, an upstream provider's raw message or anything that
//     says which secret or credential failed.
//   - code: a stable, machine-readable word (see errorCodeForStatus) so the
//     app and panels can branch without matching on text.
//   - requestId: the same id that is on the response's X-Request-Id header
//     and on every log line for the request, so a support screenshot or a
//     bug report leads straight to the server log.
//
// Server-side failures (5xx) are logged with the request id, the handler's
// file:line and the real error, so the developer sees what happened and the
// user sees only a calm, generic sentence.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/spotto/server/internal/observability"
	"github.com/spotto/server/internal/store/postgres"
)

// requestIDHeader is sent on every response (and exposed to browsers via
// CORS) so clients can show or report it.
const requestIDHeader = "X-Request-Id"

// msgInternal is the one sentence a user sees for any unexpected failure.
const msgInternal = "Something went wrong on our side. Please try again in a moment."

// errorCodeForStatus gives the default machine-readable code for a status.
func errorCodeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusPaymentRequired:
		return "payment_required"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusConflict:
		return "conflict"
	case http.StatusGone:
		return "gone"
	case http.StatusRequestEntityTooLarge:
		return "too_large"
	case http.StatusUnsupportedMediaType:
		return "unsupported_media_type"
	case http.StatusUnprocessableEntity:
		return "validation_failed"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusNotImplemented:
		return "not_available"
	case http.StatusBadGateway:
		return "upstream_failed"
	case http.StatusServiceUnavailable:
		return "unavailable"
	case http.StatusGatewayTimeout:
		return "upstream_timeout"
	}
	switch {
	case status >= 500:
		return "internal"
	case status >= 400:
		return "bad_request"
	}
	return "error"
}

// apiError is the JSON body of every error response.
type apiError struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	RequestID string `json:"requestId,omitempty"`
}

// writeErr writes an error response with the default code for its status.
// msg is shown to the user, so keep it plain and free of internals. A 5xx
// written this way is also logged (with the caller's file:line), because a
// server error nobody can find in the logs can't be fixed.
func writeErr(w http.ResponseWriter, status int, msg string) {
	if status >= 500 {
		logAPIError(w, 2, status, "", nil, msg)
	}
	writeErrBody(w, status, errorCodeForStatus(status), msg)
}

// writeErrCode is writeErr with an explicit code, for errors a client
// branches on (e.g. "email_not_verified", "plan_limit_reached").
func writeErrCode(w http.ResponseWriter, status int, code, msg string) {
	if status >= 500 {
		logAPIError(w, 2, status, code, nil, msg)
	}
	writeErrBody(w, status, code, msg)
}

// writeInternalErr logs err with context and returns the generic 500. op
// says what was being done ("load vendor bookings"), which turns a bare
// "connection refused" into a log line a developer can act on.
func writeInternalErr(w http.ResponseWriter, err error, op string) {
	logAPIError(w, 2, http.StatusInternalServerError, op, err, "")
	writeErrBody(w, http.StatusInternalServerError, "internal", msgInternal)
}

// writeUpstreamErr is for a failure in an outside service (payment gateway,
// Gemini, Google, SMS, mail). The user gets userMsg (or a generic one); the
// log gets the provider's real error.
func writeUpstreamErr(w http.ResponseWriter, status int, err error, op, userMsg string) {
	if status < 500 {
		status = http.StatusBadGateway
	}
	logAPIError(w, 2, status, op, err, "")
	if strings.TrimSpace(userMsg) == "" {
		userMsg = "A service we rely on isn't responding right now. Please try again in a moment."
	}
	writeErrBody(w, status, errorCodeForStatus(status), userMsg)
}

func writeErrBody(w http.ResponseWriter, status int, code, msg string) {
	if strings.TrimSpace(msg) == "" {
		if status >= 500 {
			msg = msgInternal
		} else {
			msg = http.StatusText(status)
		}
	}
	writeJSON(w, status, apiError{Error: msg, Code: code, RequestID: w.Header().Get(requestIDHeader)})
}

// storeErr maps ErrNotFound to 404 and anything else to a logged 500.
func storeErr(w http.ResponseWriter, err error) {
	if errors.Is(err, postgres.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "The requested item could not be found.")
		return
	}
	logAPIError(w, 2, http.StatusInternalServerError, "store", err, "")
	writeErrBody(w, http.StatusInternalServerError, "internal", msgInternal)
}

// logAPIError writes one line per server-side error:
//
//	api_error status=500 req_id=host/abc-000042 at=bookings.go:118 (handleCreateBooking) op="store" err="insert booking: duplicate key ..."
//
// skip is the number of frames above logAPIError to report as "at".
func logAPIError(w http.ResponseWriter, skip, status int, op string, err error, msg string) {
	var b strings.Builder
	fmt.Fprintf(&b, "api_error status=%d req_id=%s at=%s", status, orDash(w.Header().Get(requestIDHeader)), callerAt(skip))
	if op != "" {
		fmt.Fprintf(&b, " op=%q", op)
	}
	if err != nil {
		fmt.Fprintf(&b, " err=%q", err.Error())
	}
	if msg != "" {
		fmt.Fprintf(&b, " msg=%q", msg)
	}
	log.Print(b.String())
}

// callerAt returns "file.go:123 (funcName)" for the frame skip levels up.
func callerAt(skip int) string {
	pc, file, line, ok := runtime.Caller(skip + 1)
	if !ok {
		return "unknown"
	}
	fn := ""
	if f := runtime.FuncForPC(pc); f != nil {
		fn = f.Name()
		if i := strings.LastIndex(fn, "."); i >= 0 {
			fn = fn[i+1:]
		}
	}
	return fmt.Sprintf("%s:%d (%s)", filepath.Base(file), line, fn)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// readJSON decodes the request body into v. On failure it answers 400 or
// 413 with a message that says what is wrong with the body (bad JSON, a
// field of the wrong type) without echoing the body back.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(r.Body).Decode(v)
	if err == nil {
		return true
	}
	var maxBytesErr *http.MaxBytesError
	var typeErr *json.UnmarshalTypeError
	var syntaxErr *json.SyntaxError
	switch {
	case errors.As(err, &maxBytesErr):
		writeErrCode(w, http.StatusRequestEntityTooLarge, "too_large", "That request is too large. Please send less data at once.")
	case errors.Is(err, io.EOF):
		writeErrCode(w, http.StatusBadRequest, "invalid_body", "The request body is empty.")
	case errors.As(err, &typeErr) && typeErr.Field != "":
		writeErrCode(w, http.StatusBadRequest, "invalid_body",
			fmt.Sprintf("The field %q has the wrong type (expected %s).", typeErr.Field, jsonKind(typeErr.Type.Kind().String())))
	case errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF):
		writeErrCode(w, http.StatusBadRequest, "invalid_body", "The request body isn't valid JSON.")
	default:
		writeErrCode(w, http.StatusBadRequest, "invalid_body", "The request body couldn't be read.")
	}
	return false
}

func jsonKind(k string) string {
	switch k {
	case "string":
		return "text"
	case "bool":
		return "true or false"
	case "slice", "array":
		return "a list"
	case "map", "struct":
		return "an object"
	}
	if strings.HasPrefix(k, "int") || strings.HasPrefix(k, "uint") || strings.HasPrefix(k, "float") {
		return "a number"
	}
	return k
}

// ---------------------------------------------------------------------------
// middleware
// ---------------------------------------------------------------------------

// requestIDResponseHeader copies chi's request id onto the response so
// writeErr can put it in the body and clients can read it. It runs right
// after middleware.RequestID. A client-sent X-Request-Id that isn't a short
// plain token is replaced, so nobody can inject text into our logs with it.
func requestIDResponseHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := middleware.GetReqID(r.Context())
		if !cleanRequestID(id) {
			id = fmt.Sprintf("%s-%06d", reqIDPrefix, middleware.NextRequestID())
			r = r.WithContext(context.WithValue(r.Context(), middleware.RequestIDKey, id))
		}
		w.Header().Set(requestIDHeader, id)
		next.ServeHTTP(w, r)
	})
}

// reqIDPrefix is used for the rare id we replace; chi's own ids look like
// "hostname/random-000001".
const reqIDPrefix = "req"

func cleanRequestID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-' || c == '_' || c == '.' || c == '/' || c == ':':
		default:
			return false
		}
	}
	return true
}

// accessLog writes one line per request:
//
//	http method=GET path=/api/v1/places status=200 bytes=5120 duration_ms=12 ip=1.2.3.4 req_id=host/abc-000042
//
// Unlike chi's middleware.Logger it never writes query strings (they carry
// sign-in, unsubscribe and media tokens, OTP codes and search text), and it
// skips successful health and metrics probes, which would otherwise drown
// out everything else.
func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		if status < 400 {
			switch r.URL.Path {
			case "/health", "/healthz", "/readyz", "/metrics":
				return
			}
		}
		query := ""
		if r.URL.RawQuery != "" {
			query = " query_keys=" + queryKeys(r.URL.Query())
		}
		log.Printf("http method=%s path=%s%s status=%d bytes=%d duration_ms=%d ip=%s req_id=%s",
			r.Method, r.URL.Path, query, status, ww.BytesWritten(), time.Since(start).Milliseconds(),
			orDash(r.RemoteAddr), orDash(middleware.GetReqID(r.Context())))
	})
}

// queryKeys lists the query parameter names (never values), e.g. "lat,lng,page".
func queryKeys(q map[string][]string) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		if len(k) > 40 {
			k = k[:40]
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return "-"
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

// recoverPanics turns a handler panic into a logged, generic 500 with the
// request id, instead of chi's Recoverer, which answers with an empty body
// and prints the stack without the request id. Sentry (inside this
// middleware, with Repanic on) has already captured the panic by the time
// it reaches here.
func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler {
				// The client went away mid-response; net/http expects this
				// panic to propagate so it can close the connection quietly.
				panic(rec)
			}
			log.Printf("api_panic req_id=%s method=%s path=%s panic=%q\n%s",
				orDash(middleware.GetReqID(r.Context())), r.Method, r.URL.Path,
				observability.Redact(fmt.Sprint(rec)), debug.Stack())
			if r.Header.Get("Connection") != "Upgrade" {
				writeErrBody(w, http.StatusInternalServerError, "internal", msgInternal)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
