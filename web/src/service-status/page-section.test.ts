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

test('keeps image groups in the image section when probes are added', () => {
  expect(
    serviceStatusPageSection({ group_name: 'gpt-image-2', source: 'probe' })
  ).toBe('image')
  expect(
    serviceStatusPageSection({ group_name: 'gemini-image', source: 'probe' })
  ).toBe('image')
})

test('uses the backend target kind before source heuristics', () => {
  expect(
    serviceStatusPageSection(
      { group_name: 'future-renderer', source: 'probe' },
      'traffic-log'
    )
  ).toBe('image')
  expect(
    serviceStatusPageSection(
      { group_name: 'QA Browser Monitor', source: 'probe' },
      'custom-monitor'
    )
  ).toBe('route')
})
