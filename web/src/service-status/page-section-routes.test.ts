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
import { expect, test } from 'vitest'

import { serviceStatusPageSection } from './page-section.ts'

// Fork cases: the main entry and the named route groups on the status page.
test('traffic source keeps GPT image pipelines isolated from text routes', () => {
  expect(
    serviceStatusPageSection({ group_name: 'gpt-image-2', source: 'traffic' })
  ).toBe('image')
  expect(
    serviceStatusPageSection({ group_name: 'gpt-plus', source: 'probe' })
  ).toBe('route')
  expect(
    serviceStatusPageSection({
      group_name: 'API 主入口',
      source: 'probe',
    })
  ).toBe('entry')
  for (const group_name of [
    'grok分组',
    'gemini分组',
    'deepseek分组',
    'GLM分组',
    'Kimi分组',
  ]) {
    expect(serviceStatusPageSection({ group_name, source: 'probe' })).toBe(
      'route'
    )
  }
})
