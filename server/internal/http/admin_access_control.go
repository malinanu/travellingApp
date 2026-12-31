package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/brand"
)

// MasterCommandCenterFeatures lists all features in the Command Center and
// breaks each one down into granular to-do / access control permissions.
var MasterCommandCenterFeatures = []domain.CommandCenterFeature{
	{
		ID:          "queue",
		Name:        "Vendor Approval Queue",
		Description: "Review incoming vendor applications, business registration certificates, and storefront profiles before publishing.",
		Category:    "operations",
		Icon:        "UserCheck",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "queue.view", FeatureID: "queue", Name: "View approval queue", Description: "Browse incoming vendor registration queue and uploaded proof docs", Risk: "low"},
			{ID: "queue.approve", FeatureID: "queue", Name: "Approve vendor", Description: "Approve vendor applications and grant immediate public listing", Risk: "high"},
			{ID: "queue.reject", FeatureID: "queue", Name: "Reject vendor", Description: "Decline vendor applications and provide rejection feedback", Risk: "high"},
			{ID: "queue.request_edits", FeatureID: "queue", Name: "Request application edits", Description: "Ask vendors to revise business docs, photos, or descriptions", Risk: "medium"},
			{ID: "queue.verify_facts", FeatureID: "queue", Name: "Field-verify vendor facts", Description: "Record the field team check: verify each fact, approve photos, confirm spend per person", Risk: "high"},
		},
	},
	{
		ID:          "vendors",
		Name:        "Vendor Directory & Moderation",
		Description: "Oversee active vendors, edit metadata, manage operating status, moderate reviews, and void claims.",
		Category:    "operations",
		Icon:        "Store",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "vendors.view", FeatureID: "vendors", Name: "View vendor directory", Description: "Access vendor profiles, menus, media, and statistics", Risk: "low"},
			{ID: "vendors.edit", FeatureID: "vendors", Name: "Edit vendor details", Description: "Modify vendor profile fields, category, town, and tags", Risk: "medium"},
			{ID: "vendors.suspend", FeatureID: "vendors", Name: "Suspend / Reinstate", Description: "Temporarily pause or reactivate merchant store operations", Risk: "high"},
			{ID: "vendors.takedown", FeatureID: "vendors", Name: "Takedown vendor", Description: "Delist vendor profiles from discovery maps and listings", Risk: "critical"},
			{ID: "vendors.moderate_reviews", FeatureID: "vendors", Name: "Moderate customer reviews", Description: "Audit and delete flagged or fraudulent customer reviews", Risk: "medium"},
			{ID: "vendors.void_claims", FeatureID: "vendors", Name: "Void reward claims", Description: "Void fraudulent or disputed customer reward redemption claims", Risk: "medium"},
		},
	},
	{
		ID:          "vendor_logins",
		Name:        "Vendor Login Handover",
		Description: "Hand vendor accounts over to real business owners, change registered emails, and issue setup links.",
		Category:    "security",
		Icon:        "KeyRound",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "vendor_logins.transfer_email", FeatureID: "vendor_logins", Name: "Transfer login email", Description: "Reassign business login to verified owner email address", Risk: "critical"},
			{ID: "vendor_logins.reset_password", FeatureID: "vendor_logins", Name: "Reset owner password", Description: "Set temporary password or email 24-hour credential setup link", Risk: "critical"},
		},
	},
	{
		ID:          "users",
		Name:        "User & Device Session Control",
		Description: "Manage traveler and vendor accounts, revoke device sessions, grant publisher role, and set demo overrides.",
		Category:    "security",
		Icon:        "Users",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "users.view", FeatureID: "users", Name: "View accounts & devices", Description: "Search users and inspect signed-in devices and quest history", Risk: "low"},
			{ID: "users.support_reply", FeatureID: "users", Name: "Answer support tickets", Description: "Reply to traveller and vendor support tickets, assign them, add internal notes and manage saved replies", Risk: "medium"},
			{ID: "users.revoke_sessions", FeatureID: "users", Name: "Revoke active sessions", Description: "Sign user out of all devices and terminate session tokens", Risk: "high"},
			{ID: "users.suspend", FeatureID: "users", Name: "Suspend, ban and reinstate accounts", Description: "Block a traveller from signing in and posting, for a set time or for good, and hide what they posted", Risk: "high"},
			{ID: "users.manage_publisher", FeatureID: "users", Name: "Manage publisher access", Description: "Grant or revoke travel story and guide writing permissions", Risk: "medium"},
			{ID: "users.demo_privilege", FeatureID: "users", Name: "Set developer demo privilege", Description: "Enable location simulation override for investor presentations", Risk: "low"},
			{ID: "users.change_role", FeatureID: "users", Name: "Convert account role", Description: "Change account between traveller and vendor types", Risk: "critical"},
			{ID: "users.delete", FeatureID: "users", Name: "Delete user account", Description: "Permanently delete user profile and associated data", Risk: "critical"},
		},
	},
	{
		ID:          "spots",
		Name:        "Spots (places on the map)",
		Description: "Find any place, add curated spots, fix names, categories and locations, hide spots from travellers, and merge duplicates.",
		Category:    "operations",
		Icon:        "MapPin",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "spots.view", FeatureID: "spots", Name: "View spots", Description: "Search every place, including hidden and merged ones", Risk: "low"},
			{ID: "spots.edit", FeatureID: "spots", Name: "Add & edit spots", Description: "Create curated places and edit name, category, location, description and contact details", Risk: "medium"},
			{ID: "spots.hide", FeatureID: "spots", Name: "Hide / show spots", Description: "Remove a place from the app without deleting it, or bring it back", Risk: "high"},
			{ID: "spots.merge", FeatureID: "spots", Name: "Merge duplicate spots", Description: "Move a duplicate's reviews, photos, check-ins and saves onto the place that stays", Risk: "high"},
		},
	},
	{
		ID:          "quests",
		Name:        "Daily Quests & Sponsorships",
		Description: "Review vendor sponsored rewards, allocate daily quest calendar schedules, and track quest completions.",
		Category:    "monetization",
		Icon:        "Activity",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "quests.view", FeatureID: "quests", Name: "View quests & completions", Description: "Track daily quest progress, completions, and merchant sponsorships", Risk: "low"},
			{ID: "quests.manage_sponsorships", FeatureID: "quests", Name: "Manage sponsorships", Description: "Approve or decline vendor quest reward offers", Risk: "medium"},
			{ID: "quests.schedule", FeatureID: "quests", Name: "Schedule daily quests", Description: "Assign vendor sponsorships to calendar dates", Risk: "medium"},
		},
	},
	{
		ID:          "ads",
		Name:        "Ads & Brand Campaigns",
		Description: "Review in-feed ads, create campaigns for invoiced advertisers, and set ad pricing.",
		Category:    "monetization",
		Icon:        "Megaphone",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermAdsView, FeatureID: "ads", Name: "View ad campaigns", Description: "See every campaign, its creatives, venues and results", Risk: "low"},
			{ID: PermAdsReview, FeatureID: "ads", Name: "Review ads", Description: "Approve or reject campaigns before they go live; mark a campaign invoiced", Risk: "medium"},
			{ID: PermAdsManage, FeatureID: "ads", Name: "Manage campaigns & pricing", Description: "Create campaigns for advertisers, pause or end them, and set ad prices", Risk: "high"},
		},
	},
	{
		ID:          "geo",
		Name:        "Geo-analytics & Foot-traffic",
		Description: "Live geographic density heatmaps, traveler presence telemetry, and regional saturation metrics.",
		Category:    "intelligence",
		Icon:        "Map",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "geo.view_heat", FeatureID: "geo", Name: "View density heatmaps", Description: "Inspect live traveller density clusters and foot-traffic maps", Risk: "low"},
			{ID: "geo.filter", FeatureID: "geo", Name: "Filter regional clusters", Description: "Filter telemetry by town, beach zone, and time intervals", Risk: "low"},
		},
	},
	{
		ID:          "metrics",
		Name:        "Investor metrics",
		Description: "Active users, weekly retention cohorts, the activation funnel and marketplace totals from real data, with CSV export for the deck.",
		Category:    "intelligence",
		Icon:        "Activity",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermMetricsView, FeatureID: "metrics", Name: "View investor metrics", Description: "See and export the Metrics page: DAU/WAU/MAU, retention, funnel, GMV and take rate", Risk: "low"},
		},
	},
	{
		ID:          "bookings",
		Name:        "Bookings",
		Description: "See every booking across venues, hosts and events, and cancel one on a traveller's or vendor's behalf with a full refund.",
		Category:    "operations",
		Icon:        "Calendar",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermBookingsView, FeatureID: "bookings", Name: "View bookings", Description: "Browse bookings with their payments, refunds and ledger lines", Risk: "low"},
			{ID: PermBookingsManage, FeatureID: "bookings", Name: "Cancel bookings", Description: "Cancel any booking; a paid booking is refunded in full", Risk: "high"},
		},
	},
	{
		ID:          "services",
		Name:        "Experiences & bookable services",
		Description: "See every vendor's bookable experiences, events, tables, rooms and rentals with their bookings, and take a listing down or reinstate it.",
		Category:    "operations",
		Icon:        "Store",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermServicesView, FeatureID: "services", Name: "View experiences", Description: "Browse every bookable listing with its dates, bookings and reports", Risk: "low"},
			{ID: PermServicesTakedown, FeatureID: "services", Name: "Take down / reinstate listings", Description: "Pull a listing from travellers at once and email the business the reason, or bring it back", Risk: "critical"},
		},
	},
	{
		ID:          "finance",
		Name:        "Finance: commission, refunds & payouts",
		Description: brand.Name + "'s booking revenue, the vendor ledger, refunds that need a person, weekly payouts and commission rates.",
		Category:    "monetization",
		Icon:        "Banknote",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermFinanceView, FeatureID: "finance", Name: "View finance", Description: "Revenue summary, ledger, refunds, payouts and commission rules", Risk: "medium"},
			{ID: PermFinancePayouts, FeatureID: "finance", Name: "Run and pay out", Description: "Draft, approve and mark payouts paid; see and verify vendor bank details; settle manual refunds; ledger adjustments", Risk: "critical"},
			{ID: PermFinanceWebhooks, FeatureID: "finance", Name: "Replay payment notifications", Description: "Send a PayHere or PayPal notification that wasn't applied back through the API; it is checked again and applied at most once", Risk: "high"},
			{ID: PermCommissionManage, FeatureID: "finance", Name: "Set commission rates", Description: "Add or remove commission rules and per-guest fees; set exchange rates for gateways that charge another currency", Risk: "high"},
		},
	},
	{
		ID:          "subscriptions",
		Name:        "Subscriptions & Billing",
		Description: "Monitor merchant subscription tiers, payment statuses, and apply manual package tier upgrades.",
		Category:    "monetization",
		Icon:        "CreditCard",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "subscriptions.view", FeatureID: "subscriptions", Name: "View subscription roster", Description: "Inspect active billing tiers and payment statuses", Risk: "low"},
			{ID: "subscriptions.upgrade", FeatureID: "subscriptions", Name: "Manual tier upgrade", Description: "Manually adjust vendor tier without Stripe payment", Risk: "high"},
		},
	},
	{
		ID:          "packages",
		Name:        "Vendor Package Builder",
		Description: "Interactive Kanban package allocator to configure pricing, feature pool allocations, and limits.",
		Category:    "monetization",
		Icon:        "Layers",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "packages.view", FeatureID: "packages", Name: "View package matrix", Description: "Inspect pricing tiers, limits, and feature allocations", Risk: "low"},
			{ID: "packages.manage", FeatureID: "packages", Name: "Publish package tiers", Description: "Reconfigure pricing, create tiers, and deploy package config", Risk: "critical"},
		},
	},
	{
		ID:          "content",
		Name:        "Travel Content Studio",
		Description: "Destination editorial CMS for travel blogs, audio guides, transcript editing, and publishing.",
		Category:    "editorial",
		Icon:        "Newspaper",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "content.view", FeatureID: "content", Name: "View stories & guides", Description: "Browse travel stories, guides, and drafts in editorial CMS", Risk: "low"},
			{ID: "content.publish", FeatureID: "content", Name: "Publish travel content", Description: "Approve submitted articles and push live to mobile apps", Risk: "medium"},
			{ID: "content.unpublish", FeatureID: "content", Name: "Unpublish articles", Description: "Remove live content and return stories to draft mode", Risk: "medium"},
			{ID: "content.manage_transcripts", FeatureID: "content", Name: "Manage audio transcripts", Description: "Edit speech transcripts and trigger AI reprocessing", Risk: "medium"},
		},
	},
	{
		ID:          "local_guide",
		Name:        "Local Guide AI Console",
		Description: "Traveller conversational AI telemetry, dynamic rate limits, token quotas, and system health diagnostics.",
		Category:    "intelligence",
		Icon:        "Sparkles",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "local_guide.view_chats", FeatureID: "local_guide", Name: "Inspect AI conversations", Description: "Review traveller conversational logs and AI suggestions", Risk: "low"},
			{ID: "local_guide.configure_limits", FeatureID: "local_guide", Name: "Configure AI rate limits", Description: "Adjust dynamic rate limits and daily token quotas", Risk: "high"},
			{ID: "local_guide.system_health", FeatureID: "local_guide", Name: "System health & re-embed", Description: "Trigger vector re-embeddings and diagnose model health", Risk: "high"},
		},
	},
	{
		ID:          "passers_by",
		Name:        "People Passing By",
		Description: "Weekly grouped counts of opted-in travellers passing each vendor, offer ideas per traveller type, and which plans get them.",
		Category:    "intelligence",
		Icon:        "Activity",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermPassersByView, FeatureID: "passers_by", Name: "View passer-by counts", Description: "See grouped passer-by counts and offer ideas for every vendor, and the settings", Risk: "low"},
			{ID: PermPassersByEdit, FeatureID: "passers_by", Name: "Edit passer-by settings", Description: "Change which plans get the counts and offer ideas, the minimum group size, the window and the offer ideas", Risk: "medium"},
		},
	},
	{
		ID:          "categories",
		Name:        "Directory Taxonomy & Tags",
		Description: "Master taxonomy of merchant categories, discovery tags, amenity badges, and map filters.",
		Category:    "operations",
		Icon:        "Shapes",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "categories.view", FeatureID: "categories", Name: "View taxonomy", Description: "Inspect business categories, icons, and search tags", Risk: "low"},
			{ID: "categories.manage", FeatureID: "categories", Name: "Manage categories", Description: "Create, rename, reorder, or delete merchant categories", Risk: "medium"},
		},
	},
	{
		ID:          "signup_options",
		Name:        "Sign-up Options",
		Description: "Travel styles and interests travellers pick during sign-up and on their profile.",
		Category:    "operations",
		Icon:        "ListChecks",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermSignupOptionsView, FeatureID: "signup_options", Name: "View sign-up options", Description: "See the travel styles and interests offered at sign-up, archived ones included", Risk: "low"},
			{ID: PermSignupOptionsManage, FeatureID: "signup_options", Name: "Manage sign-up options", Description: "Create, edit, reorder, archive and restore sign-up travel styles and interests", Risk: "medium"},
		},
	},
	{
		ID:          "tags",
		Name:        "Core Engine Tags",
		Description: "The activity, vibe, food, stay and transport tags the app matches places and searches against, with their synonyms.",
		Category:    "operations",
		Icon:        "Tag",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermTagsView, FeatureID: "tags", Name: "View tags", Description: "See the tags, their synonyms and how many places carry each", Risk: "low"},
			{ID: PermTagsManage, FeatureID: "tags", Name: "Manage tags", Description: "Add and edit tags and synonyms, turn tags off, and merge tags (rewrites places' tags and travellers' interests)", Risk: "medium"},
		},
	},
	{
		ID:          "access_grants",
		Name:        "Access Grants PIN Manager",
		Description: "Audit temporary manager PIN delegations across vendors, extend durations, or revoke immediately.",
		Category:    "security",
		Icon:        "KeyRound",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "access_grants.view", FeatureID: "access_grants", Name: "View active PIN grants", Description: "Monitor temporary merchant profile edit PIN delegations", Risk: "low"},
			{ID: "access_grants.manage", FeatureID: "access_grants", Name: "Extend / Revoke PINs", Description: "Extend or immediately revoke temporary PIN delegations", Risk: "medium"},
		},
	},
	{
		ID:          "audit_log",
		Name:        "Security & Audit Trail",
		Description: "Immutable cross-admin security audit trail of all destructive actions, actor identities, and IP metadata.",
		Category:    "security",
		Icon:        "History",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "audit_log.view", FeatureID: "audit_log", Name: "View audit trail", Description: "Browse security audit log of administrative mutations", Risk: "medium"},
			{ID: "audit_log.inspect", FeatureID: "audit_log", Name: "Inspect mutation metadata", Description: "View before/after payloads, actor IP addresses, and reasons", Risk: "high"},
		},
	},
	{
		ID:          "system",
		Name:        "System Health",
		Description: "API, database and cache status, error rate and latency, recent failed requests, and which outside services are configured.",
		Category:    "operations",
		Icon:        "Activity",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "system.health", FeatureID: "system", Name: "View system health", Description: "See service status, error rates, recent failures and integration setup (no secrets are shown)", Risk: "low"},
		},
	},
	{
		ID:          "email",
		Name:        "Email Log & Suppression List",
		Description: "Every email the platform sends, its delivery status and bounce reasons, plus the addresses we no longer send to.",
		Category:    "operations",
		Icon:        "Mail",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermEmailView, FeatureID: "email", Name: "View email log", Description: "Search sent emails, read non-security emails as sent, export the log and see the suppression list", Risk: "medium"},
			{ID: PermEmailManage, FeatureID: "email", Name: "Resend & manage suppressions", Description: "Resend an email, block an address by hand, or let a bounced or complained address receive email again", Risk: "high"},
			{ID: PermEmailTemplates, FeatureID: "email", Name: "Edit email templates", Description: "Change the wording of the emails the platform sends, send test emails to yourself, reset or restore older wording", Risk: "high"},
		},
	},
	{
		ID:          "settings",
		Name:        "Platform Settings & Phone Limits",
		Description: "Global system thresholds, daily OTP SMS/WhatsApp verification limits, and anti-abuse safeguards.",
		Category:    "operations",
		Icon:        "ShieldAlert",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "settings.view", FeatureID: "settings", Name: "View system settings", Description: "Inspect platform configurations and phone-code thresholds", Risk: "low"},
			{ID: "settings.manage_limits", FeatureID: "settings", Name: "Update verification limits", Description: "Adjust daily SMS/WhatsApp OTP verification budgets", Risk: "high"},
			{ID: "settings.edit", FeatureID: "settings", Name: "Edit platform settings", Description: "Change trip destinations and other platform settings shown to travellers", Risk: "medium"},
		},
	},
	{
		ID:          "email_automation",
		Name:        "Email Automations",
		Description: "Turn each automatic email on or off, set when scheduled emails go out, and set quiet hours for non-urgent email.",
		Category:    "operations",
		Icon:        "Mail",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermEmailAutomationView, FeatureID: "email_automation", Name: "View email automations", Description: "See which emails are on and their timings", Risk: "low"},
			{ID: PermEmailAutomationManage, FeatureID: "email_automation", Name: "Change email automations", Description: "Turn emails on or off (not security emails), change their timings and quiet hours", Risk: "high"},
		},
	},
	{
		ID:          "leads",
		Name:        "Website Leads",
		Description: "Contact form messages and newsletter sign-ups from the marketing website.",
		Category:    "operations",
		Icon:        "Mail",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermLeadsView, FeatureID: "leads", Name: "View website leads", Description: "Read contact messages and the newsletter list, and export them as CSV", Risk: "medium"},
			{ID: PermLeadsManage, FeatureID: "leads", Name: "Manage website leads", Description: "Mark contact messages new, replied or closed, and unsubscribe a newsletter subscriber", Risk: "medium"},
		},
	},
	{
		ID:          "app_config",
		Name:        "App Config",
		Description: "Force app updates, maintenance mode, feature switches, and the support and legal links shown in the app.",
		Category:    "operations",
		Icon:        "Smartphone",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "app_config.view", FeatureID: "app_config", Name: "View app config", Description: "See app versions, maintenance mode, feature switches and links", Risk: "low"},
			{ID: "app_config.manage", FeatureID: "app_config", Name: "Change app config", Description: "Force updates, turn maintenance mode or features on and off, and change support and legal links", Risk: "critical"},
		},
	},
	{
		ID:          "push",
		Name:        "Push Notification Composer",
		Description: "Write push notifications, test them on one phone, and send them to travellers or vendors now or at a set time.",
		Category:    "operations",
		Icon:        "BellRing",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "push.view", FeatureID: "push", Name: "View push notifications", Description: "See sent and scheduled notifications and audience sizes", Risk: "low"},
			{ID: "push.send", FeatureID: "push", Name: "Send push notifications", Description: "Write, test, schedule and send notifications to app users", Risk: "critical"},
		},
	},
	{
		ID:          "jobs",
		Name:        "Background Jobs & Event Outbox",
		Description: "Health of the background worker's queues and scheduled tasks, and the event outbox it relays.",
		Category:    "operations",
		Icon:        "Activity",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: PermJobsView, FeatureID: "jobs", Name: "View job health", Description: "See queue backlogs, failed jobs, scheduled task runs, outbox counts and the processing queues (thumbnails, certificate checks, transcripts)", Risk: "low"},
			{ID: PermJobsManage, FeatureID: "jobs", Name: "Retry failed jobs", Description: "Requeue failed jobs, outbox events, thumbnails, certificate checks and transcripts", Risk: "medium"},
			{ID: PermJobsAlerts, FeatureID: "jobs", Name: "Manage internal alerts", Description: "Switch internal alerts and their email and Telegram channels on or off, and send a test alert", Risk: "medium"},
		},
	},
	{
		ID:          "access_control",
		Name:        "Command Center User Access Control",
		Description: "See which operators hold which permissions. Changing access stays with super-admins, so no one can grant themselves more.",
		Category:    "security",
		Icon:        "ShieldCheck",
		SubPermissions: []domain.CommandCenterPermission{
			{ID: "access_control.view", FeatureID: "access_control", Name: "View operator access controls", Description: "Browse command center access control boards and operator permissions", Risk: "low"},
		},
	},
}

