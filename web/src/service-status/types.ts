export type ServiceStatusWindow = '24h'

export type ServiceStatusState =
  | 'normal'
  | 'degraded'
  | 'fault'
  | 'untested'
  | 'disabled'

export type ServiceStatusBucketState = 'normal' | 'degraded' | 'fault' | 'empty'

export type ServiceStatusBucketSource = 'probe' | 'traffic' | 'empty'

export type ServiceStatusPipelineSource = 'probe' | 'traffic'

export type ServiceStatusBucket = {
  start_ts: number
  end_ts: number
  has_data: boolean
  success_rate: number
  avg_response_ms: number
  state: ServiceStatusBucketState
  source: ServiceStatusBucketSource
}

export type ServiceStatusSummary = {
  total: number
  normal: number
  degraded: number
  fault: number
  untested: number
  disabled: number
}

export type ServiceStatusPipeline = {
  pipeline_name: string
  probe_model?: string
  group_name: string
  source: ServiceStatusPipelineSource
  state: ServiceStatusState
  success_rate: number
  first_token_ms?: number | null
  availability_rate?: number | null
  avg_response_ms: number
  has_metrics: boolean
  metrics_source?: string | null
  short_bucket_seconds?: number
  hour_buckets: ServiceStatusBucket[]
  day_buckets: ServiceStatusBucket[]
}

export type ServiceStatusPipelineTarget = {
  display_name: string
  group_name: string
  kind: string
}

export type ServiceStatusPayload = {
  window: ServiceStatusWindow
  window_seconds: number
  window_days: number
  hour_bucket_seconds: number
  day_bucket_seconds: number
  refreshed_at: number
  target_pipelines?: ServiceStatusPipelineTarget[]
  summary: ServiceStatusSummary
  pipelines: ServiceStatusPipeline[]
}

export type ServiceStatusCacheStatus = 'miss' | 'hit' | 'stale' | 'wait'

export type ServiceStatusResponse = {
  success: boolean
  message?: string
  cache_status?: ServiceStatusCacheStatus
  data: ServiceStatusPayload
}

export type CacheRateRange = '6' | '12' | '24'

export type CacheRatePoint = {
  bucket: number
  rate: number | null
}

export type CacheRateGroup = {
  token_group: string
  rates: Record<string, number | null>
  hourly: CacheRatePoint[]
}

export type CacheRatesPayload = {
  refreshed_at: number
  overall_rates: Record<string, number | null>
  groups: Record<string, CacheRateGroup>
}

export type CacheRatesResponse = {
  success: boolean
  message?: string
  data: CacheRatesPayload
}
