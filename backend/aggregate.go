package main

import (
	"sort"
	"strings"
)

func buildPayload(pipelines []PipelineConfig, records []ProbeRecord, traffic []TrafficRecord, abilities map[string]AbilitySummary, nowTs int64) ServiceStatusPayload {
	payload := ServiceStatusPayload{
		Window: "24h", WindowSeconds: windowSeconds, WindowDays: 1,
		HourBucketSeconds: shortProbeInterval, DayBucketSeconds: longProbeInterval,
		RefreshedAt:     nowTs,
		TargetPipelines: make([]PublicPipelineTarget, 0, len(pipelines)),
		Pipelines:       make([]ServiceStatusPipeline, 0, len(pipelines)),
	}
	for _, pipeline := range pipelines {
		tokenGroups := pipeline.TokenGroupNames
		if len(tokenGroups) == 0 {
			tokenGroups = actualGroups(pipeline)
		}
		payload.TargetPipelines = append(payload.TargetPipelines, PublicPipelineTarget{
			DisplayName: pipeline.DisplayName, GroupName: pipeline.GroupName, Kind: pipeline.Kind,
			TokenGroupNames: append([]string(nil), tokenGroups...),
		})
		var statusPipeline ServiceStatusPipeline
		if pipeline.Kind == "traffic-log" {
			statusPipeline = buildTrafficPipeline(pipeline, filterTraffic(pipeline, traffic), nowTs)
		} else {
			statusPipeline = buildProbePipeline(pipeline, filterProbes(pipeline, records), combinedAbility(pipeline, abilities), nowTs)
		}
		payload.Pipelines = append(payload.Pipelines, statusPipeline)
		addSummaryState(&payload.Summary, statusPipeline.State)
	}
	payload.Summary.Total = len(payload.Pipelines)
	return payload
}

