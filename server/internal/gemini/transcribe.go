package gemini

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// Audio guide transcription: Gemini listens to a recording (or one window
// of it) and returns timed lines as structured JSON. The server's River
// job (internal/http/transcript_job.go) cuts long recordings into pieces
// first, so one call covers at most a few minutes of speech.

// DefaultTranscribeModel listens to audio guides. Google's dedicated
// gemini-3.5-transcribe model doesn't list Sinhala or Tamil among its
// languages, so a general multimodal model does the job; Flash-Lite is
// stable, takes audio, and costs about a tenth as much per hour as Flash.
// GEMINI_TRANSCRIBE_MODEL overrides it (e.g. gemini-3.8-flash if reviewers
// find Sinhala lines need too many corrections).
const DefaultTranscribeModel = "gemini-3.5-flash-lite"

// TranscriptLine is one spoken line, timed in seconds.
type TranscriptLine struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

// Transcript is Gemini's answer for one call.
type Transcript struct {
	Language string           `json:"language"`
	Lines    []TranscriptLine `json:"segments"`
}

// TranscribeRequest is one call: inline audio bytes (a piece small enough
// to send in the request) or an uploaded file, optionally only the window
// [From, To) of it.
type TranscribeRequest struct {
	Model    string // DefaultTranscribeModel when ""
	Data     []byte
	FileURI  string
	MimeType string
	// Duration is the length of what Data or FileURI holds, in seconds.
	Duration float64
	// From and To pick a window of a longer file; To 0 means all of it.
	// Times in the answer are then from the start of the whole file.
	From, To float64
	// Language is the recording's main language when already known (from
	// an earlier piece), as an ISO 639-1 code.
	Language string
}

// ErrRejected means Gemini refused this audio itself (bad or unreadable
// file, blocked content, answer cut off): trying again won't help.
var ErrRejected = errors.New("gemini: refused this recording")

// InlineAudioLimit is the largest audio piece sent inside the request: its
// base64 form has to stay under the API's 20 MB request cap.
const InlineAudioLimit = 14 << 20

const transcribePrompt = `This is a recording of a travel audio guide, usually about Sri Lanka.
Transcribe everything that is said, word for word. The speech may be in Sinhala, Tamil or English, or a mix.
- Write each language in its own script: Sinhala in Sinhala script, Tamil in Tamil script, English in Latin letters. Never translate or transliterate. Keep place and people names as spoken.
- Split the speech into short lines of one sentence or phrase, at most about 30 words each, in the order spoken.
- start and end are seconds (with decimals) from %s.
- Leave out music, silence and other sounds. If nobody speaks, return an empty segments list.
- language is the ISO 639-1 code of the main language spoken (si, ta, en, ...).`

var transcriptSchema = map[string]any{
	"type": "OBJECT",
	"properties": map[string]any{
		"language": map[string]any{"type": "STRING"},
		"segments": map[string]any{
			"type": "ARRAY",
			"items": map[string]any{
				"type": "OBJECT",
				"properties": map[string]any{
					"start": map[string]any{"type": "NUMBER"},
					"end":   map[string]any{"type": "NUMBER"},
					"text":  map[string]any{"type": "STRING"},
				},
				"required": []string{"start", "end", "text"},
			},
		},
	},
	"required": []string{"language", "segments"},
}

