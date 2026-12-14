package probe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	UserAgent       = "zzc-check/0.1.0 (+https://zhongzhuancha.com)"
	MaxResponseSize = 512 * 1024
)

// Attribution classifies why a probe succeeded or failed.
type Attribution string

const (
	AttrOK                  Attribution = "ok"
	AttrAuthError           Attribution = "auth_error"
	AttrRateLimited         Attribution = "rate_limited"
	AttrUnsupportedParam    Attribution = "unsupported_param"
	AttrUpstream5xx         Attribution = "upstream_5xx"
	AttrUpstreamStreamError Attribution = "upstream_stream_error"
	AttrIncompleteStream    Attribution = "incomplete_stream"
	AttrNonceMismatch       Attribution = "nonce_mismatch"
	AttrInvalidResponse     Attribution = "invalid_response"
	AttrNetworkError        Attribution = "network_error"
)

type Options struct {
	Endpoint     string
	Protocol     string // "openai" or "anthropic"
	Model        string
	APIKey       string // read from environment variable; never printed
	Stream       bool
	Timeout      time.Duration
	AllowPrivate bool // false by default (SSRF guard)
	Nonce        string
}

type Result struct {
	Timestamp     string      `json:"timestamp"`
	Endpoint      string      `json:"endpoint"`
	Protocol      string      `json:"protocol"`
	Model         string      `json:"model"`
	ReturnedModel string      `json:"returned_model,omitempty"`
	Stream        bool        `json:"stream"`
	HTTPStatus    int         `json:"http_status"`
	OK            bool        `json:"ok"`
	Attribution   Attribution `json:"attribution"`
	Detail        string      `json:"detail"`
	TTFTMs        *int64      `json:"ttft_ms"`
	DurationMs    int64       `json:"duration_ms"`
	StreamDone    bool        `json:"stream_done"`
	NonceMatched  bool        `json:"nonce_matched"`
	InputTokens   *int        `json:"input_tokens"`
	OutputTokens  *int        `json:"output_tokens"`
}

func randomNonce() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(b)
}

func isPrivateOrReserved(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	// Block CGNAT 100.64.0.0/10
	cgnat := netip.MustParsePrefix("100.64.0.0/10")
	return cgnat.Contains(addr)
}

// BuildEndpointURL normalizes the user base URL and enforces SSRF safety rules.
func BuildEndpointURL(rawBase, protocol string, allowPrivate bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawBase)
	if trimmed == "" {
		return nil, errors.New("endpoint is required")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "https://" + trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid endpoint URL: %w", err)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("endpoint URL must not contain credentials, query parameters, or fragments")
	}
	if !allowPrivate && u.Scheme != "https" {
		return nil, errors.New("only https:// endpoints are allowed by default (pass --allow-private for local HTTP tests)")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("unsupported scheme: %s", u.Scheme)
	}

	host := strings.ToLower(u.Hostname())
	if !allowPrivate {
		if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".lan") {
			return nil, errors.New("refusing to probe localhost or internal domain")
		}
		if ip := net.ParseIP(host); ip != nil && isPrivateOrReserved(ip) {
			return nil, errors.New("refusing to probe private or reserved IP address")
		}
	}

	path := strings.TrimRight(u.Path, "/")
	path = strings.TrimSuffix(path, "/chat/completions")
	path = strings.TrimSuffix(path, "/messages")
	path = strings.TrimSuffix(path, "/responses")
	if !strings.HasSuffix(path, "/v1") {
		path += "/v1"
	}
	switch protocol {
	case "openai":
		u.Path = path + "/chat/completions"
	case "anthropic":
		u.Path = path + "/messages"
	default:
		return nil, fmt.Errorf("unsupported protocol %q (use openai or anthropic)", protocol)
	}
	return u, nil
}

func safeHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("DNS lookup failed for %s", host)
			}
			if !allowPrivate {
				for _, ip := range ips {
					if isPrivateOrReserved(ip.IP) {
						return nil, fmt.Errorf("blocked private/reserved IP resolution for %s", host)
					}
				}
			}
			// Pin to the first validated IP address.
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		// Never follow credential-bearing redirects automatically.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Run executes a single standard health + streaming attribution probe.
func Run(ctx context.Context, opts Options) Result {
	now := time.Now().UTC()
	res := Result{
		Timestamp: now.Format(time.RFC3339),
		Protocol:  opts.Protocol,
		Model:     opts.Model,
		Stream:    opts.Stream,
	}

	if opts.Protocol == "" {
		opts.Protocol = "openai"
		res.Protocol = "openai"
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}
	if strings.TrimSpace(opts.Model) == "" {
		res.Attribution = AttrInvalidResponse
		res.Detail = "model is required"
		return res
	}
	if strings.TrimSpace(opts.APIKey) == "" {
		res.Attribution = AttrAuthError
		res.Detail = "API key environment variable is empty"
		return res
	}

	targetURL, err := BuildEndpointURL(opts.Endpoint, opts.Protocol, opts.AllowPrivate)
	if err != nil {
		res.Attribution = AttrNetworkError
		res.Detail = err.Error()
		return res
	}
	res.Endpoint = targetURL.Scheme + "://" + targetURL.Host + targetURL.Path

	nonce := opts.Nonce
	if nonce == "" {
		nonce = randomNonce()
	}
	prompt := fmt.Sprintf("Reply with exactly this token and nothing else: %s", nonce)

	var bodyObj map[string]any
	if opts.Protocol == "anthropic" {
		bodyObj = map[string]any{
			"model":      opts.Model,
			"max_tokens": 64,
			"stream":     opts.Stream,
			"messages": []map[string]string{
				{"role": "user", "content": prompt},
			},
		}
	} else {
		bodyObj = map[string]any{
			"model":                 opts.Model,
			"max_completion_tokens": 64,
			"stream":                opts.Stream,
			"messages": []map[string]string{
				{"role": "user", "content": prompt},
			},
		}
		if opts.Stream {
			bodyObj["stream_options"] = map[string]bool{"include_usage": true}
		}
	}

	payload, err := json.Marshal(bodyObj)
	if err != nil {
		res.Attribution = AttrInvalidResponse
		res.Detail = err.Error()
		return res
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL.String(), bytes.NewReader(payload))
	if err != nil {
		res.Attribution = AttrNetworkError
		res.Detail = err.Error()
		return res
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", UserAgent)
	if opts.Protocol == "anthropic" {
		req.Header.Set("x-api-key", opts.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+opts.APIKey)
	}

	client := safeHTTPClient(opts.Timeout, opts.AllowPrivate)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		res.DurationMs = time.Since(start).Milliseconds()
		res.Attribution = AttrNetworkError
		res.Detail = "network error or timeout: " + err.Error()
		return res
	}
	defer resp.Body.Close()

	res.HTTPStatus = resp.StatusCode
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.DurationMs = time.Since(start).Milliseconds()
		switch {
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			res.Attribution = AttrAuthError
			res.Detail = fmt.Sprintf("HTTP %d: check API key, model group, or region permissions", resp.StatusCode)
		case resp.StatusCode == http.StatusTooManyRequests:
			res.Attribution = AttrRateLimited
			res.Detail = "HTTP 429: rate limited or quota exhausted"
		case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnprocessableEntity:
			res.Attribution = AttrUnsupportedParam
			res.Detail = fmt.Sprintf("HTTP %d: model alias or request parameters not supported by upstream", resp.StatusCode)
		case resp.StatusCode >= 500:
			res.Attribution = AttrUpstream5xx
			res.Detail = fmt.Sprintf("HTTP %d: upstream gateway or provider server error", resp.StatusCode)
		default:
			res.Attribution = AttrInvalidResponse
			res.Detail = fmt.Sprintf("HTTP %d: unexpected non-2xx response", resp.StatusCode)
		}
		return res
	}

	limited := io.LimitReader(resp.Body, MaxResponseSize)
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if opts.Stream && strings.Contains(ct, "text/event-stream") {
		parseSSE(limited, start, opts.Protocol, nonce, &res)
	} else {
		parseJSONResponse(limited, start, opts.Protocol, nonce, &res)
	}
	res.DurationMs = time.Since(start).Milliseconds()
	return res
}

func extractUsage(raw map[string]any, res *Result) {
	if raw == nil {
		return
	}
	readInt := func(keys ...string) *int {
		for _, k := range keys {
			if v, ok := raw[k]; ok {
				if f, ok := v.(float64); ok && f >= 0 {
					n := int(f)
					return &n
				}
			}
		}
		return nil
	}
	if in := readInt("prompt_tokens", "input_tokens"); in != nil {
		res.InputTokens = in
	}
	if out := readInt("completion_tokens", "output_tokens"); out != nil {
		res.OutputTokens = out
	}
}

