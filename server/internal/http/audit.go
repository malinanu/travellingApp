package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
)

// logAdminAction is a best-effort audit write, called after an admin
// mutation has already succeeded â€” a failure here is logged, not
// propagated, since the parent request already did what it promised.
func (s *Server) logAdminAction(ctx context.Context, action, targetType, targetID string, metadata any) {
	c := auth.FromContext(ctx)
	if c == nil {
		return
	}
	markAudited(ctx)
	// A zero-value User (email/name blank) on lookup failure still leaves a
	// usable entry â€” actorID alone is enough to trace the action.
	actor, err := s.Store.UserByID(ctx, c.Subject)
	if err != nil {
		log.Printf("admin audit log: load actor user=%s (entry kept without name/email): %v", c.Subject, err)
	}
	var raw json.RawMessage
	if metadata != nil {
		if raw, err = json.Marshal(metadata); err != nil {
			log.Printf("admin audit log: encode metadata action=%s target=%s/%s (saved without it): %v", action, targetType, targetID, err)
		}
	}
	entry := domain.AdminAuditLog{
		ActorID:    c.Subject,
		ActorEmail: actor.Email,
		ActorName:  actor.Name,
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		Metadata:   raw,
		CreatedAt:  time.Now(),
	}
	if err := s.Store.InsertAdminAuditLog(ctx, entry); err != nil {
		log.Printf("admin audit log insert failed (action=%s target=%s/%s): %v", action, targetType, targetID, err)
	}
}

// handleAdminAuditLog lists audit entries most-recent-first. Gated on
// RequireSuperAdmin at the route level (see server.go).
func (s *Server) handleAdminAuditLog(w http.ResponseWriter, r *http.Request) {
	beforeID, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	entries, err := s.Store.AdminAuditLogs(r.Context(), beforeID,
		r.URL.Query().Get("targetType"), r.URL.Query().Get("actorId"), 100)
	if err != nil {
		storeErr(w, err)
		return
	}
	if entries == nil {
		entries = []domain.AdminAuditLog{}
	}
	// Before/after payloads, reasons and IPs are for admins who may inspect them.
	if c := auth.FromContext(r.Context()); c != nil {
		u, err := s.Store.UserByID(r.Context(), c.Subject)
		if err != nil || !s.hasAdminPermission(r.Context(), u.ID, u.Email, PermAuditLogInspect) {
			for i := range entries {
				entries[i].Metadata = nil
			}
		}
	}
	writeJSON(w, http.StatusOK, entries)
}
