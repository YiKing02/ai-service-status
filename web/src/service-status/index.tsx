import { Tooltip as TooltipPrimitive } from '@base-ui/react/tooltip'
import { useQuery } from '@tanstack/react-query'
import { Database, Moon, RefreshCw, Search, ShieldCheck, Sun } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'

import statusLogo from '../assets/status-logo.svg'
import { getCacheRates, getPublicStatus } from './api'
import {
  formatDuration,
  formatFirstToken,
  formatPercentage,
  hasHistoryData,
  pipelineAvailability,
  pipelineDurationMs,
  pipelineFirstTokenMs,
  supportsPipelineMetrics,
} from './metrics'
import {
  serviceStatusPageSection,
  type ServiceStatusPageSection,
} from './page-section'
import { cn, Skeleton } from './primitives'
import {
  getFirstTokenTimingHealth,
  getTotalDurationTimingHealth,
} from './timing-health'
import type {
  CacheRatePoint,
  CacheRateRange,
  CacheRatesPayload,
  ServiceStatusBucket,
  ServiceStatusPipeline,
  ServiceStatusState,
} from './types'
import {
  groupServiceStatusPipelinesByVendor,
  serviceStatusVendor,
  serviceStatusVendorNames,
  type ServiceStatusVendor,
} from './vendor'

const REFRESH_INTERVAL_MS = 30 * 1000
const STATUS_QUERY_GC_MS = 15 * 60 * 1000
const CACHE_RING_CIRC = 2 * Math.PI * 41
const VENDOR_FILTER_ORDER: ServiceStatusVendor[] = [
  'anthropic',
  'openai',
  'grok',
  'gemini',
  'domestic',
  'other',
]

const STATE_LABEL: Record<ServiceStatusState, string> = {
  normal: '正常',
  degraded: '降级',
  fault: '故障',
  untested: '待观测',
  disabled: '停用',
}

type ThemeMode = 'light' | 'dark'
type StateFilter = 'all' | 'normal' | 'issue' | 'untested'

export function ServiceStatus(props: { initialTheme?: ThemeMode }) {
  return (
    <TooltipPrimitive.Provider delay={0}>
      <ServiceStatusPage initialTheme={props.initialTheme ?? 'light'} />
    </TooltipPrimitive.Provider>
  )
}

