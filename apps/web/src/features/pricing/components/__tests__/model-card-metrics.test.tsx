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
import { afterEach, beforeEach, describe, expect, test } from 'bun:test'

import type { Root } from 'react-dom/client'

import { resetSharedDomWindow } from '@/test-utils/happy-dom-env'

import type { ModelPerfBadgeData } from '../model-perf-badge'

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { createInstance } = await import('i18next')
const { initReactI18next, I18nextProvider } = await import('react-i18next')
const { ModelCardMetrics } = await import('../model-card-metrics')

const i18n = createInstance()
await i18n.use(initReactI18next).init({ lng: 'en' })

const CURRENT_HOUR = Date.parse('2026-12-10T08:00:00Z') / 1_000
const DATA_UPDATED_AT = CURRENT_HOUR * 1_000 + 30 * 60 * 1_000
let root: Root
let host: HTMLDivElement

beforeEach(() => {
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})

afterEach(async () => {
  act(() => root.unmount())
  host.remove()
  await resetSharedDomWindow()
})

function renderMetrics(
  perf?: ModelPerfBadgeData,
  onClick = () => {},
  updatedAt = DATA_UPDATED_AT
) {
  act(() => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <div onClick={onClick}>
          <ModelCardMetrics perf={perf} updatedAt={updatedAt} />
        </div>
      </I18nextProvider>
    )
  })
  return [...host.querySelectorAll<HTMLButtonElement>('button')]
}

function badge(
  recent: ModelPerfBadgeData['recent_series']
): ModelPerfBadgeData {
  return {
    avg_latency_ms: 2_500,
    success_rate: 91.5,
    avg_tps: 42,
    recent_series: recent,
  }
}

