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

export type ServiceStatusPageSection = 'route' | 'image' | 'entry'

export function serviceStatusPageSection(
  pipeline: Pick<ServiceStatusPipeline, 'group_name' | 'source'>,
  targetKind?: string
): ServiceStatusPageSection {
  if (targetKind === 'traffic-log') return 'image'
  if (targetKind === 'service-line' || targetKind === 'custom-monitor') {
    return 'route'
  }
  if (targetKind === 'entry' || targetKind === 'api-health') return 'entry'

  const normalizedGroupName = pipeline.group_name.toLowerCase()
  if (normalizedGroupName.includes('image')) return 'image'
  if (pipeline.source === 'traffic') return 'image'

  if (
    normalizedGroupName.includes('gpt') ||
    normalizedGroupName.includes('kiro') ||
    normalizedGroupName.includes('grok') ||
    normalizedGroupName.includes('gemini') ||
    normalizedGroupName.includes('deepseek') ||
    normalizedGroupName.includes('glm') ||
    normalizedGroupName.includes('kimi')
  ) {
    return 'route'
  }
  return 'entry'
}
