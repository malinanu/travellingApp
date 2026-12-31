package domain

import "time"

// Core engine event log (spec section 10, "Event logging"; migration 196).
// Each event is stored with user, place, vendor, the vendor mode that was
// on at that moment, and time, and only for travellers with "Usage
// analytics" on.

// Engine event kinds.
const (
	EngineImpression         = "impression"
	EngineOpenVendor         = "open_vendor"
	EngineSave               = "save"
	EngineDirectionsTap      = "directions_tap"
	EngineReservation        = "reservation"
	EngineQRRedeem           = "qr_redeem"
	EngineChipChange         = "chip_change"
	EngineOverrideSet        = "override_set"
	EngineOverrideRemoved    = "override_removed"
	EngineSomethingElseQuery = "something_else_query"
	EngineFeedbackSubmitted  = "feedback_submitted"
	EnginePromptShown        = "prompt_shown"
	EnginePromptAccepted     = "prompt_accepted"
	EnginePromptDismissed    = "prompt_dismissed"
	// EngineDwell is how long the traveller stayed at a saved place
	// (nearby-alert geofence enter to exit), data {"minutes": n}. Kept
	// only with "Learn my taste" on (migration 216).
	EngineDwell = "dwell"
	// EnginePass is a traveller with "Learn my taste" on coming near a
	// watched place and leaving within a few minutes (migration 218):
	// only the place, for the vendor "People passing by" counts.
	EnginePass = "pass"
)

// EngineClientKinds are the kinds the app reports itself
// (POST /me/engine-events). The rest are written by the server where the
// action happens (a save, a booking, a QR redeem, a feedback answer, a
// drawer open or directions tap from POST /analytics/events), so they
// can't be double counted or made up.
var EngineClientKinds = map[string]bool{
	EngineImpression:         true,
	EngineChipChange:         true,
	EngineOverrideSet:        true,
	EngineOverrideRemoved:    true,
	EngineSomethingElseQuery: true,
	EnginePromptShown:        true,
	EnginePromptAccepted:     true,
	EnginePromptDismissed:    true,
	EngineDwell:              true,
	EnginePass:               true,
}

// EngineEvent is one logged event. VendorID and ModeID are filled by the
// store from the place (and the vendor's modes at At) when left empty.
type EngineEvent struct {
	UserID       string
	Kind         string
	PlaceID      string
	VendorID     string
	ModeID       string
	MatchPercent *int
	Data         map[string]any
	At           time.Time
}
