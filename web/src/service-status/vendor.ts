/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { ServiceStatusPipeline } from './types'

export type ServiceStatusVendor =
  | 'anthropic'
  | 'openai'
  | 'grok'
  | 'gemini'
  | 'domestic'
  | 'other'

type PipelineVendorSource = {
  group_name: ServiceStatusPipeline['group_name']
  probe_model?: ServiceStatusPipeline['probe_model'] | null
}

export type ServiceStatusVendorGroup<T extends PipelineVendorSource> = {
  vendor: ServiceStatusVendor
  pipelines: T[]
}

export const serviceStatusVendorNames: Record<ServiceStatusVendor, string> = {
  anthropic: 'Anthropic',
  openai: 'OpenAI',
  grok: 'Grok',
  gemini: 'Gemini',
  domestic: '国模分组',
  other: '其他厂商',
}

const SERVICE_STATUS_VENDOR_ORDER: ServiceStatusVendor[] = [
  'anthropic',
  'openai',
  'grok',
  'gemini',
  'domestic',
  'other',
]

export function serviceStatusVendor(
  pipeline: PipelineVendorSource
): ServiceStatusVendor {
  const identity =
    `${pipeline.group_name} ${pipeline.probe_model ?? ''}`.toLowerCase()

  if (/(anthropic|claude|kiro|cc[\s_-]*max)/.test(identity)) {
    return 'anthropic'
  }
  if (/(openai|chatgpt|gpt)/.test(identity)) {
    return 'openai'
  }
  if (/(grok|xai|x\.ai)/.test(identity)) {
    return 'grok'
  }
  if (/(gemini|google)/.test(identity)) {
    return 'gemini'
  }
  if (/(deepseek|glm|zhipu|chatglm|kimi|moonshot|minimax)/.test(identity)) {
    return 'domestic'
  }
  return 'other'
}

export function groupServiceStatusPipelinesByVendor<
  T extends PipelineVendorSource,
>(pipelines: T[]): ServiceStatusVendorGroup<T>[] {
  const grouped = new Map<ServiceStatusVendor, T[]>()

  for (const pipeline of pipelines) {
    const vendor = serviceStatusVendor(pipeline)
    const vendorPipelines = grouped.get(vendor)
    if (vendorPipelines) {
      vendorPipelines.push(pipeline)
    } else {
      grouped.set(vendor, [pipeline])
    }
  }

  return SERVICE_STATUS_VENDOR_ORDER.flatMap((vendor) => {
    const vendorPipelines = grouped.get(vendor)
    return vendorPipelines
      ? [{ vendor, pipelines: vendorPipelines }]
      : []
  })
}
