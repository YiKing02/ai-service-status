package main

import (
	"math"
	"strings"
)

// CacheUsageHourlyRow is an internal aggregation row used strictly on the server
// to compute weighted average cache hit rates. Raw counts never leave the server.
type CacheUsageHourlyRow struct {
	TokenGroup   string
	Bucket       int64
	HitTokens    int64
	PromptTokens int64
}

// PublicCacheRatePoint exposes only the hourly hit-rate percentage.
type PublicCacheRatePoint struct {
	Bucket int64    `json:"bucket"`
	Rate   *float64 `json:"rate"`
}

// PublicCacheRateGroup exposes only the percentage summary and trend per GPT group.
type PublicCacheRateGroup struct {
	TokenGroup string                 `json:"token_group"`
	Rates      map[string]*float64    `json:"rates"`
	Hourly     []PublicCacheRatePoint `json:"hourly"`
}

// CacheRatesPayload is returned by GET /api/cache_rates without any traffic volume fields.
type CacheRatesPayload struct {
	RefreshedAt  int64                           `json:"refreshed_at"`
	OverallRates map[string]*float64             `json:"overall_rates"`
	Groups       map[string]PublicCacheRateGroup `json:"groups"`
}

// CacheRatesResponse wraps CacheRatesPayload.
type CacheRatesResponse struct {
	Success bool              `json:"success"`
	Message string            `json:"message,omitempty"`
	Data    CacheRatesPayload `json:"data"`
}

// PublicStatusBucket strips request/success/failure counts from ServiceStatusBucket.
type PublicStatusBucket struct {
	StartTS       int64   `json:"start_ts"`
	EndTS         int64   `json:"end_ts"`
	HasData       bool    `json:"has_data"`
	SuccessRate   float64 `json:"success_rate"`
	AvgResponseMs int64   `json:"avg_response_ms"`
	State         string  `json:"state"`
	Source        string  `json:"source"`
}

// PublicStatusPipeline strips raw traffic counts and probe sample counts.
type PublicStatusPipeline struct {
	PipelineName         string               `json:"pipeline_name"`
	ProbeModel           string               `json:"probe_model,omitempty"`
	GroupName            string               `json:"group_name"`
	Source               string               `json:"source"`
	State                string               `json:"state"`
	SuccessRate          float64              `json:"success_rate"`
	AvailabilityRate     *float64             `json:"availability_rate"`
	FirstTokenMs         *int64               `json:"first_token_ms"`
	AvgResponseMs        int64                `json:"avg_response_ms"`
	HasMetrics           bool                 `json:"has_metrics"`
	MetricsSource        string               `json:"metrics_source"`
	ShortBucketSeconds   int64                `json:"short_bucket_seconds"`
	HourBuckets          []PublicStatusBucket `json:"hour_buckets"`
	DayBuckets           []PublicStatusBucket `json:"day_buckets"`
}

// PublicStatusPayload is returned by GET /api/public_status for browser rendering.
type PublicStatusPayload struct {
	Window            string                 `json:"window"`
	WindowSeconds     int64                  `json:"window_seconds"`
	WindowDays        int                    `json:"window_days"`
	HourBucketSeconds int64                  `json:"hour_bucket_seconds"`
	DayBucketSeconds  int64                  `json:"day_bucket_seconds"`
	RefreshedAt       int64                  `json:"refreshed_at"`
	TargetPipelines   []PublicPipelineTarget `json:"target_pipelines"`
	Summary           ServiceStatusSummary   `json:"summary"`
	Pipelines         []PublicStatusPipeline `json:"pipelines"`
}

// PublicStatusResponse wraps PublicStatusPayload.
type PublicStatusResponse struct {
	Success bool                `json:"success"`
	Message string              `json:"message,omitempty"`
	Data    PublicStatusPayload `json:"data"`
}

