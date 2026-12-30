import { describe, expect, it } from 'vitest'

import { formatDuration, formatPercentage } from './metrics'
import { serviceStatusPageSection } from './page-section'

describe('standalone service status behavior', () => {
  it('routes dynamic GPT and DeepSeek targets to user pipelines', () => {
    expect(serviceStatusPageSection({ group_name: 'gpt-特价不降智', source: 'probe' })).toBe('route')
    expect(serviceStatusPageSection({ group_name: 'deepseek', source: 'probe' })).toBe('route')
  })

  it('keeps status metric formatting compatible with the NewAPI page', () => {
    expect(formatPercentage(99.96)).toBe('100%')
    expect(formatDuration(2500)).toBe('2.5s')
  })
})
