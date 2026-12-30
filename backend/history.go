package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type HistoryReader interface {
	Abilities(context.Context, []PipelineConfig) (map[string]AbilitySummary, error)
	Probes(context.Context, []PipelineConfig, int64, int64) ([]ProbeRecord, error)
	Traffic(context.Context, []PipelineConfig, int64, int64) ([]TrafficRecord, error)
	CacheUsageHourly(context.Context, []string, int64, int64) ([]CacheUsageHourlyRow, error)
	Ping(context.Context) error
	Close()
}

type EmptyHistoryReader struct{}

func (EmptyHistoryReader) Abilities(context.Context, []PipelineConfig) (map[string]AbilitySummary, error) {
	return map[string]AbilitySummary{}, nil
}
func (EmptyHistoryReader) Probes(context.Context, []PipelineConfig, int64, int64) ([]ProbeRecord, error) {
	return []ProbeRecord{}, nil
}
func (EmptyHistoryReader) Traffic(context.Context, []PipelineConfig, int64, int64) ([]TrafficRecord, error) {
	return []TrafficRecord{}, nil
}
func (EmptyHistoryReader) CacheUsageHourly(context.Context, []string, int64, int64) ([]CacheUsageHourlyRow, error) {
	return []CacheUsageHourlyRow{}, nil
}
func (EmptyHistoryReader) Ping(context.Context) error { return nil }
func (EmptyHistoryReader) Close()                     {}

type PostgresHistoryReader struct {
	pool *pgxpool.Pool
}

func NewPostgresHistoryReader(ctx context.Context, databaseURL string) (*PostgresHistoryReader, error) {
	poolConfig, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	if poolConfig.ConnConfig.RuntimeParams == nil {
		poolConfig.ConnConfig.RuntimeParams = make(map[string]string)
	}
	poolConfig.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	poolConfig.ConnConfig.RuntimeParams["statement_timeout"] = "10000"
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	reader := &PostgresHistoryReader{pool: pool}
	if err := reader.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect read-only history database: %w", err)
	}
	return reader, nil
}

func (reader *PostgresHistoryReader) Ping(ctx context.Context) error {
	return reader.pool.Ping(ctx)
}

func (reader *PostgresHistoryReader) Close() {
	reader.pool.Close()
}

func (reader *PostgresHistoryReader) Abilities(ctx context.Context, pipelines []PipelineConfig) (map[string]AbilitySummary, error) {
	abilityPipelines := make([]PipelineConfig, 0, len(pipelines))
	for _, pipeline := range pipelines {
		if pipeline.Kind == "service-line" && pipeline.BaseURLEnv == "" {
			abilityPipelines = append(abilityPipelines, pipeline)
		}
	}
	groups := uniquePipelineGroups(abilityPipelines, false)
	if len(groups) == 0 {
		return map[string]AbilitySummary{}, nil
	}
	rows, err := reader.pool.Query(ctx, `
		SELECT "group", COUNT(DISTINCT model), COUNT(DISTINCT channel_id)
		FROM abilities
		WHERE "group" = ANY($1) AND enabled = TRUE
		GROUP BY "group"`, groups)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byGroup := make(map[string]AbilitySummary, len(groups))
	for rows.Next() {
		var group string
		var summary AbilitySummary
		if err := rows.Scan(&group, &summary.EnabledModelCount, &summary.EnabledChannelCount); err != nil {
			return nil, err
		}
		byGroup[group] = summary
	}
	return byGroup, rows.Err()
}