describe('model-square hourly status blocks', () => {
  test('a model without hourly measurements hides the entire status strip', () => {
    renderMetrics()

    expect(host.querySelector('[role="group"]')).toBeNull()
    expect(host.textContent).toBe('')
  })

  test('sparse, unordered observations keep their hour and missing hours stay unknown', () => {
    const hours = renderMetrics(
      badge([
        { ts: CURRENT_HOUR, latency_ms: 2_000, success_rate: 100 },
        { ts: CURRENT_HOUR - 2 * 3_600, latency_ms: 500, success_rate: 0 },
      ])
    )

    expect(hours).toHaveLength(24)
    expect(hours[21].getAttribute('aria-label')).toContain('0.0%')
    expect(hours[22].getAttribute('aria-label')).toContain('No data')
    expect(hours[23].getAttribute('aria-label')).toContain('100.0%')
    expect(
      hours.filter((hour) =>
        hour.getAttribute('aria-label')?.includes('No data')
      )
    ).toHaveLength(22)
  })

  test('a measured failure, partial success, and unknown hour use distinct statuses', () => {
    const hours = renderMetrics(
      badge([
        { ts: CURRENT_HOUR - 3 * 3_600, latency_ms: 200, success_rate: 0 },
        { ts: CURRENT_HOUR - 2 * 3_600, latency_ms: 200, success_rate: 80 },
        { ts: CURRENT_HOUR - 3_600, latency_ms: null, success_rate: null },
        { ts: CURRENT_HOUR, latency_ms: 200, success_rate: 100 },
      ])
    )

    expect(hours[20].getAttribute('aria-label')).toContain('0.0%')
    expect(hours[21].getAttribute('aria-label')).toContain('80.0%')
    expect(hours[22].getAttribute('aria-label')).toContain('No data')
    expect(
      hours[20].querySelector('span')?.classList.contains('bg-red-500')
    ).toBe(true)
    expect(
      hours[21].querySelector('span')?.classList.contains('bg-amber-500')
    ).toBe(true)
    expect(
      hours[23].querySelector('span')?.classList.contains('bg-emerald-500')
    ).toBe(true)
  })

  test('a rate without latency remains visible without fabricating latency', () => {
    const hours = renderMetrics({
      ...badge([
        {
          ts: CURRENT_HOUR,
          latency_ms: null,
          success_rate: 85,
          source: 'upstream',
        },
      ]),
      avg_latency_ms: null,
    })

    expect(hours[23].getAttribute('aria-label')).toContain('85.0%')
    expect(hours[23].getAttribute('aria-label')).not.toContain('0ms')
  })

  test('a measured zero latency keeps the timeline visible without inventing a rate', () => {
    const hours = renderMetrics(
      badge([{ ts: CURRENT_HOUR, latency_ms: 0, success_rate: null }])
    )

    expect(hours).toHaveLength(24)
    expect(hours[23].getAttribute('aria-label')).toContain('No data')
    expect(hours[23].getAttribute('aria-label')).toContain('Latency short: 0ms')

    act(() => hours[23].click())

    expect(host.textContent).toContain('0ms')
    expect(host.textContent).not.toContain('91.5%')
  })

  test('observations older than 24 hours hide the status strip', () => {
    renderMetrics(
      badge([
        {
          ts: CURRENT_HOUR - 24 * 3_600,
          latency_ms: 100,
          success_rate: 100,
        },
      ])
    )

    expect(host.querySelector('[role="group"]')).toBeNull()
  })

  test('non-finite measurements stay unknown rather than showing invalid values', () => {
    renderMetrics(
      badge([
        {
          ts: CURRENT_HOUR,
          latency_ms: Number.NaN,
          success_rate: Number.NaN,
        },
      ])
    )

    expect(host.querySelector('[role="group"]')).toBeNull()
    expect(host.textContent).not.toContain('NaN')
  })

  test('selecting an hour reveals its measurements without opening model details', () => {
    let detailsOpened = false
    const hours = renderMetrics(
      badge([{ ts: CURRENT_HOUR, latency_ms: 1_200, success_rate: 75 }]),
      () => {
        detailsOpened = true
      }
    )

    act(() => hours[23].click())

    expect(hours[23].getAttribute('aria-pressed')).toBe('true')
    expect(host.textContent).toContain('75.0%')
    expect(host.textContent).toContain('1.20s')
    expect(detailsOpened).toBe(false)

    act(() => hours[23].click())

    expect(hours[23].getAttribute('aria-pressed')).toBe('false')
    expect(host.textContent).toContain('91.5%')
  })

  test('keyboard focus reveals an hour and restores the summary after leaving', () => {
    const hours = renderMetrics(
      badge([{ ts: CURRENT_HOUR, latency_ms: 500, success_rate: 80 }])
    )

    act(() => hours[23].focus())

    expect(document.activeElement).toBe(hours[23])
    expect(host.textContent).toContain('80.0%')

    act(() => hours[23].blur())

    expect(host.textContent).toContain('91.5%')
  })

  test('arrow keys move the single tab stop across hourly blocks', () => {
    const hours = renderMetrics(
      badge(
        Array.from({ length: 24 }, (_, index) => ({
          ts: CURRENT_HOUR - (23 - index) * 3_600,
          latency_ms: 500,
          success_rate: 100,
        }))
      )
    )

    expect(hours.filter((hour) => hour.tabIndex === 0)).toHaveLength(1)
    expect(hours[23].tabIndex).toBe(0)

    act(() => {
      hours[23].dispatchEvent(
        new KeyboardEvent('keydown', {
          key: 'ArrowLeft',
          bubbles: true,
          cancelable: true,
        })
      )
    })

    expect(document.activeElement).toBe(hours[22])
    expect(hours[22].tabIndex).toBe(0)
    expect(hours.filter((hour) => hour.tabIndex === 0)).toHaveLength(1)
  })

  test('refreshed measurements update the selected hour without moving selection', () => {
    const hours = renderMetrics(
      badge([{ ts: CURRENT_HOUR, latency_ms: 500, success_rate: 80 }])
    )
    act(() => hours[23].click())

    renderMetrics(
      badge([{ ts: CURRENT_HOUR, latency_ms: 600, success_rate: 100 }])
    )

    expect(
      host.querySelector('[aria-pressed="true"]')?.getAttribute('aria-label')
    ).toContain('100.0%')
    expect(host.textContent).toContain('100.0%')
  })
})
