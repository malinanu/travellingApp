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

// Author is one photo author Google says must be credited wherever the
// photo is shown (name, profile link and avatar).
type Author struct {
	Name     string `json:"name"`
	URI      string `json:"uri,omitempty"`
	PhotoURI string `json:"photoUri,omitempty"`
}

// LivePhoto is a place photo looked up fresh for one viewing. Google's
// terms allow storing only the place ID, so nothing here may be cached:
// URL is a short-lived Google address the app loads directly.
type LivePhoto struct {
	URL     string   `json:"url"`
	Width   int      `json:"width,omitempty"`
	Height  int      `json:"height,omitempty"`
	Authors []Author `json:"authors"`
}

// PlacePhoto looks up a place's first photo by its Google place ID and
// returns a fresh image address with the photo's author credit. It makes
// two calls: Place Details with only the photos field (the Essentials
// (IDs Only) tier) and one Place Photos call, which is the billed one.
// ErrNoResult means Google has no photo for the place.
func (c *Client) PlacePhoto(ctx context.Context, googlePlaceID string, maxWidth int) (LivePhoto, error) {
	googlePlaceID = strings.TrimSpace(googlePlaceID)
	if googlePlaceID == "" || strings.ContainsAny(googlePlaceID, "/?#") {
		return LivePhoto{}, ErrNoResult
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/places/"+url.PathEscape(googlePlaceID), nil)
	if err != nil {
		return LivePhoto{}, fmt.Errorf("googleplaces: place photo: build request: %w", err)
	}
	req.Header.Set("X-Goog-Api-Key", c.APIKey)
	req.Header.Set("X-Goog-FieldMask", "photos")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return LivePhoto{}, fmt.Errorf("googleplaces: place photo: %w", upstream.ScrubURL(err))
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return LivePhoto{}, ErrNoResult
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return LivePhoto{}, fmt.Errorf("googleplaces: place photo: HTTP %d: %s", res.StatusCode, upstream.Message(msg))
	}
	var details struct {
		Photos []struct {
			Name               string `json:"name"`
			WidthPx            int    `json:"widthPx"`
			HeightPx           int    `json:"heightPx"`
			AuthorAttributions []struct {
				DisplayName string `json:"displayName"`
				URI         string `json:"uri"`
				PhotoURI    string `json:"photoUri"`
			} `json:"authorAttributions"`
		} `json:"photos"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&details); err != nil {
		return LivePhoto{}, fmt.Errorf("googleplaces: place photo: decode details: %w", err)
	}
	if len(details.Photos) == 0 || details.Photos[0].Name == "" {
		return LivePhoto{}, ErrNoResult
	}
	first := details.Photos[0]
	uri, err := c.photoURI(ctx, first.Name, maxWidth)
	if err != nil {
		return LivePhoto{}, err
	}
	out := LivePhoto{URL: uri, Width: first.WidthPx, Height: first.HeightPx, Authors: []Author{}}
	for _, a := range first.AuthorAttributions {
		if strings.TrimSpace(a.DisplayName) == "" {
			continue
		}
		out.Authors = append(out.Authors, Author{Name: a.DisplayName, URI: httpsOnly(a.URI), PhotoURI: httpsOnly(a.PhotoURI)})
	}
	if maxWidth > 0 && out.Width > maxWidth {
		out.Height = out.Height * maxWidth / out.Width
		out.Width = maxWidth
	}
	return out, nil
}

// photoURI asks Places Photos for the image's address instead of its
// bytes (skipHttpRedirect), so the app loads it straight from Google and
// Spotto never holds a copy.
func (c *Client) photoURI(ctx context.Context, photoName string, maxWidth int) (string, error) {
	if maxWidth <= 0 {
		maxWidth = 800
	}
	u := fmt.Sprintf("%s/v1/%s/media?maxWidthPx=%d&skipHttpRedirect=true", c.BaseURL, photoName, maxWidth)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", fmt.Errorf("googleplaces: photo address: build request failed")
	}
	req.Header.Set("X-Goog-Api-Key", c.APIKey)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("googleplaces: photo address: %w", upstream.ScrubURL(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return "", fmt.Errorf("googleplaces: photo address: HTTP %d: %s", res.StatusCode, upstream.Message(msg))
	}
	var out struct {
		PhotoURI string `json:"photoUri"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out); err != nil {
		return "", fmt.Errorf("googleplaces: photo address: decode: %w", err)
	}
	if uri := httpsOnly(out.PhotoURI); uri != "" {
		return uri, nil
	}
	return "", fmt.Errorf("googleplaces: photo address: Google returned no usable address")
}

// httpsOnly keeps an address only when it is https (Google sometimes
// returns protocol-relative "//lh3..." avatar addresses, which it fixes).
func httpsOnly(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	}
	if !strings.HasPrefix(s, "https://") {
		return ""
	}
	return s
}
