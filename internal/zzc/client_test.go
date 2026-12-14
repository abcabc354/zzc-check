package zzc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientPublicEndpoints(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/transit/summary":
			_, _ = w.Write([]byte(`{"partial":false,"summary":{"sites":11,"channels":40,"total":952,"passed":878,"normal":797,"slow":81,"failed":74,"availability":0.9223,"vendors":[{"vendor":"openai","total":428,"passed":423,"availability":0.9883}]}}`))
		case "/api/transit/sites":
			_, _ = w.Write([]byte(`{"total":2,"directoryTotal":411,"page":1,"pageCount":1,"generatedAt":"2026-12-08T08:00:00Z","items":[{"slug":"micuapi","name":"micuapi","domain":"micuapi.ai","models":["Claude","GPT"],"score":79.15,"availability":0.9894,"latency":4454,"completionSamples":284,"completionPassed":281,"supportsRefund":true,"supportsInvoice":true},{"slug":"demo-null","name":"Demo","domain":"example.invalid","models":["GPT"],"score":null,"availability":null,"latency":null,"completionSamples":0,"completionPassed":0,"supportsRefund":null,"supportsInvoice":null}]}`))
		case "/api/transit/monitoring":
			_, _ = w.Write([]byte(`{"hours":72,"from":"2026-12-05T08:00:00Z","generatedAt":"2026-12-08T08:00:00Z","kind":"completion","items":[{"siteSlug":"micuapi","siteName":"micuapi","group":"Claude","model":"claude-sonnet-5-5","protocol":"anthropic","retired":false,"total":142,"passed":141,"availability":0.993},{"siteSlug":"micuapi","siteName":"micuapi","group":"Old","model":"claude-sonnet-5-5","protocol":"anthropic","retired":true,"total":10,"passed":1,"availability":0.1}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	client, err := NewClient(ts.URL, 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	ctx := context.Background()

	sum, err := client.GetSummary(ctx)
	if err != nil {
		t.Fatalf("GetSummary failed: %v", err)
	}
	if sum.Summary == nil || sum.Summary.Sites != 11 || sum.Summary.Passed != 878 {
		t.Fatalf("unexpected summary: %+v", sum.Summary)
	}

	sites, err := client.ListSites(ctx, SitesQuery{Model: "Claude", Sort: "availability", Limit: 5})
	if err != nil {
		t.Fatalf("ListSites failed: %v", err)
	}
	if sites.DirectoryTotal != 411 || len(sites.Items) != 2 {
		t.Fatalf("unexpected sites response: %+v", sites)
	}
	if sites.Items[1].Availability != nil || sites.Items[1].Score != nil {
		t.Fatalf("expected nil pointers for unmeasured site, got %+v", sites.Items[1])
	}

	mon, err := client.GetMonitoring(ctx, 72, "micuapi", false)
	if err != nil {
		t.Fatalf("GetMonitoring failed: %v", err)
	}
	if len(mon.Items) != 1 || mon.Items[0].Retired {
		t.Fatalf("expected retired channels filtered out, got %+v", mon.Items)
	}
}
