package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxHomeOverviewBody = 1 << 20

var homeOverviewClient = &http.Client{
	Timeout: homeMetadataTimeout,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type homeOverviewPipeline struct {
	Name          string   `json:"name"`
	State         string   `json:"state"`
	ProbeCount    int64    `json:"probe_count"`
	SuccessCount  int64    `json:"success_count"`
	Availability  *float64 `json:"availability"`
	AvgResponseMs int64    `json:"avg_response_ms"`
}

type homeOverviewStatistics struct {
	PipelineCount int                      `json:"pipeline_count"`
	FaultCount    int                      `json:"fault_count"`
	ProbeCount    int64                    `json:"probe_count"`
	SuccessCount  int64                    `json:"success_count"`
	Availability  *float64                 `json:"availability"`
	WindowSeconds int64                    `json:"window_seconds"`
	Pipelines     []homeOverviewPipeline   `json:"pipelines"`
	Trend         []homeOverviewTrendPoint `json:"trend"`
	RefreshedAt   int64                    `json:"refreshed_at"`
}

type homeOverviewTrendPoint struct {
	StartTS      int64   `json:"start_ts"`
	EndTS        int64   `json:"end_ts"`
	ProbeCount   int64   `json:"probe_count"`
	SuccessCount int64   `json:"success_count"`
	Availability float64 `json:"availability"`
}

func (app *App) handleHomeOverview(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	payload, cacheStatus, err := app.statusPayload(request.Context())
	var fields map[string]json.RawMessage
	if err == nil {
		metadata, metadataStatus, metadataErr := app.homeMetadata.read(request.Context(), app.lifecycle, app.now,
			homeMetadataCacheTTL, homeMetadataTimeout, "home overview metadata", app.readHomeOverview)
		fields, err = maps.Clone(metadata), metadataErr
		if metadataStatus == "stale" {
			cacheStatus = "stale"
		}
	}
	if request.Context().Err() != nil {
		return
	}
	if err != nil {
		writeJSON(writer, http.StatusBadGateway, map[string]any{"success": false, "message": "首页数据暂时不可用，请稍后重试"})
		return
	}
	encoded, err := json.Marshal(buildHomeOverviewStatistics(payload))
	var statistics map[string]json.RawMessage
	if err != nil || json.Unmarshal(encoded, &statistics) != nil {
		writeJSON(writer, http.StatusInternalServerError, map[string]any{"success": false, "message": "首页数据暂时不可用，请稍后重试"})
		return
	}
	maps.Copy(fields, statistics)
	writer.Header().Set("X-Service-Status-Cache", cacheStatus)
	writeJSON(writer, http.StatusOK, map[string]any{"success": true, "data": fields})
}

func (app *App) readHomeOverview(ctx context.Context, _ time.Time) (map[string]json.RawMessage, error) {
	upstreamURL, err := url.Parse(app.newAPIBaseURL)
	if err != nil || upstreamURL.Host == "" || (upstreamURL.Scheme != "http" && upstreamURL.Scheme != "https") {
		return nil, errors.New("invalid NewAPI overview base URL")
	}
	// The configured internal address bypasses the public Nginx compatibility
	// route. Browser cookies, authorization and Host are never copied upstream.
	upstreamURL.Path = strings.TrimRight(upstreamURL.Path, "/") + "/api/home_overview"
	upstreamURL.RawQuery = ""
	upstreamURL.Fragment = ""
	upstreamRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, upstreamURL.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := homeOverviewClient.Do(upstreamRequest)
	if err != nil {
		return nil, fmt.Errorf("fetch NewAPI overview: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("NewAPI overview returned status %d", response.StatusCode)
	}
	encoded, err := io.ReadAll(io.LimitReader(response.Body, maxHomeOverviewBody+1))
	if err != nil {
		return nil, fmt.Errorf("read NewAPI overview: %w", err)
	}
	if len(encoded) > maxHomeOverviewBody {
		return nil, errors.New("NewAPI overview exceeded size limit")
	}
	envelope := struct {
		Success bool                       `json:"success"`
		Fields  map[string]json.RawMessage `json:"data"`
	}{}
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		return nil, fmt.Errorf("decode NewAPI overview: %w", err)
	}
	if !envelope.Success || envelope.Fields == nil {
		return nil, errors.New("NewAPI overview did not return a successful payload")
	}
	return envelope.Fields, nil
}

func buildHomeOverviewStatistics(payload ServiceStatusPayload) homeOverviewStatistics {
	statistics := homeOverviewStatistics{
		Pipelines: make([]homeOverviewPipeline, 0, len(payload.Pipelines)),
		Trend:     make([]homeOverviewTrendPoint, 0, shortBucketCount), RefreshedAt: payload.RefreshedAt,
	}
	var trend [shortBucketCount]homeOverviewTrendPoint
	for _, pipeline := range payload.Pipelines {
		if pipeline.State == "disabled" || strings.Contains(pipeline.PipelineName, "鉴权") || strings.Contains(strings.ToLower(pipeline.PipelineName), "gemini-image") {
			continue
		}
		summary := homeOverviewPipeline{Name: pipeline.PipelineName, State: pipeline.State, AvgResponseMs: pipeline.AvgResponseMs}
		var weightedMs, minStart, maxEnd int64
		for index, bucket := range pipeline.HourBuckets {
			summary.ProbeCount += bucket.RequestCount
			summary.SuccessCount += bucket.SuccessCount
			weightedMs += bucket.AvgResponseMs * bucket.RequestCount
			if minStart == 0 || bucket.StartTS < minStart {
				minStart = bucket.StartTS
			}
			if bucket.EndTS > maxEnd {
				maxEnd = bucket.EndTS
			}
			if len(pipeline.HourBuckets) == shortBucketCount {
				point := &trend[index]
				if point.StartTS == 0 || bucket.StartTS < point.StartTS {
					point.StartTS = bucket.StartTS
				}
				point.EndTS = max(point.EndTS, bucket.EndTS)
				point.ProbeCount += bucket.RequestCount
				point.SuccessCount += bucket.SuccessCount
			}
		}
		if maxEnd-minStart > statistics.WindowSeconds {
			statistics.WindowSeconds = maxEnd - minStart
		}
		if summary.ProbeCount > 0 {
			rate := float64(summary.SuccessCount) / float64(summary.ProbeCount)
			summary.Availability = &rate
			summary.AvgResponseMs = weightedMs / summary.ProbeCount
		}
		statistics.Pipelines = append(statistics.Pipelines, summary)
		statistics.ProbeCount += summary.ProbeCount
		statistics.SuccessCount += summary.SuccessCount
		if summary.State == "fault" {
			statistics.FaultCount++
		}
	}
	for _, point := range trend {
		if point.ProbeCount > 0 {
			point.Availability = float64(point.SuccessCount) / float64(point.ProbeCount)
			statistics.Trend = append(statistics.Trend, point)
		}
	}
	statistics.PipelineCount = len(statistics.Pipelines)
	if statistics.ProbeCount > 0 {
		rate := float64(statistics.SuccessCount) / float64(statistics.ProbeCount)
		statistics.Availability = &rate
	}
	return statistics
}