func (reader *PostgresHistoryReader) Probes(ctx context.Context, pipelines []PipelineConfig, startTimestamp int64, endTimestamp int64) ([]ProbeRecord, error) {
	groups := uniquePipelineGroups(pipelines, false)
	if len(groups) == 0 {
		return []ProbeRecord{}, nil
	}
	rows, err := reader.pool.Query(ctx, `
		SELECT "group", model_name, created_at, type, use_time, COALESCE(other, '')
		FROM logs
		WHERE "group" = ANY($1)
		  AND created_at >= $2 AND created_at <= $3
		  AND token_name = ANY($4)
		  AND type = ANY($5)
		ORDER BY created_at ASC`, groups, startTimestamp, endTimestamp, []string{"服务监控", "模型测试"}, []int32{2, 5})
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	allowedModels := pipelineModelsByGroup(pipelines, false)
	records := make([]ProbeRecord, 0)
	for rows.Next() {
		var group, modelName, other string
		var createdAt int64
		var logType, useTime int
		if err := rows.Scan(&group, &modelName, &createdAt, &logType, &useTime, &other); err != nil {
			return nil, err
		}
		if !stringSetContains(allowedModels[group], modelName) {
			continue
		}
		metadata := parseJSONMap(other)
		if clientDisconnected(metadata) {
			continue
		}
		period, _ := metadata["service_status_probe_period"].(string)
		if period != "1h" && period != "24h" {
			continue
		}
		responseMs := positiveJSONNumber(metadata, "probe_response_ms")
		if responseMs == 0 {
			responseMs = positiveJSONNumber(metadata, "frt")
		}
		if responseMs == 0 && useTime > 0 {
			responseMs = int64(useTime) * 1000
		}
		var firstTokenMs *int64
		if value, ok := nonNegativeJSONNumber(metadata, "first_token_ms"); ok {
			firstTokenMs = &value
		}
		records = append(records, ProbeRecord{
			GroupName: group, ModelName: modelName, Period: period, TestTime: createdAt,
			Success: logType == 2 && !streamMetadataFailed(metadata), ResponseMs: responseMs,
			FirstTokenMs: firstTokenMs, Source: "newapi_history",
		})
	}
	return records, rows.Err()
}

