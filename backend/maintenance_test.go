package main

import "testing"

func TestMaintenanceCancellationDoesNotHideRealTimeouts(t *testing.T) {
	now := int64(2000000)
	pipeline := PipelineConfig{GroupName: "gpt-plus", DisplayName: "gpt-plus", Kind: "service-line", ProbeModel: "gpt-6.1-sol"}
	records := []ProbeRecord{
		{GroupName: "gpt-plus", ModelName: "gpt-6.1-sol", Period: "1h", TestTime: now - 2, Source: "independent_probe", Error: `Post "http://upstream.example:8080/v1/chat/completions": terminated signal received`},
		{GroupName: "gpt-plus", ModelName: "gpt-6.1-sol", Period: "1h", TestTime: now - 1, Source: "independent_probe", Error: "context deadline exceeded"},
	}
	payload := buildPayload([]PipelineConfig{pipeline}, records, nil, map[string]AbilitySummary{"gpt-plus": {EnabledChannelCount: 1}}, now)
	if payload.Pipelines[0].RequestCount != 1 || payload.Pipelines[0].FailureCount != 1 {
		t.Fatalf("real timeout was hidden or maintenance counted: %+v", payload.Pipelines[0])
	}
	scheduler := NewScheduler(nil, &MemoryProbeStore{}, EmptyHistoryReader{})
	if !scheduler.claim(pipeline, "1h", 120, records[:1], now) {
		t.Fatal("maintenance cancellation suppressed replacement probe")
	}
}

func TestClientDisconnectDoesNotEnterTrafficAvailability(t *testing.T) {
	now := int64(2_000_000)
	config := PipelineConfig{GroupName: "image", DisplayName: "image", Kind: "traffic-log", TrafficModels: []string{"image-model"}}
	traffic := []TrafficRecord{
		{Type: 5, Other: `{"error_code":"client_disconnected","status_code":499}`},
		{Type: 5, Other: `{"stream_status":{"end_reason":"client_gone"},"status_code":499}`},
		{Type: 2, Other: `{"duration_ms":33,"abnormal_billing_reason":"client_disconnected_mid_stream"}`},
		{Type: 5, Other: `{"status_code":499,"error_code":"bad_response_status_code"}`},
		{Type: 5, Other: `{"status_code":503,"stream_status":{"end_reason":"timeout"}}`},
		{Type: 5, Other: `{"stream_status":{"end_reason":"client_gone","response_status":"failed"}}`},
		{Type: 2, Other: `{"duration_ms":100}`},
	}
	for index := range traffic {
		traffic[index].GroupName = config.GroupName
		traffic[index].ModelName = config.TrafficModels[0]
		traffic[index].TestTime = now - int64(len(traffic)-index)
	}
	pipeline := buildPayload([]PipelineConfig{config}, nil, traffic, nil, now).Pipelines[0]
	if pipeline.RequestCount != 4 || pipeline.SuccessCount != 1 || pipeline.FailureCount != 3 {
		t.Fatalf("unexpected traffic availability: requests=%d success=%d failure=%d",
			pipeline.RequestCount, pipeline.SuccessCount, pipeline.FailureCount)
	}
}
