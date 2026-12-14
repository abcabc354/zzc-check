package probe

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestProbeOpenAIStreamPass(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"model\":\"gpt-test\",\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"deadbeef\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"model\":\"gpt-test\",\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":4}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer ts.Close()

	res := Run(context.Background(), Options{
		Endpoint:     ts.URL,
		Protocol:     "openai",
		Model:        "gpt-test",
		APIKey:       "test-dummy-token",
		Stream:       true,
		Timeout:      5 * time.Second,
		AllowPrivate: true,
		Nonce:        "deadbeef",
	})

	if !res.OK || res.Attribution != AttrOK {
		t.Fatalf("expected OK, got %+v", res)
	}
	if !res.StreamDone || !res.NonceMatched || res.TTFTMs == nil {
		t.Fatalf("unexpected streaming fields: %+v", res)
	}
	if res.InputTokens == nil || *res.InputTokens != 12 || res.OutputTokens == nil || *res.OutputTokens != 4 {
		t.Fatalf("unexpected usage: %+v", res)
	}
}

func TestProbeDetectsHTTP200StreamError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"error\":{\"message\":\"upstream overloaded\"}}\n\n")
	}))
	defer ts.Close()

	res := Run(context.Background(), Options{
		Endpoint:     ts.URL,
		Protocol:     "openai",
		Model:        "gpt-test",
		APIKey:       "test-dummy-token",
		Stream:       true,
		AllowPrivate: true,
		Nonce:        "deadbeef",
	})

	if res.OK || res.Attribution != AttrUpstreamStreamError {
		t.Fatalf("expected upstream_stream_error, got %+v", res)
	}
}

func TestProbeDetectsIncompleteSSEStream(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// Missing finish_reason and [DONE]
		fmt.Fprint(w, "data: {\"model\":\"gpt-test\",\"choices\":[{\"delta\":{\"content\":\"deadbeef\"}}]}\n\n")
	}))
	defer ts.Close()

	res := Run(context.Background(), Options{
		Endpoint:     ts.URL,
		Protocol:     "openai",
		Model:        "gpt-test",
		APIKey:       "test-dummy-token",
		Stream:       true,
		AllowPrivate: true,
		Nonce:        "deadbeef",
	})

	if res.OK || res.Attribution != AttrIncompleteStream {
		t.Fatalf("expected incomplete_stream, got %+v", res)
	}
}

func TestProbeAnthropicStreamAndAuthError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "bad-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-test\",\"usage\":{\"input_tokens\":15}}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"cafe1234\"}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer ts.Close()

	okRes := Run(context.Background(), Options{
		Endpoint:     ts.URL,
		Protocol:     "anthropic",
		Model:        "claude-test",
		APIKey:       "good-dummy-token",
		Stream:       true,
		AllowPrivate: true,
		Nonce:        "cafe1234",
	})
	if !okRes.OK || okRes.Attribution != AttrOK {
		t.Fatalf("expected anthropic OK, got %+v", okRes)
	}

	authRes := Run(context.Background(), Options{
		Endpoint:     ts.URL,
		Protocol:     "anthropic",
		Model:        "claude-test",
		APIKey:       "bad-key",
		Stream:       true,
		AllowPrivate: true,
		Nonce:        "cafe1234",
	})
	if authRes.OK || authRes.Attribution != AttrAuthError || authRes.HTTPStatus != 401 {
		t.Fatalf("expected auth_error 401, got %+v", authRes)
	}
}

func TestSSRFGuardBlocksLocalhostByDefault(t *testing.T) {
	if _, err := BuildEndpointURL("http://127.0.0.1:8080/v1", "openai", false); err == nil {
		t.Fatal("expected SSRF guard to block localhost/http by default")
	}
	if _, err := BuildEndpointURL("https://169.254.169.254/v1", "openai", false); err == nil {
		t.Fatal("expected SSRF guard to block link-local IP by default")
	}
}