// handleAdminAccessControlCatalog returns the complete Command Center feature catalog
// and broken-down granular permissions.
func (s *Server) handleAdminAccessControlCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"features": MasterCommandCenterFeatures,
	})
}

// handleAdminAccessControlAdmins returns all Command Center admin accounts with
// their current permission set and super-admin status.
func (s *Server) handleAdminAccessControlAdmins(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	admins, err := s.Store.ListAdminUsers(ctx)
	if err != nil {
		log.Printf("list admin users: %v", err)
		writeErr(w, http.StatusInternalServerError, "Couldn't load Command Center admin users.")
		return
	}
	for i := range admins {
		admins[i].IsSuperAdmin = s.isSuperAdmin(admins[i].Email)
	}
	writeJSON(w, http.StatusOK, admins)
}

// handleAdminAccessControlUpdate updates an admin user's Command Center permissions.
func (s *Server) handleAdminAccessControlUpdate(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Permissions []string `json:"permissions"`
		Reason      string   `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if req.Permissions == nil || reason == "" {
		writeErr(w, http.StatusBadRequest, "Please choose the permissions and give a reason for the change.")
		return
	}
	u, err := s.Store.UserByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if u.Role != domain.RoleAdmin {
		writeErr(w, http.StatusBadRequest, "Permissions can only be set for admin accounts.")
		return
	}

	cleaned := make([]string, 0, len(req.Permissions))
	seen := make(map[string]bool, len(req.Permissions))
	for _, p := range req.Permissions {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			cleaned = append(cleaned, p)
		}
	}

	if err := s.Store.SetAdminPermissions(r.Context(), id, cleaned); err != nil {
		log.Printf("set admin permissions user=%s: %v", id, err)
		writeErr(w, http.StatusInternalServerError, "Couldn't save permissions. Please try again.")
		return
	}
	s.logAdminAction(r.Context(), "user.permissions", "user", id, map[string]any{
		"permissions": cleaned,
		"reason":      reason,
	})
	s.alertAdminAccessChanged(r.Context(), id, "") // email_lifecycle_send.go
	perms, err := s.Store.AdminPermissions(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"userId":           id,
		"adminPermissions": nonNilStrings(perms),
	})
}

// handleAdminAccessControlGroups returns all access control groups.
func (s *Server) handleAdminAccessControlGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.Store.ListAdminGroups(r.Context())
	if err != nil {
		log.Printf("list admin groups: %v", err)
		writeErr(w, http.StatusInternalServerError, "Couldn't load access control groups.")
		return
	}
	writeJSON(w, http.StatusOK, groups)
}

// handleAdminAccessControlCreateGroup creates a new custom access control group.
func (s *Server) handleAdminAccessControlCreateGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Icon        string   `json:"icon"`
		Permissions []string `json:"permissions"`
		Reason      string   `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "Please enter a group name.")
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Please give a reason. It is saved in the audit log.")
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.ID))
	if id == "" {
		id = strings.ReplaceAll(strings.ToLower(name), " ", "_")
	}
	icon := strings.TrimSpace(req.Icon)
	if icon == "" {
		icon = "Shield"
	}
	cleaned := make([]string, 0, len(req.Permissions))
	seen := make(map[string]bool)
	for _, p := range req.Permissions {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			cleaned = append(cleaned, p)
		}
	}
	now := time.Now()
	group := domain.AdminGroup{
		ID:          id,
		Name:        name,
		Description: strings.TrimSpace(req.Description),
		Icon:        icon,
		IsSystem:    false,
		Permissions: cleaned,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.Store.CreateAdminGroup(r.Context(), group); err != nil {
		if postgres.IsUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "A group with this ID already exists.")
			return
		}
		log.Printf("create admin group %s: %v", id, err)
		writeErr(w, http.StatusInternalServerError, "Couldn't create group.")
		return
	}
	s.logAdminAction(r.Context(), "group.create", "group", id, map[string]any{
		"name": name, "permissions": cleaned, "reason": reason,
	})
	writeJSON(w, http.StatusCreated, group)
}

