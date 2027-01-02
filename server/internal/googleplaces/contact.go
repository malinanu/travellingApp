package googleplaces

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spotto/server/internal/upstream"
)

// contactFieldMask asks Place Details (New) for the phone and website
// only. These fields put the call on the Place Details Enterprise SKU;
// asking for nothing else keeps it from adding any other field's cost.
const contactFieldMask = "nationalPhoneNumber,internationalPhoneNumber,websiteUri"

// Contact is a place's phone and website, looked up fresh for one tap.
// Google's terms allow storing only the place ID, so nothing here may be
// cached: the caller hands it straight to the app and drops it.
type Contact struct {
	Phone   string `json:"phone"`
	Website string `json:"website"`
}

// PlaceContact looks up a place's phone number and website by its Google
// place ID in one Place Details (New) call. The international number is
// preferred, so it dials from a foreign SIM too; the national one is the
// fallback. ErrNoResult means Google doesn't know the place.
func (c *Client) PlaceContact(ctx context.Context, googlePlaceID string) (Contact, error) {
	googlePlaceID = strings.TrimSpace(googlePlaceID)
	if googlePlaceID == "" || strings.ContainsAny(googlePlaceID, "/?#") {
		return Contact{}, ErrNoResult
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/places/"+url.PathEscape(googlePlaceID), nil)
	if err != nil {
		return Contact{}, fmt.Errorf("googleplaces: place contact: build request: %w", err)
	}
	req.Header.Set("X-Goog-Api-Key", c.APIKey)
	req.Header.Set("X-Goog-FieldMask", contactFieldMask)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return Contact{}, fmt.Errorf("googleplaces: place contact: %w", upstream.ScrubURL(err))
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return Contact{}, ErrNoResult
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return Contact{}, fmt.Errorf("googleplaces: place contact: HTTP %d: %s", res.StatusCode, upstream.Message(msg))
	}
	var out struct {
		NationalPhoneNumber      string `json:"nationalPhoneNumber"`
		InternationalPhoneNumber string `json:"internationalPhoneNumber"`
		WebsiteURI               string `json:"websiteUri"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return Contact{}, fmt.Errorf("googleplaces: place contact: decode: %w", err)
	}
	phone := strings.TrimSpace(out.InternationalPhoneNumber)
	if phone == "" {
		phone = strings.TrimSpace(out.NationalPhoneNumber)
	}
	return Contact{Phone: phone, Website: webOnly(out.WebsiteURI)}, nil
}

// webOnly keeps a website only when it is an http(s) address, so the app
// never opens another kind of link from Google's data.
func webOnly(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return raw
}
