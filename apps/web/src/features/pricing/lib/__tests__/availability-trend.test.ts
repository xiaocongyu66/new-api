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
import { describe, expect, test } from 'bun:test'

import type { PerfModelRecentPoint } from '@/features/performance-metrics/types'

import { toAvailabilityTrend } from '../availability-trend'

describe('availability trend from model summary', () => {
  test('uses each summary hour and preserves gaps instead of joining them', () => {
    const points: PerfModelRecentPoint[] = [
      { ts: 1_796_889_600, latency_ms: 200, success_rate: 92 },
      { ts: 1_796_893_200, latency_ms: null, success_rate: null },
      { ts: 1_796_896_800, latency_ms: 100, success_rate: 100 },
      { ts: 1_796_900_400, latency_ms: 100, success_rate: Number.NaN },
    ]

    expect(toAvailabilityTrend(points)).toEqual([
      {
        date: new Date(1_796_889_600 * 1_000).toISOString(),
        rate: 92,
        incidents: 1,
        outage_minutes: 0,
      },
      {
        date: new Date(1_796_893_200 * 1_000).toISOString(),
        rate: null,
        incidents: 0,
        outage_minutes: 0,
      },
      {
        date: new Date(1_796_896_800 * 1_000).toISOString(),
        rate: 100,
        incidents: 0,
        outage_minutes: 0,
      },
      {
        date: new Date(1_796_900_400 * 1_000).toISOString(),
        rate: null,
        incidents: 0,
        outage_minutes: 0,
      },
    ])
  })
})