// handleAdminAccessControlUpdateGroup updates a custom group's name, description, icon, or permissions.
func (s *Server) handleAdminAccessControlUpdateGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Icon        string   `json:"icon"`
		Permissions []string `json:"permissions"`
		Reason      string   `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, "Please enter a group name.")
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Please give a reason. It is saved in the audit log.")
		return
	}
	cleaned := make([]string, 0, len(req.Permissions))
	seen := make(map[string]bool)
	for _, p := range req.Permissions {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			cleaned = append(cleaned, p)
		}
	}
	icon := strings.TrimSpace(req.Icon)
	if icon == "" {
		icon = "Shield"
	}
	group := domain.AdminGroup{
		ID:          id,
		Name:        name,
		Description: strings.TrimSpace(req.Description),
		Icon:        icon,
		Permissions: cleaned,
		UpdatedAt:   time.Now(),
	}
	if err := s.Store.UpdateAdminGroup(r.Context(), group); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "group.update", "group", id, map[string]any{
		"name": name, "permissions": cleaned, "reason": reason,
	})
	writeJSON(w, http.StatusOK, group)
}

// handleAdminAccessControlDeleteGroup removes a custom access control group.
func (s *Server) handleAdminAccessControlDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		Reason string `json:"reason"`
	}
	readJSON(w, r, &req)
	reason := sanitizeText(req.Reason, 500)
	g, err := s.Store.AdminGroupByID(r.Context(), id)
	if err != nil {
		storeErr(w, err)
		return
	}
	if g.IsSystem {
		writeErr(w, http.StatusBadRequest, "Built-in system groups cannot be deleted.")
		return
	}
	if err := s.Store.DeleteAdminGroup(r.Context(), id); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "group.delete", "group", id, map[string]any{
		"name": g.Name, "reason": reason,
	})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// handleAdminAccessControlAddUser invites or grants Command Center operator access to a user
// directly without needing to edit .env.
func (s *Server) handleAdminAccessControlAddUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email           string  `json:"email"`
		Name            string  `json:"name"`
		GroupID         *string `json:"groupId"`
		Reason          string  `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || !strings.Contains(email, "@") {
		writeErr(w, http.StatusBadRequest, "Please enter a valid email address.")
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Please give a reason. It is saved in the audit log.")
		return
	}
	var groupID *string
	if req.GroupID != nil && strings.TrimSpace(*req.GroupID) != "" {
		g := strings.TrimSpace(*req.GroupID)
		groupID = &g
	}

	u, err := s.Store.UserByEmail(r.Context(), email)
	created := false
	if errors.Is(err, postgres.ErrNotFound) {
		// New operators never get a password from us: the account starts
		// locked and the owner of the address chooses one through a one-time
		// link. (There used to be a shared default password.)
		b := make([]byte, 6)
		rand.Read(b)
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = strings.Split(email, "@")[0]
		}
		u = domain.User{
			ID:           "usr_adm_" + hex.EncodeToString(b),
			Email:        email,
			Name:         name,
			PasswordHash: "!locked",
			Role:         domain.RoleAdmin,
			AdminGroupID: groupID,
			CreatedAt:    time.Now(),
		}
		if err := s.Store.CreateUser(r.Context(), u); err != nil {
			log.Printf("create operator: create user %s: %v", u.ID, err)
			writeErr(w, http.StatusInternalServerError, "Couldn't create operator account.")
			return
		}
		created = true
	} else if err != nil {
		storeErr(w, err)
		return
	} else {
		// Promoting an existing account: whoever registered it may not own
		// the address (sign-up doesn't verify email), so its password is
		// locked and every session ended; only the inbox owner can get in.
		if err := s.Store.SetUserRole(r.Context(), u.ID, domain.RoleAdmin); err != nil {
			storeErr(w, err)
			return
		}
		if err := s.Store.SetUserAdminGroup(r.Context(), u.ID, groupID); err != nil {
			storeErr(w, err)
			return
		}
		if err := s.Store.SetPasswordAndSignOut(r.Context(), u.ID, "!locked"); err != nil {
			storeErr(w, err)
			return
		}
	}

	setupLink, emailSent := s.sendOperatorSetupLink(r.Context(), u.ID, email)
	action := "user.promote_operator"
	if created {
		action = "user.create_operator"
	}
	s.logAdminAction(r.Context(), action, "user", u.ID, map[string]any{
		"email": email, "groupId": groupID, "previousRole": u.Role, "reason": reason, "setupEmailSent": emailSent,
	})
	perms, err := s.Store.AdminPermissions(r.Context(), u.ID)
	if err != nil {
		log.Printf("create operator: load permissions user=%s: %v", u.ID, err)
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, struct {
		domain.AdminAccessUser
		EmailSent bool   `json:"emailSent"`
		SetupLink string `json:"setupLink,omitempty"`
	}{
		AdminAccessUser: domain.AdminAccessUser{
			ID:               u.ID,
			Name:             u.Name,
			Email:            u.Email,
			Role:             domain.RoleAdmin,
			AdminGroupID:     groupID,
			AdminPermissions: nonNilStrings(perms),
			CreatedAt:        u.CreatedAt,
		},
		EmailSent: emailSent,
		SetupLink: setupLink,
	})
}

