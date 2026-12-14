package zzc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultBaseURL = "https://zhongzhuancha.com"
	UserAgent      = "zzc-check/0.1.0 (+https://zhongzhuancha.com)"
)

// Client is a read-only client for zhongzhuancha.com public JSON endpoints.
type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

// NewClient constructs a read-only client with sane defaults.
func NewClient(baseURL string, timeout time.Duration) (*Client, error) {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		raw = DefaultBaseURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid base URL: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
	}
	if u.User != nil {
		return nil, fmt.Errorf("base URL must not contain embedded credentials")
	}
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	return &Client{
		BaseURL: strings.TrimRight(u.String(), "/"),
		HTTPClient: &http.Client{
			Timeout: timeout,
		},
	}, nil
}

type VendorSummary struct {
	Vendor       string  `json:"vendor"`
	Total        int     `json:"total"`
	Passed       int     `json:"passed"`
	Availability float64 `json:"availability"`
}

type SummaryMetrics struct {
	Sites        int             `json:"sites"`
	Channels     int             `json:"channels"`
	Total        int             `json:"total"`
	Passed       int             `json:"passed"`
	Normal       int             `json:"normal"`
	Slow         int             `json:"slow"`
	Failed       int             `json:"failed"`
	Availability float64         `json:"availability"`
	Vendors      []VendorSummary `json:"vendors"`
}

type SummaryResponse struct {
	Summary *SummaryMetrics `json:"summary"`
	Partial bool            `json:"partial"`
}

type SiteItem struct {
	Slug              string   `json:"slug"`
	Name              string   `json:"name"`
	Domain            string   `json:"domain"`
	Models            []string `json:"models"`
	Score             *float64 `json:"score"`
	Availability      *float64 `json:"availability"`
	Latency           *float64 `json:"latency"`
	CompletionSamples int      `json:"completionSamples"`
	CompletionPassed  int      `json:"completionPassed"`
	SupportsRefund    *bool    `json:"supportsRefund"`
	SupportsInvoice   *bool    `json:"supportsInvoice"`
	CheckedAt         *string  `json:"checkedAt"`
}

type SitesResponse struct {
	Items          []SiteItem `json:"items"`
	Total          int        `json:"total"`
	DirectoryTotal int        `json:"directoryTotal"`
	Page           int        `json:"page"`
	PageCount      int        `json:"pageCount"`
	GeneratedAt    string     `json:"generatedAt"`
}

type SitesQuery struct {
	Query       string
	Model       string
	InvoiceOnly bool
	Billing     string
	Sort        string
	Limit       int
	Page        int
}

type MonitoringChannel struct {
	SiteSlug     string   `json:"siteSlug"`
	SiteName     string   `json:"siteName"`
	Group        string   `json:"group"`
	Model        string   `json:"model"`
	Protocol     string   `json:"protocol"`
	Retired      bool     `json:"retired"`
	Total        *int     `json:"total"`
	Passed       *int     `json:"passed"`
	Availability *float64 `json:"availability"`
	AvgLatencyMs *float64 `json:"avgLatencyMs"`
}

type MonitoringResponse struct {
	Hours       int                 `json:"hours"`
	From        string              `json:"from"`
	GeneratedAt string              `json:"generatedAt"`
	Kind        string              `json:"kind"`
	Items       []MonitoringChannel `json:"items"`
}

func (c *Client) getJSON(ctx context.Context, path string, query url.Values, dst any) error {
	target := c.BaseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", UserAgent)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GET %s returned HTTP %d", path, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, dst)
}

// GetSummary queries /api/transit/summary (24h public monitoring overview).
func (c *Client) GetSummary(ctx context.Context) (*SummaryResponse, error) {
	var out SummaryResponse
	if err := c.getJSON(ctx, "/api/transit/summary", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListSites queries /api/transit/sites (public directory and ranking).
func (c *Client) ListSites(ctx context.Context, q SitesQuery) (*SitesResponse, error) {
	params := url.Values{}
	if s := strings.TrimSpace(q.Query); s != "" {
		params.Set("q", s)
	}
	if m := strings.TrimSpace(q.Model); m != "" {
		params.Set("model", m)
	}
	if q.InvoiceOnly {
		params.Set("invoice", "1")
	}
	if b := strings.TrimSpace(q.Billing); b != "" && b != "all" {
		params.Set("billing", b)
	}
	if sort := strings.TrimSpace(q.Sort); sort != "" {
		params.Set("sort", sort)
	}
	if q.Limit > 0 {
		if q.Limit > 24 {
			q.Limit = 24
		}
		params.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Page > 0 {
		params.Set("page", strconv.Itoa(q.Page))
	}

	var out SitesResponse
	if err := c.getJSON(ctx, "/api/transit/sites", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetMonitoring queries /api/transit/monitoring for 24/72/168/720h completion stats.
func (c *Client) GetMonitoring(ctx context.Context, hours int, siteFilter string, includeRetired bool) (*MonitoringResponse, error) {
	switch hours {
	case 24, 72, 168, 720:
	default:
		hours = 72
	}
	params := url.Values{}
	params.Set("hours", strconv.Itoa(hours))
	params.Set("kind", "completion")

	var out MonitoringResponse
	if err := c.getJSON(ctx, "/api/transit/monitoring", params, &out); err != nil {
		return nil, err
	}

	filter := strings.ToLower(strings.TrimSpace(siteFilter))
	if filter != "" || !includeRetired {
		filtered := make([]MonitoringChannel, 0, len(out.Items))
		for _, ch := range out.Items {
			if !includeRetired && ch.Retired {
				continue
			}
			if filter != "" {
				hay := strings.ToLower(ch.SiteSlug + " " + ch.SiteName)
				if !strings.Contains(hay, filter) {
					continue
				}
			}
			filtered = append(filtered, ch)
		}
		out.Items = filtered
	}
	return &out, nil
}
