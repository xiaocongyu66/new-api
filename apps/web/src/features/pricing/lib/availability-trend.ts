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
import type { PerfModelRecentPoint } from '@/features/performance-metrics/types'

export type AvailabilityTrendPoint = {
  date: string
  rate: number | null
  incidents: number
  outage_minutes: number
}

export function toAvailabilityTrend(
  points: PerfModelRecentPoint[]
): AvailabilityTrendPoint[] {
  return points.map((point) => {
    const rate =
      point.success_rate != null && Number.isFinite(point.success_rate)
        ? point.success_rate
        : null
    return {
      date: new Date(point.ts * 1_000).toISOString(),
      rate,
      incidents: rate != null && rate < 100 ? 1 : 0,
      outage_minutes: 0,
    }
  })
}
