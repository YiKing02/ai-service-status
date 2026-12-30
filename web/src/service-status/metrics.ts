import type { ServiceStatusBucket, ServiceStatusPipeline } from './types'

export function pipelineAvailability(
  pipeline: ServiceStatusPipeline
): number | null {
  if (!supportsPipelineMetrics(pipeline)) return null
  if (pipeline.availability_rate !== undefined) {
    return isPercentage(pipeline.availability_rate)
      ? pipeline.availability_rate
      : null
  }
  if (!pipeline.has_metrics) return null
  return isPercentage(pipeline.success_rate) ? pipeline.success_rate : null
}

export function pipelineFirstTokenMs(
  pipeline: ServiceStatusPipeline
): number | null {
  if (pipeline.source !== 'probe' || !supportsPipelineMetrics(pipeline)) {
    return null
  }
  const firstTokenMs = pipeline.first_token_ms
  if (
    firstTokenMs == null ||
    !Number.isFinite(firstTokenMs) ||
    firstTokenMs < 0
  ) {
    return null
  }
  return firstTokenMs
}

export function pipelineDurationMs(
  pipeline: ServiceStatusPipeline
): number | null {
  if (
    pipeline.metrics_source === 'image_logs' &&
    pipeline.availability_rate === 0
  ) {
    return null
  }
  if (!supportsPipelineMetrics(pipeline) || !pipeline.has_metrics) return null
  if (
    !Number.isFinite(pipeline.avg_response_ms) ||
    pipeline.avg_response_ms < 0
  ) {
    return null
  }
  return pipeline.avg_response_ms
}

export function formatPercentage(value: number | null): string {
  if (value == null) return '—'
  if (value >= 99.95) return '100%'
  return `${value.toFixed(1)}%`
}

export function formatFirstToken(firstTokenMs: number | null): string {
  if (firstTokenMs == null) return '—'
  if (firstTokenMs < 1000) return `${Math.round(firstTokenMs)}ms`
  return `${(firstTokenMs / 1000).toFixed(1)}s`
}

export function formatDuration(durationMs: number | null): string {
  if (durationMs == null) return '—'
  if (durationMs < 1000) return `${Math.round(durationMs)}ms`
  return `${(durationMs / 1000).toFixed(1)}s`
}

function isPercentage(value: number | null | undefined): value is number {
  return value != null && Number.isFinite(value) && value >= 0 && value <= 100
}

export function supportsPipelineMetrics(
  pipeline: ServiceStatusPipeline
): boolean {
  if (pipeline.source === 'traffic') {
    return pipeline.metrics_source === 'image_logs'
  }
  if (pipeline.source !== 'probe') return false
  if (pipeline.metrics_source == null || pipeline.metrics_source === '') {
    return true
  }
  return pipeline.metrics_source === 'probe'
}

export function hasHistoryData(buckets: ServiceStatusBucket[]): boolean {
  return buckets.some((bucket) => bucket.has_data)
}
