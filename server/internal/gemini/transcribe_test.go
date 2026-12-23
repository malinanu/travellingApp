package gemini

import (
	"errors"
	"strings"
	"testing"
)

func TestParseTranscript(t *testing.T) {
	got, err := ParseTranscript("```json\n" + `{"language":" SI ","segments":[
		{"start":0.5,"end":3.2,"text":"  ආයුබෝවන්,   සිගිරියට "},
		{"start":3.2,"end":4,"text":"   "},
		{"start":4,"end":7.5,"text":"Welcome to Sigiriya."}]}` + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	if got.Language != "si" {
		t.Errorf("language = %q, want si", got.Language)
	}
	if len(got.Lines) != 2 || got.Lines[0].Text != "ආයුබෝවන්, සිගිරියට" || got.Lines[1].Start != 4 {
		t.Errorf("lines = %+v", got.Lines)
	}
}

func TestDecodeTranscript(t *testing.T) {
	ok := `{"candidates":[{"content":{"parts":[{"text":"{\"language\":\"ta\",\"segments\":[{\"start\":1,\"end\":2,\"text\":\"வணக்கம்\"}]}"}]},"finishReason":"STOP"}],
		"usageMetadata":{"promptTokenCount":19200,"candidatesTokenCount":40,"totalTokenCount":19240}}`
	tr, usage, err := decodeTranscript(strings.NewReader(ok))
	if err != nil {
		t.Fatal(err)
	}
	if tr.Language != "ta" || len(tr.Lines) != 1 || usage.PromptTokens != 19200 || usage.CompletionTokens != 40 {
		t.Errorf("got %+v %+v", tr, usage)
	}

	for name, body := range map[string]string{
		"cut off": `{"candidates":[{"content":{"parts":[{"text":"{\"lang"}]},"finishReason":"MAX_TOKENS"}]}`,
		"blocked": `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`,
		"safety":  `{"candidates":[{"finishReason":"SAFETY"}]}`,
	} {
		if _, _, err := decodeTranscript(strings.NewReader(body)); !errors.Is(err, ErrRejected) {
			t.Errorf("%s: want ErrRejected, got %v", name, err)
		}
	}
	// An empty answer is worth another try, not a permanent failure.
	if _, _, err := decodeTranscript(strings.NewReader(`{"candidates":[]}`)); err == nil || errors.Is(err, ErrRejected) {
		t.Errorf("empty answer: got %v", err)
	}
}

func TestTranscribePrompt(t *testing.T) {
	whole := transcribeText(TranscribeRequest{Duration: 600, Language: "si"})
	if !strings.Contains(whole, "from the start of this audio") || !strings.Contains(whole, `"si"`) {
		t.Errorf("piece prompt: %s", whole)
	}
	win := transcribeText(TranscribeRequest{Duration: 5400, From: 600, To: 1200})
	for _, want := range []string{"1:30:00 long", "from 10:00 to 20:00", "600 to 1200 seconds", "start of the whole recording"} {
		if !strings.Contains(win, want) {
			t.Errorf("window prompt is missing %q:\n%s", want, win)
		}
	}
}
