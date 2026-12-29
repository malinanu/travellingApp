package httpapi

// PDF documents (E11): booking receipts (T4), paid-content receipts (T8),
// plan invoices (V12), refund notes (T7) and payout remittance statements
// (V15).
//
// A document is issued when the money moves (documents_content.go builds
// what it prints): the store gives it the next number of its type and
// freezes its content. The PDF itself is rendered on first download, in
// pure Go (internal/pdfdoc), and stored once in object storage; later
// downloads read the stored file. Emails link to it with a signed link
// (/documents/{id}?exp=&sig=) instead of attaching it, and the app and the
// vendor portal list their documents with fresh links:
//
//	GET /me/documents                  a user's receipts and refund notes
//	GET /me/bookings/{id}/receipt      a paid booking's receipt (issued on demand)
//	GET /me/purchases/{id}/receipt     a paid purchase's receipt (issued on demand)
//	GET /vendor/documents              plan invoices and payout statements (owner)
//
// Settings (env, read once): DOCUMENT_SELLER_NAME, DOCUMENT_SELLER_ADDRESS
// (lines separated by ";"), DOCUMENT_SELLER_REG_NO, DOCUMENT_VAT_NUMBER,
// DOCUMENT_VAT_RATE_BPS (VAT lines on plan invoices only when both VAT
// settings are set), DOCUMENT_NUMBER_PREFIX and DOCUMENT_LINK_TTL_DAYS.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/pdfdoc"
	"github.com/spotto/server/internal/store/postgres"
)

// documentSettings is who issues the documents and how they're numbered
// and linked.
type documentSettings struct {
	SellerName    string
	SellerAddress []string
	SellerRegNo   string
	VATNumber     string
	VATRateBps    int // applied only with VATNumber
	NumberPrefix  string
	LinkTTL       time.Duration
}

// vatOn reports whether plan invoices carry VAT lines.
func (d documentSettings) vatOn() bool { return d.VATNumber != "" && d.VATRateBps > 0 }

const (
	defaultDocumentLinkDays = 90
	maxDocumentBytes        = 5 << 20 // a stored PDF bigger than this is not ours
)

func documentSettingsFromEnv(getenv func(string) string) documentSettings {
	d := documentSettings{
		SellerName:   strings.TrimSpace(getenv("DOCUMENT_SELLER_NAME")),
		SellerRegNo:  strings.TrimSpace(getenv("DOCUMENT_SELLER_REG_NO")),
		VATNumber:    strings.TrimSpace(getenv("DOCUMENT_VAT_NUMBER")),
		NumberPrefix: strings.TrimSpace(getenv("DOCUMENT_NUMBER_PREFIX")),
		LinkTTL:      defaultDocumentLinkDays * 24 * time.Hour,
	}
	if d.SellerName == "" {
		d.SellerName = brand.Name
	}
	for _, l := range strings.Split(getenv("DOCUMENT_SELLER_ADDRESS"), ";") {
		if l = strings.TrimSpace(l); l != "" {
			d.SellerAddress = append(d.SellerAddress, l)
		}
	}
	if raw := strings.TrimSpace(getenv("DOCUMENT_VAT_RATE_BPS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 && n <= 5000 {
			d.VATRateBps = n
		} else {
			log.Printf("documents: ignoring DOCUMENT_VAT_RATE_BPS=%q (want 0-5000)", raw)
		}
	}
	if raw := strings.TrimSpace(getenv("DOCUMENT_LINK_TTL_DAYS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 3650 {
			d.LinkTTL = time.Duration(n) * 24 * time.Hour
		} else {
			log.Printf("documents: ignoring DOCUMENT_LINK_TTL_DAYS=%q (want 1-3650)", raw)
		}
	}
	if len(d.NumberPrefix) > 12 || strings.ContainsAny(d.NumberPrefix, " /\\\"'<>") {
		log.Printf("documents: ignoring DOCUMENT_NUMBER_PREFIX=%q (want up to 12 characters, no spaces or slashes)", d.NumberPrefix)
		d.NumberPrefix = ""
	}
	return d
}

var envDocumentSettings = sync.OnceValue(func() documentSettings { return documentSettingsFromEnv(os.Getenv) })

// documents returns the document settings: the test override, or env.
func (s *Server) documents() documentSettings {
	if s.documentSettingsOverride != nil {
		return *s.documentSettingsOverride
	}
	return envDocumentSettings()
}

// documentCodes are the number prefixes per type ("INV-000042").
var documentCodes = map[string]string{
	postgres.DocBookingReceipt:      "BR",
	postgres.DocPurchaseReceipt:     "PR",
	postgres.DocSubscriptionInvoice: "INV",
	postgres.DocRefundNote:          "RN",
	postgres.DocPayoutStatement:     "PS",
}