function ServiceStatusPage(props: { initialTheme: ThemeMode }) {
  const [theme, setTheme] = useState<ThemeMode>(props.initialTheme)
  const [cacheRange, setCacheRange] = useState<CacheRateRange>('12')
  const [vendorFilter, setVendorFilter] = useState<ServiceStatusVendor | 'all'>(
    'all'
  )
  const [stateFilter, setStateFilter] = useState<StateFilter>('all')
  const [search, setSearch] = useState('')
  const [highlightPipeline, setHighlightPipeline] = useState<string | null>(
    null
  )
  const highlightTimerRef = useRef<number | null>(null)

  const statusQuery = useQuery({
    queryKey: ['public-status'],
    queryFn: getPublicStatus,
    refetchInterval: REFRESH_INTERVAL_MS,
    staleTime: REFRESH_INTERVAL_MS - 10 * 1000,
    gcTime: STATUS_QUERY_GC_MS,
    refetchOnWindowFocus: false,
    retry: false,
  })

  const cacheQuery = useQuery({
    queryKey: ['cache-rates'],
    queryFn: getCacheRates,
    refetchInterval: 60 * 1000,
    staleTime: 45 * 1000,
    gcTime: STATUS_QUERY_GC_MS,
    refetchOnWindowFocus: false,
    retry: false,
  })

  useEffect(() => {
    document.documentElement.setAttribute('data-theme', theme)
    document.documentElement.classList.toggle('dark', theme === 'dark')
    try {
      window.localStorage.setItem('ai-service-status-theme', theme)
    } catch {
      // Ignore storage failures in restricted browsing modes.
    }
  }, [theme])

  useEffect(() => {
    return () => {
      if (highlightTimerRef.current != null) {
        window.clearTimeout(highlightTimerRef.current)
      }
    }
  }, [])

  const payload = statusQuery.data?.data
  const cachePayload = cacheQuery.data?.data
  const pipelines = payload?.pipelines ?? []

  const targetKinds = useMemo(
    () =>
      new Map(
        (payload?.target_pipelines ?? []).map((target) => [
          target.group_name,
          target.kind,
        ])
      ),
    [payload]
  )

  const vendorCounts = useMemo(() => {
    const counts: Record<string, number> = { all: pipelines.length }
    for (const p of pipelines) {
      const v = serviceStatusVendor(p)
      counts[v] = (counts[v] ?? 0) + 1
    }
    return counts
  }, [pipelines])

  const filteredPipelines = useMemo(() => {
    const query = search.trim().toLowerCase()
    return pipelines.filter((p) => {
      if (vendorFilter !== 'all' && serviceStatusVendor(p) !== vendorFilter) {
        return false
      }
      const st = effectiveState(p)
      if (stateFilter === 'normal' && st !== 'normal') return false
      if (stateFilter === 'issue' && st !== 'fault' && st !== 'degraded') {
        return false
      }
      if (stateFilter === 'untested' && st !== 'untested' && st !== 'disabled') {
        return false
      }
      if (query) {
        const hay = `${p.pipeline_name} ${p.group_name} ${p.probe_model ?? ''}`.toLowerCase()
        if (!hay.includes(query)) return false
      }
      return true
    })
  }, [pipelines, search, stateFilter, vendorFilter])

  const summary = payload?.summary
  const healthyPct =
    summary && summary.total > 0 ? (summary.normal / summary.total) * 100 : 0

  const avgAvail = useMemo(() => {
    const vals = pipelines
      .map((p) => pipelineAvailability(p))
      .filter((v): v is number => v != null)
    return vals.length > 0
      ? { value: vals.reduce((a, b) => a + b, 0) / vals.length, count: vals.length }
      : { value: null, count: 0 }
  }, [pipelines])

  const avgTtft = useMemo(() => {
    const vals = pipelines
      .filter(
        (p) =>
          serviceStatusPageSection(p, targetKinds.get(p.group_name)) === 'route'
      )
      .map((p) => pipelineFirstTokenMs(p))
      .filter((v): v is number => v != null && v > 0)
    return vals.length > 0
      ? { value: vals.reduce((a, b) => a + b, 0) / vals.length, count: vals.length }
      : { value: null, count: 0 }
  }, [pipelines, targetKinds])

  const handleJumpToCacheGroup = (pipelineName: string) => {
    setVendorFilter('openai')
    setStateFilter('all')
    setHighlightPipeline(pipelineName)
    window.requestAnimationFrame(() => {
      const el = document.querySelector(
        `[data-pipeline="${CSS.escape(pipelineName)}"]`
      )
      if (el) el.scrollIntoView({ behavior: 'smooth', block: 'center' })
    })
    if (highlightTimerRef.current != null) {
      window.clearTimeout(highlightTimerRef.current)
    }
    highlightTimerRef.current = window.setTimeout(() => {
      setHighlightPipeline((prev) => (prev === pipelineName ? null : prev))
    }, 2800)
  }

  const handleSheenMove = (event: React.PointerEvent<HTMLElement>) => {
    const rect = event.currentTarget.getBoundingClientRect()
    event.currentTarget.style.setProperty('--mx', `${event.clientX - rect.left}px`)
    event.currentTarget.style.setProperty('--my', `${event.clientY - rect.top}px`)
  }

  const routePipelines = filteredPipelines.filter(
    (p) =>
      serviceStatusPageSection(p, targetKinds.get(p.group_name)) === 'route'
  )
  const imagePipelines = filteredPipelines.filter(
    (p) =>
      serviceStatusPageSection(p, targetKinds.get(p.group_name)) === 'image'
  )
  const entryPipelines = filteredPipelines.filter(
    (p) =>
      serviceStatusPageSection(p, targetKinds.get(p.group_name)) === 'entry'
  )

  const handleRefresh = () => {
    void statusQuery.refetch()
    void cacheQuery.refetch()
  }

  return (
    <>
      <div className='ambient-canvas' aria-hidden='true'>
        <div className='orb orb-1' />
        <div className='orb orb-2' />
        <div className='orb orb-3' />
        <div className='orb orb-4' />
      </div>
      <div className='grain-overlay' aria-hidden='true' />

      <svg width='0' height='0' style={{ position: 'absolute' }} aria-hidden='true'>
        <defs>
          <linearGradient id='cacheRingGrad' x1='0%' y1='0%' x2='100%' y2='100%'>
            <stop offset='0%' stopColor='#0ea5e9' />
            <stop offset='55%' stopColor='#14b8a6' />
            <stop offset='100%' stopColor='#10b981' />
          </linearGradient>
        </defs>
      </svg>

      <div className='shell'>
        <header className='glass topbar'>
          <div className='brand'>
            <div className='brand-orb'>
              <img className='brand-logo-img' src={statusLogo} alt='AI Service Status' />
            </div>
            <div>
              <div className='brand-title'>AI Service Status</div>
              <div className='brand-sub'>
                <span className='live-dot' aria-hidden='true' />
                <span>实时监控大盘</span>
              </div>
            </div>
          </div>

          <div className='topbar-actions'>
            <span className='updated-text tabular'>
              更新于 {formatFullTimestamp(payload?.refreshed_at)}
            </span>
            <button
              type='button'
              className='pill-btn icon-only'
              aria-label='切换浅色或深色主题'
              title='切换浅色/深色玻璃主题'
              onClick={() => setTheme((prev) => (prev === 'light' ? 'dark' : 'light'))}
            >
              {theme === 'dark' ? (
                <Sun className='size-4' aria-hidden='true' />
              ) : (
                <Moon className='size-4' aria-hidden='true' />
              )}
            </button>
            <button
              type='button'
              className='pill-btn'
              onClick={handleRefresh}
              disabled={statusQuery.isFetching || cacheQuery.isFetching}
            >
              <RefreshCw
                className={cn(
                  'size-3.5',
                  (statusQuery.isFetching || cacheQuery.isFetching) && 'animate-spin'
                )}
                aria-hidden='true'
              />
              刷新
            </button>
          </div>
        </header>

        <section className='hero-strip'>
          <div className='glass glass-sheen hero-compact' onPointerMove={handleSheenMove}>
            <div className='card-eyebrow'>
              <span className='eyebrow-label'>
                <ShieldCheck className='size-3.5' aria-hidden='true' />
                全局健康度
              </span>
              <span
                className='tabular'
                style={{ fontWeight: 740, color: 'var(--state-normal-ink)' }}
              >
                {summary ? `${healthyPct.toFixed(1)}% 在线` : '—'}
              </span>
            </div>
            <div className='health-main-row'>
              <div className='health-score tabular'>
                <span className='health-big'>{summary ? summary.normal : '—'}</span>
                <span className='health-denom'>/ {summary ? summary.total : '—'}</span>
              </div>
              <div className='health-pills'>
                {summary && (
                  <>
                    <button
                      type='button'
                      className='mini-pill normal'
                      onClick={() => setStateFilter('normal')}
                    >
                      <span className='dot' />
                      {summary.normal} 正常
                    </button>
                    {summary.fault + summary.degraded > 0 && (
                      <button
                        type='button'
                        className='mini-pill fault'
                        onClick={() => setStateFilter('issue')}
                      >
                        <span className='dot' />
                        {summary.fault + summary.degraded} 异常
                      </button>
                    )}
                    {summary.untested > 0 && (
                      <button
                        type='button'
                        className='mini-pill untested'
                        onClick={() => setStateFilter('untested')}
                      >
                        <span className='dot' />
                        {summary.untested} 待观测
                      </button>
                    )}
                  </>
                )}
              </div>
            </div>
          </div>

          <div className='glass glass-sheen dual-tile' onPointerMove={handleSheenMove}>
            <div className='stat-mini'>
              <div className='stat-label'>24h 综合可用率</div>
              <div className='stat-val tabular t-good'>
                {avgAvail.value == null ? '—' : `${avgAvail.value.toFixed(1)}%`}
              </div>
              <div className='stat-meta'>
                {avgAvail.count > 0 ? `${avgAvail.count} 条观测管线` : '暂无数据'}
              </div>
            </div>
            <div className='stat-mini'>
              <div className='stat-label'>平均首字 TTFT</div>
              <div className='stat-val tabular' style={{ color: 'var(--cyan)' }}>
                {formatFirstToken(avgTtft.value)}
              </div>
              <div className='stat-meta'>
                {avgTtft.count > 0 ? `${avgTtft.count} 条流式线路` : '暂无数据'}
              </div>
            </div>
          </div>

          <GptCacheSpotlight
            payload={cachePayload}
            isLoading={cacheQuery.isLoading}
            range={cacheRange}
            onRangeChange={setCacheRange}
            onSelectGroup={handleJumpToCacheGroup}
            onPointerMove={handleSheenMove}
          />
        </section>

        <nav className='glass toolbar' aria-label='线路筛选'>
          <div className='chip-row'>
            <button
              type='button'
              className={cn('chip', vendorFilter === 'all' && 'active')}
              onClick={() => setVendorFilter('all')}
            >
              全部 <span className='chip-count tabular'>{vendorCounts.all ?? 0}</span>
            </button>
            {VENDOR_FILTER_ORDER.filter((v) => (vendorCounts[v] ?? 0) > 0).map(
              (vendor) => (
                <button
                  key={vendor}
                  type='button'
                  className={cn('chip', vendorFilter === vendor && 'active')}
                  onClick={() => setVendorFilter(vendor)}
                >
                  {serviceStatusVendorNames[vendor]}{' '}
                  <span className='chip-count tabular'>
                    {vendorCounts[vendor]}
                  </span>
                </button>
              )
            )}
          </div>
          <div className='toolbar-right'>
            <div className='seg' role='tablist' aria-label='状态筛选'>
              {(
                [
                  ['all', '全部'],
                  ['normal', '正常'],
                  ['issue', '异常'],
                  ['untested', '待观测'],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type='button'
                  className={cn(stateFilter === key && 'active')}
                  onClick={() => setStateFilter(key)}
                >
                  {label}
                </button>
              ))}
            </div>
            <div className='search-box'>
              <Search className='size-3.5' aria-hidden='true' />
              <input
                type='search'
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder='搜索分组…'
                aria-label='搜索分组'
              />
            </div>
          </div>
        </nav>

        <main>
          {statusQuery.isLoading && !payload ? (
            <ServiceStatusLoading />
          ) : statusQuery.isError && !payload ? (
            <div className='glass empty-state'>
              无法加载服务状态，请稍后刷新重试。
            </div>
          ) : filteredPipelines.length === 0 ? (
            <div className='glass empty-state'>
              没有符合当前筛选条件的线路，试试清空搜索或切换筛选条件。
            </div>
          ) : (
            <>
              <StatusSection
                title='用户线路'
                pipelines={routePipelines}
                section='route'
                cachePayload={cachePayload}
                cacheRange={cacheRange}
                highlightPipeline={highlightPipeline}
              />
              <StatusSection
                title='生图管线'
                pipelines={imagePipelines}
                section='image'
                cachePayload={cachePayload}
                cacheRange={cacheRange}
                highlightPipeline={highlightPipeline}
              />
              <StatusSection
                title='基础入口'
                pipelines={entryPipelines}
                section='entry'
                cachePayload={cachePayload}
                cacheRange={cacheRange}
                highlightPipeline={highlightPipeline}
              />
            </>
          )}
        </main>

        <footer className='status-footer'>
          仅展示健康状态、延迟、可用率与缓存命中率，不公开请求次数与 Token 数量 · GPT 缓存率统计口径与主站{' '}
          <code>/dashboard/usage</code> 一致 · <a href='/source.tar.gz'>源代码</a>
        </footer>
      </div>
    </>
  )
}

