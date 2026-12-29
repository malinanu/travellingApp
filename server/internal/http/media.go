package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/media"
	"github.com/spotto/server/internal/store/postgres"
)

// singleValueRoles hold at most one object per owner â€” a new upload replaces
// (and deletes from R2) the previous one. br_cert is single-value (unlike
// the generic multi-value "doc") because a re-upload should replace the
// vendor's one Business Registration certificate, not add another. A post's
// audio file is single-value too; its inline images ("inline") and chapter
// photos ("chapter") are not.
var singleValueRoles = map[string]bool{"cover": true, "promo": true, "avatar": true, "br_cert": true, "audio": true}

// roleAllowsKind gates which file kind a role accepts: promo is video-only,
// audio is audio-only, docs (and the dedicated br_cert role) may be a PDF or
// a scanned image, everything else is an image.
func roleAllowsKind(role, kind string) bool {
	switch role {
	case "promo", "ad_video":
		return kind == media.KindVideo
	case "audio":
		return kind == media.KindAudio
	case "doc", "br_cert":
		return kind == media.KindDoc || kind == media.KindImage
	default:
		return kind == media.KindImage
	}
}

// canUploadFor authorises a caller to attach media to an owner. Admins may
// touch anything; otherwise a vendor may only upload to its own vendor, a
// user to its own avatar, any authenticated user may contribute a place
// photo, a review's photos only by its author, and a post's files only by
// its author while they're still a publisher and the post is editable.
func (s *Server) canUploadFor(ctx context.Context, c *auth.Claims, ownerType, ownerID string) bool {
	if ownerType == "" || ownerID == "" {
		return false
	}
	if c.Role == domain.RoleAdmin {
		return true
	}
	switch ownerType {
	case "vendor":
		return c.VendorID != "" && c.VendorID == ownerID
	case "user":
		return c.Subject == ownerID
	case "place":
		return true
	case "review":
		rv, err := s.Store.ReviewByID(ctx, ownerID)
		return err == nil && rv.TravellerID == c.Subject
	case "ad":
		// An ad campaign's files: its advertiser, while it's editable.
		camp, err := s.Store.AdCampaignByID(ctx, ownerID)
		return err == nil && c.VendorID != "" && camp.AdvertiserVendorID == c.VendorID &&
			(camp.Status == domain.AdDraft || camp.Status == domain.AdRejected)
	case "content":
		item, err := s.Store.ContentByID(ctx, ownerID)
		if err != nil || item.AuthorID == nil || *item.AuthorID != c.Subject || !authorCanEdit(item.Status) {
			return false
		}
		u, err := s.Store.UserByID(ctx, c.Subject)
		return err == nil && u.Publisher
	}
	return false
}

// handleMediaPresign validates the request and hands back a short-lived
// presigned PUT URL the client uploads the file straight to R2 with.
// validOwnerID limits owner IDs to the characters our own IDs use, since the
// value becomes part of the storage key.
var validOwnerID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// placeRoleAllowed keeps single-value roles on a place (cover, audio, ...)
// admin-only: confirming one replaces, and deletes, the existing object, and
// any traveller may otherwise upload to any place.
func placeRoleAllowed(c *auth.Claims, ownerType, role string) bool {
	return ownerType != "place" || !singleValueRoles[role] || c.Role == domain.RoleAdmin
}

// logMediaStep logs a best-effort follow-up step of an upload or delete
// that failed: the request still succeeds, but the leftover (an orphaned
// object, a stale avatar or docs flag) should be visible in the logs.
func logMediaStep(step string, err error) {
	if err != nil {
		log.Printf("media: %s: %v", step, err)
	}
}

// uploadTTL is how long a presigned upload stays valid for confirm.
const uploadTTL = 10 * time.Minute

