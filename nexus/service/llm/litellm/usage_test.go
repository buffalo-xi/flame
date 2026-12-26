package litellm

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"flame/nexus/service/llm/gateway"
)

func TestBuildChatRequestRequestsStreamUsage(t *testing.T) {
	g := New("http://example.invalid", "k", nil)
	streamReq := g.buildChatRequest(gateway.ModelInput{GatewayModel: "m"}, nil, nil, true)
	opts, ok := streamReq["stream_options"].(map[string]any)
	if !ok || opts["include_usage"] != true {
		t.Fatalf("stream request must ask for include_usage, got %#v", streamReq["stream_options"])
	}
	nonStream := g.buildChatRequest(gateway.ModelInput{GatewayModel: "m"}, nil, nil, false)
	if _, exists := nonStream["stream_options"]; exists {
		t.Fatalf("non-stream request must not carry stream_options: %#v", nonStream["stream_options"])
	}
}

func TestReadSSEStreamCapturesTrailingUsage(t *testing.T) {
	sse := "" +
		`data: {"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}` + "\n\n" +
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n" +
		`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}` + "\n\n" +
		"data: [DONE]\n\n"
	g := New("http://example.invalid", "k", nil)
	ch := make(chan gateway.StreamChunk, 32)
	go g.readSSEStream(io.NopCloser(strings.NewReader(sse)), ch)

	var content string
	var usage *gateway.Usage
	done := false
	for c := range ch {
		content += c.Content
		if c.Usage != nil {
			usage = c.Usage
		}
		if c.Done {
			done = true
		}
	}
	if content != "hi" || !done {
		t.Fatalf("content=%q done=%v", content, done)
	}
	if usage == nil || usage.PromptTokens != 3 || usage.CompletionTokens != 2 || usage.TotalTokens != 5 || usage.Source != "provider" {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestGenerateReturnsProviderUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 4, "total_tokens": 15},
		})
	}))
	defer srv.Close()
	g := New(srv.URL, "k", nil)
	resp, err := g.Generate(t.Context(), gateway.ModelInput{GatewayModel: "m"}, []gateway.Message{{Role: "user", Content: "hi"}}, nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Content != "ok" || resp.Usage == nil || resp.Usage.PromptTokens != 11 || resp.Usage.CompletionTokens != 4 {
		t.Fatalf("unexpected response: %+v usage=%+v", resp, resp.Usage)
	}
}
