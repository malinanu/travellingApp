package bgjobs

import "github.com/riverqueue/river"

// AttractionImport asks Gemini to propose visit details for up to Limit
// places in visitor categories that have none, and queues each proposal
// for staff review (place_visit_proposals; the worker is in
// internal/http/attraction_import.go). Nothing reaches the app until staff
// approve. Queued by an admin; at most one runs or waits at a time.
type AttractionImport struct {
	Limit int `json:"limit"`
}

func (AttractionImport) Kind() string { return "attraction.import" }

func (AttractionImport) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueDefault,
		// A retry only asks about places that still have no proposal.
		MaxAttempts: 2,
		UniqueOpts:  river.UniqueOpts{ByState: ActiveStates},
	}
}