function GptCacheSpotlight(props: {
  payload?: CacheRatesPayload
  isLoading: boolean
  range: CacheRateRange
  onRangeChange: (next: CacheRateRange) => void
  onSelectGroup: (name: string) => void
  onPointerMove: (event: React.PointerEvent<HTMLElement>) => void
}) {
  const overall = props.payload?.overall_rates?.[props.range] ?? null
  const rows = useMemo(() => {
    const groups = props.payload?.groups ?? {}
    return Object.entries(groups)
      .map(([name, group]) => ({
        name,
        tokenGroup: group.token_group,
        rate: group.rates?.[props.range] ?? null,
      }))
      .sort((a, b) => (b.rate ?? -1) - (a.rate ?? -1))
  }, [props.payload, props.range])

  const dashOffset = CACHE_RING_CIRC * (1 - (overall ?? 0) / 100)

  return (
    <div
      className='glass glass-sheen cache-slim'
      onPointerMove={props.onPointerMove}
    >
      <div className='cache-top'>
        <div className='cache-title-group'>
          <Database className='size-3.5 text-sky-500' aria-hidden='true' />
          GPT 分组平均缓存率
        </div>
        <div className='seg' role='tablist' aria-label='缓存率时间窗口'>
          {(['6', '12', '24'] as const).map((key) => (
            <button
              key={key}
              type='button'
              className={cn(props.range === key && 'active')}
              onClick={() => props.onRangeChange(key)}
            >
              {key}h
            </button>
          ))}
        </div>
      </div>

      <div className='cache-body'>
        <div className='ring-wrap'>
          <svg className='ring-svg' viewBox='0 0 100 100' aria-hidden='true'>
            <circle className='ring-bg' cx='50' cy='50' r='41' />
            <circle
              className='ring-fg'
              cx='50'
              cy='50'
              r='41'
              strokeDasharray={CACHE_RING_CIRC}
              strokeDashoffset={dashOffset}
            />
          </svg>
          <div className='ring-center'>
            <div className='ring-num tabular'>
              {overall == null ? '—' : `${overall.toFixed(1)}%`}
            </div>
            <div className='ring-cap'>{props.range}h 均值</div>
          </div>
        </div>

        {rows.length > 0 ? (
          <div className='cache-list-2col'>
            {rows.map((row) => (
              <button
                key={row.name}
                type='button'
                className='cache-line'
                title={row.tokenGroup}
                onClick={() => props.onSelectGroup(row.name)}
              >
                <span className='cache-line-name'>{row.name}</span>
                <span className='cache-line-track'>
                  <span
                    className={cn(
                      'cache-line-fill',
                      row.rate != null && row.rate < 82 && 'warn'
                    )}
                    style={{ width: `${row.rate ?? 0}%` }}
                  />
                </span>
                <span className='cache-line-pct tabular'>
                  {row.rate == null ? '—' : `${row.rate.toFixed(1)}%`}
                </span>
              </button>
            ))}
          </div>
        ) : (
          <div className='cache-empty'>
            {props.isLoading ? '正在加载缓存命中率…' : '暂无缓存命中率数据'}
          </div>
        )}
      </div>
    </div>
  )
}