func buildPublicStatusPayload(src ServiceStatusPayload) PublicStatusPayload {
	pipelines := make([]PublicStatusPipeline, 0, len(src.Pipelines))
	for _, p := range src.Pipelines {
		hourBuckets := make([]PublicStatusBucket, len(p.HourBuckets))
		for i, b := range p.HourBuckets {
			hourBuckets[i] = PublicStatusBucket{
				StartTS:       b.StartTS,
				EndTS:         b.EndTS,
				HasData:       b.RequestCount > 0,
				SuccessRate:   b.SuccessRate,
				AvgResponseMs: b.AvgResponseMs,
				State:         b.State,
				Source:        b.Source,
			}
		}
		dayBuckets := make([]PublicStatusBucket, len(p.DayBuckets))
		for i, b := range p.DayBuckets {
			dayBuckets[i] = PublicStatusBucket{
				StartTS:       b.StartTS,
				EndTS:         b.EndTS,
				HasData:       b.RequestCount > 0,
				SuccessRate:   b.SuccessRate,
				AvgResponseMs: b.AvgResponseMs,
				State:         b.State,
				Source:        b.Source,
			}
		}
		sampleCount := p.MetricsSampleCount
		if sampleCount <= 0 {
			if p.Source == "probe" {
				sampleCount = p.ProbeCount
			} else {
				sampleCount = p.RequestCount
			}
		}
		pipelines = append(pipelines, PublicStatusPipeline{
			PipelineName:       p.PipelineName,
			ProbeModel:         p.ProbeModel,
			GroupName:          p.GroupName,
			Source:             p.Source,
			State:              p.State,
			SuccessRate:        p.SuccessRate,
			AvailabilityRate:   p.AvailabilityRate,
			FirstTokenMs:       p.FirstTokenMs,
			AvgResponseMs:      p.AvgResponseMs,
			HasMetrics:         sampleCount > 0,
			MetricsSource:      p.MetricsSource,
			ShortBucketSeconds: p.ShortBucketSeconds,
			HourBuckets:        hourBuckets,
			DayBuckets:         dayBuckets,
		})
	}
	return PublicStatusPayload{
		Window:            src.Window,
		WindowSeconds:     src.WindowSeconds,
		WindowDays:        src.WindowDays,
		HourBucketSeconds: src.HourBucketSeconds,
		DayBucketSeconds:  src.DayBucketSeconds,
		RefreshedAt:       src.RefreshedAt,
		TargetPipelines:   src.TargetPipelines,
		Summary:           src.Summary,
		Pipelines:         pipelines,
	}
}

func gptCacheTokenGroups(pipelines []PipelineConfig) ([]string, map[string]string) {
	seen := make(map[string]struct{})
	groups := make([]string, 0)
	// token_group -> pipeline_name
	byTokenGroup := make(map[string]string)
	for _, p := range pipelines {
		if p.Kind != "service-line" {
			continue
		}
		identity := strings.ToLower(p.GroupName + " " + p.DisplayName + " " + p.ProbeModel)
		if !strings.Contains(identity, "gpt") || strings.Contains(identity, "image") {
			continue
		}
		for _, tg := range p.TokenGroupNames {
			trimmed := strings.TrimSpace(tg)
			if trimmed == "" {
				continue
			}
			if _, exists := seen[trimmed]; !exists {
				seen[trimmed] = struct{}{}
				groups = append(groups, trimmed)
			}
			byTokenGroup[trimmed] = p.DisplayName
		}
	}
	return groups, byTokenGroup
}

func roundPctPtr(hit, total int64) *float64 {
	if total <= 0 {
		return nil
	}
	val := math.Round((float64(hit)*10000.0)/float64(total)) / 100.0
	if val < 0 {
		val = 0
	} else if val > 100 {
		val = 100
	}
	return &val
}

func buildCacheRatesPayload(pipelines []PipelineConfig, rows []CacheUsageHourlyRow, nowTs int64) CacheRatesPayload {
	_, tokenToPipeline := gptCacheTokenGroups(pipelines)
	byPipeline := make(map[string][]CacheUsageHourlyRow)
	groupTokenName := make(map[string]string)
	for _, row := range rows {
		plName, ok := tokenToPipeline[row.TokenGroup]
		if !ok {
			continue
		}
		byPipeline[plName] = append(byPipeline[plName], row)
		groupTokenName[plName] = row.TokenGroup
	}

	windows := []struct {
		key   string
		hours int64
	}{
		{"6", 6},
		{"12", 12},
		{"24", 24},
	}

	groups := make(map[string]PublicCacheRateGroup, len(byPipeline))
	overallHit := map[string]int64{"6": 0, "12": 0, "24": 0}
	overallTotal := map[string]int64{"6": 0, "12": 0, "24": 0}
	cutoff24 := nowTs - 24*3600

	for plName, plRows := range byPipeline {
		rates := make(map[string]*float64, len(windows))
		for _, w := range windows {
			cutoff := nowTs - w.hours*3600
			var hit, total int64
			for _, r := range plRows {
				if r.Bucket >= cutoff {
					hit += r.HitTokens
					total += r.PromptTokens
				}
			}
			rates[w.key] = roundPctPtr(hit, total)
			overallHit[w.key] += hit
			overallTotal[w.key] += total
		}
		hourly := make([]PublicCacheRatePoint, 0, len(plRows))
		for _, r := range plRows {
			if r.Bucket >= cutoff24 {
				hourly = append(hourly, PublicCacheRatePoint{
					Bucket: r.Bucket,
					Rate:   roundPctPtr(r.HitTokens, r.PromptTokens),
				})
			}
		}
		groups[plName] = PublicCacheRateGroup{
			TokenGroup: groupTokenName[plName],
			Rates:      rates,
			Hourly:     hourly,
		}
	}

	overallRates := make(map[string]*float64, len(windows))
	for _, w := range windows {
		overallRates[w.key] = roundPctPtr(overallHit[w.key], overallTotal[w.key])
	}
	return CacheRatesPayload{
		RefreshedAt:  nowTs,
		OverallRates: overallRates,
		Groups:       groups,
	}
}