func (reader *PostgresHistoryReader) Traffic(ctx context.Context, pipelines []PipelineConfig, startTimestamp int64, endTimestamp int64) ([]TrafficRecord, error) {
	groups := uniquePipelineGroups(pipelines, true)
	if len(groups) == 0 {
		return []TrafficRecord{}, nil
	}
	modelsByGroup := pipelineModelsByGroup(pipelines, true)
	allModels := make([]string, 0)
	seenModels := make(map[string]struct{})
	for _, models := range modelsByGroup {
		for model := range models {
			if _, exists := seenModels[model]; !exists {
				seenModels[model] = struct{}{}
				allModels = append(allModels, model)
			}
		}
	}
	rows, err := reader.pool.Query(ctx, `
		SELECT "group", model_name, token_name, created_at, type, use_time, request_id, COALESCE(other, '')
		FROM logs
		WHERE "group" = ANY($1) AND model_name = ANY($2)
		  AND created_at >= $3 AND created_at <= $4
		  AND token_name <> ALL($5) AND type = ANY($6)
		ORDER BY created_at ASC`, groups, allModels, startTimestamp, endTimestamp, []string{"服务监控", "模型测试"}, []int32{2, 5})
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]TrafficRecord, 0)
	for rows.Next() {
		record := TrafficRecord{}
		if err := rows.Scan(&record.GroupName, &record.ModelName, &record.TokenName, &record.TestTime, &record.Type, &record.UseTime, &record.RequestID, &record.Other); err != nil {
			return nil, err
		}
		if !stringSetContains(modelsByGroup[record.GroupName], record.ModelName) || !isImageTraffic(record) {
			continue
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func (reader *PostgresHistoryReader) CacheUsageHourly(ctx context.Context, tokenGroups []string, startTimestamp int64, endTimestamp int64) ([]CacheUsageHourlyRow, error) {
	if len(tokenGroups) == 0 {
		return []CacheUsageHourlyRow{}, nil
	}
	// Mirrors new-api's /api/data/cache-usage formula for non-Claude GPT groups:
	// SUM(other.cache_tokens) / SUM(GREATEST(prompt_tokens, 0)), excluding probe logs.
	// Uses regex extraction instead of full JSONB casting so 25h scans stay well under
	// the read-only pool's 10s statement_timeout (~1.8s vs >10s).
	rows, err := reader.pool.Query(ctx, `
		SELECT
			"group",
			(created_at - (created_at % 3600)) AS bucket,
			COALESCE(SUM(COALESCE(NULLIF(substring(other FROM '"cache_tokens"\s*:\s*([0-9]{1,19})'), '')::bigint, 0)), 0) AS hit_tokens,
			COALESCE(SUM(GREATEST(prompt_tokens, 0)), 0) AS prompt_tokens
		FROM logs
		WHERE created_at >= $2 AND created_at < $3
			AND type = 2
			AND (COALESCE(token_id, 0) <> 0 OR COALESCE(token_name, '') NOT IN ('服务监控', '模型测试'))
			AND "group" = ANY($1)
		GROUP BY "group", bucket
		ORDER BY "group" ASC, bucket ASC`, tokenGroups, startTimestamp, endTimestamp)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]CacheUsageHourlyRow, 0)
	for rows.Next() {
		var row CacheUsageHourlyRow
		if err := rows.Scan(&row.TokenGroup, &row.Bucket, &row.HitTokens, &row.PromptTokens); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func uniquePipelineGroups(pipelines []PipelineConfig, trafficOnly bool) []string {
	seen := make(map[string]struct{})
	groups := make([]string, 0)
	for _, pipeline := range pipelines {
		if (pipeline.Kind == "traffic-log") != trafficOnly {
			continue
		}
		for _, group := range actualGroups(pipeline) {
			if _, exists := seen[group]; exists {
				continue
			}
			seen[group] = struct{}{}
			groups = append(groups, group)
		}
	}
	return groups
}

func pipelineModelsByGroup(pipelines []PipelineConfig, trafficOnly bool) map[string]map[string]struct{} {
	modelsByGroup := make(map[string]map[string]struct{})
	for _, pipeline := range pipelines {
		if (pipeline.Kind == "traffic-log") != trafficOnly {
			continue
		}
		models := probeModels(pipeline)
		if trafficOnly {
			models = pipeline.TrafficModels
		}
		for _, group := range actualGroups(pipeline) {
			if modelsByGroup[group] == nil {
				modelsByGroup[group] = make(map[string]struct{})
			}
			for _, model := range models {
				modelsByGroup[group][model] = struct{}{}
			}
		}
	}
	return modelsByGroup
}

func stringSetContains(values map[string]struct{}, value string) bool {
	_, exists := values[value]
	return exists
}

func parseJSONMap(raw string) map[string]any {
	values := make(map[string]any)
	_ = json.Unmarshal([]byte(raw), &values)
	return values
}

func positiveJSONNumber(values map[string]any, key string) int64 {
	value, ok := nonNegativeJSONNumber(values, key)
	if !ok || value <= 0 {
		return 0
	}
	return value
}

func nonNegativeJSONNumber(values map[string]any, key string) (int64, bool) {
	value, exists := values[key]
	if !exists {
		return 0, false
	}
	switch number := value.(type) {
	case float64:
		if number >= 0 {
			return int64(number + 0.5), true
		}
	case json.Number:
		parsed, err := number.Int64()
		return parsed, err == nil && parsed >= 0
	}
	return 0, false
}

func streamMetadataFailed(values map[string]any) bool {
	streamStatus, ok := values["stream_status"].(map[string]any)
	if !ok {
		return false
	}
	status, _ := streamStatus["status"].(string)
	return status != "" && status != "ok"
}

func clientDisconnected(metadata map[string]any) bool {
	stream, _ := metadata["stream_status"].(map[string]any)
	code, _ := metadata["error_code"].(string)
	reason, _ := metadata["abnormal_billing_reason"].(string)
	outcome, _ := stream["response_status"].(string)
	if reason == "upstream_failed_before_output" || reason == "upstream_interrupted" || outcome == "failed" || outcome == "incomplete" {
		return false
	}
	// A bare HTTP 499 can also come from an upstream. Use NewAPI's attribution.
	return code == "client_disconnected" || stream["end_reason"] == "client_gone" ||
		reason == "client_disconnected_before_output" || reason == "client_disconnected_mid_stream"
}

func isImageTraffic(record TrafficRecord) bool {
	other := record.Other
	if strings.Contains(other, `"request_path":"/v1/images/generations`) ||
		strings.Contains(other, `"request_path":"/v1/images/edits`) ||
		strings.Contains(other, `"request_path":"/pg/images/generations`) ||
		strings.Contains(other, `"request_path":"/pg/images/edits`) ||
		strings.Contains(other, `"image_generation_call":true`) {
		return true
	}
	return strings.HasPrefix(record.ModelName, "gemini-") && strings.Contains(record.ModelName, "image") &&
		strings.Contains(other, `"request_path":"/v1beta/models/`+record.ModelName+`:generateContent`)
}