// documentNumberer turns a type's sequence number into its printed number.
func (d documentSettings) documentNumberer(docType string) func(int64) string {
	code := documentCodes[docType]
	return func(seq int64) string {
		return d.NumberPrefix + code + "-" + fmt.Sprintf("%06d", seq)
	}
}

// errNoDocument means the record has no document to issue (a free or
// unpaid booking, a refund still in flight).
var errNoDocument = errors.New("documents: nothing to issue")

// issueDocument freezes st as the content of the document for
// (docType, sourceID), or returns the one already issued.
func (s *Server) issueDocument(ctx context.Context, docType, sourceID, userID, vendorID, title string, amount int64, currency string, st pdfdoc.Statement) (postgres.Document, error) {
	content, err := json.Marshal(st)
	if err != nil {
		return postgres.Document{}, err
	}
	d, _, err := s.Store.IssueDocument(ctx, postgres.NewDocument{
		Type: docType, SourceID: sourceID, UserID: userID, VendorID: vendorID, Title: title,
		AmountMinor: amount, Currency: currency, Content: content, Number: s.documents().documentNumberer(docType),
	})
	return d, err
}

// renderDocument renders a document's frozen content as a PDF.
func renderDocument(d postgres.Document) ([]byte, error) {
	var st pdfdoc.Statement
	if err := json.Unmarshal(d.Content, &st); err != nil {
		return nil, fmt.Errorf("document %s: content: %w", d.ID, err)
	}
	st.Number = d.Number
	st.Date = inSriLanka(d.IssuedAt).Format("2 Jan 2006")
	return pdfdoc.Render(st)
}

// documentObjectKey is where a document's PDF lives in object storage.
func documentObjectKey(d postgres.Document) string {
	return "documents/" + d.Type + "/" + d.ID + ".pdf"
}

// documentPDF returns a document's PDF: the stored file when there is one,
// else a fresh render, which is then stored (once) for next time.
func (s *Server) documentPDF(ctx context.Context, d postgres.Document) ([]byte, error) {
	if d.ObjectKey != "" && s.Media != nil {
		body, _, err := s.Media.Get(ctx, d.ObjectKey)
		if err == nil {
			b, rerr := io.ReadAll(io.LimitReader(body, maxDocumentBytes+1))
			body.Close()
			if rerr == nil && len(b) > 0 && len(b) <= maxDocumentBytes {
				return b, nil
			}
			err = rerr
		}
		log.Printf("documents: read stored %s: %v; rendering again", d.ID, err)
	}
	b, err := renderDocument(d)
	if err != nil {
		return nil, err
	}
	if d.ObjectKey == "" && s.Media != nil {
		key := documentObjectKey(d)
		if err := s.Media.Put(ctx, key, "application/pdf", bytes.NewReader(b)); err != nil {
			log.Printf("documents: store %s: %v", d.ID, err)
		} else if err := s.Store.MarkDocumentStored(ctx, d.ID, key, len(b)); err != nil {
			log.Printf("documents: mark %s stored: %v", d.ID, err)
		}
	}
	return b, nil
}

// ---- signed links ----

func (s *Server) documentLinkKey() []byte { return s.Tokens.DeriveKey("document-link") }

