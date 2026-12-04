package gemini

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// GenerateTTS translates (when needed) and synthesizes natural spoken audio
// for a content transcript in targetLang using Gemini audio output. Returns
// the raw audio bytes and MIME type.
func (c *Client) GenerateTTS(ctx context.Context, transcript, targetLang string) ([]byte, string, error) {
	text := strings.TrimSpace(transcript)
	if text == "" {
		return nil, "", fmt.Errorf("gemini: empty transcript")
	}

	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	promptText := fmt.Sprintf(
		"Read the following travel audio guide aloud naturally in language %q. "+
			"Translate it into %q if it is in another language, keeping place names accurate.\n\n%s",
		targetLang, targetLang, text,
	)

	reqBody := map[string]any{
		"contents": []any{map[string]any{
			"parts": []any{map[string]any{"text": promptText}},
		}},
		"generationConfig": map[string]any{
			"responseModalities": []string{"AUDIO"},
		},
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", err
	}

	res, err := post(ctx, fmt.Sprintf(generateEndpointFmt, c.ChatModel), body, c.apiKey)
	if err != nil {
		return nil, "", fmt.Errorf("gemini tts: request: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "", upstreamError("tts", res)
	}

	var raw struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData *struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(res.Body).Decode(&raw); err != nil {
		return nil, "", fmt.Errorf("gemini tts: decode: %w", err)
	}
	for _, cand := range raw.Candidates {
		for _, part := range cand.Content.Parts {
			if part.InlineData != nil && part.InlineData.Data != "" {
				audioBytes, err := base64.StdEncoding.DecodeString(part.InlineData.Data)
				if err != nil {
					return nil, "", fmt.Errorf("gemini tts: decode audio: %w", err)
				}
				mime := part.InlineData.MimeType
				if mime == "" {
					mime = "audio/wav"
				}
				return audioBytes, mime, nil
			}
		}
	}
	return nil, "", fmt.Errorf("gemini tts: no audio returned")
}
