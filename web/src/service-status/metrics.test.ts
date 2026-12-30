import { expect, test } from 'vitest'

import {
  formatDuration,
  formatFirstToken,
  formatPercentage,
  hasHistoryData,
  pipelineAvailability,
  pipelineDurationMs,
  pipelineFirstTokenMs,
} from './metrics.ts'
import type { ServiceStatusBucket, ServiceStatusPipeline } from './types.ts'

const basePipeline = {
  source: 'probe',
  has_metrics: true,
  success_rate: 90,
  avg_response_ms: 1250,
} as ServiceStatusPipeline

test('prefers explicit availability and falls back only when has_metrics is true', () => {
  expect(
    pipelineAvailability({ ...basePipeline, availability_rate: 98.5 })
  ).toBe(98.5)
  expect(pipelineAvailability({ ...basePipeline, has_metrics: false })).toBe(
    null
  )
  expect(pipelineAvailability(basePipeline)).toBe(90)
  expect(
    pipelineAvailability({ ...basePipeline, availability_rate: null })
  ).toBe(null)
  expect(pipelineDurationMs({ ...basePipeline, has_metrics: false })).toBe(null)
})

test('does not invent first-token metrics or use traffic metrics', () => {
  expect(pipelineFirstTokenMs(basePipeline)).toBe(null)
  expect(pipelineAvailability({ ...basePipeline, source: 'traffic' })).toBe(
    null
  )
  expect(
    pipelineFirstTokenMs({
      ...basePipeline,
      source: 'traffic',
      first_token_ms: 100,
    })
  ).toBe(null)
  expect(formatPercentage(null)).toBe('—')
  expect(formatFirstToken(null)).toBe('—')
  expect(formatDuration(2500)).toBe('2.5s')
})

test('accepts explicit image log metrics without inventing first-token timing', () => {
  const imagePipeline = {
    ...basePipeline,
    source: 'traffic',
    metrics_source: 'image_logs',
    has_metrics: true,
    availability_rate: 95,
    avg_response_ms: 35000,
    first_token_ms: 35000,
  } as ServiceStatusPipeline
  expect(pipelineAvailability(imagePipeline)).toBe(95)
  expect(pipelineDurationMs(imagePipeline)).toBe(35000)
  expect(pipelineFirstTokenMs(imagePipeline)).toBe(null)
  expect(
    pipelineAvailability({ ...imagePipeline, metrics_source: 'traffic' })
  ).toBe(null)
  expect(
    pipelineDurationMs({
      ...imagePipeline,
      availability_rate: 0,
      avg_response_ms: 0,
    })
  ).toBe(null)
})

test('detects populated history slots without exposing raw counts', () => {
  const emptySlots = Array.from(
    { length: 12 },
    () => ({ has_data: false }) as ServiceStatusBucket
  )
  expect(hasHistoryData(emptySlots)).toBe(false)
  expect(
    hasHistoryData([...emptySlots, { has_data: true } as ServiceStatusBucket])
  ).toBe(true)
})
