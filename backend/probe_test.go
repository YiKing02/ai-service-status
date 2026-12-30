package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestChatProbeRequiresSemanticOutputAndMatchingChallenge(t *testing.T) {
	questionPattern := regexp.MustCompile(`^(\d+)\s*([+-])\s*(\d+)=\? only number$`)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/chat/completions" {
			t.Fatalf("unexpected path %s", request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer test-secret" {
			t.Fatal("probe did not use configured bearer token")
		}
		body := struct {
			Model       string   `json:"model"`
			Stream      bool     `json:"stream"`
			MaxTokens   int      `json:"max_tokens"`
			Temperature *float64 `json:"temperature"`
			Messages    []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}{}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "gpt-6.1-sol" || !body.Stream || body.MaxTokens != 9 || body.Temperature == nil || *body.Temperature != 0 {
			t.Fatalf("unexpected request: %+v", body)
		}
		matches := questionPattern.FindStringSubmatch(body.Messages[0].Content)
		if len(matches) != 4 {
			t.Fatalf("challenge missing from prompt: %q", body.Messages[0].Content)
		}
		left, _ := strconv.Atoi(matches[1])
		right, _ := strconv.Atoi(matches[3])
		answer := left + right
		if matches[2] == "-" {
			answer = left - right
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n")
		fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"%d\"}}]}\n\n", answer)
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("TEST_PROBE_BASE", server.URL)
	t.Setenv("TEST_PROBE_KEY", "test-secret")
	prober := NewProber()
	temperature := 0.0
	outcome, err := prober.Run(context.Background(), PipelineConfig{
		Kind: "service-line", ProbeModel: "gpt-6.1-sol", BaseURLEnv: "TEST_PROBE_BASE", KeyEnv: "TEST_PROBE_KEY",
		ProbeMaxTokens: 9, ProbeTemperature: &temperature,
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome.FirstTokenMs == nil {
		t.Fatal("semantic TTFT was not recorded")
	}
}

func TestChatProbeOmitsTemperatureWhenUnset(t *testing.T) {
	questionPattern := regexp.MustCompile(`^(\d+)\s*([+-])\s*(\d+)=\? only number$`)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body := struct {
			Temperature *float64 `json:"temperature"`
			Messages    []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}{}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Temperature != nil {
			t.Fatal("temperature must be omitted when no pipeline value is configured")
		}
		matches := questionPattern.FindStringSubmatch(body.Messages[0].Content)
		if len(matches) != 4 {
			t.Fatalf("challenge missing from prompt: %q", body.Messages[0].Content)
		}
		left, _ := strconv.Atoi(matches[1])
		right, _ := strconv.Atoi(matches[3])
		answer := left + right
		if matches[2] == "-" {
			answer = left - right
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"%d\"}}]}\n\n", answer)
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("TEST_PROBE_BASE", server.URL)
	t.Setenv("TEST_PROBE_KEY", "test-secret")
	_, err := NewProber().Run(context.Background(), PipelineConfig{
		Kind: "service-line", ProbeModel: "claude-haiku-5-5", BaseURLEnv: "TEST_PROBE_BASE", KeyEnv: "TEST_PROBE_KEY",
		ProbeMaxTokens: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestChatProbeMergesProviderExtraBodyWithoutOverridingCoreFields(t *testing.T) {
	questionPattern := regexp.MustCompile(`^(\d+)\s*([+-])\s*(\d+)=\? only number$`)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body := struct {
			Model    string `json:"model"`
			Thinking struct {
				Type string `json:"type"`
			} `json:"thinking"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}{}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "deepseek-v4.1-flash" {
			t.Fatalf("extra body must not override model: %q", body.Model)
		}
		if body.Thinking.Type != "disabled" {
			t.Fatalf("unexpected thinking switch: %q", body.Thinking.Type)
		}
		matches := questionPattern.FindStringSubmatch(body.Messages[0].Content)
		if len(matches) != 4 {
			t.Fatalf("extra body must not override messages: %q", body.Messages[0].Content)
		}
		left, _ := strconv.Atoi(matches[1])
		right, _ := strconv.Atoi(matches[3])
		answer := left + right
		if matches[2] == "-" {
			answer = left - right
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"%d\"}}]}\n\n", answer)
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("TEST_PROBE_BASE", server.URL)
	t.Setenv("TEST_PROBE_KEY", "test-secret")
	_, err := NewProber().Run(context.Background(), PipelineConfig{
		Kind: "service-line", ProbeModel: "deepseek-v4.1-flash", BaseURLEnv: "TEST_PROBE_BASE", KeyEnv: "TEST_PROBE_KEY",
		ProbeMaxTokens: 32,
		ProbeExtraBody: map[string]any{
			"thinking": map[string]any{"type": "disabled"},
			"model":    "should-not-apply",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestChatProbeRejectsStreamWithoutSemanticOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n")
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("TEST_PROBE_BASE", server.URL)
	t.Setenv("TEST_PROBE_KEY", "test-secret")
	_, err := NewProber().Run(context.Background(), PipelineConfig{
		Kind: "service-line", ProbeModel: "gpt-6.1-sol", BaseURLEnv: "TEST_PROBE_BASE", KeyEnv: "TEST_PROBE_KEY",
	})
	if err == nil || !strings.Contains(err.Error(), "no semantic output") {
		t.Fatalf("expected semantic output error, got %v", err)
	}
}

func TestChatProbeAcceptsVerifiedAnswerWithoutTerminalEvent(t *testing.T) {
	questionPattern := regexp.MustCompile(`^(\d+)\s*([+-])\s*(\d+)=\? only number$`)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body := struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}{}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		matches := questionPattern.FindStringSubmatch(body.Messages[0].Content)
		if len(matches) != 4 {
			t.Errorf("unexpected probe prompt: %q", body.Messages[0].Content)
			return
		}
		left, _ := strconv.Atoi(matches[1])
		right, _ := strconv.Atoi(matches[3])
		answer := left + right
		if matches[2] == "-" {
			answer = left - right
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"%d\"}}]}\n\n", answer)
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		<-request.Context().Done()
	}))
	defer server.Close()
	t.Setenv("TEST_PROBE_BASE", server.URL)
	t.Setenv("TEST_PROBE_KEY", "test-secret")
	temperature := 0.0
	outcome, err := NewProber().Run(context.Background(), PipelineConfig{
		Kind: "service-line", ProbeModel: "gpt-6.2-sol", BaseURLEnv: "TEST_PROBE_BASE",
		KeyEnv: "TEST_PROBE_KEY", ProbeMaxTokens: 9, ProbeTemperature: &temperature,
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome.FirstTokenMs == nil || outcome.ResponseMs <= 0 {
		t.Fatalf("missing probe timing: %+v", outcome)
	}
}

func TestEndpointProbeKeepsModelsAuthSemantics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	t.Setenv("TEST_ENTRY_BASE", server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := NewProber().Run(ctx, PipelineConfig{Kind: "api-health", BaseURLEnv: "TEST_ENTRY_BASE", ProbePath: "/v1/models"})
	if err != nil {
		t.Fatalf("401 remains a healthy auth endpoint: %v", err)
	}
}

func TestSchedulerUsesIndependentShortAndLongCadence(t *testing.T) {
	pipeline := PipelineConfig{GroupName: "gpt-plus"}
	scheduler := NewScheduler([]PipelineConfig{pipeline}, &MemoryProbeStore{}, EmptyHistoryReader{})
	nowTs := int64(100_000)
	records := []ProbeRecord{
		{GroupName: "gpt-plus", Period: "1h", TestTime: nowTs - shortProbeInterval + 1},
		{GroupName: "gpt-plus", Period: "24h", TestTime: nowTs - longProbeInterval + 1},
	}
	if scheduler.claim(pipeline, "1h", shortProbeInterval, records, nowTs) {
		t.Fatal("short probe was scheduled before 120 seconds elapsed")
	}
	if scheduler.claim(pipeline, "24h", longProbeInterval, records, nowTs) {
		t.Fatal("long probe was scheduled before 7200 seconds elapsed")
	}
	if !scheduler.claim(pipeline, "1h", shortProbeInterval, records, nowTs+shortProbeInterval) {
		t.Fatal("short probe was not scheduled after 120 seconds")
	}
	if !scheduler.claim(pipeline, "24h", longProbeInterval, records, nowTs+longProbeInterval) {
		t.Fatal("long probe was not scheduled after 7200 seconds")
	}
}

func TestSingleTokenProbeRunsOncePerConfiguredInterval(t *testing.T) {
	promptPattern := regexp.MustCompile("^Say ([1-9])$")
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Model           string `json:"model"`
			MaxTokens       int    `json:"max_tokens"`
			ReasoningEffort string `json:"reasoning_effort"`
			Messages        []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		if payload.Model != "gemini-3.5-flash-lite" || payload.MaxTokens != 1 || payload.ReasoningEffort != "none" || len(payload.Messages) != 1 {
			t.Errorf("unexpected single-token request: %+v", payload)
			return
		}
		matches := promptPattern.FindStringSubmatch(payload.Messages[0].Content)
		if len(matches) != 2 {
			t.Errorf("unexpected probe prompt: %q", payload.Messages[0].Content)
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", matches[1])
		fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("TEST_PROBE_BASE", server.URL)
	t.Setenv("TEST_PROBE_KEY", "test-secret")

	pipeline := PipelineConfig{
		Kind: "service-line", GroupName: "gemini分组", ProbeModel: "gemini-3.5-flash-lite",
		BaseURLEnv: "TEST_PROBE_BASE", KeyEnv: "TEST_PROBE_KEY",
		ProbeMaxTokens: 1, ProbeIntervalSeconds: 600, ProbeExtraBody: map[string]any{"reasoning_effort": "none"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &MemoryProbeStore{}
	startedAt := int64(100_000)
	if err := store.Append(ProbeRecord{GroupName: pipeline.GroupName, ModelName: "gemini-3.8-flash", Period: "1h", TestTime: startedAt - 30}); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		elapsed  int64
		attempts int
	}{{0, 1}, {599, 0}, {600, 1}} {
		scheduler := NewScheduler([]PipelineConfig{pipeline}, store, EmptyHistoryReader{})
		now := time.Unix(startedAt+scenario.elapsed, 0)
		scheduler.now = func() time.Time { return now }
		scheduler.schedule(ctx)
		if len(scheduler.attempts) != scenario.attempts {
			t.Fatalf("elapsed=%d attempts=%v, want %d", scenario.elapsed, scheduler.attempts, scenario.attempts)
		}
		if scenario.attempts == 0 {
			continue
		}
		scheduler.probes.Wait()
		records, err := store.ReadSince(now.Unix())
		if err != nil || len(records) != 1 || !records[0].Success || records[0].ModelName != pipeline.ProbeModel || records[0].FirstTokenMs == nil {
			t.Fatalf("elapsed=%d new samples=%+v, error=%v", scenario.elapsed, records, err)
		}
	}
}
