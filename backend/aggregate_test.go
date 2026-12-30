package main

import "testing"

func TestBuildPayloadMergesLegacyAndCurrentProbeModels(t *testing.T) {
	nowTs := int64(2_000_000)
	pipeline := PipelineConfig{
		DisplayName: "gpt-plus", GroupName: "gpt-plus", Kind: "service-line",
		ProbeModel: "gpt-6.1-sol", LegacyProbeModels: []string{"gpt-5.6-sol"},
		BaseURLEnv: "TEST_BASE", KeyEnv: "TEST_KEY",
	}
	legacyTTFT := int64(500)
	currentTTFT := int64(700)
	records := []ProbeRecord{
		{GroupName: "gpt-plus", ModelName: "gpt-5.6-sol", Period: "1h", TestTime: nowTs - 220, Success: true, ResponseMs: 900, FirstTokenMs: &legacyTTFT},
		{GroupName: "gpt-plus", ModelName: "gpt-6.1-sol", Period: "1h", TestTime: nowTs - 100, Success: true, ResponseMs: 11_000, FirstTokenMs: &currentTTFT},
		{GroupName: "gpt-plus", ModelName: "gpt-6.1-sol", Period: "24h", TestTime: nowTs - 100, Success: true, ResponseMs: 11_000},
	}
	payload := buildPayload([]PipelineConfig{pipeline}, records, nil, map[string]AbilitySummary{"gpt-plus": {EnabledChannelCount: 2, EnabledModelCount: 1}}, nowTs)
	status := payload.Pipelines[0]
	if status.RequestCount != 2 || status.SuccessCount != 2 {
		t.Fatalf("legacy and current probes were not merged: %+v", status)
	}
	if status.State != "degraded" {
		t.Fatalf("latest >10s probe should be degraded, got %s", status.State)
	}
	if status.FirstTokenMs == nil || *status.FirstTokenMs != 600 {
		t.Fatalf("unexpected semantic TTFT average: %v", status.FirstTokenMs)
	}
	if len(status.HourBuckets) != 30 || len(status.DayBuckets) != 12 {
		t.Fatalf("bucket contract changed: hour=%d day=%d", len(status.HourBuckets), len(status.DayBuckets))
	}
}

func TestSharedProbeSamplesPopulateBothWindows(t *testing.T) {
	nowTs := int64(2_000_000)
	pipeline := PipelineConfig{
		DisplayName: "Gemini-pro", GroupName: "gemini分组", Kind: "service-line",
		ProbeModel: "gemini-3.5-flash-lite", LegacyProbeModels: []string{"gemini-3.8-flash"},
		ProbeIntervalSeconds: 600, BaseURLEnv: "TEST_BASE", KeyEnv: "TEST_KEY",
	}
	records := []ProbeRecord{
		{GroupName: pipeline.GroupName, ModelName: "gemini-3.8-flash", Period: "24h", TestTime: nowTs - 7500},
		{GroupName: pipeline.GroupName, ModelName: pipeline.ProbeModel, Period: sharedProbePeriod, TestTime: nowTs - 650, Success: true, ResponseMs: 900},
		{GroupName: pipeline.GroupName, ModelName: "gemini-3.8-flash", Period: "1h", TestTime: nowTs - 90},
		{GroupName: pipeline.GroupName, ModelName: pipeline.ProbeModel, Period: sharedProbePeriod, TestTime: nowTs - 50, Success: true, ResponseMs: 1000},
	}
	status := buildPayload([]PipelineConfig{pipeline}, records, nil, nil, nowTs).Pipelines[0]
	if status.State != "normal" || status.LastProbeAt != nowTs-50 || status.ProbeCount != 3 || status.ShortBucketSeconds != 600 || len(status.HourBuckets) != 6 {
		t.Fatalf("unexpected status for current Gemini probe: %+v", status)
	}
	if status.HourBuckets[4].SuccessCount != 1 || status.HourBuckets[5].SuccessCount != 1 || status.HourBuckets[5].FailureCount != 1 {
		t.Fatalf("unexpected 10-minute buckets: %+v", status.HourBuckets)
	}
	if len(status.DayBuckets) != 12 || status.DayBuckets[10].FailureCount != 1 || status.DayBuckets[11].SuccessCount != 2 {
		t.Fatalf("unexpected daily buckets: %+v", status.DayBuckets)
	}
}

func TestTrafficPipelineUsesLogsWithoutActiveProbe(t *testing.T) {
	nowTs := int64(2_000_000)
	pipeline := PipelineConfig{
		DisplayName: "gpt-image", GroupName: "gpt-image", Kind: "traffic-log",
		ActualGroupNames: []string{"gpt-image-2"}, TrafficModels: []string{"gpt-image-2"},
	}
	traffic := []TrafficRecord{
		{GroupName: "gpt-image-2", ModelName: "gpt-image-2", TestTime: nowTs - 30, Type: 2, UseTime: 2, RequestID: "one", Other: `{"request_path":"/v1/images/generations"}`},
		{GroupName: "gpt-image-2", ModelName: "gpt-image-2", TestTime: nowTs - 20, Type: 5, RequestID: "two", Other: `{"request_path":"/v1/images/generations"}`},
	}
	payload := buildPayload([]PipelineConfig{pipeline}, nil, traffic, nil, nowTs)
	status := payload.Pipelines[0]
	if status.Source != "traffic" || status.State != "degraded" || status.RequestCount != 2 {
		t.Fatalf("unexpected traffic aggregation: %+v", status)
	}
}