func parseSSE(r io.Reader, start time.Time, protocol, nonce string, res *Result) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), MaxResponseSize)

	var textBuf strings.Builder
	sawDone := false
	finishedNormally := false
	var dataLines []string

	flushEvent := func() (bool, string) {
		if len(dataLines) == 0 {
			return true, ""
		}
		data := strings.Join(dataLines, "\n")
		dataLines = nil
		if data == "[DONE]" {
			if protocol == "openai" {
				sawDone = true
			}
			return true, ""
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(data), &obj); err != nil {
			return false, "malformed JSON chunk inside SSE stream"
		}
		if _, hasErr := obj["error"]; hasErr || obj["type"] == "error" {
			return false, "upstream returned embedded error event inside HTTP 200 SSE stream"
		}
		if m, ok := obj["model"].(string); ok && m != "" {
			res.ReturnedModel = m
		}
		if u, ok := obj["usage"].(map[string]any); ok {
			extractUsage(u, res)
		}

		if protocol == "openai" {
			if choices, ok := obj["choices"].([]any); ok && len(choices) > 0 {
				if c0, ok := choices[0].(map[string]any); ok {
					if delta, ok := c0["delta"].(map[string]any); ok {
						if content, ok := delta["content"].(string); ok && content != "" {
							if res.TTFTMs == nil {
								ms := time.Since(start).Milliseconds()
								res.TTFTMs = &ms
							}
							textBuf.WriteString(content)
						}
					}
					if fr, ok := c0["finish_reason"].(string); ok && (fr == "stop" || fr == "length") {
						finishedNormally = true
					}
				}
			}
		} else if protocol == "anthropic" {
			if msg, ok := obj["message"].(map[string]any); ok {
				if m, ok := msg["model"].(string); ok && m != "" {
					res.ReturnedModel = m
				}
				if u, ok := msg["usage"].(map[string]any); ok {
					extractUsage(u, res)
				}
			}
			if obj["type"] == "content_block_delta" {
				if delta, ok := obj["delta"].(map[string]any); ok {
					if txt, ok := delta["text"].(string); ok && txt != "" {
						if res.TTFTMs == nil {
							ms := time.Since(start).Milliseconds()
							res.TTFTMs = &ms
						}
						textBuf.WriteString(txt)
					}
				}
			}
			if obj["type"] == "message_stop" {
				sawDone = true
				finishedNormally = true
			}
		}
		return true, ""
	}

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			if ok, errMsg := flushEvent(); !ok {
				if strings.Contains(errMsg, "embedded error") {
					res.Attribution = AttrUpstreamStreamError
				} else {
					res.Attribution = AttrInvalidResponse
				}
				res.Detail = errMsg
				return
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}

	if err := scanner.Err(); err != nil {
		res.Attribution = AttrIncompleteStream
		res.Detail = "stream interrupted before completion: " + err.Error()
		return
	}
	if len(dataLines) > 0 {
		res.Attribution = AttrIncompleteStream
		res.Detail = "SSE stream ended with unterminated trailing event buffer"
		return
	}

	res.StreamDone = sawDone && finishedNormally
	res.NonceMatched = strings.Contains(textBuf.String(), nonce)

	if !res.StreamDone {
		res.Attribution = AttrIncompleteStream
		res.Detail = "HTTP 200 SSE stream closed without normal completion marker ([DONE]+finish_reason or message_stop)"
		return
	}
	if !res.NonceMatched {
		res.Attribution = AttrNonceMismatch
		res.Detail = "stream completed but response text did not contain the random probe nonce"
		return
	}

	res.OK = true
	res.Attribution = AttrOK
	res.Detail = "streaming probe passed (completion marker and random nonce verified)"
}

func parseJSONResponse(r io.Reader, start time.Time, protocol, nonce string, res *Result) {
	body, err := io.ReadAll(r)
	if err != nil {
		res.Attribution = AttrNetworkError
		res.Detail = "failed reading response body: " + err.Error()
		return
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		res.Attribution = AttrInvalidResponse
		res.Detail = "HTTP 200 body is not valid JSON"
		return
	}
	if _, hasErr := obj["error"]; hasErr || obj["type"] == "error" {
		res.Attribution = AttrUpstreamStreamError
		res.Detail = "upstream returned JSON error object with HTTP 200"
		return
	}
	if m, ok := obj["model"].(string); ok {
		res.ReturnedModel = m
	}
	if u, ok := obj["usage"].(map[string]any); ok {
		extractUsage(u, res)
	}

	var text string
	if protocol == "anthropic" {
		if content, ok := obj["content"].([]any); ok {
			for _, item := range content {
				if part, ok := item.(map[string]any); ok {
					if t, ok := part["text"].(string); ok {
						text += t
					}
				}
			}
		}
		if sr, ok := obj["stop_reason"].(string); ok && (sr == "end_turn" || sr == "max_tokens") {
			res.StreamDone = true
		}
	} else {
		if choices, ok := obj["choices"].([]any); ok && len(choices) > 0 {
			if c0, ok := choices[0].(map[string]any); ok {
				if msg, ok := c0["message"].(map[string]any); ok {
					if content, ok := msg["content"].(string); ok {
						text = content
					}
				}
				if fr, ok := c0["finish_reason"].(string); ok && (fr == "stop" || fr == "length") {
					res.StreamDone = true
				}
			}
		}
	}

	ms := time.Since(start).Milliseconds()
	res.TTFTMs = &ms
	res.NonceMatched = strings.Contains(text, nonce)
	if !res.StreamDone {
		res.Attribution = AttrIncompleteStream
		res.Detail = "response missing normal finish_reason/stop_reason"
		return
	}
	if !res.NonceMatched {
		res.Attribution = AttrNonceMismatch
		res.Detail = "response text did not contain the random probe nonce"
		return
	}
	res.OK = true
	res.Attribution = AttrOK
	res.Detail = "non-streaming probe passed (finish marker and random nonce verified)"
}