function StatusSection(props: {
  title: string
  description?: string
  pipelines: ServiceStatusPipeline[]
  section: ServiceStatusPageSection
  cachePayload?: CacheRatesPayload
  cacheRange: CacheRateRange
  highlightPipeline: string | null
}) {
  if (props.pipelines.length === 0) return null
  const healthy = props.pipelines.filter(
    (p) => effectiveState(p) === 'normal'
  ).length
  const vendorGroups = groupServiceStatusPipelinesByVendor(props.pipelines)
  const overallCache = props.cachePayload?.overall_rates?.[props.cacheRange] ?? null

  return (
    <section className='glass section-card'>
      <div className='section-head'>
        <div>
          <h2 className='section-title'>{props.title}</h2>
          {props.description && (
            <p className='section-desc'>{props.description}</p>
          )}
        </div>
        <span className='section-health-pill tabular'>
          {healthy} / {props.pipelines.length} 正常
        </span>
      </div>
      <div className='col-labels'>
        <span>线路</span>
        <span>核心指标{props.section === 'route' ? ' · 缓存率' : ''}</span>
        <span>近期探测</span>
        <span>近 24 小时</span>
      </div>
      {vendorGroups.map((vendorGroup) => {
        const showOpenAiCache =
          props.section === 'route' &&
          vendorGroup.vendor === 'openai' &&
          overallCache != null
        return (
          <div key={vendorGroup.vendor}>
            <div className='vendor-band'>
              <div className='vendor-left'>
                <span className='vendor-icon' data-vendor={vendorGroup.vendor}>
                  <VendorMark vendor={vendorGroup.vendor} />
                </span>
                <span className='vendor-name'>
                  {serviceStatusVendorNames[vendorGroup.vendor]}
                </span>
                <span className='vendor-count tabular'>
                  {vendorGroup.pipelines.length} 个分组
                </span>
              </div>
              {showOpenAiCache && (
                <span className='vendor-extra tabular'>
                  {props.cacheRange}h 分组平均缓存率 {overallCache.toFixed(2)}%
                </span>
              )}
            </div>
            {vendorGroup.pipelines.map((pipeline) => (
              <StatusPipelineRow
                key={pipeline.group_name}
                pipeline={pipeline}
                section={props.section}
                cachePayload={props.cachePayload}
                cacheRange={props.cacheRange}
                highlighted={props.highlightPipeline === pipeline.pipeline_name}
              />
            ))}
          </div>
        )
      })}
    </section>
  )
}

