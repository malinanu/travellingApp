package domain

import "time"

// AppConfig is the remote configuration the traveller app reads from
// GET /config on launch and when it comes back to the foreground. Admins
// change it from the admin panel's App config page.
type AppConfig struct {
	Android       AppPlatformConfig `json:"android"`
	IOS           AppPlatformConfig `json:"ios"`
	UpdateMessage string            `json:"updateMessage"`
	Maintenance   AppMaintenance    `json:"maintenance"`
	Flags         map[string]bool   `json:"flags"`
	Links         AppLinks          `json:"links"`
	VoiceSearch   AppVoiceSearch    `json:"voiceSearch"`
	AskAgain      AppAskAgain       `json:"askAgain"`
	UpdatedAt     *time.Time        `json:"updatedAt,omitempty"`
	UpdatedBy     string            `json:"updatedBy,omitempty"`

	// GuideProximity tunes the "You're at … play the audio guide?" prompt.
	GuideProximity AppGuideProximity `json:"guideProximity"`
}

// AppPlatformConfig holds one store's versions. Below MinVersion the app
// blocks with an update screen; below LatestVersion it shows a dismissible
// prompt. Empty means no check.
type AppPlatformConfig struct {
	MinVersion    string `json:"minVersion"`
	LatestVersion string `json:"latestVersion"`
	StoreURL      string `json:"storeUrl"`
}

// AppMaintenance puts the app behind a maintenance screen while Enabled.
type AppMaintenance struct {
	Enabled bool       `json:"enabled"`
	Message string     `json:"message"`
	EndsAt  *time.Time `json:"endsAt,omitempty"`
}

// AppLinks are the support and legal links the app shows in Profile.
type AppLinks struct {
	SupportEmail    string `json:"supportEmail"`
	SupportWhatsApp string `json:"supportWhatsApp"`
	SupportURL      string `json:"supportUrl"`
	PrivacyURL      string `json:"privacyUrl"`
	TermsURL        string `json:"termsUrl"`
}

// AppVoiceSearch tunes the talking search behind the mic in "Something
// else": the traveller says what they want, the assistant asks a few short
// follow-up questions, then searches.
type AppVoiceSearch struct {
	// MaxQuestions is the most follow-up questions it may ask before it
	// must search (VoiceMaxQuestionsMin..VoiceMaxQuestionsMax). Each one is
	// another model call, so it bounds the cost of one search.
	MaxQuestions int `json:"maxQuestions"`
}

// Voice search question limits. The upper bound keeps one search to a
// handful of model calls whatever an admin saves.
const (
	VoiceMaxQuestionsDefault = 3
	VoiceMaxQuestionsMin     = 1
	VoiceMaxQuestionsMax     = 5
)

// VoiceMaxQuestions is the saved question limit, or the default when it's
// unset or out of range.
func (c AppConfig) VoiceMaxQuestions() int {
	n := c.VoiceSearch.MaxQuestions
	if n < VoiceMaxQuestionsMin || n > VoiceMaxQuestionsMax {
		return VoiceMaxQuestionsDefault
	}
	return n
}

// AppAskAgain tunes how the app asks skipped onboarding questions again
// later (the "Want more nights like this?" style prompts). Zero means the
// default.
type AppAskAgain struct {
	// NotNowSnoozeDays is how long "Not now" hides a prompt.
	NotNowSnoozeDays int `json:"notNowSnoozeDays"`
	// MaxNotNow is how many "Not now" taps stop a prompt for good.
	MaxNotNow int `json:"maxNotNow"`
}

// Ask-again limits (spec section 4: "Not now hides a prompt for 14 days;
// after 3 Not now taps it never shows again").
const (
	AskAgainSnoozeDaysDefault = 14
	AskAgainSnoozeDaysMin     = 1
	AskAgainSnoozeDaysMax     = 90
	AskAgainMaxNotNowDefault  = 3
	AskAgainMaxNotNowMin      = 1
	AskAgainMaxNotNowMax      = 10
)

// AskAgainLimits is the saved ask-again settings, each falling back to its
// default when unset or out of range.
func (c AppConfig) AskAgainLimits() AppAskAgain {
	out := c.AskAgain
	if out.NotNowSnoozeDays < AskAgainSnoozeDaysMin || out.NotNowSnoozeDays > AskAgainSnoozeDaysMax {
		out.NotNowSnoozeDays = AskAgainSnoozeDaysDefault
	}
	if out.MaxNotNow < AskAgainMaxNotNowMin || out.MaxNotNow > AskAgainMaxNotNowMax {
		out.MaxNotNow = AskAgainMaxNotNowDefault
	}
	return out
}

// AppFeatureFlag is one switch admins can turn off without a release. The
// API enforces each one as well, so older app builds are covered too.
type AppFeatureFlag struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Default     bool   `json:"default"`
}

// Feature flag keys.
const (
	FlagLocalGuide       = "local_guide"
	FlagInspirationBoard = "inspiration_board"
	FlagBookings         = "bookings"
	// FlagPostVisitFeedback is the "How was …?" card after a visit.
	FlagPostVisitFeedback = "post_visit_feedback"
	// FlagVoiceSearch is the talking search behind the "Something else" mic.
	FlagVoiceSearch = "voice_search"
	// FlagGuideProximity is the prompt to play an audio guide when the
	// traveller is at one of its places.
	FlagGuideProximity = "guide_proximity"
	// FlagDealUsedQuestion is "Did you use this deal?" later the same day
	// after a coupon is claimed (Deals 4/8).
	FlagDealUsedQuestion = "deal_used_question"
)

// AppFeatureFlags is the catalog of flags. Only these keys can be saved.
var AppFeatureFlags = []AppFeatureFlag{
	{Key: FlagLocalGuide, Label: "Local Guide chat", Description: "The AI Local Guide. When off, travellers can't start or continue a chat.", Default: true},
	{Key: FlagInspirationBoard, Label: "Spots from shared links", Description: "Turning shared reels and links into saved spots. When off, no new links are processed; saved ones stay.", Default: true},
	{Key: FlagBookings, Label: "New bookings", Description: "Booking experiences in the app. When off, no new bookings or payments start; existing bookings can still be viewed and cancelled.", Default: true},
	{Key: FlagPostVisitFeedback, Label: "Post-visit feedback", Description: "The \"How was …?\" card an hour after a deal is redeemed or a reservation starts. When off, the app stops asking; answers already given still count.", Default: true},
	{Key: FlagVoiceSearch, Label: "Voice search conversation", Description: "Tapping the mic in \"Something else\" starts a short spoken chat: a few questions, then matching places. Uses the AI model on every turn. When off, the mic just fills in the text box as before.", Default: true},
	{Key: FlagDealUsedQuestion, Label: "\"Did you use this deal?\"", Description: "Later the same day a coupon is claimed (2 hours after, or when its time window ends), the app asks the customer whether they used it, inside the post-visit card when there is one. The answer is shown to vendors next to staff scans; it never counts as a scanned visit and never blocks the discount. When off, the app stops asking.", Default: true},
	{Key: FlagGuideProximity, Label: "Audio guide nearby prompt", Description: "\"You're at … play the audio guide?\" when a traveller with Nearby alerts on reaches a guide's place: a banner while the app is open, a notification when it's closed. Worked out on the phone; the location isn't sent. When off, no guide prompts.", Default: true},
}

// FlagOn reports whether a flag is on, falling back to its catalog default.
func (c AppConfig) FlagOn(key string) bool {
	if v, ok := c.Flags[key]; ok {
		return v
	}
	for _, f := range AppFeatureFlags {
		if f.Key == key {
			return f.Default
		}
	}
	return true
}
