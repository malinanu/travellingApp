package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// RequireAdminTwoFactor keeps admins who haven't turned on two-step sign-in
// (TOTP) out of every /admin route while AdminRequire2FA is set. /me,
// /auth/2fa/setup and /auth/2fa/enable live outside the admin group, so a
// locked-out admin can still enrol from the Profile page.
func (s *Server) RequireAdminTwoFactor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.AdminRequire2FA {
			next.ServeHTTP(w, r)
			return
		}
		c := auth.FromContext(r.Context())
		if c == nil {
			writeErr(w, http.StatusForbidden, "You don't have permission to do this.")
			return
		}
		u, err := s.Store.UserByID(r.Context(), c.Subject)
		if errors.Is(err, postgres.ErrNotFound) {
			writeErr(w, http.StatusForbidden, "You don't have permission to do this.")
			return
		}
		if err != nil {
			writeInternalErr(w, fmt.Errorf("load admin user=%s for the two-step check: %w", c.Subject, err), "admin 2FA gate")
			return
		}
		if !u.TOTPEnabled {
			writeErrCode(w, http.StatusForbidden, "admin_2fa_required", "Turn on two-step sign-in on your Profile page to use the Command Center.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type auditMarkKey struct{}

// markAudited records that this request already wrote its own audit entry,
// so auditAdminWrites doesn't add a generic one too.
func markAudited(ctx context.Context) {
	if flag, ok := ctx.Value(auditMarkKey{}).(*bool); ok {
		*flag = true
	}
}

// auditAdminWrites makes sure every successful admin write (POST, PUT,
// PATCH, DELETE under /admin) leaves an audit entry. Handlers that call
// logAdminAction keep their richer entry; anything else gets a generic
// "admin.write" row naming the route, the id in the URL and the status.
// Request bodies are not stored: they can hold passwords or keys.
func (s *Server) auditAdminWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			next.ServeHTTP(w, r)
			return
		}
		audited := false
		ctx := context.WithValue(r.Context(), auditMarkKey{}, &audited)
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r.WithContext(ctx))
		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		if audited || status >= 400 {
			return
		}
		route := r.URL.Path
		targetID := ""
		params := map[string]string{}
		if rc := chi.RouteContext(ctx); rc != nil {
			if p := rc.RoutePattern(); p != "" {
				route = p
			}
			for i, k := range rc.URLParams.Keys {
				if k == "*" || i >= len(rc.URLParams.Values) {
					continue
				}
				params[k] = rc.URLParams.Values[i]
				if targetID == "" || k == "id" {
					targetID = rc.URLParams.Values[i]
				}
			}
		}
		if auditSkipRoutes[r.Method+" "+route] {
			return
		}
		meta := map[string]any{"method": r.Method, "route": route, "status": status}
		if len(params) > 0 {
			meta["params"] = params
		}
		s.logAdminAction(ctx, "admin.write", adminTargetType(route), targetID, meta)
	})
}

// auditSkipRoutes are writes that change nothing anyone would audit.
var auditSkipRoutes = map[string]bool{
	"POST /admin/notifications/read": true,
}

// adminTargetType turns "/admin/categories/{id}" into "categories".
func adminTargetType(route string) string {
	rest := strings.TrimPrefix(route, "/admin/")
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	if rest == "" {
		return "admin"
	}
	return rest
}

// handleAdminResetTwoFactor turns off another admin's two-step sign-in
// (lost phone) and signs them out everywhere. Super-admin only; they set it
// up again on next sign-in. Admins can't reset their own.
func (s *Server) handleAdminResetTwoFactor(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Please give a reason. It is saved in the audit log.")
		return
	}
	if c := auth.FromContext(r.Context()); c != nil && c.Subject == id {
		writeErr(w, http.StatusConflict, "You can't reset your own two-step sign-in. Ask another super-admin to do it.")
		return
	}
	u, err := s.Store.UserByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if u.Role != domain.RoleAdmin {
		writeErr(w, http.StatusBadRequest, "Only admin accounts can be reset here.")
		return
	}
	if err := s.Store.DisableUserTOTP(r.Context(), u.ID); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "admin.2fa_reset", "user", u.ID, map[string]any{
		"email":      u.Email,
		"wasEnabled": u.TOTPEnabled,
		"reason":     reason,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"reset": true})
}