// sendOperatorSetupLink emails a new operator a one-time set-password link
// for the admin app. When mail isn't configured or fails, the link is
// returned so the super-admin can pass it on, as the vendor hand-over does.
func (s *Server) sendOperatorSetupLink(ctx context.Context, userID, email string) (link string, sent bool) {
	raw := newResetToken()
	if err := s.Store.CreatePasswordResetToken(ctx, newID("prt"), userID, hashResetToken(raw), time.Now().Add(setupLinkTTL)); err != nil {
		log.Printf("operator setup link user=%s: %v", userID, err)
		return "", false
	}
	link = s.AdminAppURL + "/login?resetToken=" + raw
	if !s.Mail.Enabled() {
		return link, false
	}
	if err := s.sendEmailNow(ctx, outEmail{Key: emailOperatorSetup, To: email, ToUserID: userID,
		Subject: "Set up your " + brand.Name + " Command Center access", HTML: operatorSetupEmailHTML(link)}); err != nil {
		log.Printf("operator setup email user=%s: %v", userID, err)
		return link, false
	}
	return "", true
}

// handleAdminAccessControlSetUserGroup reassigns an admin to an access control group.
func (s *Server) handleAdminAccessControlSetUserGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		GroupID *string `json:"groupId"`
		Reason  string  `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reason := sanitizeText(req.Reason, 500)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Please give a reason. It is saved in the audit log.")
		return
	}
	var groupID *string
	if req.GroupID != nil && strings.TrimSpace(*req.GroupID) != "" {
		g := strings.TrimSpace(*req.GroupID)
		groupID = &g
	}
	if err := s.Store.SetUserAdminGroup(r.Context(), id, groupID); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "user.set_admin_group", "user", id, map[string]any{
		"groupId": groupID, "reason": reason,
	})
	s.alertAdminGroupChanged(r.Context(), id, groupID) // email_lifecycle_send.go
	perms, err := s.Store.AdminPermissions(r.Context(), id)
	if err != nil {
		log.Printf("set admin group: load permissions user=%s: %v", id, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"userId":           id,
		"adminGroupId":     groupID,
		"adminPermissions": nonNilStrings(perms),
	})
}

// RequirePermission returns an HTTP middleware ensuring the user has the required permission.
func (s *Server) RequirePermission(perm string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c := auth.FromContext(r.Context())
			if c == nil {
				writeErr(w, http.StatusUnauthorized, "Please sign in first.")
				return
			}
			u, err := s.Store.UserByID(r.Context(), c.Subject)
			if err != nil {
				storeErr(w, err)
				return
			}
			if u.Role != domain.RoleAdmin {
				writeErr(w, http.StatusForbidden, "This is only for admin accounts.")
				return
			}
			if !s.hasAdminPermission(r.Context(), u.ID, u.Email, perm) {
				writeErrCode(w, http.StatusForbidden, "permission_required", fmt.Sprintf("You need the %q permission for this. Ask a super-admin to give it to you.", perm))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