function StatusPipelineRow(props: {
  pipeline: ServiceStatusPipeline
  section: ServiceStatusPageSection
  cachePayload?: CacheRatesPayload
  cacheRange: CacheRateRange
  highlighted: boolean
}) {
  const { pipeline, section } = props
  const state = effectiveState(pipeline)
  const avail = pipelineAvailability(pipeline)
  const ttft = pipelineFirstTokenMs(pipeline)
  const duration = pipelineDurationMs(pipeline)
  const hasMetrics = supportsPipelineMetrics(pipeline)
  const hourBuckets = hasMetrics ? pipeline.hour_buckets : []
  const dayBuckets = hasMetrics ? pipeline.day_buckets : []
  const cacheGroup = props.cachePayload?.groups?.[pipeline.pipeline_name]
  const cacheRate = cacheGroup?.rates?.[props.cacheRange] ?? null
  const cacheHourly = useMemo(() => {
    if (!cacheGroup || !props.cachePayload) return []
    const cutoff = props.cachePayload.refreshed_at - Number(props.cacheRange) * 3600
    return cacheGroup.hourly.filter((h) => h.bucket >= cutoff)
  }, [cacheGroup, props.cachePayload, props.cacheRange])

  const availClass =
    avail == null ? 't-muted' : avail >= 99 ? 't-good' : avail >= 95 ? 't-warn' : 't-bad'
  const ttftClass =
    ttft == null
      ? 't-muted'
      : getFirstTokenTimingHealth(ttft / 1000) === 'success'
        ? 't-good'
        : getFirstTokenTimingHealth(ttft / 1000) === 'warning'
          ? 't-warn'
          : 't-bad'
  const durationClass =
    duration == null
      ? 't-muted'
      : getTotalDurationTimingHealth(duration / 1000) === 'success'
        ? 't-good'
        : getTotalDurationTimingHealth(duration / 1000) === 'warning'
          ? 't-warn'
          : 't-bad'

  return (
    <article
      className={cn('status-row', props.highlighted && 'highlight')}
      data-pipeline={pipeline.pipeline_name}
    >
      <div className='row-name-col'>
        <div className='row-title-line'>
          <span className='row-name'>{pipeline.pipeline_name}</span>
          <span className={cn('state-pill', state)}>
            <span className='dot' />
            {STATE_LABEL[state]}
          </span>
        </div>
      </div>

      <div className='metrics-col'>
        <div className='metric-kv'>
          <span className='metric-k'>{section === 'image' ? '成功率' : '可用率'}</span>
          <span className={cn('metric-v tabular', availClass)}>
            {formatPercentage(avail)}
          </span>
        </div>
        {section === 'route' ? (
          <>
            <div className='metric-kv'>
              <span className='metric-k'>首字</span>
              <span className={cn('metric-v tabular', ttftClass)}>
                {formatFirstToken(ttft)}
              </span>
            </div>
            <div className='metric-kv'>
              <span className='metric-k'>耗时</span>
              <span className={cn('metric-v tabular', durationClass)}>
                {formatDuration(duration)}
              </span>
            </div>
          </>
        ) : (
          <div className='metric-kv'>
            <span className='metric-k'>{section === 'image' ? '生成耗时' : '耗时'}</span>
            <span className={cn('metric-v tabular', durationClass)}>
              {formatDuration(duration)}
            </span>
          </div>
        )}
        {section === 'route' && cacheGroup && (
          <CacheRatePill
            name={pipeline.pipeline_name}
            tokenGroup={cacheGroup.token_group}
            range={props.cacheRange}
            rate={cacheRate}
            hourly={cacheHourly}
          />
        )}
      </div>

      <div className='bars-col'>
        <div className='bars-head'>
          <span>{formatShortHistoryWindow(pipeline, hourBuckets)}</span>
          <span>{hasHistoryData(hourBuckets) ? '' : '暂无记录'}</span>
        </div>
        <StatusBars
          buckets={hourBuckets}
          label={`${pipeline.pipeline_name} ${formatShortHistoryWindow(pipeline, hourBuckets)}`}
        />
      </div>

      <div className='bars-col'>
        <div className='bars-head'>
          <span>近 24 小时</span>
        </div>
        <StatusBars
          buckets={dayBuckets}
          label={`${pipeline.pipeline_name} 近 24 小时`}
          compact
        />
      </div>
    </article>
  )
}

