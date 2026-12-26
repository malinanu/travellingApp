package domain

import "time"

// Help centre FAQ entries and versioned legal documents, edited in the
// admin panel's Help centre & legal page.

const (
	HelpAudienceTraveller = "traveller"
	HelpAudienceVendor    = "vendor"
)

// HelpAudiences lists the audiences an FAQ entry can be for.
var HelpAudiences = []string{HelpAudienceTraveller, HelpAudienceVendor}

// HelpTranslation is one language's copy of an FAQ entry.
type HelpTranslation struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// HelpArticle is one FAQ entry. Answer is markdown.
type HelpArticle struct {
	ID           string                     `json:"id"`
	Audience     string                     `json:"audience"`
	Category     string                     `json:"category"`
	Question     string                     `json:"question"`
	Answer       string                     `json:"answer"`
	SortOrder    int                        `json:"sortOrder"`
	Active       bool                       `json:"active"`
	Translations map[string]HelpTranslation `json:"translations"`
	CreatedAt    time.Time                  `json:"createdAt"`
	UpdatedAt    time.Time                  `json:"updatedAt"`
	UpdatedBy    string                     `json:"updatedBy"`
}

// Localized returns the question and answer in lang, falling back to the
// English text for a language with no (complete) translation.
func (a HelpArticle) Localized(lang string) (question, answer string) {
	if t, ok := a.Translations[lang]; ok && t.Question != "" && t.Answer != "" {
		return t.Question, t.Answer
	}
	return a.Question, a.Answer
}

const (
	LegalTerms       = "terms"
	LegalPrivacy     = "privacy"
	LegalVendorTerms = "vendor_terms"
)

// LegalDocTypes lists the legal documents, in the order the admin page
// shows them.
var LegalDocTypes = []string{LegalTerms, LegalPrivacy, LegalVendorTerms}

// LegalDocLabel is the name an admin or user sees for a document type.
func LegalDocLabel(docType string) string {
	switch docType {
	case LegalTerms:
		return "Terms of use"
	case LegalPrivacy:
		return "Privacy policy"
	case LegalVendorTerms:
		return "Vendor terms"
	}
	return docType
}

// IsLegalDocType reports whether t is a known document type.
func IsLegalDocType(t string) bool {
	for _, k := range LegalDocTypes {
		if k == t {
			return true
		}
	}
	return false
}

// LegalDocForRole is the document a user of this role must accept, or ""
// when the role accepts none (admins). The privacy policy is shown, not
// accepted.
func LegalDocForRole(role Role) string {
	switch role {
	case RoleTraveller:
		return LegalTerms
	case RoleVendor:
		return LegalVendorTerms
	}
	return ""
}

// LegalDocument is one version of a legal document. It is a draft until
// PublishedAt is set; published versions are never changed.
type LegalDocument struct {
	ID          string     `json:"id"`
	Type        string     `json:"type"`
	Version     int        `json:"version"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	ChangeNote  string     `json:"changeNote"`
	PublishedAt *time.Time `json:"publishedAt"`
	PublishedBy string     `json:"publishedBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	UpdatedBy   string     `json:"updatedBy"`
}