func filterProbes(pipeline PipelineConfig, records []ProbeRecord) []ProbeRecord {
	groups := makeStringSet(actualGroups(pipeline))
	models := makeStringSet(probeModels(pipeline))
	filtered := make([]ProbeRecord, 0)
	for _, record := range records {
		if isMaintenanceCancellation(record) {
			continue
		}
		if stringSetContains(groups, record.GroupName) && stringSetContains(models, record.ModelName) {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

func isMaintenanceCancellation(record ProbeRecord) bool {
	return record.Source == "independent_probe" && (strings.HasSuffix(record.Error, "context canceled") ||
		strings.HasSuffix(record.Error, "terminated signal received") ||
		strings.HasSuffix(record.Error, "interrupt signal received"))
}

func filterTraffic(pipeline PipelineConfig, records []TrafficRecord) []TrafficRecord {
	groups := makeStringSet(actualGroups(pipeline))
	models := makeStringSet(pipeline.TrafficModels)
	filtered := make([]TrafficRecord, 0)
	for _, record := range records {
		if stringSetContains(groups, record.GroupName) && stringSetContains(models, record.ModelName) {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

func makeStringSet(values []string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	return set
}

func combinedAbility(pipeline PipelineConfig, abilities map[string]AbilitySummary) AbilitySummary {
	combined := AbilitySummary{}
	for _, group := range actualGroups(pipeline) {
		groupSummary := abilities[group]
		combined.EnabledChannelCount += groupSummary.EnabledChannelCount
		combined.EnabledModelCount += groupSummary.EnabledModelCount
	}
	return combined
}

func buildProbePipeline(config PipelineConfig, records []ProbeRecord, ability AbilitySummary, nowTs int64) ServiceStatusPipeline {
	var activeModels []string
	if sequence := probeSequence(config); len(sequence) > 1 {
		activeModels = sequence
	}
	hourRecords := probePeriodRecords(records, "1h")
	dayRecords := probePeriodRecords(records, "24h")
	metricsRecords := recordsSince(hourRecords, nowTs-windowSeconds+1, nowTs)
	hourInterval := config.ProbeIntervalSeconds
	var hourVisible []ProbeRecord
	var hourBuckets, dayBuckets []ServiceStatusBucket
	if hourInterval > 0 {
		hourCount := int(shortWindowSeconds / hourInterval)
		hourVisible = recordsSince(hourRecords, nowTs-shortWindowSeconds+1, nowTs)
		hourBuckets = buildTimeAlignedProbeBuckets(hourVisible, hourInterval, hourCount, nowTs)
		dayBuckets = buildTimeAlignedProbeBuckets(dayRecords, longProbeInterval, longBucketCount, nowTs)
	} else {
		hourInterval = shortProbeInterval
		hourVisible = latestProbeRecords(hourRecords, hourInterval, shortBucketCount, nowTs)
		dayVisible := latestProbeRecords(dayRecords, longProbeInterval, longBucketCount, nowTs)
		hourBuckets = buildProbeBuckets(hourVisible, hourInterval, shortBucketCount, nowTs)
		dayBuckets = buildProbeBuckets(dayVisible, longProbeInterval, longBucketCount, nowTs)
	}
	successCount, failureCount, _ := summarizeProbes(hourVisible)
	metricsSuccessCount, _, metricsAverageMs := summarizeProbes(metricsRecords)
	latest := latestProbe(hourVisible)
	state := resolveProbeState(config, ability.EnabledChannelCount, hourBuckets)
	if config.ProbeIntervalSeconds > 0 && state != "untested" && state != "disabled" {
		state = "fault"
		if latest.Success {
			state = probeBucketState(1, 0, latest.ResponseMs)
		}
	}
	return ServiceStatusPipeline{
		PipelineName: config.DisplayName, ProbeModel: config.ProbeModel, ProbeModels: activeModels,
		GroupName: config.GroupName, Source: "probe",
		State:        state,
		RequestCount: int64(len(hourVisible)), SuccessCount: successCount, FailureCount: failureCount,
		SuccessRate: successRate(successCount, int64(len(hourVisible))), AvgResponseMs: metricsAverageMs,
		LastResponseMs: latest.ResponseMs, LastProbeAt: latest.TestTime, LastProbeMs: latest.ResponseMs,
		ProbeCount: int64(len(hourVisible)), AvailabilityRate: availabilityRate(metricsSuccessCount, int64(len(metricsRecords))),
		FirstTokenMs: averageFirstTokenMs(metricsRecords), MetricsWindowSeconds: windowSeconds,
		MetricsSampleCount: int64(len(metricsRecords)), MetricsSource: "probe",
		EnabledChannelCount: ability.EnabledChannelCount, EnabledModelCount: ability.EnabledModelCount,
		ShortBucketSeconds: hourInterval, HourBuckets: hourBuckets, DayBuckets: dayBuckets,
	}
}

func probePeriodRecords(records []ProbeRecord, period string) []ProbeRecord {
	filtered := make([]ProbeRecord, 0)
	for _, record := range records {
		if record.Period == period || record.Period == sharedProbePeriod {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

func recordsSince(records []ProbeRecord, startTs, endTs int64) []ProbeRecord {
	filtered := make([]ProbeRecord, 0)
	for _, record := range records {
		if record.TestTime >= startTs && record.TestTime <= endTs {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

type logicalProbeRecord struct {
	record ProbeRecord
	slot   int
}

func logicalProbeRecords(records []ProbeRecord, interval int64) []logicalProbeRecord {
	sortedRecords := append([]ProbeRecord(nil), records...)
	sort.SliceStable(sortedRecords, func(left, right int) bool { return sortedRecords[left].TestTime < sortedRecords[right].TestTime })
	logical := make([]logicalProbeRecord, 0, len(sortedRecords))
	currentSlot := 0
	var previousAt int64
	for _, record := range sortedRecords {
		if previousAt > 0 {
			elapsed := record.TestTime - previousAt
			if elapsed > 0 {
				currentSlot += int((elapsed + interval/2) / interval)
			}
		}
		logical = append(logical, logicalProbeRecord{record: record, slot: currentSlot})
		previousAt = record.TestTime
	}
	return logical
}

func latestProbeRecords(records []ProbeRecord, interval int64, count int, endTs int64) []ProbeRecord {
	logical := logicalProbeRecords(records, interval)
	if len(logical) == 0 || count <= 0 {
		return []ProbeRecord{}
	}
	latest := logical[len(logical)-1]
	lastVisible := latest.slot + trailingEmptySlots(endTs, latest.record.TestTime, interval)
	firstVisible := lastVisible - count + 1
	visible := make([]ProbeRecord, 0, len(logical))
	for _, item := range logical {
		if item.slot >= firstVisible {
			visible = append(visible, item.record)
		}
	}
	return visible
}

func buildProbeBuckets(records []ProbeRecord, interval int64, count int, endTs int64) []ServiceStatusBucket {
	buckets := emptyBuckets(interval, count, endTs)
	logical := logicalProbeRecords(records, interval)
	lastVisible := 0
	if len(logical) > 0 {
		latest := logical[len(logical)-1]
		lastVisible = latest.slot + trailingEmptySlots(endTs, latest.record.TestTime, interval)
	}
	return fillProbeBuckets(buckets, logical, lastVisible-count+1)
}

func buildTimeAlignedProbeBuckets(records []ProbeRecord, interval int64, count int, endTs int64) []ServiceStatusBucket {
	buckets := emptyBuckets(interval, count, endTs)
	startTs := endTs - int64(count)*interval + 1
	slots := make([]logicalProbeRecord, 0, len(records))
	for _, record := range records {
		if record.TestTime >= startTs && record.TestTime <= endTs {
			slots = append(slots, logicalProbeRecord{record: record, slot: int((record.TestTime - startTs) / interval)})
		}
	}
	return fillProbeBuckets(buckets, slots, 0)
}

func fillProbeBuckets(buckets []ServiceStatusBucket, slots []logicalProbeRecord, firstVisible int) []ServiceStatusBucket {
	responseSums := make([]int64, len(buckets))
	responseCounts := make([]int64, len(buckets))
	for _, item := range slots {
		index := item.slot - firstVisible
		if index < 0 || index >= len(buckets) {
			continue
		}
		bucket := &buckets[index]
		bucket.RequestCount++
		if item.record.Success {
			bucket.SuccessCount++
		} else {
			bucket.FailureCount++
		}
		if item.record.ResponseMs > 0 {
			responseSums[index] += item.record.ResponseMs
			responseCounts[index]++
			bucket.AvgResponseMs = responseSums[index] / responseCounts[index]
		}
		bucket.SuccessRate = successRate(bucket.SuccessCount, bucket.RequestCount)
		bucket.State = probeBucketState(bucket.RequestCount, bucket.FailureCount, bucket.AvgResponseMs)
		bucket.Source = "probe"
	}
	return buckets
}

func emptyBuckets(interval int64, count int, endTs int64) []ServiceStatusBucket {
	lastStart := endTs - interval + 1
	firstStart := lastStart - int64(count-1)*interval
	buckets := make([]ServiceStatusBucket, count)
	for index := range buckets {
		start := firstStart + int64(index)*interval
		buckets[index] = ServiceStatusBucket{StartTS: start, EndTS: start + interval - 1, State: "empty", Source: "empty"}
	}
	return buckets
}

func trailingEmptySlots(endTs, latestAt, interval int64) int {
	if endTs <= latestAt || latestAt <= 0 || interval <= 0 {
		return 0
	}
	distance := int((endTs - latestAt + interval/2) / interval)
	if distance <= 1 {
		return 0
	}
	return distance - 1
}

func summarizeProbes(records []ProbeRecord) (int64, int64, int64) {
	var successes, failures, responseSum, responseCount int64
	for _, record := range records {
		if record.Success {
			successes++
			if record.ResponseMs > 0 {
				responseSum += record.ResponseMs
				responseCount++
			}
		} else {
			failures++
		}
	}
	if responseCount == 0 {
		return successes, failures, 0
	}
	return successes, failures, responseSum / responseCount
}

func latestProbe(records []ProbeRecord) ProbeRecord {
	var latest ProbeRecord
	for _, record := range records {
		if record.TestTime > latest.TestTime {
			latest = record
		}
	}
	return latest
}

func averageFirstTokenMs(records []ProbeRecord) *int64 {
	var sum, count int64
	for _, record := range records {
		if record.Success && record.FirstTokenMs != nil && *record.FirstTokenMs >= 0 {
			sum += *record.FirstTokenMs
			count++
		}
	}
	if count == 0 {
		return nil
	}
	average := sum / count
	return &average
}

func probeBucketState(count, failures, averageMs int64) string {
	if count == 0 {
		return "empty"
	}
	if failures > 0 {
		return "fault"
	}
	if averageMs > normalSpeedMs {
		return "degraded"
	}
	return "normal"
}

func resolveProbeState(config PipelineConfig, enabledChannels int64, buckets []ServiceStatusBucket) string {
	if config.Kind == "service-line" && config.BaseURLEnv == "" && enabledChannels == 0 {
		return "disabled"
	}
	emptyCount := 0
	for index := len(buckets) - 1; index >= 0; index-- {
		if buckets[index].State == "empty" {
			emptyCount++
			if emptyCount >= 2 {
				return "untested"
			}
			continue
		}
		return buckets[index].State
	}
	return "untested"
}

func buildTrafficPipeline(config PipelineConfig, records []TrafficRecord, nowTs int64) ServiceStatusPipeline {
	terminal := terminalTrafficRecords(records)
	metrics := trafficSince(terminal, nowTs-windowSeconds+1, nowTs)
	hour := trafficSince(terminal, nowTs-imageBucketInterval*imageBucketCount+1, nowTs)
	hourSuccess, hourFailure, _ := summarizeTraffic(hour)
	metricsSuccess, _, metricsAverageMs := summarizeTraffic(metrics)
	lastAt, lastMs := latestTraffic(metrics)
	return ServiceStatusPipeline{
		PipelineName: config.DisplayName, GroupName: config.GroupName, Source: "traffic",
		State: trafficState(hour), RequestCount: int64(len(hour)), SuccessCount: hourSuccess,
		FailureCount: hourFailure, SuccessRate: successRate(hourSuccess, int64(len(hour))),
		AvgResponseMs: metricsAverageMs, LastResponseMs: lastMs, LastRequestAt: lastAt,
		AvailabilityRate:     availabilityRate(metricsSuccess, int64(len(metrics))),
		MetricsWindowSeconds: windowSeconds, MetricsSampleCount: int64(len(metrics)), MetricsSource: "image_logs",
		ShortBucketSeconds: imageBucketInterval,
		HourBuckets:        buildTrafficBuckets(terminal, imageBucketInterval, imageBucketCount, nowTs),
		DayBuckets:         buildTrafficBuckets(terminal, longProbeInterval, longBucketCount, nowTs),
	}
}

func terminalTrafficRecords(records []TrafficRecord) []TrafficRecord {
	sortedRecords := append([]TrafficRecord(nil), records...)
	sort.SliceStable(sortedRecords, func(left, right int) bool { return sortedRecords[left].TestTime < sortedRecords[right].TestTime })
	terminal := make([]TrafficRecord, 0, len(records))
	byRequest := make(map[string]int)
	for _, record := range sortedRecords {
		if !isTerminalTraffic(record) {
			continue
		}
		requestID := strings.TrimSpace(record.RequestID)
		if requestID == "" {
			terminal = append(terminal, record)
			continue
		}
		index, exists := byRequest[requestID]
		if !exists {
			byRequest[requestID] = len(terminal)
			terminal = append(terminal, record)
			continue
		}
		if terminal[index].Type == 2 && record.Type != 2 {
			continue
		}
		terminal[index] = record
	}
	return terminal
}

func isTerminalTraffic(record TrafficRecord) bool {
	metadata := parseJSONMap(record.Other)
	if clientDisconnected(metadata) {
		return false
	}
	if record.Type == 5 {
		return true
	}
	if record.Type != 2 {
		return false
	}
	if isTask, _ := metadata["is_task"].(bool); isTask {
		return false
	}
	_, hasDuration := trafficDurationMs(record)
	return hasDuration
}

func trafficDurationMs(record TrafficRecord) (int64, bool) {
	metadata := parseJSONMap(record.Other)
	if duration, ok := nonNegativeJSONNumber(metadata, "duration_ms"); ok {
		return duration, true
	}
	if record.UseTime > 0 {
		return int64(record.UseTime) * 1000, true
	}
	return 0, false
}

func trafficSince(records []TrafficRecord, startTs, endTs int64) []TrafficRecord {
	filtered := make([]TrafficRecord, 0)
	for _, record := range records {
		if record.TestTime >= startTs && record.TestTime <= endTs {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

func summarizeTraffic(records []TrafficRecord) (int64, int64, int64) {
	var success, failure, durationSum, durationCount int64
	for _, record := range records {
		if record.Type == 2 {
			success++
			if duration, ok := trafficDurationMs(record); ok {
				durationSum += duration
				durationCount++
			}
		} else {
			failure++
		}
	}
	if durationCount == 0 {
		return success, failure, 0
	}
	return success, failure, durationSum / durationCount
}

func trafficState(records []TrafficRecord) string {
	if len(records) == 0 {
		return "untested"
	}
	success, failure, _ := summarizeTraffic(records)
	if failure == 0 {
		return "normal"
	}
	if success == 0 {
		return "fault"
	}
	return "degraded"
}

func latestTraffic(records []TrafficRecord) (int64, int64) {
	var lastAt, lastMs int64
	for _, record := range records {
		if record.TestTime > lastAt {
			lastAt = record.TestTime
			lastMs, _ = trafficDurationMs(record)
		}
	}
	return lastAt, lastMs
}

func buildTrafficBuckets(records []TrafficRecord, interval int64, count int, endTs int64) []ServiceStatusBucket {
	buckets := emptyBuckets(interval, count, endTs)
	durationSums := make([]int64, count)
	durationCounts := make([]int64, count)
	startTs := buckets[0].StartTS
	for _, record := range records {
		if record.TestTime < startTs || record.TestTime > endTs {
			continue
		}
		index := int((record.TestTime - startTs) / interval)
		bucket := &buckets[index]
		bucket.RequestCount++
		if record.Type == 2 {
			bucket.SuccessCount++
			if duration, ok := trafficDurationMs(record); ok {
				durationSums[index] += duration
				durationCounts[index]++
				bucket.AvgResponseMs = durationSums[index] / durationCounts[index]
			}
		} else {
			bucket.FailureCount++
		}
		bucket.SuccessRate = successRate(bucket.SuccessCount, bucket.RequestCount)
		bucket.Source = "traffic"
		switch {
		case bucket.FailureCount == 0:
			bucket.State = "normal"
		case bucket.SuccessCount == 0:
			bucket.State = "fault"
		default:
			bucket.State = "degraded"
		}
	}
	return buckets
}

func successRate(success, total int64) float64 {
	if total == 0 {
		return 0
	}
	return float64(success) * 100 / float64(total)
}

func availabilityRate(success, total int64) *float64 {
	if total == 0 {
		return nil
	}
	rate := successRate(success, total)
	return &rate
}

func addSummaryState(summary *ServiceStatusSummary, state string) {
	switch state {
	case "normal":
		summary.Normal++
	case "degraded":
		summary.Degraded++
	case "disabled":
		summary.Disabled++
	case "untested":
		summary.Untested++
	default:
		summary.Fault++
	}
}
