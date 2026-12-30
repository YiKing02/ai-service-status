package main

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHomeOverviewPreservesMetadataAndUsesIndependentHourBuckets(t *testing.T) {
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamCalls.Add(1)
		if request.URL.Path != "/api/home_overview" || request.Host == "public.example" {
			t.Errorf("unexpected upstream destination: %s %s", request.Host, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "" || request.Header.Get("Cookie") != "" {
			t.Error("browser credentials were forwarded")
		}
		_, _ = io.WriteString(writer, `{"success":true,"data":{"model_count":321,"vendors":[{"name":"Gemini","model_count":18}],"future_metadata":{"release":"retained"},"pipelines":[{"name":"obsolete"}],"pipeline_count":99,"probe_count":99,"success_count":0,"availability":0,"refreshed_at":1}}`)
	}))
	defer upstream.Close()
	nowTs := int64(2_000_000)
	payload := ServiceStatusPayload{RefreshedAt: nowTs, Pipelines: []ServiceStatusPipeline{
		{
			PipelineName: "gemini分组", State: "fault", AvgResponseMs: 9999,
			HourBuckets: []ServiceStatusBucket{
				{StartTS: nowTs - 3599, EndTS: nowTs - 3480, RequestCount: 10, SuccessCount: 2, AvgResponseMs: 100},
				{StartTS: nowTs - 119, EndTS: nowTs, RequestCount: 20, SuccessCount: 18, AvgResponseMs: 200},
			},
		},
		{PipelineName: "gpt-特价不降智", State: "normal", HourBuckets: []ServiceStatusBucket{{StartTS: nowTs - 119, EndTS: nowTs, RequestCount: 4, SuccessCount: 4, AvgResponseMs: 800}}},
		{PipelineName: "新管线", State: "untested", AvgResponseMs: 99},
		{PipelineName: "disabled", State: "disabled", HourBuckets: []ServiceStatusBucket{{RequestCount: 100}}},
		{PipelineName: "API 鉴权入口", State: "normal", HourBuckets: []ServiceStatusBucket{{RequestCount: 100}}},
		{PipelineName: "GEMINI-image 专线", State: "normal", HourBuckets: []ServiceStatusBucket{{RequestCount: 100}}},
	}}
	app := newOverviewTestApp(upstream.URL, payload)
	request := newDirectTestRequest(http.MethodGet, "http://public.example/api/home_overview")
	request.Header.Set("Authorization", "Bearer browser-only-secret")
	request.Header.Set("Cookie", "session=browser-only-secret")
	response := httptest.NewRecorder()
	app.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusOK || upstreamCalls.Load() != 1 || response.Header().Get("X-Service-Status-Cache") != "hit" {
		t.Fatalf("code=%d upstream calls=%d cache=%s", response.Code, upstreamCalls.Load(), response.Header().Get("X-Service-Status-Cache"))
	}
	envelope := struct {
		Success bool                       `json:"success"`
		Fields  map[string]json.RawMessage `json:"data"`
	}{}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || !envelope.Success {
		t.Fatalf("decode overview: success=%v error=%v", envelope.Success, err)
	}
	for field, expected := range map[string]string{
		"model_count": "321", "vendors": `[{"name":"Gemini","model_count":18}]`,
		"future_metadata": `{"release":"retained"}`,
	} {
		if string(envelope.Fields[field]) != expected {
			t.Errorf("upstream field %s changed: %s", field, envelope.Fields[field])
		}
	}
	var statistics homeOverviewStatistics
	if err := json.Unmarshal(response.Body.Bytes(), &struct {
		Statistics *homeOverviewStatistics `json:"data"`
	}{Statistics: &statistics}); err != nil {
		t.Fatal(err)
	}
	if statistics.PipelineCount != 3 || statistics.FaultCount != 1 || statistics.ProbeCount != 34 || statistics.SuccessCount != 24 || statistics.WindowSeconds != 3599 || statistics.RefreshedAt != nowTs {
		t.Fatalf("unexpected hour statistics: %+v", statistics)
	}
	if statistics.Availability == nil || math.Abs(*statistics.Availability-24.0/34.0) > 1e-12 {
		t.Fatalf("overall availability must use weighted 0..1 rate: %v", statistics.Availability)
	}
	gemini := statistics.Pipelines[0]
	if gemini.ProbeCount != 30 || gemini.SuccessCount != 20 || gemini.AvgResponseMs != 166 || gemini.Availability == nil || math.Abs(*gemini.Availability-2.0/3.0) > 1e-12 {
		t.Fatalf("Gemini must use hour buckets rather than old or 24h fields: %+v", gemini)
	}
	if statistics.Pipelines[1].Name != "gpt-特价不降智" || statistics.Pipelines[2].Availability != nil || statistics.Pipelines[2].AvgResponseMs != 99 {
		t.Fatalf("new or untested pipeline missing: %+v", statistics.Pipelines)
	}
}

