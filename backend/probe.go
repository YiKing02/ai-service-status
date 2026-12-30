package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxProbeBody = 1 << 20

var probeNumberPattern = regexp.MustCompile(`-?\d+`)

type ProbeChallenge struct {
	Prompt   string
	Expected string
}

type ProbeOutcome struct {
	ResponseMs   int64
	FirstTokenMs *int64
	StatusCode   int
}

type Prober struct {
	client *http.Client
}

func NewProber() *Prober {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &Prober{client: &http.Client{
		Timeout:   probeTimeoutSeconds * time.Second,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func (prober *Prober) Run(ctx context.Context, pipeline PipelineConfig) (ProbeOutcome, error) {
	if pipeline.Kind == "entry" || pipeline.Kind == "api-health" {
		return prober.probeEndpoint(ctx, pipeline)
	}
	return prober.probeChatCompletions(ctx, pipeline)
}

func (prober *Prober) probeEndpoint(ctx context.Context, pipeline PipelineConfig) (ProbeOutcome, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv(pipeline.BaseURLEnv)), "/")
	requestURL, err := url.Parse(baseURL + pipeline.ProbePath)
	if err != nil || requestURL.Scheme == "" || requestURL.Host == "" {
		return ProbeOutcome{}, fmt.Errorf("invalid endpoint base URL from %s", pipeline.BaseURLEnv)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL.String(), nil)
	if err != nil {
		return ProbeOutcome{}, err
	}
	startTime := time.Now()
	response, err := prober.client.Do(request)
	if err != nil {
		return ProbeOutcome{ResponseMs: time.Since(startTime).Milliseconds()}, err
	}
	defer response.Body.Close()
	bytesRead, readErr := io.Copy(io.Discard, io.LimitReader(response.Body, maxProbeBody+1))
	outcome := ProbeOutcome{ResponseMs: time.Since(startTime).Milliseconds(), StatusCode: response.StatusCode}
	if readErr != nil {
		return outcome, readErr
	}
	if bytesRead > maxProbeBody {
		return outcome, errors.New("endpoint probe response exceeded size limit")
	}
	healthy := response.StatusCode >= 200 && response.StatusCode < 300
	if pipeline.Kind == "api-health" {
		healthy = response.StatusCode == http.StatusOK || response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden
	}
	if !healthy {
		return outcome, fmt.Errorf("endpoint probe returned status %d", response.StatusCode)
	}
	return outcome, nil
}

func (prober *Prober) probeChatCompletions(ctx context.Context, pipeline PipelineConfig) (ProbeOutcome, error) {
	baseURLEnv := pipeline.BaseURLEnv
	if baseURLEnv == "" {
		baseURLEnv = "SERVICE_STATUS_PROBE_BASE_URL"
	}
	baseURL := strings.TrimSpace(os.Getenv(baseURLEnv))
	apiKey := strings.TrimSpace(os.Getenv(pipeline.KeyEnv))
	if baseURL == "" {
		return ProbeOutcome{}, fmt.Errorf("missing probe base URL env %s", baseURLEnv)
	}
	if apiKey == "" {
		return ProbeOutcome{}, fmt.Errorf("missing probe key env %s", pipeline.KeyEnv)
	}
	requestURL, err := openAIEndpointURL(baseURL, "chat/completions")
	if err != nil {
		return ProbeOutcome{}, err
	}
	challenge := newProbeChallenge()
	maxTokens := pipeline.ProbeMaxTokens
	if maxTokens <= 0 {
		maxTokens = 4
	}
	if maxTokens == 1 {
		answer := strconv.Itoa(1 + rand.IntN(9))
		challenge = ProbeChallenge{Prompt: "Say " + answer, Expected: answer}
	}
	probeBody := map[string]any{
		"model":          pipeline.ProbeModel,
		"stream":         true,
		"stream_options": map[string]bool{"include_usage": true},
		"max_tokens":     maxTokens,
		"messages":       []map[string]string{{"role": "user", "content": challenge.Prompt}},
	}
	// Some models reject any non-default sampling parameters, so temperature
	// is only sent when the pipeline explicitly configures it.
	if pipeline.ProbeTemperature != nil {
		probeBody["temperature"] = *pipeline.ProbeTemperature
	}
	// Provider-specific switches (for example disabling reasoning) are passed
	// through without letting config override the probe's own core fields.
	for key, value := range pipeline.ProbeExtraBody {
		if _, exists := probeBody[key]; !exists {
			probeBody[key] = value
		}
	}
	body, err := json.Marshal(probeBody)
	if err != nil {
		return ProbeOutcome{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL, bytes.NewReader(body))
	if err != nil {
		return ProbeOutcome{}, err
	}
	request.Header.Set("Authorization", "Bearer "+apiKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	startTime := time.Now()
	response, err := prober.client.Do(request)
	if err != nil {
		return ProbeOutcome{ResponseMs: time.Since(startTime).Milliseconds()}, err
	}
	defer response.Body.Close()
	outcome := ProbeOutcome{StatusCode: response.StatusCode}
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxProbeBody+1))
		outcome.ResponseMs = time.Since(startTime).Milliseconds()
		return outcome, fmt.Errorf("chat probe returned status %d", response.StatusCode)
	}
	limitedBody := &io.LimitedReader{R: response.Body, N: maxProbeBody + 1}
	scanner := bufio.NewScanner(limitedBody)
	scanner.Buffer(make([]byte, 4096), maxProbeBody+1)
	foundSemanticOutput := false
	foundTerminal := false
	responseText := strings.Builder{}
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			foundTerminal = true
			break
		}
		semantic, content, decodeErr := decodeProbeEvent([]byte(payload))
		if decodeErr != nil {
			outcome.ResponseMs = time.Since(startTime).Milliseconds()
			return outcome, decodeErr
		}
		responseText.WriteString(content)
		if semantic && !foundSemanticOutput {
			firstTokenMs := time.Since(startTime).Milliseconds()
			outcome.FirstTokenMs = &firstTokenMs
			foundSemanticOutput = true
		}
		// Availability only needs a verified semantic answer. Some compatible
		// gateways keep an SSE connection open after the answer, which previously
		// turned a successful probe into a timeout.
		if probeResponseMatchesChallenge(responseText.String(), challenge.Expected) {
			outcome.ResponseMs = time.Since(startTime).Milliseconds()
			return outcome, nil
		}
	}
	outcome.ResponseMs = time.Since(startTime).Milliseconds()
	if limitedBody.N <= 0 {
		return outcome, errors.New("chat probe response exceeded size limit")
	}
	if err := scanner.Err(); err != nil {
		return outcome, err
	}
	if !foundTerminal {
		return outcome, errors.New("chat probe stream ended before terminal event")
	}
	if !foundSemanticOutput {
		return outcome, errors.New("chat probe stream has no semantic output")
	}
	if !probeResponseMatchesChallenge(responseText.String(), challenge.Expected) {
		return outcome, fmt.Errorf("chat probe challenge mismatch: expected %s", challenge.Expected)
	}
	return outcome, nil
}