function CacheRatePill(props: {
  name: string
  tokenGroup: string
  range: CacheRateRange
  rate: number | null
  hourly: CacheRatePoint[]
}) {
  return (
    <TooltipPrimitive.Root>
      <TooltipPrimitive.Trigger
        render={
          <span className='cache-pill' tabIndex={0}>
            <span className='cache-pill-top'>
              <span className='cache-pill-label'>{props.range}h缓存</span>
              <span className='cache-pill-val tabular'>
                {props.rate == null ? '—' : `${props.rate.toFixed(1)}%`}
              </span>
            </span>
            <span className='cache-pill-bar'>
              <i style={{ width: `${props.rate ?? 0}%` }} />
            </span>
          </span>
        }
      />
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Positioner side='top' sideOffset={9} align='center' className='isolate z-[100]'>
          <TooltipPrimitive.Popup className='lg-tooltip'>
            <span className='tt-state' style={{ color: '#7dd3fc' }}>
              {props.name} · {props.range}h 缓存率{' '}
              {props.rate == null ? '—' : `${props.rate.toFixed(2)}%`}
            </span>
            <span className='tt-time'>{props.tokenGroup}</span>
            <Sparkline hourly={props.hourly} />
          </TooltipPrimitive.Popup>
        </TooltipPrimitive.Positioner>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  )
}

function Sparkline(props: { hourly: CacheRatePoint[] }) {
  if (props.hourly.length < 2) return null
  const w = 204
  const h = 46
  const pad = 4
  const vals = props.hourly.map((x) => x.rate ?? 0)
  const min = Math.max(0, Math.floor((Math.min(...vals) - 5) / 5) * 5)
  const max = Math.min(100, Math.ceil((Math.max(...vals) + 2) / 5) * 5 || 100)
  const span = Math.max(10, max - min)
  const pts = props.hourly.map((x, i) => [
    pad + (i / (props.hourly.length - 1)) * (w - pad * 2),
    h - pad - (((x.rate ?? min) - min) / span) * (h - pad * 2),
  ])
  const line = pts
    .map((p, i) => `${i === 0 ? 'M' : 'L'}${p[0].toFixed(1)},${p[1].toFixed(1)}`)
    .join(' ')
  const area = `${line} L${pts[pts.length - 1][0].toFixed(1)},${h - pad} L${pts[0][0].toFixed(1)},${h - pad} Z`
  return (
    <svg width={w} height={h} viewBox={`0 0 ${w} ${h}`} style={{ display: 'block', marginTop: 8 }}>
      <path d={area} fill='rgba(14,165,233,0.18)' />
      <path d={line} fill='none' stroke='#38bdf8' strokeWidth='2' strokeLinecap='round' strokeLinejoin='round' />
      <circle cx={pts[pts.length - 1][0]} cy={pts[pts.length - 1][1]} r='3' fill='#34d399' />
    </svg>
  )
}

