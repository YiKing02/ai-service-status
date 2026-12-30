package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type RuntimeConfig struct {
	ListenAddr       string
	DatabaseURL      string
	DataDir          string
	PublicDir        string
	NewAPIBaseURL    string
	SchedulerEnabled bool
	ProbeHandoffAt   int64
	Pipelines        []PipelineConfig
}

func loadRuntimeConfig() (RuntimeConfig, error) {
	configPath := strings.TrimSpace(os.Getenv("SERVICE_STATUS_CONFIG"))
	if configPath == "" {
		return RuntimeConfig{}, errors.New("SERVICE_STATUS_CONFIG is required")
	}
	configBytes, err := os.ReadFile(filepath.Clean(configPath))
	if err != nil {
		return RuntimeConfig{}, fmt.Errorf("read pipeline config: %w", err)
	}
	fileConfig := FileConfig{}
	if err := json.Unmarshal(configBytes, &fileConfig); err != nil {
		return RuntimeConfig{}, fmt.Errorf("decode pipeline config: %w", err)
	}
	if err := validatePipelines(fileConfig.Pipelines); err != nil {
		return RuntimeConfig{}, err
	}
	listenAddr := strings.TrimSpace(os.Getenv("SERVICE_STATUS_LISTEN_ADDR"))
	if listenAddr == "" {
		listenAddr = ":8080"
	}
	dataDir := strings.TrimSpace(os.Getenv("SERVICE_STATUS_DATA_DIR"))
	if dataDir == "" {
		dataDir = "/data"
	}
	newAPIBaseURL := strings.TrimSpace(os.Getenv("SERVICE_STATUS_NEWAPI_BASE_URL"))
	if newAPIBaseURL == "" {
		newAPIBaseURL = "http://newapi:3000"
	}
	var probeHandoffAt int64
	if raw := os.Getenv("SERVICE_STATUS_PROBE_HANDOFF_AT"); raw != "" {
		probeHandoffAt, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || probeHandoffAt <= 0 {
			return RuntimeConfig{}, errors.New("SERVICE_STATUS_PROBE_HANDOFF_AT must be a positive Unix timestamp")
		}
	}
	return RuntimeConfig{
		ListenAddr:       listenAddr,
		DatabaseURL:      strings.TrimSpace(os.Getenv("SERVICE_STATUS_DATABASE_URL")),
		DataDir:          dataDir,
		PublicDir:        strings.TrimSpace(os.Getenv("SERVICE_STATUS_PUBLIC_DIR")),
		NewAPIBaseURL:    newAPIBaseURL,
		SchedulerEnabled: parseEnvBool("SERVICE_STATUS_SCHEDULER_ENABLED", true),
		ProbeHandoffAt:   probeHandoffAt,
		Pipelines:        fileConfig.Pipelines,
	}, nil
}

func validatePipelines(pipelines []PipelineConfig) error {
	if len(pipelines) == 0 {
		return errors.New("pipeline config must contain at least one pipeline")
	}
	seenGroups := make(map[string]struct{}, len(pipelines))
	for index := range pipelines {
		pipeline := &pipelines[index]
		pipeline.DisplayName = strings.TrimSpace(pipeline.DisplayName)
		pipeline.GroupName = strings.TrimSpace(pipeline.GroupName)
		pipeline.Kind = strings.TrimSpace(pipeline.Kind)
		pipeline.ProbeModel = strings.TrimSpace(pipeline.ProbeModel)
		pipeline.BaseURLEnv = strings.TrimSpace(pipeline.BaseURLEnv)
		pipeline.KeyEnv = strings.TrimSpace(pipeline.KeyEnv)
		pipeline.ProbePath = strings.TrimSpace(pipeline.ProbePath)
		if len(pipeline.ProbeModels) > 0 {
			models := make([]string, 0, len(pipeline.ProbeModels))
			seenModels := make(map[string]struct{}, len(pipeline.ProbeModels))
			for _, rawModel := range pipeline.ProbeModels {
				model := strings.TrimSpace(rawModel)
				if model == "" {
					return fmt.Errorf("pipeline %q probe_models contains an empty model", pipeline.GroupName)
				}
				if _, exists := seenModels[model]; exists {
					return fmt.Errorf("pipeline %q probe_models contains duplicate model %q", pipeline.GroupName, model)
				}
				seenModels[model] = struct{}{}
				models = append(models, model)
			}
			pipeline.ProbeModels = models
			if pipeline.ProbeModel == "" {
				pipeline.ProbeModel = models[0]
			}
			if pipeline.ProbeModel != models[0] {
				return fmt.Errorf("pipeline %q probe_model must be the first entry in probe_models", pipeline.GroupName)
			}
		}
		if pipeline.ProbeMaxTokens < 0 || pipeline.ProbeMaxTokens > 128 {
			return fmt.Errorf("pipeline %q probe_max_tokens must be between 1 and 128", pipeline.GroupName)
		}
		interval := pipeline.ProbeIntervalSeconds
		if interval < 0 || (interval > 0 && (interval%probeScheduleTickSeconds != 0 || shortWindowSeconds%interval != 0)) {
			return fmt.Errorf("pipeline %q probe_interval_seconds must be a multiple of %d that divides %d", pipeline.GroupName, probeScheduleTickSeconds, shortWindowSeconds)
		}
		if pipeline.DisplayName == "" || pipeline.GroupName == "" {
			return fmt.Errorf("pipeline %d requires display_name and group_name", index)
		}
		if _, exists := seenGroups[pipeline.GroupName]; exists {
			return fmt.Errorf("duplicate pipeline group_name %q", pipeline.GroupName)
		}
		seenGroups[pipeline.GroupName] = struct{}{}
		switch pipeline.Kind {
		case "service-line":
			if pipeline.ProbeModel == "" || pipeline.KeyEnv == "" {
				return fmt.Errorf("service-line %q requires probe_model and key_env", pipeline.GroupName)
			}
		case "entry", "api-health":
			if pipeline.ProbePath == "" || pipeline.BaseURLEnv == "" {
				return fmt.Errorf("endpoint pipeline %q requires probe_path and base_url_env", pipeline.GroupName)
			}
		case "traffic-log":
			if len(pipeline.TrafficModels) == 0 {
				return fmt.Errorf("traffic-log %q requires traffic_models", pipeline.GroupName)
			}
		default:
			return fmt.Errorf("pipeline %q has unsupported kind %q", pipeline.GroupName, pipeline.Kind)
		}
	}
	return nil
}

func parseEnvBool(name string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func actualGroups(pipeline PipelineConfig) []string {
	if len(pipeline.ActualGroupNames) > 0 {
		return append([]string(nil), pipeline.ActualGroupNames...)
	}
	return []string{pipeline.GroupName}
}

func probeModels(pipeline PipelineConfig) []string {
	models := make([]string, 0, len(pipeline.ProbeModels)+1+len(pipeline.LegacyProbeModels))
	seen := make(map[string]struct{}, cap(models))
	for _, rawModel := range append(probeSequence(pipeline), pipeline.LegacyProbeModels...) {
		model := strings.TrimSpace(rawModel)
		if model == "" {
			continue
		}
		if _, exists := seen[model]; exists {
			continue
		}
		seen[model] = struct{}{}
		models = append(models, model)
	}
	return models
}

func probeSequence(pipeline PipelineConfig) []string {
	if len(pipeline.ProbeModels) > 0 {
		return append([]string(nil), pipeline.ProbeModels...)
	}
	if pipeline.ProbeModel == "" {
		return nil
	}
	return []string{pipeline.ProbeModel}
}
