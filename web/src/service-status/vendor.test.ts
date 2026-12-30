import { describe, expect, it } from 'vitest'

import {
  groupServiceStatusPipelinesByVendor,
  serviceStatusVendor,
} from './vendor'

const SAMPLE_PIPELINES = [
  ['gpt-primary', 'gpt-5'],
  ['gpt-fast', 'gpt-5'],
  ['gpt-enterprise', 'gpt-5'],
  ['gpt-budget', 'gpt-5'],
  ['Claude kiro-stable', 'claude-sonnet-4-6'],
  ['Claude kiro-standard', 'claude-sonnet-5'],
  ['AWS-kiro', 'claude-sonnet-5'],
  ['CC-MAX', 'claude-haiku-4-5'],
  ['gemini-primary', 'gemini-2.5-flash'],
  ['Gemini-stable', 'gemini-2.5-pro'],
  ['deepseek-primary', 'deepseek-chat'],
  ['GLM-primary', 'glm-4-flash'],
  ['Kimi-primary', 'kimi-k2'],
  ['API 主入口', 'API 主入口'],
  ['API 鉴权入口', 'API 鉴权入口'],
  ['gpt-image', null],
  ['gemini-image', null],
  ['gpt-pro-a', 'gpt-5'],
  ['gpt-pro-b', 'gpt-5'],
  ['grok-primary', 'grok-3'],
] as const

describe('service status vendor grouping', () => {
  it('recognizes every sample pipeline by model family', () => {
    const expectedCounts = {
      anthropic: 4,
      openai: 7,
      grok: 1,
      gemini: 3,
      domestic: 3,
      other: 2,
    }
    const pipelines = SAMPLE_PIPELINES.map(([group_name, probe_model]) => ({
      group_name,
      probe_model,
    }))
    const groups = groupServiceStatusPipelinesByVendor(pipelines)

    expect(groups.map((group) => group.vendor)).toEqual([
      'anthropic',
      'openai',
      'grok',
      'gemini',
      'domestic',
      'other',
    ])
    expect(
      Object.fromEntries(
        groups.map((group) => [group.vendor, group.pipelines.length])
      )
    ).toEqual(expectedCounts)
    expect(groups.flatMap((group) => group.pipelines)).toHaveLength(
      SAMPLE_PIPELINES.length
    )
  })

  it('maps Kiro and CC-MAX groups to Anthropic and image groups to their vendors', () => {
    expect(
      serviceStatusVendor({
        group_name: 'AWS-kiro',
        probe_model: 'claude-sonnet-5',
      })
    ).toBe('anthropic')
    expect(
      serviceStatusVendor({
        group_name: 'CC-MAX',
        probe_model: 'claude-haiku-5-5',
      })
    ).toBe('anthropic')
    expect(
      serviceStatusVendor({ group_name: 'gpt-image', probe_model: null })
    ).toBe('openai')
    expect(
      serviceStatusVendor({ group_name: 'gemini-image', probe_model: null })
    ).toBe('gemini')
    for (const group_name of ['deepseek分组', 'GLM分组', 'Kimi分组', 'MiniMax分组']) {
      expect(serviceStatusVendor({ group_name, probe_model: null })).toBe(
        'domestic'
      )
    }
  })

  it('preserves the original order within each vendor', () => {
    const groups = groupServiceStatusPipelinesByVendor([
      { group_name: 'gpt-b', probe_model: 'gpt-6.1-sol' },
      { group_name: 'Claude-a', probe_model: 'claude-sonnet-5' },
      { group_name: 'gpt-a', probe_model: 'gpt-6.1-sol' },
    ])

    expect(groups[0].pipelines.map((pipeline) => pipeline.group_name)).toEqual([
      'Claude-a',
    ])
    expect(groups[1].pipelines.map((pipeline) => pipeline.group_name)).toEqual([
      'gpt-b',
      'gpt-a',
    ])
  })
})