function StatusBars(props: {
  buckets: ServiceStatusBucket[]
  label: string
  compact?: boolean
}) {
  if (props.buckets.length === 0) {
    return (
      <div
        className={cn('bars-grid', props.compact && 'compact')}
        style={{ gridTemplateColumns: '1fr' }}
        aria-label={`${props.label}，暂无记录`}
      >
        <span className='bar-btn empty' style={{ height: 6, alignSelf: 'end' }} />
      </div>
    )
  }
  return (
    <div
      className={cn('bars-grid', props.compact && 'compact')}
      style={{ gridTemplateColumns: `repeat(${props.buckets.length}, minmax(0, 1fr))` }}
      aria-label={props.label}
    >
      {props.buckets.map((bucket) => (
        <StatusBar
          key={`${bucket.start_ts}-${bucket.end_ts}`}
          bucket={bucket}
        />
      ))}
    </div>
  )
}

function StatusBar(props: { bucket: ServiceStatusBucket }) {
  const { bucket } = props
  const label = bucket.state === 'empty' ? '无记录' : STATE_LABEL[bucket.state]
  const color =
    bucket.state === 'normal'
      ? '#6ee7b7'
      : bucket.state === 'degraded'
        ? '#fcd34d'
        : bucket.state === 'fault'
          ? '#fca5a5'
          : '#cbd5e1'
  const detail = bucket.has_data
    ? `${formatPercentage(bucket.success_rate)} 可用${bucket.avg_response_ms > 0 ? ` · ${Math.round(bucket.avg_response_ms)}ms` : ''}`
    : '暂无记录'

  return (
    <TooltipPrimitive.Root>
      <TooltipPrimitive.Trigger
        render={
          <button
            type='button'
            aria-label={`${formatFullTimestamp(bucket.end_ts)}，${label}，${detail}`}
            className={cn('bar-btn', bucket.state)}
          />
        }
      />
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Positioner side='top' sideOffset={9} align='center' className='isolate z-[100]'>
          <TooltipPrimitive.Popup className='lg-tooltip'>
            <span className='tt-state' style={{ color }}>
              {label}
            </span>
            <span className='tt-time tabular'>
              {formatFullTimestamp(bucket.end_ts)}
            </span>
            <span className='tt-detail tabular'>{detail}</span>
          </TooltipPrimitive.Popup>
        </TooltipPrimitive.Positioner>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  )
}