func TestHomeOverviewRejectsBadUpstreamWithoutLeakingDetailsOrFollowingRedirects(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		statusCode int
		body       string
	}{
		{name: "http error", statusCode: http.StatusInternalServerError, body: "private-upstream-detail"},
		{name: "failed envelope", statusCode: http.StatusOK, body: `{"success":false,"message":"private-upstream-detail","data":{}}`},
		{name: "missing payload", statusCode: http.StatusOK, body: `{"success":true}`},
		{name: "invalid json", statusCode: http.StatusOK, body: "private-upstream-detail"},
		{name: "oversized body", statusCode: http.StatusOK, body: strings.Repeat("x", maxHomeOverviewBody+1)},
		{name: "redirect loop", statusCode: http.StatusTemporaryRedirect, body: "private-upstream-detail"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var upstreamCalls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				upstreamCalls.Add(1)
				writer.Header().Set("Location", "/api/home_overview")
				writer.WriteHeader(scenario.statusCode)
				_, _ = io.WriteString(writer, scenario.body)
			}))
			defer upstream.Close()
			app := newOverviewTestApp(upstream.URL, ServiceStatusPayload{RefreshedAt: 2_000_000})
			response := httptest.NewRecorder()
			app.Routes().ServeHTTP(response, newDirectTestRequest(http.MethodGet, "/api/home_overview"))
			if response.Code != http.StatusBadGateway || upstreamCalls.Load() != 1 {
				t.Fatalf("code=%d upstream calls=%d", response.Code, upstreamCalls.Load())
			}
			if strings.Contains(response.Body.String(), "private-upstream-detail") || strings.Contains(response.Body.String(), upstream.URL) || !strings.Contains(response.Body.String(), "首页数据暂时不可用") {
				t.Fatalf("public failure leaked details: %s", response.Body.String())
			}
		})
	}
}

