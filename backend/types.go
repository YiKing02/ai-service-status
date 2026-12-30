package main

type PipelineConfig struct {
	DisplayName          string         `json:"display_name"`
	GroupName            string         `json:"group_name"`
	Kind                 string         `json:"kind"`
	ProbeModel           string         `json:"probe_model,omitempty"`
	ProbeModels          []string       `json:"probe_models,omitempty"`
	LegacyProbeModels    []string       `json:"legacy_probe_models,omitempty"`
	ActualGroupNames     []string       `json:"actual_group_names,omitempty"`
	TokenGroupNames      []string       `json:"token_group_names,omitempty"`
	TrafficModels        []string       `json:"traffic_models,omitempty"`
	BaseURLEnv           string         `json:"base_url_env,omitempty"`
	KeyEnv               string         `json:"key_env,omitempty"`
	ProbePath            string         `json:"probe_path,omitempty"`
	ProbeTemperature     *float64       `json:"probe_temperature,omitempty"`
	ProbeMaxTokens       int            `json:"probe_max_tokens,omitempty"`
	ProbeIntervalSeconds int64          `json:"probe_interval_seconds,omitempty"`
	ProbeExtraBody       map[string]any `json:"probe_extra_body,omitempty"`
}

type FileConfig struct {
	Pipelines []PipelineConfig `json:"pipelines"`
}

type PublicPipelineTarget struct {
	DisplayName     string   `json:"display_name"`
	GroupName       string   `json:"group_name"`
	Kind            string   `json:"kind"`
	TokenGroupNames []string `json:"token_group_names,omitempty"`
}

type ServiceStatusResponse struct {
	Success bool                 `json:"success"`
	Message string               `json:"message,omitempty"`
	Data    ServiceStatusPayload `json:"data"`
}

type ServiceStatusPayload struct {
	Window            string                  `json:"window"`
	WindowSeconds     int64                   `json:"window_seconds"`
	WindowDays        int                     `json:"window_days"`
	HourBucketSeconds int64                   `json:"hour_bucket_seconds"`
	DayBucketSeconds  int64                   `json:"day_bucket_seconds"`
	RefreshedAt       int64                   `json:"refreshed_at"`
	TargetPipelines   []PublicPipelineTarget  `json:"target_pipelines"`
	Summary           ServiceStatusSummary    `json:"summary"`
	Pipelines         []ServiceStatusPipeline `json:"pipelines"`
}

type ServiceStatusSummary struct {
	Total    int `json:"total"`
	Normal   int `json:"normal"`
	Degraded int `json:"degraded"`
	Fault    int `json:"fault"`
	Untested int `json:"untested"`
	Disabled int `json:"disabled"`
}

type ServiceStatusPipeline struct {
	PipelineName         string                `json:"pipeline_name"`
	ProbeModel           string                `json:"probe_model,omitempty"`
	ProbeModels          []string              `json:"probe_models,omitempty"`
	GroupName            string                `json:"group_name"`
	Source               string                `json:"source"`
	State                string                `json:"state"`
	RequestCount         int64                 `json:"request_count"`
	SuccessCount         int64                 `json:"success_count"`
	FailureCount         int64                 `json:"failure_count"`
	SuccessRate          float64               `json:"success_rate"`
	AvgResponseMs        int64                 `json:"avg_response_ms"`
	P50ResponseMs        int64                 `json:"p50_response_ms"`
	P90ResponseMs        int64                 `json:"p90_response_ms"`
	LastResponseMs       int64                 `json:"last_response_ms"`
	LastRequestAt        int64                 `json:"last_request_at"`
	LastProbeAt          int64                 `json:"last_probe_at"`
	LastProbeMs          int64                 `json:"last_probe_ms"`
	ProbeCount           int64                 `json:"probe_count"`
	AvailabilityRate     *float64              `json:"availability_rate"`
	FirstTokenMs         *int64                `json:"first_token_ms"`
	MetricsWindowSeconds int64                 `json:"metrics_window_seconds"`
	MetricsSampleCount   int64                 `json:"metrics_sample_count"`
	MetricsSource        string                `json:"metrics_source"`
	EnabledChannelCount  int64                 `json:"enabled_channel_count"`
	EnabledModelCount    int64                 `json:"enabled_model_count"`
	ShortBucketSeconds   int64                 `json:"short_bucket_seconds"`
	HourBuckets          []ServiceStatusBucket `json:"hour_buckets"`
	DayBuckets           []ServiceStatusBucket `json:"day_buckets"`
}

type ServiceStatusBucket struct {
	StartTS       int64   `json:"start_ts"`
	EndTS         int64   `json:"end_ts"`
	RequestCount  int64   `json:"request_count"`
	SuccessCount  int64   `json:"success_count"`
	FailureCount  int64   `json:"failure_count"`
	SuccessRate   float64 `json:"success_rate"`
	AvgResponseMs int64   `json:"avg_response_ms"`
	State         string  `json:"state"`
	Source        string  `json:"source"`
}

type AbilitySummary struct {
	EnabledModelCount   int64
	EnabledChannelCount int64
}

type ProbeRecord struct {
	GroupName    string `json:"group_name"`
	ModelName    string `json:"model_name"`
	Period       string `json:"period"`
	TestTime     int64  `json:"test_time"`
	Success      bool   `json:"success"`
	ResponseMs   int64  `json:"response_ms"`
	FirstTokenMs *int64 `json:"first_token_ms,omitempty"`
	StatusCode   int    `json:"status_code,omitempty"`
	Source       string `json:"source"`
	Error        string `json:"error,omitempty"`
}

type TrafficRecord struct {
	GroupName string
	ModelName string
	TokenName string
	TestTime  int64
	Type      int
	UseTime   int
	RequestID string
	Other     string
}

const (
	probeScheduleTickSeconds = 30
	sharedProbePeriod        = "shared"
	shortProbeInterval       = int64(120)
	longProbeInterval        = int64(7200)
	shortBucketCount         = 30
	shortWindowSeconds       = shortProbeInterval * shortBucketCount
	longBucketCount          = 12
	imageBucketInterval      = int64(300)
	imageBucketCount         = 12
	windowSeconds            = longProbeInterval * longBucketCount
	normalSpeedMs            = int64(10_000)
	probeTimeoutSeconds      = 90
)