func decodeProbeEvent(payload []byte) (bool, string, error) {
	event := struct {
		Choices []struct {
			Delta struct {
				Content          any   `json:"content"`
				ReasoningContent any   `json:"reasoning_content"`
				ToolCalls        []any `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
		Error    any    `json:"error"`
		Type     string `json:"type"`
		Response struct {
			Status string `json:"status"`
			Error  any    `json:"error"`
		} `json:"response"`
	}{}
	if err := json.Unmarshal(payload, &event); err != nil {
		return false, "", fmt.Errorf("decode chat probe event: %w", err)
	}
	if event.Error != nil || event.Response.Error != nil || event.Type == "response.failed" || event.Type == "response.incomplete" || event.Response.Status == "failed" || event.Response.Status == "incomplete" {
		return false, "", errors.New("chat probe received an upstream error event")
	}
	semantic := false
	content := strings.Builder{}
	for _, choice := range event.Choices {
		contentText := probePartText(choice.Delta.Content)
		reasoningText := probePartText(choice.Delta.ReasoningContent)
		content.WriteString(contentText)
		if strings.TrimSpace(contentText) != "" || strings.TrimSpace(reasoningText) != "" || len(choice.Delta.ToolCalls) > 0 {
			semantic = true
		}
	}
	return semantic, content.String(), nil
}

func probePartText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		parts := strings.Builder{}
		for _, item := range typed {
			if itemMap, ok := item.(map[string]any); ok {
				if text, ok := itemMap["text"].(string); ok {
					parts.WriteString(text)
				}
			}
		}
		return parts.String()
	default:
		return ""
	}
}

func openAIEndpointURL(baseURL string, endpointPath string) (string, error) {
	parsedURL, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return "", errors.New("invalid probe base URL")
	}
	basePath := strings.TrimRight(parsedURL.Path, "/")
	if !strings.HasSuffix(basePath, "/v1") {
		basePath += "/v1"
	}
	parsedURL.Path = basePath + "/" + strings.TrimLeft(endpointPath, "/")
	parsedURL.RawQuery = ""
	parsedURL.Fragment = ""
	return parsedURL.String(), nil
}

func newProbeChallenge() ProbeChallenge {
	left := 1 + rand.IntN(50)
	right := 1 + rand.IntN(50)
	operator := "+"
	expected := left + right
	if rand.IntN(2) == 1 {
		operator = "-"
		if right > left {
			left, right = right, left
		}
		expected = left - right
	}
	return ProbeChallenge{
		Prompt:   fmt.Sprintf("%d%s%d=? only number", left, operator, right),
		Expected: strconv.Itoa(expected),
	}
}

func probeResponseMatchesChallenge(responseText string, expected string) bool {
	for _, number := range probeNumberPattern.FindAllString(responseText, -1) {
		if number == expected {
			return true
		}
	}
	return false
}

type Scheduler struct {
	pipelines []PipelineConfig
	store     ProbeStore
	history   HistoryReader
	prober    *Prober
	now       func() time.Time
	handoffAt int64
	mu        sync.Mutex
	attempts  map[string]int64
	running   map[string]bool
	probes    sync.WaitGroup
}

func NewScheduler(pipelines []PipelineConfig, store ProbeStore, history HistoryReader) *Scheduler {
	return &Scheduler{
		pipelines: pipelines, store: store, history: history, prober: NewProber(),
		now: time.Now, attempts: make(map[string]int64), running: make(map[string]bool),
	}
}

func (scheduler *Scheduler) Run(ctx context.Context) {
	defer scheduler.probes.Wait()
	scheduler.schedule(ctx)
	ticker := time.NewTicker(probeScheduleTickSeconds * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			scheduler.schedule(ctx)
		}
	}
}

func (scheduler *Scheduler) schedule(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	nowTs := scheduler.now().Unix()
	records, err := scheduler.store.ReadSince(nowTs - windowSeconds)
	if err != nil {
		slog.Error("probe scheduler persistence unavailable", "error", err)
		return
	}
	legacyRecords, err := scheduler.history.Probes(ctx, scheduler.pipelines, nowTs-windowSeconds, nowTs)
	if err == nil {
		records = append(records, legacyRecords...)
	}
	// A service handoff stops new probes and lets existing ones persist before exit.
	probeContext := context.WithoutCancel(ctx)
	for _, pipeline := range scheduler.pipelines {
		if ctx.Err() != nil {
			return
		}
		if pipeline.Kind == "traffic-log" {
			continue
		}
		if interval := pipeline.ProbeIntervalSeconds; interval > 0 {
			if scheduler.claim(pipeline, sharedProbePeriod, interval, records, nowTs) {
				model := scheduler.nextProbeModel(pipeline, sharedProbePeriod, records)
				scheduler.probes.Go(func() { scheduler.runProbe(probeContext, pipeline, sharedProbePeriod, model) })
			}
			continue
		}
		for _, period := range []struct {
			name     string
			interval int64
		}{{"1h", shortProbeInterval}, {"24h", longProbeInterval}} {
			if scheduler.claim(pipeline, period.name, period.interval, records, nowTs) {
				model := scheduler.nextProbeModel(pipeline, period.name, records)
				scheduler.probes.Go(func() { scheduler.runProbe(probeContext, pipeline, period.name, model) })
			}
		}
	}
}

func (scheduler *Scheduler) nextProbeModel(pipeline PipelineConfig, period string, records []ProbeRecord) string {
	models := probeSequence(pipeline)
	if len(models) == 0 {
		return pipeline.ProbeModel
	}
	if len(models) == 1 {
		return models[0]
	}
	latestAt := int64(-1)
	latestIndex := -1
	for _, record := range records {
		if record.GroupName != pipeline.GroupName || record.Period != period || record.TestTime < latestAt {
			continue
		}
		for index, model := range models {
			if model != record.ModelName {
				continue
			}
			latestAt, latestIndex = record.TestTime, index
			break
		}
	}
	if latestIndex < 0 {
		return models[0]
	}
	return models[(latestIndex+1)%len(models)]
}

func (scheduler *Scheduler) claim(pipeline PipelineConfig, period string, interval int64, records []ProbeRecord, nowTs int64) bool {
	// The legacy scheduler can exit before an in-flight attempt reaches disk.
	if scheduler.handoffAt > 0 && nowTs-scheduler.handoffAt < interval {
		return false
	}
	key := pipeline.GroupName + ":" + period
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	if scheduler.running[key] || scheduler.attempts[key] > nowTs-interval {
		return false
	}
	if _, seenAttempt := scheduler.attempts[key]; !seenAttempt {
		for _, record := range records {
			if isMaintenanceCancellation(record) {
				continue
			}
			if record.Period == period && record.GroupName == pipeline.GroupName && record.TestTime > nowTs-interval {
				return false
			}
		}
	}
	scheduler.attempts[key] = nowTs
	scheduler.running[key] = true
	return true
}

func (scheduler *Scheduler) runProbe(parent context.Context, pipeline PipelineConfig, period string, selectedModel ...string) {
	key := pipeline.GroupName + ":" + period
	defer func() {
		scheduler.mu.Lock()
		delete(scheduler.running, key)
		scheduler.mu.Unlock()
	}()
	if parent.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, probeTimeoutSeconds*time.Second)
	defer cancel()
	startedAt := scheduler.now().Unix()
	model := strings.TrimSpace(pipeline.ProbeModel)
	if sequence := probeSequence(pipeline); len(sequence) > 0 && model == "" {
		model = sequence[0]
	}
	if len(selectedModel) > 0 && strings.TrimSpace(selectedModel[0]) != "" {
		model = strings.TrimSpace(selectedModel[0])
	}
	probePipeline := pipeline
	probePipeline.ProbeModel = model
	outcome, err := scheduler.prober.Run(ctx, probePipeline)
	if parentErr := parent.Err(); parentErr != nil && errors.Is(err, parentErr) {
		return
	}
	record := ProbeRecord{
		GroupName: pipeline.GroupName, ModelName: model, Period: period,
		TestTime: startedAt, Success: err == nil, ResponseMs: outcome.ResponseMs,
		FirstTokenMs: outcome.FirstTokenMs, StatusCode: outcome.StatusCode, Source: "independent_probe",
	}
	if err != nil {
		record.Error = err.Error()
	}
	if appendErr := scheduler.store.Append(record); appendErr != nil {
		slog.Error("persist probe sample failed", "group", pipeline.GroupName, "error", appendErr)
	}
}
