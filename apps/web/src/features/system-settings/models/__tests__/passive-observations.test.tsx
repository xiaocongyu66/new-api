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
import { afterEach, beforeEach, expect, test } from 'bun:test'
import type { Root } from 'react-dom/client'

import { resetSharedDomWindow } from '@/test-utils/happy-dom-env'

import type { PassiveObservation } from '../api-probe'

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { createInstance } = await import('i18next')
const { initReactI18next, I18nextProvider } = await import('react-i18next')
const { PassiveObservations } = await import('../passive-observations')

const i18n = createInstance()
await i18n.use(initReactI18next).init({ lng: 'en' })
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

function renderObservations(observations: PassiveObservation[]): void {
  act(() => root.render(
    <I18nextProvider i18n={i18n}>
      <PassiveObservations observations={observations} />
    </I18nextProvider>
  ))
}

test('an empty channel hides the observation table', () => {
  renderObservations([])
  expect(host.querySelector('table')).toBeNull()
})

test('a failed upstream observation keeps unknown latency and separates both timestamps', () => {
  const observedAt = 1796893200
  const collectedAt = observedAt + 3600
  renderObservations([{
    model: 'failed-model', source: 'sub2api-monitor', observed_at: observedAt,
    collected_at: collectedAt, success_rate: 0, latency_ms: null, ttft_ms: null,
  }])
  expect(host.querySelector('section')?.getAttribute('aria-label')).toBe('Passive observations')
  const row = host.querySelector('tbody tr')
  expect(row?.textContent).toContain('Upstream group statistics')
  expect(row?.textContent).toContain('0.0%')
  const cells = row?.querySelectorAll('td')
  expect(cells?.[3].textContent).toBe('—')
  expect(cells?.[4].textContent).toBe('—')
  expect(cells?.[5].textContent).toBe(new Date(observedAt * 1000).toLocaleString())
  expect(cells?.[6].textContent).toBe(new Date(collectedAt * 1000).toLocaleString())
})