func TestHomeOverviewClientCancelDoesNotAbortSharedMetadataRefresh(t *testing.T) {
	var calls atomic.Int64
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		close(entered)
		select {
		case <-request.Context().Done():
			t.Error("visitor canceled the shared metadata refresh")
		case <-release:
			_, _ = io.WriteString(writer, `{"success":true,"data":{"model_count":321}}`)
		}
	}))
	defer upstream.Close()
	defer unblock.Do(func() { close(release) })
	app := newOverviewTestApp(upstream.URL, ServiceStatusPayload{RefreshedAt: 2_000_000})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	routes := app.Routes()
	response := httptest.NewRecorder()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		routes.ServeHTTP(response, newDirectTestRequest(http.MethodGet, "/api/home_overview").WithContext(ctx))
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("metadata refresh did not start")
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("disconnected request still waiting for metadata")
	}
	if response.Body.Len() != 0 {
		t.Fatalf("client cancel became an HTTP error: %s", response.Body.String())
	}
	unblock.Do(func() { close(release) })
	response = httptest.NewRecorder()
	routes.ServeHTTP(response, newDirectTestRequest(http.MethodGet, "/api/home_overview"))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"model_count":321`) || calls.Load() != 1 {
		t.Fatalf("another visitor could not use shared metadata: %d calls=%d %s", response.Code, calls.Load(), response.Body.String())
	}
}

func TestHomeOverviewUnavailableSnapshotDoesNotLeakFailure(t *testing.T) {
	app := NewApp(RuntimeConfig{}, &MemoryProbeStore{}, unavailableHistory{})
	response := httptest.NewRecorder()
	app.Routes().ServeHTTP(response, newDirectTestRequest(http.MethodGet, "/api/home_overview"))
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "首页数据暂时不可用") || strings.Contains(response.Body.String(), "history unavailable") {
		t.Fatalf("unavailable snapshot response: %d %s", response.Code, response.Body.String())
	}
}

func TestHomeOverviewRuntimeConfigUsesDirectNewAPIAddress(t *testing.T) {
	t.Setenv("SERVICE_STATUS_CONFIG", "../config/pipelines.example.json")
	t.Setenv("SERVICE_STATUS_NEWAPI_BASE_URL", "")
	config, err := loadRuntimeConfig()
	if err != nil || config.NewAPIBaseURL != "http://newapi:3000" {
		t.Fatalf("default NewAPI address=%s error=%v", config.NewAPIBaseURL, err)
	}
	t.Setenv("SERVICE_STATUS_NEWAPI_BASE_URL", " http://127.0.0.1:3000 ")
	config, err = loadRuntimeConfig()
	if err != nil || config.NewAPIBaseURL != "http://127.0.0.1:3000" {
		t.Fatalf("configured NewAPI address=%s error=%v", config.NewAPIBaseURL, err)
	}
}

func TestHomeOverviewMetadataCacheRefreshesWithoutRetainingPipelineStatistics(t *testing.T) {
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamCalls.Add(1)
		_, _ = io.WriteString(writer, `{"success":true,"data":{"model_count":321,"vendors":[],"probe_count":99,"pipelines":[{"name":"old"}]}}`)
	}))
	defer upstream.Close()
	app := newOverviewTestApp(upstream.URL, ServiceStatusPayload{RefreshedAt: 2_000_000, Pipelines: []ServiceStatusPipeline{{PipelineName: "first", State: "normal"}}})
	for _, name := range []string{"first", "new independent pipeline"} {
		app.statusSnapshot.value.Pipelines[0].PipelineName = name
		response := httptest.NewRecorder()
		app.Routes().ServeHTTP(response, newDirectTestRequest(http.MethodGet, "/api/home_overview"))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), name) {
			t.Fatalf("fresh independent statistics missing: %d %s", response.Code, response.Body.String())
		}
	}
	if upstreamCalls.Load() != 1 || string(app.homeMetadata.value["probe_count"]) != "99" || string(app.homeMetadata.value["pipelines"]) != `[{"name":"old"}]` {
		t.Fatalf("metadata was refetched or original cache mutated: calls=%d fields=%v", upstreamCalls.Load(), app.homeMetadata.value)
	}
	app.now = func() time.Time { return time.Unix(2_000_061, 0) }
	response := httptest.NewRecorder()
	app.Routes().ServeHTTP(response, newDirectTestRequest(http.MethodGet, "/api/home_overview"))
	if response.Code != http.StatusOK || response.Header().Get("X-Service-Status-Cache") != "stale" {
		t.Fatalf("expired metadata should be served during refresh: code=%d", response.Code)
	}
	waitForSnapshotRefresh(t, &app.homeMetadata)
	if upstreamCalls.Load() != 2 {
		t.Fatalf("metadata did not refresh after 60 seconds: calls=%d", upstreamCalls.Load())
	}
}

func TestHomeOverviewCoalescesConcurrentMetadataRequests(t *testing.T) {
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamCalls.Add(1)
		time.Sleep(10 * time.Millisecond)
		_, _ = io.WriteString(writer, `{"success":true,"data":{"model_count":321,"vendors":[]}}`)
	}))
	defer upstream.Close()
	app := newOverviewTestApp(upstream.URL, ServiceStatusPayload{RefreshedAt: 2_000_000})
	var pending sync.WaitGroup
	for range 16 {
		pending.Add(1)
		go func() {
			defer pending.Done()
			response := httptest.NewRecorder()
			app.Routes().ServeHTTP(response, newDirectTestRequest(http.MethodGet, "/api/home_overview"))
			if response.Code != http.StatusOK {
				t.Errorf("concurrent overview returned %d", response.Code)
			}
		}()
	}
	pending.Wait()
	if upstreamCalls.Load() != 1 {
		t.Fatalf("concurrent requests reached NewAPI %d times", upstreamCalls.Load())
	}
}

func newDirectTestRequest(method, target string) *http.Request {
	request := httptest.NewRequest(method, target, nil)
	request.RemoteAddr = "127.0.0.1:12345"
	return request
}

func newOverviewTestApp(upstreamURL string, payload ServiceStatusPayload) *App {
	app := NewApp(RuntimeConfig{NewAPIBaseURL: upstreamURL}, &MemoryProbeStore{}, EmptyHistoryReader{})
	now := time.Unix(2_000_000, 0)
	app.now = func() time.Time { return now }
	app.statusSnapshot.value = payload
	app.statusSnapshot.measuredAt = now
	return app
}
