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
import { memo, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  formatLatency,
  getSuccessRateDotClass,
  getSuccessRateTextClass,
} from '@/features/performance-metrics/lib/format'
import { cn } from '@/lib/utils'

import type {
  ModelPerfBadgeData,
  ModelPerfTrendPoint,
} from './model-perf-badge'

const HOUR_SECONDS = 3_600
const HISTORY_HOURS = 24

export const ModelCardMetrics = memo(function ModelCardMetrics(props: {
  perf: ModelPerfBadgeData | undefined
  className?: string
  updatedAt?: number
}) {
  const { t } = useTranslation()
  const latestPointTs = (props.perf?.recent_series ?? []).reduce(
    (latest, point) => Math.max(latest, point.ts),
    0
  )
  const currentHour =
    Math.floor(
      (props.updatedAt ?? latestPointTs * 1_000) / 1_000 / HOUR_SECONDS
    ) * HOUR_SECONDS
  const [hovered, setHovered] = useState<number | null>(null)
  const [focused, setFocused] = useState<number | null>(null)
  const [pinned, setPinned] = useState<number | null>(null)
  const [focusIndex, setFocusIndex] = useState(HISTORY_HOURS - 1)
  const hourButtons = useRef(new Map<number, HTMLButtonElement>())
  const series = useMemo<ModelPerfTrendPoint[]>(() => {
    const byHour = new Map(
      (props.perf?.recent_series ?? []).map((point) => [point.ts, point])
    )
    return Array.from({ length: HISTORY_HOURS }, (_, index) => {
      const ts = currentHour - (HISTORY_HOURS - 1 - index) * HOUR_SECONDS
      return (
        byHour.get(ts) ?? {
          ts,
          latency_ms: null,
          success_rate: null,
          source: 'none',
        }
      )
    })
  }, [currentHour, props.perf?.recent_series])
  const hasHourlyData = series.some(
    (point) =>
      (point.success_rate != null && Number.isFinite(point.success_rate)) ||
      (point.latency_ms != null &&
        Number.isFinite(point.latency_ms) &&
        point.latency_ms >= 0)
  )
  const activeTs = hovered ?? focused ?? pinned
  const activePoint = series.find((point) => point.ts === activeTs)
  const latency = activePoint
    ? activePoint.latency_ms
    : props.perf?.avg_latency_ms
  const rate = activePoint ? activePoint.success_rate : props.perf?.success_rate
  const hasRate = rate != null && Number.isFinite(rate)
  const rateText = hasRate ? `${rate.toFixed(1)}%` : '—'
  let latencyText = '—'
  if (latency != null) {
    latencyText = latency === 0 ? '0ms' : formatLatency(latency)
  }

  if (!hasHourlyData) return null

  return (
    <div className={cn('mx-1 mt-auto border-t pt-3', props.className)}>
      <div className='flex min-w-0 items-center justify-between gap-2 text-[11px] tabular-nums'>
        <span className='text-muted-foreground flex items-baseline gap-1.5'>
          {t('Latency short')}
          <span className='text-foreground font-mono font-medium'>
            {latencyText}
          </span>
        </span>
        <span className='text-muted-foreground flex items-baseline gap-1.5'>
          {t('Success rate')}
          <span
            className={cn(
              'font-mono font-semibold',
              getSuccessRateTextClass(hasRate ? rate : Number.NaN)
            )}
          >
            {rateText}
          </span>
        </span>
      </div>

      <div
        role='group'
        aria-label={t('Hourly status (last 24h)')}
        className='mt-1 grid grid-cols-[repeat(24,minmax(0,1fr))] items-center gap-[3px]'
        onPointerLeave={() => setHovered(null)}
        onBlur={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget)) {
            setFocused(null)
          }
        }}
      >
        {series.map((point, index) => {
          const pointRate = point.success_rate
          const measured = pointRate != null && Number.isFinite(pointRate)
          const timeLabel = new Date(point.ts * 1_000).toLocaleString(
            undefined,
            {
              month: 'short',
              day: 'numeric',
              hour: '2-digit',
              minute: '2-digit',
            }
          )
          const statusLabel = measured
            ? `${t('Success rate')}: ${pointRate.toFixed(1)}%`
            : t('No data')
          let latencyLabel = '—'
          if (point.latency_ms != null) {
            latencyLabel =
              point.latency_ms === 0 ? '0ms' : formatLatency(point.latency_ms)
          }
          let sourceLabel = ''
          if (point.source === 'request') sourceLabel = t('Real requests')
          if (point.source === 'upstream') sourceLabel = t('Upstream health')
          const label = `${timeLabel} · ${statusLabel}${sourceLabel ? ` · ${sourceLabel}` : ''} · ${t('Latency short')}: ${latencyLabel}`
          const selected = activePoint?.ts === point.ts

          return (
            <button
              key={point.ts}
              type='button'
              aria-label={label}
              aria-pressed={pinned === point.ts}
              tabIndex={focusIndex === index ? 0 : -1}
              title={label}
              className='group/hour focus-visible:ring-ring pointer-events-auto flex h-8 min-w-0 cursor-pointer items-center rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-offset-2'
              ref={(element) => {
                if (element) hourButtons.current.set(index, element)
                else hourButtons.current.delete(index)
              }}
              onPointerEnter={(event) => {
                if (event.pointerType !== 'touch') setHovered(point.ts)
              }}
              onFocus={() => {
                setHovered(null)
                setFocusIndex(index)
                setFocused(point.ts)
              }}
              onClick={(event) => {
                event.stopPropagation()
                setHovered(null)
                setFocused(null)
                setPinned((current) => (current === point.ts ? null : point.ts))
              }}
              onKeyDown={(event) => {
                if (event.key === 'Escape') {
                  event.stopPropagation()
                  setHovered(null)
                  setFocused(null)
                  setPinned(null)
                  return
                }
                let nextIndex: number | null = null
                if (event.key === 'ArrowLeft') {
                  nextIndex = Math.max(0, index - 1)
                }
                if (event.key === 'ArrowRight') {
                  nextIndex = Math.min(HISTORY_HOURS - 1, index + 1)
                }
                if (event.key === 'Home') nextIndex = 0
                if (event.key === 'End') nextIndex = HISTORY_HOURS - 1
                if (nextIndex == null) return
                event.preventDefault()
                setFocusIndex(nextIndex)
                hourButtons.current.get(nextIndex)?.focus()
              }}
            >
              <span
                aria-hidden='true'
                className={cn(
                  'aspect-square w-full rounded-[2px] transition-[opacity,box-shadow] group-hover/hour:ring-2 group-hover/hour:ring-current motion-reduce:transition-none',
                  measured
                    ? getSuccessRateDotClass(pointRate)
                    : 'bg-muted-foreground/15 ring-border ring-1 ring-inset',
                  selected && 'ring-foreground/60 ring-2 ring-offset-1'
                )}
              />
            </button>
          )
        })}
      </div>

      <div className='text-muted-foreground/70 flex items-center justify-between gap-2 text-[10px] leading-4'>
        <span className='truncate font-mono'>
          {new Date(series[0].ts * 1_000).toLocaleTimeString(undefined, {
            hour: '2-digit',
            minute: '2-digit',
          })}
        </span>
        <span className='truncate text-center'>
          {activePoint
            ? new Date(activePoint.ts * 1_000).toLocaleTimeString(undefined, {
                hour: '2-digit',
                minute: '2-digit',
              })
            : t('Last 24 hours')}
        </span>
        <span className='truncate font-mono'>
          {new Date(series[HISTORY_HOURS - 1].ts * 1_000).toLocaleTimeString(
            undefined,
            { hour: '2-digit', minute: '2-digit' }
          )}
        </span>
      </div>
    </div>
  )
})