func documentSig(key []byte, id string, exp int64) string {
	m := hmac.New(sha256.New, key)
	fmt.Fprintf(m, "doc|1|%s|%d", id, exp)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

// documentURL is a signed download link for d under base (this API's
// public URL), valid for the configured link lifetime from now; "" when
// links can't be signed.
func (s *Server) documentURL(base string, d postgres.Document, now time.Time) string {
	key := s.documentLinkKey()
	if len(key) == 0 || d.ID == "" {
		return ""
	}
	exp := now.Add(s.documents().LinkTTL).Unix()
	return strings.TrimRight(base, "/") + "/documents/" + url.PathEscape(d.ID) +
		"?exp=" + strconv.FormatInt(exp, 10) + "&sig=" + documentSig(key, d.ID, exp)
}

// verifyDocumentLink checks a link's signature and expiry. expired is
// true for a genuine link that has run out.
func (s *Server) verifyDocumentLink(id, expRaw, sig string, now time.Time) (ok, expired bool) {
	key := s.documentLinkKey()
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if len(key) == 0 || err != nil || id == "" || len(sig) > 64 {
		return false, false
	}
	if !hmac.Equal([]byte(sig), []byte(documentSig(key, id, exp))) {
		return false, false
	}
	if now.Unix() > exp {
		return false, true
	}
	return true, false
}

// documentEmailLink issues a document for an email and returns the link
// to put in it. It returns an empty link (the email goes without one)
// when there's nothing to issue, no public URL to link to, or the issue
// fails.
func (s *Server) documentEmailLink(label string, issue func() (postgres.Document, error)) mail.Button {
	d, err := issue()
	if err != nil {
		if !errors.Is(err, errNoDocument) {
			log.Printf("documents: issue for email (%s): %v (email goes without the link)", label, err)
		}
		return mail.Button{}
	}
	if s.PublicAPIURL == "" {
		return mail.Button{} // nowhere to link to; the app still lists it
	}
	link := s.documentURL(s.PublicAPIURL, d, time.Now())
	if link == "" {
		return mail.Button{}
	}
	return mail.Button{Label: label, URL: link}
}

// ---- routes ----

func (s *Server) registerDocumentRoutes(r chi.Router) {
	r.Get("/documents/{id}", s.handleDocumentDownload)
	r.Group(func(r chi.Router) {
		r.Use(s.Authenticated)
		r.Get("/me/documents", s.handleMyDocuments)
		r.Get("/me/purchases/{id}/receipt", s.handleMyPurchaseReceipt)
	})
	r.Group(func(r chi.Router) {
		r.Use(s.Authenticated, auth.RequireRole(domain.RoleTraveller))
		r.Get("/me/bookings/{id}/receipt", s.handleMyBookingReceipt)
	})
	r.Group(func(r chi.Router) {
		r.Use(s.Authenticated, auth.RequireRole(domain.RoleVendor), auth.RequireVendorOwner)
		r.Get("/vendor/documents", s.handleVendorDocuments)
	})
}

// documentView is a document as the app and the portal list it.
type documentView struct {
	postgres.Document
	URL string `json:"url"`
}

func (s *Server) documentViews(r *http.Request, docs []postgres.Document) []documentView {
	base, now := s.publicBaseURL(r), time.Now()
	out := make([]documentView, 0, len(docs))
	for _, d := range docs {
		out = append(out, documentView{Document: d, URL: s.documentURL(base, d, now)})
	}
	return out
}

// handleDocumentDownload serves a document's PDF to anyone holding a valid
// signed link (the link in an email, or one the app just fetched).
func (s *Server) handleDocumentDownload(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	q := r.URL.Query()
	ok, expired := s.verifyDocumentLink(id, q.Get("exp"), q.Get("sig"), time.Now())
	if expired {
		writeErr(w, http.StatusGone, "This link has expired. You can download the document again from the "+brand.Name+" app or the vendor portal.")
		return
	}
	if !ok {
		writeErr(w, http.StatusForbidden, "This download link isn't valid. Please open the document again from the "+brand.Name+" app or the vendor portal.")
		return
	}
	d, err := s.Store.DocumentByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "We couldn't find that document.")
		} else {
			storeErr(w, fmt.Errorf("document download id=%s: %w", id, err))
		}
		return
	}
	b, err := s.documentPDF(r.Context(), d)
	if err != nil {
		const msg = "The document couldn't be prepared. Please try again."
		logAPIError(w, 1, http.StatusInternalServerError, "document download", fmt.Errorf("render %s: %w", d.ID, err), msg)
		writeErrBody(w, http.StatusInternalServerError, errorCodeForStatus(http.StatusInternalServerError), msg)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="`+d.Number+`.pdf"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (s *Server) handleMyDocuments(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	docs, err := s.Store.Documents(r.Context(), postgres.DocumentFilter{UserID: c.Subject, Type: documentTypeParam(r)})
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": s.documentViews(r, docs)})
}

func (s *Server) handleVendorDocuments(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	docs, err := s.Store.Documents(r.Context(), postgres.DocumentFilter{VendorID: v.ID, Type: documentTypeParam(r)})
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": s.documentViews(r, docs)})
}

// documentTypeParam is a valid ?type= filter, or "".
func documentTypeParam(r *http.Request) string {
	t := r.URL.Query().Get("type")
	if _, ok := documentCodes[t]; ok {
		return t
	}
	return ""
}

func (s *Server) handleMyBookingReceipt(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownBooking(w, r)
	if !ok {
		return
	}
	s.writeIssued(w, r, "This booking has no receipt: nothing was paid for it.", func() (postgres.Document, error) {
		return s.issueBookingReceipt(r.Context(), b)
	})
}

func (s *Server) handleMyPurchaseReceipt(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	p, err := s.Store.PurchaseByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, fmt.Errorf("purchase receipt: load purchase id=%s: %w", chi.URLParam(r, "id"), err), "purchase receipt")
		return
	}
	if err != nil || p.UserID != c.Subject {
		writeErr(w, http.StatusNotFound, "We couldn't find that purchase.")
		return
	}
	s.writeIssued(w, r, "This purchase has no receipt yet: it hasn't been paid.", func() (postgres.Document, error) {
		return s.issuePurchaseReceipt(r.Context(), p)
	})
}

// writeIssued issues (or finds) a document and answers with it and a
// fresh download link.
func (s *Server) writeIssued(w http.ResponseWriter, r *http.Request, none string, issue func() (postgres.Document, error)) {
	d, err := issue()
	if errors.Is(err, errNoDocument) {
		writeErr(w, http.StatusNotFound, none)
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.documentViews(r, []postgres.Document{d})[0])
}
