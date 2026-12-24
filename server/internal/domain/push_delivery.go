package domain

// PushDevice is one registered phone, as the push sender sees it.
type PushDevice struct {
	ID       string // user_push_tokens.id
	UserID   string
	Token    string
	Platform string
}

// Push delivery log statuses (push_delivery_log.status).
const (
	PushLogSent   = "sent"
	PushLogFailed = "failed"
	PushLogPruned = "pruned" // FCM said the device is gone; its token was deleted
)

// PushDeliveryLog is one device's outcome for one push.
type PushDeliveryLog struct {
	UserID    string
	VendorID  string // empty for pushes not about a vendor
	DeviceID  string
	Platform  string
	Kind      string
	Status    string
	ErrorCode string
}

// Traveller push categories. Each send to a traveller names one, and goes
// out only when that switch is on.
const (
	PushCategoryBookings    = "bookings"
	PushCategoryFlashSales  = "flash_sales"
	PushCategoryInspiration = "inspiration"
	PushCategoryNews        = "news"
)

// PushSettings are a traveller's push switches (user_push_settings).
type PushSettings struct {
	Bookings    bool `json:"bookings"`
	FlashSales  bool `json:"flashSales"`
	Inspiration bool `json:"inspirationReady"`
	News        bool `json:"news"`
}

// DefaultPushSettings applies until the traveller changes a switch:
// everything on. News is shown to travellers as "Offers & promotions"
// (admin push campaigns); the stored key stays "news".
func DefaultPushSettings() PushSettings {
	return PushSettings{Bookings: true, FlashSales: true, Inspiration: true, News: true}
}

// Allows reports whether a push of the given category may be sent. An
// empty or unknown category is not a traveller category and is allowed.
func (p PushSettings) Allows(category string) bool {
	switch category {
	case PushCategoryBookings:
		return p.Bookings
	case PushCategoryFlashSales:
		return p.FlashSales
	case PushCategoryInspiration:
		return p.Inspiration
	case PushCategoryNews:
		return p.News
	default:
		return true
	}
}
