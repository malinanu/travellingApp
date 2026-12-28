package gemini

import "testing"

func TestBaseURLMovesEveryEndpoint(t *testing.T) {
	google := &Client{}
	if got := google.endpoint(embedEndpointFmt, "m"); got != "https://generativelanguage.googleapis.com/v1beta/models/m:batchEmbedContents" {
		t.Fatalf("default embed endpoint = %q", got)
	}
	fake := &Client{BaseURL: "http://127.0.0.1:9999/"}
	for name, got := range map[string]string{
		"embed":    fake.endpoint(embedEndpointFmt, "m"),
		"generate": fake.endpoint(generateEndpointFmt, "m"),
		"chat":     fake.at(chatEndpoint),
		"files":    fake.at(filesBaseURL) + "/v1beta/files/x",
	} {
		if len(got) < 22 || got[:22] != "http://127.0.0.1:9999/" {
			t.Errorf("%s endpoint = %q, want it on the base URL", name, got)
		}
	}
}