function VendorMark(props: { vendor: ServiceStatusVendor }) {
  const iconProps = {
    width: 15,
    height: 15,
    viewBox: '0 0 24 24',
    fill: 'none',
    'aria-hidden': true as const,
  }
  if (props.vendor === 'anthropic') {
    return (
      <svg {...iconProps}>
        <path d='M12 2.5v19M2.5 12h19M5.3 5.3l13.4 13.4M18.7 5.3 5.3 18.7' stroke='currentColor' strokeWidth='2.2' strokeLinecap='round' />
      </svg>
    )
  }
  if (props.vendor === 'openai') {
    return (
      <svg {...iconProps}>
        <path d='M22.2819 9.8211a5.9847 5.9847 0 0 0-.5157-4.9108 6.0462 6.0462 0 0 0-6.5098-2.9A6.0651 6.0651 0 0 0 4.9807 4.1818a5.9847 5.9847 0 0 0-3.9977 2.9 6.0462 6.0462 0 0 0 .7427 7.0966 5.98 5.98 0 0 0 .511 4.9107 6.051 6.051 0 0 0 6.5146 2.9001A5.9847 5.9847 0 0 0 13.2599 24a6.0557 6.0557 0 0 0 5.7718-4.2058 5.9894 5.9894 0 0 0 3.9977-2.9001 6.0557 6.0557 0 0 0-.7475-7.0729Zm-9.022 12.6081a4.4755 4.4755 0 0 1-2.8764-1.0408l.1419-.0804 4.7783-2.7582a.7948.7948 0 0 0 .3927-.6813v-6.7369l2.02 1.1686a.071.071 0 0 1 .038.052v5.5826a4.504 4.504 0 0 1-4.4945 4.4944Zm-9.6607-4.1254a4.4708 4.4708 0 0 1-.5346-3.0137l.142.0852 4.783 2.7582a.7712 7712 0 0 0 .7806 0l5.8428-3.3685v2.3324a.0804.0804 0 0 1-.0332.0615L9.74 19.9502a4.4992 4.4992 0 0 1-6.1408-1.6464ZM2.3408 7.8956a4.485 4.485 0 0 1 2.3655-1.9728V11.6a.7664.7664 0 0 0 .3879.6765l5.8144 3.3543-2.0201 1.1685a.0757.0757 0 0 1-.071 0l-4.8303-2.7865A4.504 4.504 0 0 1 2.3408 7.872Zm16.5963 3.8558L13.1038 8.364 15.1192 7.2a.0757.0757 0 0 1 .071 0l4.8303 2.7913a4.4944 4.4944 0 0 1-.6765 8.1042v-5.6772a.79.79 0 0 0-.407-.667Zm2.0107-3.0231-.142-.0852-4.7735-2.7818a.7759.7759 0 0 0-.7854 0L9.409 9.2297V6.8974a.0662.0662 0 0 1 .0284-.0615l4.8303-2.7866a4.4992 4.4992 0 0 1 6.6802 4.66ZM8.3065 12.863l-2.02-1.1638a.0804.0804 0 0 1-.038-.0567V6.0742a4.4992 4.4992 0 0 1 7.3757-3.4537l-.142.0805L8.704 5.459a.7948.7948 0 0 0-.3927.6813Zm1.0976-2.3654 2.602-1.4998 2.6069 1.4998v2.9994l-2.5974 1.4997-2.6067-1.4997Z' fill='currentColor' />
      </svg>
    )
  }
  if (props.vendor === 'grok') {
    return (
      <svg {...iconProps}>
        <circle cx='11.8' cy='12.2' r='6.6' stroke='currentColor' strokeWidth='2.4' />
        <path d='M4.2 19.8 19.8 4.2' stroke='currentColor' strokeWidth='2.2' strokeLinecap='round' />
      </svg>
    )
  }
  if (props.vendor === 'gemini') {
    return (
      <svg {...iconProps}>
        <path d='M12 2.4c.8 5.7 3.9 8.8 9.6 9.6-5.7.8-8.8 3.9-9.6 9.6-.8-5.7-3.9-8.8-9.6-9.6 5.7-.8 8.8-3.9 9.6-9.6Z' fill='currentColor' />
      </svg>
    )
  }
  if (props.vendor === 'domestic') {
    return (
      <svg {...iconProps}>
        <path d='M4 12a8 8 0 0 1 16 0M7 16a5 5 0 0 1 10 0' stroke='currentColor' strokeWidth='2' strokeLinecap='round' />
        <circle cx='12' cy='19' r='1.5' fill='currentColor' />
      </svg>
    )
  }
  return (
    <svg {...iconProps}>
      <rect x='4' y='4' width='6' height='6' rx='1.4' stroke='currentColor' strokeWidth='1.8' />
      <rect x='14' y='4' width='6' height='6' rx='1.4' stroke='currentColor' strokeWidth='1.8' />
      <rect x='4' y='14' width='6' height='6' rx='1.4' stroke='currentColor' strokeWidth='1.8' />
      <rect x='14' y='14' width='6' height='6' rx='1.4' stroke='currentColor' strokeWidth='1.8' />
    </svg>
  )
}

function ServiceStatusLoading() {
  return (
    <div className='glass section-card' style={{ padding: 20 }}>
      {[1, 2, 3, 4, 5, 6].map((key) => (
        <div key={key} style={{ padding: '10px 0' }}>
          <Skeleton className='h-6 w-full rounded-lg' />
        </div>
      ))}
    </div>
  )
}

function effectiveState(pipeline: ServiceStatusPipeline): ServiceStatusState {
  return supportsPipelineMetrics(pipeline) ? pipeline.state : 'untested'
}

function formatFullTimestamp(timestamp: number | undefined): string {
  if (!timestamp) return '—'
  return new Date(timestamp * 1000).toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })
}

function formatShortHistoryWindow(
  pipeline: ServiceStatusPipeline,
  buckets: ServiceStatusBucket[]
): string {
  const bucketSeconds = pipeline.short_bucket_seconds ?? 120
  const totalSeconds = bucketSeconds * Math.max(buckets.length, 1)
  if (totalSeconds % 3600 === 0) return `近 ${totalSeconds / 3600} 小时`
  if (totalSeconds % 60 === 0) return `近 ${totalSeconds / 60} 分钟`
  return `近 ${totalSeconds} 秒`
}
