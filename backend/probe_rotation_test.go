package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestRotatingGrokUltraConfiguration(t *testing.T) {
	configBytes, err := os.ReadFile(filepath.Join("..", "config", "pipelines.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	config := FileConfig{}
	if err := json.Unmarshal(configBytes, &config); err != nil {
		t.Fatal(err)
	}
	if err := validatePipelines(config.Pipelines); err != nil {
		t.Fatal(err)
	}
	var grok *PipelineConfig
	for index := range config.Pipelines {
		if config.Pipelines[index].GroupName == "grok-primary" {
			grok = &config.Pipelines[index]
		}
	}
	if grok == nil {
		t.Fatal("missing grok-primary pipeline")
	}
	if grok.ProbeModel != "grok-3" || !reflect.DeepEqual(grok.ProbeModels, []string{"grok-3", "grok-3-mini"}) ||
		grok.ProbeMaxTokens != 9 || grok.ProbeIntervalSeconds != 120 ||
		grok.BaseURLEnv != "SERVICE_STATUS_PROBE_BASE_URL" ||
		grok.KeyEnv != "SERVICE_STATUS_PROBE_GROK_API_KEY" ||
		grok.ProbeTemperature != nil || grok.ProbeExtraBody != nil {
		t.Fatalf("unexpected grok-primary configuration: %+v", *grok)
	}

	for _, invalid := range []PipelineConfig{
		{DisplayName: "grok-ultra", GroupName: "grok-ultra", Kind: "service-line",
			ProbeModel: "grok-4.6", ProbeModels: []string{"grok-4.6", "grok-4.6"}, KeyEnv: "TEST_KEY"},
		{DisplayName: "grok-ultra", GroupName: "grok-ultra", Kind: "service-line",
			ProbeModel: "grok-4.7", ProbeModels: []string{"grok-4.6", "grok-4.7"}, KeyEnv: "TEST_KEY"},
		{DisplayName: "grok-ultra", GroupName: "grok-ultra", Kind: "service-line",
			ProbeModel: "grok-4.6", ProbeModels: []string{"grok-4.6", " "}, KeyEnv: "TEST_KEY"},
	} {
		if err := validatePipelines([]PipelineConfig{invalid}); err == nil {
			t.Fatalf("invalid rotation config was accepted: %+v", invalid)
		}
	}
}

func TestNextProbeModelUsesPeriodAndContinuesAfterFailure(t *testing.T) {
	pipeline := PipelineConfig{
		GroupName: "grok-ultra", ProbeModel: "grok-4.6",
		ProbeModels: []string{"grok-4.6", "grok-4.7"}, ProbeIntervalSeconds: 120,
	}
	scheduler := NewScheduler(nil, &MemoryProbeStore{}, EmptyHistoryReader{})
	if got := scheduler.nextProbeModel(pipeline, sharedProbePeriod, nil); got != "grok-4.6" {
		t.Fatalf("first rotating probe = %q, want grok-4.6", got)
	}
	oldPeriod := []ProbeRecord{{GroupName: "grok-ultra", ModelName: "grok-4.7", Period: "1h", TestTime: 500}}
	if got := scheduler.nextProbeModel(pipeline, sharedProbePeriod, oldPeriod); got != "grok-4.6" {
		t.Fatalf("historical 1h record changed first shared model: %q", got)
	}
	failed := []ProbeRecord{{GroupName: "grok-ultra", ModelName: "grok-4.7", Period: sharedProbePeriod, TestTime: 500, Success: false}}
	if got := scheduler.nextProbeModel(pipeline, sharedProbePeriod, failed); got != "grok-4.6" {
		t.Fatalf("failed grok-4.7 probe did not advance to grok-4.6: %q", got)
	}
}

func TestSchedulerAlternatesGrokModelsEveryTwoMinutes(t *testing.T) {
	questionPattern := regexp.MustCompile(`^(\d+)\s*([+-])\s*(\d+)=\? only number$`)
	var mu sync.Mutex
	seenModels := make([]string, 0, 6)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path %s", request.URL.Path)
			return
		}
		if request.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("probe did not use configured bearer token")
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		allowed := map[string]bool{"model": true, "stream": true, "stream_options": true, "max_tokens": true, "messages": true}
		for key := range payload {
			if !allowed[key] {
				t.Errorf("unexpected request field %q", key)
				return
			}
		}
		model, _ := payload["model"].(string)
		stream, _ := payload["stream"].(bool)
		maxTokens, _ := payload["max_tokens"].(float64)
		streamOptions, _ := payload["stream_options"].(map[string]any)
		includeUsage, _ := streamOptions["include_usage"].(bool)
		messages, _ := payload["messages"].([]any)
		if !stream || maxTokens != 9 || !includeUsage || len(messages) != 1 {
			t.Errorf("unexpected probe body: %#v", payload)
			return
		}
		message, _ := messages[0].(map[string]any)
		content, _ := message["content"].(string)
		matches := questionPattern.FindStringSubmatch(content)
		if len(matches) != 4 {
			t.Errorf("unexpected challenge prompt: %q", content)
			return
		}
		left, _ := strconv.Atoi(matches[1])
		right, _ := strconv.Atoi(matches[3])
		answer := left + right
		if matches[2] == "-" {
			answer = left - right
		}
		mu.Lock()
		seenModels = append(seenModels, model)
		mu.Unlock()
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"%d\"}}]}\n\n", answer)
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("TEST_PROBE_BASE", server.URL)
	t.Setenv("TEST_PROBE_KEY", "test-secret")

	pipeline := PipelineConfig{
		DisplayName: "grok-ultra", GroupName: "grok-ultra", Kind: "service-line",
		ProbeModel: "grok-4.6", ProbeModels: []string{"grok-4.6", "grok-4.7"},
		ProbeMaxTokens: 9, ProbeIntervalSeconds: 120,
		BaseURLEnv: "TEST_PROBE_BASE", KeyEnv: "TEST_PROBE_KEY",
	}
	ctx := context.Background()
	store := &MemoryProbeStore{}
	base := int64(2_000_000)
	nowTs := base
	scheduler := NewScheduler([]PipelineConfig{pipeline}, store, EmptyHistoryReader{})
	scheduler.now = func() time.Time { return time.Unix(nowTs, 0) }
	for _, step := range []struct {
		offset   int64
		expected int
	}{{0, 1}, {60, 1}, {120, 2}, {240, 3}, {360, 4}} {
		nowTs = base + step.offset
		scheduler.schedule(ctx)
		scheduler.probes.Wait()
		records, err := store.ReadSince(0)
		if err != nil || len(records) != step.expected {
			t.Fatalf("offset=%d records=%+v error=%v, want %d", step.offset, records, err, step.expected)
		}
	}
	records, _ := store.ReadSince(0)
	models := make([]string, 0, len(records))
	for _, record := range records {
		if record.GroupName != "grok-ultra" || record.Period != sharedProbePeriod || !record.Success {
			t.Fatalf("unexpected probe record: %+v", record)
		}
		models = append(models, record.ModelName)
	}
	if want := []string{"grok-4.6", "grok-4.7", "grok-4.6", "grok-4.7"}; !reflect.DeepEqual(models, want) {
		t.Fatalf("model sequence = %v, want %v", models, want)
	}
	mu.Lock()
	requestModels := append([]string(nil), seenModels...)
	mu.Unlock()
	if !reflect.DeepEqual(requestModels, models) {
		t.Fatalf("request models = %v, persisted = %v", requestModels, models)
	}

	restarted := NewScheduler([]PipelineConfig{pipeline}, store, EmptyHistoryReader{})
	nowTs = base + 480
	restarted.now = func() time.Time { return time.Unix(nowTs, 0) }
	restarted.schedule(ctx)
	restarted.probes.Wait()
	records, err := store.ReadSince(0)
	if err != nil || len(records) != 5 || records[4].ModelName != "grok-4.6" {
		t.Fatalf("restart did not continue alternation: records=%+v error=%v", records, err)
	}
}