func (s *Server) handleMediaPresign(w http.ResponseWriter, r *http.Request) {
	if s.Media == nil {
		writeErr(w, http.StatusNotImplemented, "Uploads aren't available right now.")
		return
	}
	var req struct {
		OwnerType   string `json:"ownerType"`
		OwnerID     string `json:"ownerId"`
		Role        string `json:"role"`
		ContentType string `json:"contentType"`
		Size        int64  `json:"size"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	c := auth.FromContext(r.Context())
	if !validOwnerID.MatchString(req.OwnerID) {
		writeErr(w, http.StatusBadRequest, "That upload target isn't valid.")
		return
	}
	if !s.canUploadFor(r.Context(), c, req.OwnerType, req.OwnerID) || !placeRoleAllowed(c, req.OwnerType, req.Role) {
		writeErr(w, http.StatusForbidden, "You can't upload files here.")
		return
	}
	ext, kind, maxSize, ok := media.Resolve(req.ContentType)
	if !ok {
		writeErr(w, http.StatusBadRequest, "That file type isn't supported.")
		return
	}
	if !roleAllowsKind(req.Role, kind) {
		writeErr(w, http.StatusBadRequest, "That kind of file can't be used here.")
		return
	}
	if req.Size > maxSize {
		writeErr(w, http.StatusBadRequest, "That file is too large.")
		return
	}
	if !s.vendorMediaWithinPlan(w, r, c, req.OwnerType, req.OwnerID, req.Role) {
		return
	}
	key := fmt.Sprintf("%s/%s/%s%s", mediaKeyPrefix(req.OwnerType), req.OwnerID, newID("m"), ext)
	url, err := s.Media.PresignPut(r.Context(), key, req.ContentType, uploadTTL)
	if err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err, "presign upload "+key, "We couldn't start the upload. Please try again in a moment.")
		return
	}
	if err := s.Store.InsertPendingUpload(r.Context(), postgres.PendingUpload{
		ObjectKey: key, UploadedBy: c.Subject, OwnerType: req.OwnerType, OwnerID: req.OwnerID,
		Role: req.Role, ExpiresAt: time.Now().Add(uploadTTL),
	}); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"uploadUrl": url, "key": key, "publicUrl": s.Media.PublicURL(key), "kind": kind,
	})
}

// handleMediaConfirm records an uploaded object and associates it with its
// owner after verifying it actually landed in R2.
func (s *Server) handleMediaConfirm(w http.ResponseWriter, r *http.Request) {
	if s.Media == nil {
		writeErr(w, http.StatusNotImplemented, "Uploads aren't available right now.")
		return
	}
	var req struct {
		Key       string `json:"key"`
		OwnerType string `json:"ownerType"`
		OwnerID   string `json:"ownerId"`
		Role      string `json:"role"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	c := auth.FromContext(r.Context())
	// The key must be one this caller was issued by presign, for this owner
	// and role. Without this a caller could name any object in the bucket
	// and have it re-linked, signed for reading, or deleted.
	pending, err := s.Store.ConsumePendingUpload(r.Context(), req.Key, c.Subject)
	if errors.Is(err, postgres.ErrNotFound) {
		writeErr(w, http.StatusForbidden, "This upload has expired or wasn't started here. Please upload the file again.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	if pending.OwnerType != req.OwnerType || pending.OwnerID != req.OwnerID || pending.Role != req.Role {
		writeErr(w, http.StatusForbidden, "This upload was started for something else. Please upload the file again.")
		return
	}
	if exists, err := s.Store.MediaKeyExists(r.Context(), req.Key); err != nil {
		writeInternalErr(w, err, "check media key "+req.Key)
		return
	} else if exists {
		writeErr(w, http.StatusConflict, "This upload has already been saved.")
		return
	}
	// Re-check: rights can change in the ten minutes since presign.
	if !s.canUploadFor(r.Context(), c, req.OwnerType, req.OwnerID) || !placeRoleAllowed(c, req.OwnerType, req.Role) {
		writeErr(w, http.StatusForbidden, "You can't upload files here.")
		return
	}
	size, contentType, err := s.Media.Head(r.Context(), req.Key)
	if err != nil {
		log.Printf("media: confirm %s, object not found in storage: %v", req.Key, err)
		writeErr(w, http.StatusBadRequest, "We couldn't find the uploaded file. Please upload it again.")
		return
	}
	_, kind, maxSize, ok := media.Resolve(contentType)
	if !ok || size > maxSize || !roleAllowsKind(req.Role, kind) {
		logMediaStep("delete rejected upload "+req.Key, s.Media.Delete(r.Context(), req.Key))
		writeErr(w, http.StatusBadRequest, "The uploaded file isn't allowed here (wrong type or too large).")
		return
	}
	// Re-check the plan: parallel presigns or a downgrade since presign
	// could otherwise push a vendor past their allowance.
	if !s.vendorMediaWithinPlan(w, r, c, req.OwnerType, req.OwnerID, req.Role) {
		logMediaStep("delete over-plan upload "+req.Key, s.Media.Delete(r.Context(), req.Key))
		return
	}

	// Single-value roles (cover/promo/avatar) replace the previous object.
	if singleValueRoles[req.Role] {
		old, err := s.Store.ClearOwnerRole(r.Context(), req.OwnerType, req.OwnerID, req.Role)
		logMediaStep(fmt.Sprintf("clear previous %s of %s %s", req.Role, req.OwnerType, req.OwnerID), err)
		for _, o := range old {
			logMediaStep("delete replaced object "+o.ObjectKey, s.Media.Delete(r.Context(), o.ObjectKey))
			if o.ThumbKey != "" {
				logMediaStep("delete replaced thumbnail "+o.ThumbKey, s.Media.Delete(r.Context(), o.ThumbKey))
			}
		}
	}

	// Thumbnail generation happens off the request path â€” see
	// thumbnail_worker.go. Marking it pending here just queues it; the
	// confirm response goes out immediately with no thumb/micro yet
	// (clients already fall back to the full-size url in that case).
	var thumbStatus string
	if kind == media.KindImage {
		thumbStatus = "pending"
	}

	m := domain.Media{
		ID: newID("med"), OwnerType: req.OwnerType, OwnerID: req.OwnerID, Kind: kind, Role: req.Role,
		ObjectKey: req.Key, URL: s.Media.PublicURL(req.Key), ThumbStatus: thumbStatus,
		ContentType: contentType, Size: size,
		Width: req.Width, Height: req.Height, UploadedBy: c.Subject, Status: "ready", CreatedAt: time.Now(),
	}
	if err := s.Store.InsertMedia(r.Context(), m); err != nil {
		storeErr(w, err)
		return
	}
	if req.Role == "avatar" {
		logMediaStep("set avatar user="+req.OwnerID, s.Store.SetUserAvatar(r.Context(), req.OwnerID, m.URL))
	}
	if req.OwnerType == "content" && (req.Role == "cover" || req.Role == "audio") {
		logMediaStep(fmt.Sprintf("set %s of content %s", req.Role, req.OwnerID), s.Store.SetContentMedia(r.Context(), req.OwnerID, req.Role, m.URL))
	}
	if req.OwnerType == "content" && req.Role == "audio" {
		s.queueTranscript(r.Context(), req.OwnerID, m.URL) // m.URL is still the unsigned path here
	}
	if req.OwnerType == "vendor" && req.Role == "doc" {
		logMediaStep("mark docs uploaded vendor="+req.OwnerID, s.Store.SetVendorDocs(r.Context(), req.OwnerID, true))
	}
	if req.OwnerType == "vendor" && req.Role == "br_cert" {
		logMediaStep("mark docs uploaded vendor="+req.OwnerID, s.Store.SetVendorDocs(r.Context(), req.OwnerID, true))
		// Queues the br-cert scheduler's OCR sweep; leaves any
		// already-confirmed number/verify state untouched.
		logMediaStep("queue BR certificate OCR vendor="+req.OwnerID, s.Store.StartVendorBRCertOCR(r.Context(), req.OwnerID))
	}
	s.resyncVendorMediaBestEffort(r.Context(), req.OwnerType, req.OwnerID)
	// ThumbURL/MicroThumb are always empty at this point â€” thumb_status is
	// only just now "pending" (see thumbnail_worker.go) â€” so no signing is
	// needed here, unlike m.URL, which is always present.
	m.URL = s.signMediaPath(m.URL)
	writeJSON(w, http.StatusOK, m)
}

// handleMediaRaw proxies a read of one R2 object through our own API â€” the
// bucket is private, so this is the only way any client (app or web) ever
// sees the bytes. Authorisation is a signed, single-key token in the query
// string (see auth.Tokens.IssueMediaView) rather than the usual bearer
// session header: plain <img>/<video>/<a> tags in the vendor/admin web apps
// can't attach an Authorization header, so this route intentionally sits
// outside the Authenticated middleware group (see server.go). A single
// "Range: bytes=…" request is passed through to R2 and answered with 206,
// which audio players (iOS especially) need in order to seek.
func (s *Server) handleMediaRaw(w http.ResponseWriter, r *http.Request) {
	if s.Media == nil {
		writeErr(w, http.StatusNotImplemented, "Uploads aren't available right now.")
		return
	}
	key := chi.URLParam(r, "*")
	tokenKey, err := s.Tokens.VerifyMediaView(r.URL.Query().Get("token"))
	if err != nil || tokenKey != key {
		writeErr(w, http.StatusForbidden, "This file link has expired. Please reload the page.")
		return
	}
	byteRange := r.Header.Get("Range")
	if !singleByteRange.MatchString(byteRange) {
		byteRange = "" // none, or one we don't serve (several ranges): send it all
	}
	obj, err := s.Media.GetRange(r.Context(), key, byteRange)
	if errors.Is(err, media.ErrInvalidRange) {
		writeErr(w, http.StatusRequestedRangeNotSatisfiable, "The requested part of the file is out of range.")
		return
	}
	if err != nil {
		// Most often a deleted object; the cause is logged in case it isn't.
		log.Printf("media: read %s from storage: %v", key, err)
		writeErr(w, http.StatusNotFound, "That file couldn't be found.")
		return
	}
	defer obj.Body.Close()
	if obj.ContentType != "" {
		w.Header().Set("Content-Type", obj.ContentType)
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Accept-Ranges", "bytes")
	if obj.Length >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(obj.Length, 10))
	}
	if obj.ContentRange != "" {
		w.Header().Set("Content-Range", obj.ContentRange)
		w.WriteHeader(http.StatusPartialContent)
	}
	if _, err := io.Copy(w, obj.Body); err != nil && r.Context().Err() == nil {
		log.Printf("media: stream %s: %v", key, err)
	}
}

// singleByteRange matches one HTTP byte range: "bytes=0-", "bytes=100-199"
// or a suffix like "bytes=-500".
var singleByteRange = regexp.MustCompile(`^bytes=(\d+-\d*|-\d+)$`)

// signMediaPath appends a fresh, short-lived view token to a stored
// "/media/raw/<key>" path â€” called at HTTP-response time, never when a
// media row is written, so a signed URL is never stale by the time a client
// sees it. Paths that don't start with the proxy prefix (empty strings,
// or anything else) pass through unchanged. Idempotent: if path already
// carries a "?token=..." (e.g. a client persisted an already-signed URL
// it was handed, like the vendor menu editor does with a photo's confirm
// response), any existing query string is discarded first rather than
// appended to, so this never produces a doubly-signed URL.
func (s *Server) signMediaPath(path string) string {
	// Auto-heal any database records that were rewritten to the absolute CDN
	// URL by the importer script, bringing them back to the proxy architecture.
	path = strings.ReplaceAll(path, "https://spotto-images.threelogiq.com/", "/media/raw/")

	const prefix = "/media/raw/"
	base, _, _ := strings.Cut(path, "?")
	if !strings.HasPrefix(base, prefix) {
		return path
	}
	key := strings.TrimPrefix(base, prefix)
	token, err := s.Tokens.IssueMediaView(key)
	if err != nil {
		log.Printf("media: sign view token for %s (sent unsigned): %v", key, err)
		return base
	}
	return base + "?token=" + token
}

// handleMediaDelete removes an object (R2 + row) after an ownership check.
func (s *Server) handleMediaDelete(w http.ResponseWriter, r *http.Request) {
	if s.Media == nil {
		writeErr(w, http.StatusNotImplemented, "Uploads aren't available right now.")
		return
	}
	m, err := s.Store.MediaByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	c := auth.FromContext(r.Context())
	if !s.canUploadFor(r.Context(), c, m.OwnerType, m.OwnerID) {
		writeErr(w, http.StatusForbidden, "You can't delete this file.")
		return
	}
	// canUploadFor's blanket true for ownerType "place" is correct for
	// uploads (any traveller can contribute a photo to a public place) but
	// far too permissive for deletion â€” without this, any signed-in
	// traveller could delete any other traveller's place photo, not just
	// their own.
	if m.OwnerType == "place" && c.Role != domain.RoleAdmin && m.UploadedBy != c.Subject {
		writeErr(w, http.StatusForbidden, "You can only delete photos you added.")
		return
	}
	logMediaStep("delete object "+m.ObjectKey+" of media "+m.ID, s.Media.Delete(r.Context(), m.ObjectKey))
	if m.ThumbKey != "" {
		logMediaStep("delete thumbnail "+m.ThumbKey+" of media "+m.ID, s.Media.Delete(r.Context(), m.ThumbKey))
	}
	if err := s.Store.DeleteMedia(r.Context(), m.ID); err != nil {
		storeErr(w, err)
		return
	}
	if m.Role == "avatar" {
		logMediaStep("clear avatar user="+m.OwnerID, s.Store.SetUserAvatar(r.Context(), m.OwnerID, ""))
	}
	if m.OwnerType == "content" && (m.Role == "cover" || m.Role == "audio") {
		logMediaStep(fmt.Sprintf("clear %s of content %s", m.Role, m.OwnerID), s.Store.SetContentMedia(r.Context(), m.OwnerID, m.Role, ""))
	}
	if m.OwnerType == "content" && m.Role == "audio" {
		logMediaStep("delete transcript of content "+m.OwnerID, s.Store.DeleteTranscript(r.Context(), m.OwnerID))
	}
	if m.OwnerType == "vendor" && (m.Role == "doc" || m.Role == "br_cert") {
		// Recompute the docs flag from whatever remains.
		remaining, err := s.Store.MediaByOwner(r.Context(), "vendor", m.OwnerID)
		logMediaStep("list remaining docs vendor="+m.OwnerID, err)
		hasDoc := false
		for _, x := range remaining {
			if x.Role == "doc" || x.Role == "br_cert" {
				hasDoc = true
				break
			}
		}
		logMediaStep(fmt.Sprintf("set docs uploaded=%v vendor=%s", hasDoc, m.OwnerID), s.Store.SetVendorDocs(r.Context(), m.OwnerID, hasDoc))
		if m.Role == "br_cert" {
			// Nothing left to OCR â€” but a previously confirmed/verified
			// certificate number is preserved, not reset.
			logMediaStep("reset BR certificate OCR vendor="+m.OwnerID, s.Store.ResetVendorBRCertOCR(r.Context(), m.OwnerID))
		}
	}
	s.resyncVendorMediaBestEffort(r.Context(), m.OwnerType, m.OwnerID)
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// signMediaList signs every item's URL in place before it goes out in a
// response â€” the stored value is always the unsigned "/media/raw/<key>"
// path (see signMediaPath).
func (s *Server) signMediaList(list []domain.Media) []domain.Media {
	for i := range list {
		list[i].URL = s.signMediaPath(list[i].URL)
		// ThumbURL isn't a stored column (only ThumbKey is, via scanMedia) â€”
		// derive it here the same way handleMediaConfirm does right after
		// generating it, so it round-trips correctly through the DB too.
		if list[i].ThumbKey != "" {
			list[i].ThumbURL = s.signMediaPath(s.Media.PublicURL(list[i].ThumbKey))
		}
	}
	return list
}

// handleVendorMedia lists a vendor's media (cover/gallery/promo/doc) for the
// vendor portal and admin detail.
func (s *Server) handleVendorMedia(w http.ResponseWriter, r *http.Request) {
	media, err := s.Store.MediaByOwner(r.Context(), "vendor", chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.signMediaList(media))
}

// handleVendorOwnMedia lists the calling vendor's own media (vendor portal).
func (s *Server) handleVendorOwnMedia(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	media, err := s.Store.MediaByOwner(r.Context(), "vendor", v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.signMediaList(media))
}

// resyncVendorMediaBestEffort re-mirrors a vendor's media into its traveller
// place whenever that vendor's media changes.
func (s *Server) resyncVendorMediaBestEffort(ctx context.Context, ownerType, ownerID string) {
	if ownerType != "vendor" {
		return
	}
	if v, err := s.Store.VendorByID(ctx, ownerID); err == nil {
		s.syncVendorPlaceBestEffort(ctx, v)
	}
}

// mediaKeyPrefix is the first path segment of an uploaded object's key.
// Ad media is stored under "campaign/" rather than "ad/": browser ad
// blockers (EasyList-style rules in uBlock, AdBlock, Brave) block any URL
// with an "/ad/" segment, which broke the vendor portal's direct-to-R2
// upload and its previews with a bare network error. Nothing parses the
// owner back out of a key (confirm matches the pending_uploads row), so
// older "ad/..." keys keep working.
func mediaKeyPrefix(ownerType string) string {
	if ownerType == "ad" {
		return "campaign"
	}
	return ownerType
}
