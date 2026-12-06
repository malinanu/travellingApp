package domain

import "time"

// Ad campaign objectives.
const (
	AdObjectiveVendor = "vendor" // promote the advertiser's own venue
	AdObjectiveOffer  = "offer"  // promote one of the advertiser's offers
	AdObjectiveBrand  = "brand"  // a brand pointing to the venues that carry it
)

// Ad campaign statuses.
const (
	AdDraft          = "draft"
	AdPendingReview  = "pending_review"
	AdPendingPayment = "pending_payment"
	AdScheduled      = "scheduled"
	AdLive           = "live"
	AdPaused         = "paused"
	AdEnded          = "ended"
	AdRejected       = "rejected"
)

// Ad placements: where in the app an ad can show.
const (
	AdPlacementSpotsFeed = "spots_feed"
	AdPlacementSearch    = "search"
	AdPlacementDiscover  = "discover"
)

// AdPlacements is every valid placement.
var AdPlacements = map[string]bool{AdPlacementSpotsFeed: true, AdPlacementSearch: true, AdPlacementDiscover: true}

// AdCTAs are the button labels an advertiser may pick.
var AdCTAs = map[string]bool{"View": true, "Get offer": true, "Directions": true, "Book": true}

// AdMaxVideoSeconds caps a video creative's length.
const AdMaxVideoSeconds = 15

type AdCampaign struct {
	ID                 string     `json:"id"`
	AdvertiserVendorID string     `json:"advertiserVendorId"`
	AdvertiserName     string     `json:"advertiserName,omitempty"`
	Name               string     `json:"name"`
	Objective          string     `json:"objective"`
	OfferID            *string    `json:"offerId,omitempty"`
	Status             string     `json:"status"`
	RejectReason       string     `json:"rejectReason,omitempty"`
	StartsAt           time.Time  `json:"startsAt"`
	EndsAt             time.Time  `json:"endsAt"`
	Placements         []string   `json:"placements"`
	Keywords           []string   `json:"keywords"`
	CategoryIDs        []string   `json:"categoryIds"`
	RegionIDs          []string   `json:"regionIds"`
	TotalImpressions   int        `json:"totalImpressions"`
	DailyImpressionCap int        `json:"dailyImpressionCap"`
	ImpressionsServed  int        `json:"impressionsServed"`
	Clicks             int        `json:"clicks"`
	AdultsOnly         bool       `json:"adultsOnly"`
	PriceMinor         int64      `json:"priceMinor"`
	Currency           string     `json:"currency"`
	PaidAt             *time.Time `json:"paidAt,omitempty"`
	PaymentRef         string     `json:"paymentRef,omitempty"`
	ReviewedBy         string     `json:"reviewedBy,omitempty"`
	ReviewedAt         *time.Time `json:"reviewedAt,omitempty"`
	CreatedBy          string     `json:"createdBy"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`

	Creatives []AdCreative `json:"creatives"`
	Venues    []AdVenue    `json:"venues"`
}

type AdCreative struct {
	ID         string    `json:"id"`
	CampaignID string    `json:"campaignId"`
	Kind       string    `json:"kind"` // image | video
	MediaURL   string    `json:"mediaUrl"`
	PosterURL  string    `json:"posterUrl,omitempty"`
	Headline   string    `json:"headline"`
	Body       string    `json:"body"`
	CTA        string    `json:"cta"`
	DurationS  int       `json:"durationS,omitempty"`
	Sort       int       `json:"sort"`
	CreatedAt  time.Time `json:"createdAt"`
}

// AdVenue is one venue a campaign points to. For a served ad, PlaceID,
// Lat/Lng and DistanceKm are filled in from the venue's place.
type AdVenue struct {
	VendorID   string     `json:"vendorId"`
	Name       string     `json:"name"`
	Town       string     `json:"town,omitempty"`
	OfferNote  string     `json:"offerNote,omitempty"`
	OptedOutAt *time.Time `json:"optedOutAt,omitempty"`
	PlaceID    string     `json:"placeId,omitempty"`
	Lat        float64    `json:"lat,omitempty"`
	Lng        float64    `json:"lng,omitempty"`
	DistanceKm *float64   `json:"distanceKm,omitempty"`
	Deal       string     `json:"deal,omitempty"`
	OpenNow    *bool      `json:"openNow,omitempty"`
}

// AdDay is one day of a campaign's counters.
type AdDay struct {
	Day         string `json:"day"`
	Impressions int    `json:"impressions"`
	Clicks      int    `json:"clicks"`
	VideoViews  int    `json:"videoViews"`
	Hides       int    `json:"hides"`
}

// AdPricing is what ads cost, edited by admins (platform_settings).
type AdPricing struct {
	Currency string `json:"currency"`
	// CPMMinor is the price per 1,000 impressions for each placement.
	CPMMinor map[string]int64 `json:"cpmMinor"`
	// VideoSurchargeBps is added for a campaign with a video creative.
	VideoSurchargeBps int   `json:"videoSurchargeBps"`
	MinSpendMinor     int64 `json:"minSpendMinor"`
	MinImpressions    int   `json:"minImpressions"`
}

// DefaultAdPricing is used until an admin saves pricing.
func DefaultAdPricing() AdPricing {
	return AdPricing{
		Currency: "LKR",
		CPMMinor: map[string]int64{
			AdPlacementSpotsFeed: 40000, // LKR 400 per 1,000
			AdPlacementSearch:    60000,
			AdPlacementDiscover:  80000,
		},
		VideoSurchargeBps: 2500,
		MinSpendMinor:     200000, // LKR 2,000
		MinImpressions:    1000,
	}
}

// Quote is the price of a campaign: impressions at the dearest of its
// placements' CPMs, plus the video surcharge, and at least the minimum.
func (p AdPricing) Quote(impressions int, placements []string, hasVideo bool) int64 {
	var cpm int64
	for _, pl := range placements {
		if c := p.CPMMinor[pl]; c > cpm {
			cpm = c
		}
	}
	price := (int64(impressions)*cpm + 999) / 1000
	if hasVideo {
		price += price * int64(p.VideoSurchargeBps) / 10000
	}
	if price < p.MinSpendMinor {
		price = p.MinSpendMinor
	}
	return price
}

// ServedAd is an ad as the app receives it.
type ServedAd struct {
	CampaignID     string     `json:"campaignId"`
	Objective      string     `json:"objective"`
	AdvertiserName string     `json:"advertiserName"`
	Placement      string     `json:"placement"`
	Creative       AdCreative `json:"creative"`
	OfferID        *string    `json:"offerId,omitempty"`
	// Venues are the campaign's venues nearest first (up to 5);
	// NearestVenue is the first of them, the default tap target.
	Venues       []AdVenue `json:"venues"`
	NearestVenue *AdVenue  `json:"nearestVenue,omitempty"`
}