// clock writes seconds as H:MM:SS (or MM:SS under an hour), the form the
// Gemini docs use to point at part of a recording.
func clock(sec float64) string {
	s := int(math.Round(sec))
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

func transcribeText(req TranscribeRequest) string {
	var b strings.Builder
	if req.To > 0 {
		fmt.Fprintf(&b, transcribePrompt, "the start of the whole recording")
		fmt.Fprintf(&b, "\n\nThe recording is %s long. Only transcribe the speech from %s to %s (%.0f to %.0f seconds); skip everything before and after.",
			clock(req.Duration), clock(req.From), clock(req.To), req.From, req.To)
	} else {
		fmt.Fprintf(&b, transcribePrompt, "the start of this audio")
		if req.Duration > 0 {
			fmt.Fprintf(&b, "\n\nThis audio is %.1f seconds long.", req.Duration)
		}
	}
	if req.Language != "" {
		fmt.Fprintf(&b, "\nThe recording is mostly in language %q.", req.Language)
	}
	return b.String()
}

// Transcribe asks Gemini for the lines spoken in one piece or window.
func (c *Client) Transcribe(ctx context.Context, req TranscribeRequest) (Transcript, *Usage, error) {
	if req.Model == "" {
		req.Model = DefaultTranscribeModel
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	var audio map[string]any
	switch {
	case req.FileURI != "":
		audio = map[string]any{"file_data": map[string]string{"mime_type": req.MimeType, "file_uri": req.FileURI}}
	case len(req.Data) > 0 && len(req.Data) <= InlineAudioLimit:
		audio = map[string]any{"inline_data": map[string]string{
			"mime_type": req.MimeType,
			"data":      base64.StdEncoding.EncodeToString(req.Data),
		}}
	default:
		return Transcript{}, nil, fmt.Errorf("gemini: transcribe: %d bytes of audio, want 1 to %d (or a file)", len(req.Data), InlineAudioLimit)
	}
	body, err := json.Marshal(map[string]any{
		"contents": []any{map[string]any{"role": "user", "parts": []any{audio, map[string]any{"text": transcribeText(req)}}}},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"responseSchema":   transcriptSchema,
			"temperature":      0,
			"maxOutputTokens":  32768,
		},
	})
	if err != nil {
		return Transcript{}, nil, err
	}
	res, err := post(ctx, fmt.Sprintf(generateEndpointFmt, req.Model), body, c.apiKey)
	if err != nil {
		return Transcript{}, nil, fmt.Errorf("gemini: transcribe request: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		err := upstreamError("transcribe", res)
		if res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusRequestEntityTooLarge {
			err = fmt.Errorf("%w: %w", ErrRejected, err)
		}
		return Transcript{}, nil, err
	}
	return decodeTranscript(res.Body)
}

func decodeTranscript(r io.Reader) (Transcript, *Usage, error) {
	var raw struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		PromptFeedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
			TotalTokenCount      int `json:"totalTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return Transcript{}, nil, fmt.Errorf("gemini: decode transcript: %w", err)
	}
	usage := &Usage{
		PromptTokens:     raw.UsageMetadata.PromptTokenCount,
		CompletionTokens: raw.UsageMetadata.CandidatesTokenCount,
		TotalTokens:      raw.UsageMetadata.TotalTokenCount,
	}
	if raw.PromptFeedback.BlockReason != "" {
		return Transcript{}, usage, fmt.Errorf("%w: blocked (%s)", ErrRejected, raw.PromptFeedback.BlockReason)
	}
	if len(raw.Candidates) == 0 {
		return Transcript{}, usage, errors.New("gemini: transcribe: no answer")
	}
	cand := raw.Candidates[0]
	switch cand.FinishReason {
	case "", "STOP":
	case "MAX_TOKENS":
		return Transcript{}, usage, fmt.Errorf("%w: the transcript was longer than one answer can hold", ErrRejected)
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII":
		return Transcript{}, usage, fmt.Errorf("%w: stopped (%s)", ErrRejected, cand.FinishReason)
	default:
		return Transcript{}, usage, fmt.Errorf("gemini: transcribe stopped early (%s)", cand.FinishReason)
	}
	var sb strings.Builder
	for _, p := range cand.Content.Parts {
		if !p.Thought {
			sb.WriteString(p.Text)
		}
	}
	t, err := ParseTranscript(sb.String())
	return t, usage, err
}

// ParseTranscript reads Gemini's JSON answer. Lines are trimmed, empty
// ones dropped; timings are left for the caller to check against the
// piece it sent.
func ParseTranscript(text string) (Transcript, error) {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	var t Transcript
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &t); err != nil {
		return Transcript{}, fmt.Errorf("gemini: parse transcript: %w", err)
	}
	kept := t.Lines[:0]
	for _, l := range t.Lines {
		l.Text = strings.Join(strings.Fields(l.Text), " ")
		if l.Text != "" {
			kept = append(kept, l)
		}
	}
	t.Lines = kept
	t.Language = strings.ToLower(strings.TrimSpace(t.Language))
	return t, nil
}

// UploadAudio sends a recording too big to go inline through the Files
// API; DeleteFile removes it again (Gemini deletes files by itself after
// 48 hours anyway).
func (c *Client) UploadAudio(ctx context.Context, data []byte, mimeType string) (name, uri string, err error) {
	f, err := c.uploadFile(ctx, data, mimeType)
	return f.Name, f.URI, err
}

// DeleteFile removes an uploaded file (best effort).
func (c *Client) DeleteFile(ctx context.Context, name string) { c.deleteFile(ctx, name) }
