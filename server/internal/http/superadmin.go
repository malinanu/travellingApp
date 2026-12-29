package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// superAdminSet builds a lowercased, trimmed lookup set from
// config.Config.SuperAdminEmails.
func superAdminSet(emails []string) map[string]bool {
	set := make(map[string]bool, len(emails))
	for _, e := range emails {
		set[strings.ToLower(strings.TrimSpace(e))] = true
	}
	return set
}

// isSuperAdmin reports whether email is listed in SUPER_ADMIN_EMAILS.
func (s *Server) isSuperAdmin(email string) bool {
	return s.SuperAdminEmails[strings.ToLower(strings.TrimSpace(email))]
}

// RequireSuperAdmin further restricts an admin-role route (use after
// auth.RequireRole(domain.RoleAdmin)) to accounts listed in
// SUPER_ADMIN_EMAILS. It lives here rather than in package auth because it
// needs a Store lookup (email isn't in the JWT claims) â€” matching how every
// other DB-dependent check in this codebase (Authenticated itself, the
// vendor-grant access checks) is a *Server method, not a package-auth func.
func (s *Server) RequireSuperAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := auth.FromContext(r.Context())
		if c == nil {
			writeErr(w, http.StatusForbidden, msgSuperAdminOnly)
			return
		}
		u, err := s.Store.UserByID(r.Context(), c.Subject)
		if err != nil && !errors.Is(err, postgres.ErrNotFound) {
			writeInternalErr(w, err, "super-admin check: load user "+c.Subject)
			return
		}
		if err != nil || !s.isSuperAdmin(u.Email) {
			writeErr(w, http.StatusForbidden, msgSuperAdminOnly)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// PermVendorLogins lets an admin change a vendor account's login email and
// password (handing a business over to its real owner). Super-admins grant
// it per admin; they always hold it themselves.
const PermVendorLogins = "vendor_logins"

const (
	msgSuperAdminOnly    = "Only a super-admin can do this."
	msgNoAdminPermission = "You don't have permission to do this. Ask a super-admin to give you access."
)

// Sub-permissions checked by route guards in server.go. Each one is listed in
// MasterCommandCenterFeatures so super-admins can grant it.
const (
	PermSupportReply    = "users.support_reply"
	PermAuditLogView    = "audit_log.view"
	PermAuditLogInspect = "audit_log.inspect"
	PermUsersChangeRole = "users.change_role"
	PermUsersDelete     = "users.delete"
)

// hasAdminPermission reports whether this admin may use perm: super-admins
// always can, other admins only when a super-admin granted it. Supports
// hierarchical matching where holding a parent feature (e.g. "queue") grants its
// sub-permissions (e.g. "queue.view"), and holding a sub-permission (e.g.
// "vendor_logins.transfer_email") satisfies general feature gates.
func (s *Server) hasAdminPermission(ctx context.Context, userID, email, perm string) bool {
	if s.isSuperAdmin(email) {
		return true
	}
	perms, err := s.Store.AdminPermissions(ctx, userID)
	if err != nil {
		log.Printf("admin permissions: load failed, denying %q (user_id=%s): %v", perm, userID, err)
		return false
	}
	if slices.Contains(perms, "*") || slices.Contains(perms, perm) {
		return true
	}
	// Granular sub-permission check (e.g. "queue.view") satisfied if parent feature ("queue") is held.
	if parts := strings.SplitN(perm, ".", 2); len(parts) == 2 {
		if slices.Contains(perms, parts[0]) {
			return true
		}
	}
	// Feature gate check (e.g. "vendor_logins") satisfied if any sub-permission is held.
	for _, p := range perms {
		if strings.HasPrefix(p, perm+".") {
			return true
		}
	}
	return false
}

// RequireAdminPermission restricts an admin-role route to admins holding
// any one of perms (see hasAdminPermission). Same shape as RequireSuperAdmin.
func (s *Server) RequireAdminPermission(perms ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c := auth.FromContext(r.Context())
			if c == nil {
				writeErr(w, http.StatusForbidden, msgNoAdminPermission)
				return
			}
			u, err := s.Store.UserByID(r.Context(), c.Subject)
			if err != nil && !errors.Is(err, postgres.ErrNotFound) {
				writeInternalErr(w, err, "admin permission check: load user "+c.Subject)
				return
			}
			if err != nil || u.Role != domain.RoleAdmin {
				writeErr(w, http.StatusForbidden, msgNoAdminPermission)
				return
			}
			for _, perm := range perms {
				if s.hasAdminPermission(r.Context(), u.ID, u.Email, perm) {
					next.ServeHTTP(w, r)
					return
				}
			}
			writeErr(w, http.StatusForbidden, msgNoAdminPermission)
		})
	}
}