func TestRotatingProbeModelsSharePipelineHistory(t *testing.T) {
	pipeline := PipelineConfig{
		DisplayName: "grok-ultra", GroupName: "grok-ultra", Kind: "service-line",
		ProbeModel: "grok-4.6", ProbeModels: []string{"grok-4.6", "grok-4.7"},
		ProbeIntervalSeconds: 120, BaseURLEnv: "TEST_BASE", KeyEnv: "TEST_KEY",
	}
	if got := probeModels(pipeline); !reflect.DeepEqual(got, []string{"grok-4.6", "grok-4.7"}) {
		t.Fatalf("probeModels = %v", got)
	}
	nowTs := int64(2_000_000)
	records := []ProbeRecord{
		{GroupName: "grok-ultra", ModelName: "grok-4.6", Period: sharedProbePeriod, TestTime: nowTs - 240, Success: true, ResponseMs: 1000},
		{GroupName: "grok-ultra", ModelName: "grok-4.7", Period: sharedProbePeriod, TestTime: nowTs - 120, Success: true, ResponseMs: 1100},
	}
	status := buildPayload([]PipelineConfig{pipeline}, records, nil, nil, nowTs).Pipelines[0]
	if status.ProbeModel != "grok-4.6" || !reflect.DeepEqual(status.ProbeModels, []string{"grok-4.6", "grok-4.7"}) ||
		status.RequestCount != 2 || status.SuccessCount != 2 || status.LastProbeAt != nowTs-120 ||
		status.ShortBucketSeconds != 120 || len(status.HourBuckets) != 30 || len(status.DayBuckets) != 12 {
		t.Fatalf("rotating pipeline history was not merged: %+v", status)
	}
	if status.State != "normal" {
		t.Fatalf("rotating pipeline state = %q, want normal", status.State)
	}
	var shortRequests int64
	for _, bucket := range status.HourBuckets {
		shortRequests += bucket.RequestCount
	}
	if shortRequests != 2 {
		t.Fatalf("short buckets contain %d requests, want 2", shortRequests)
	}
}
