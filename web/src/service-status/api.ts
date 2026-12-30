import type { CacheRatesResponse, ServiceStatusResponse } from './types'

export async function getPublicStatus(): Promise<ServiceStatusResponse> {
  const response = await fetch('/api/public_status', { cache: 'no-store' })
  const status: ServiceStatusResponse = await response.json()
  if (!response.ok || !status.success) {
    throw new Error(status.message || '服务状态暂时不可用')
  }
  const cacheStatus = response.headers.get('x-service-status-cache')
  if (
    cacheStatus === 'hit' ||
    cacheStatus === 'miss' ||
    cacheStatus === 'stale' ||
    cacheStatus === 'wait'
  ) {
    status.cache_status = cacheStatus
  }
  return status
}

export async function getCacheRates(): Promise<CacheRatesResponse> {
  const response = await fetch('/api/cache_rates', { cache: 'no-store' })
  const payload: CacheRatesResponse = await response.json()
  if (!response.ok || !payload.success) {
    throw new Error(payload.message || '缓存率统计暂时不可用')
  }
  return payload
}
