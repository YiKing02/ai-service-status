package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type stubCacheHistory struct {
	EmptyHistoryReader
	rows []CacheUsageHourlyRow
}

func (s stubCacheHistory) CacheUsageHourly(_ context.Context, _ []string, _, _ int64) ([]CacheUsageHourlyRow, error) {
	return s.rows, nil
}

func TestPublicStatusAndCacheRatesStripRawCounts(t *testing.T) {
	nowTs := int64(2_000_000)
	pipeline := PipelineConfig{
		DisplayName:     "gpt-plus",
		GroupName:       "gpt-plus",
		Kind:            "service-line",
		ProbeModel:      "gpt-6.2-sol",
		KeyEnv:          "TEST_KEY",
		TokenGroupNames: []string{"gpt-primary"},
	}
	store := &MemoryProbeStore{records: []ProbeRecord{
		{GroupName: "gpt-plus", ModelName: "gpt-6.2-sol", Period: "1h", TestTime: nowTs - 120, Success: true, ResponseMs: 420},
	}}
	history := stubCacheHistory{rows: []CacheUsageHourlyRow{
		{TokenGroup: "gpt-primary", Bucket: nowTs - 2*3600, HitTokens: 900, PromptTokens: 1000},
		{TokenGroup: "gpt-primary", Bucket: nowTs - 10*3600, HitTokens: 700, PromptTokens: 1000},
		{TokenGroup: "gpt-primary", Bucket: nowTs - 20*3600, HitTokens: 500, PromptTokens: 1000},
	}}
	app := NewApp(RuntimeConfig{Pipelines: []PipelineConfig{pipeline}}, store, history)
	app.now = func() time.Time { return time.Unix(nowTs, 0) }
	server := httptest.NewServer(app.Routes())
	defer server.Close()

	// Verify /api/public_status omits raw counts
	resp, err := http.Get(server.URL + "/api/public_status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/public_status returned %d", resp.StatusCode)
	}
	var pubRaw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&pubRaw); err != nil {
		t.Fatal(err)
	}
	pubStr := string(pubRaw)
	for _, forbidden := range []string{`"request_count"`, `"success_count"`, `"failure_count"`, `"probe_count"`, `"metrics_sample_count"`} {
		if strings.Contains(pubStr, forbidden) {
			t.Fatalf("/api/public_status leaked %s", forbidden)
		}
	}

	// Verify /api/cache_rates returns exact weighted rates and omits raw volumes
	cResp, err := http.Get(server.URL + "/api/cache_rates")
	if err != nil {
		t.Fatal(err)
	}
	defer cResp.Body.Close()
	if cResp.StatusCode != http.StatusOK {
		t.Fatalf("/api/cache_rates returned %d", cResp.StatusCode)
	}
	var cacheRaw json.RawMessage
	if err := json.NewDecoder(cResp.Body).Decode(&cacheRaw); err != nil {
		t.Fatal(err)
	}
	cacheStr := string(cacheRaw)
	for _, forbidden := range []string{`"hit_tokens"`, `"prompt_tokens"`, `"total_in"`, `"reqs"`, `"request_count"`} {
		if strings.Contains(cacheStr, forbidden) {
			t.Fatalf("/api/cache_rates leaked %s", forbidden)
		}
	}
	var parsed CacheRatesResponse
	if err := json.Unmarshal(cacheRaw, &parsed); err != nil {
		t.Fatal(err)
	}
	if !parsed.Success {
		t.Fatalf("expected success=true")
	}
	if got := parsed.Data.OverallRates["6"]; got == nil || *got != 90.0 {
		t.Fatalf("6h overall rate = %v, want 90.0", got)
	}
	if got := parsed.Data.OverallRates["12"]; got == nil || *got != 80.0 {
		t.Fatalf("12h overall rate = %v, want 80.0", got)
	}
	if got := parsed.Data.OverallRates["24"]; got == nil || *got != 70.0 {
		t.Fatalf("24h overall rate = %v, want 70.0", got)
	}

	// Verify proxied (public Nginx) requests to count-bearing endpoints are rejected with 403.
	for _, path := range []string{"/api/service_status", "/api/home_overview"} {
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Forwarded-For", "203.0.113.10")
		req.Header.Set("X-Forwarded-Proto", "https")
		blocked, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		blocked.Body.Close()
		if blocked.StatusCode != http.StatusForbidden {
			t.Fatalf("proxied %s returned %d, want 403", path, blocked.StatusCode)
		}
	}
}
