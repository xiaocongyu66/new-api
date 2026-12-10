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
import { useTranslation } from 'react-i18next'

import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { formatLatency } from '@/features/performance-metrics/lib/format'

import type { PassiveObservation } from './api-probe'

export function PassiveObservations(props: { observations: PassiveObservation[] }) {
  const { t } = useTranslation()
  if (props.observations.length === 0) return null

  const sourceLabels: Record<string, string> = {
    newapi: t('Upstream model statistics'),
    'sub2api-monitor': t('Upstream group statistics'),
    sub2api: t('Upstream account requests'),
    jk: t('Public monitor'),
    local: t('Real requests'),
    request: t('Real requests'),
  }

  return (
    <section className='bg-muted/20 space-y-2 p-3' aria-label={t('Passive observations')}>
      <h3 className='text-sm font-medium'>{t('Passive observations')}</h3>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t('Model')}</TableHead>
            <TableHead>{t('Source')}</TableHead>
            <TableHead>{t('Success rate')}</TableHead>
            <TableHead>{t('Average latency')}</TableHead>
            <TableHead>{t('TTFT')}</TableHead>
            <TableHead>{t('Observed at')}</TableHead>
            <TableHead>{t('Collected at')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {props.observations.map((observation) => (
            <TableRow key={observation.model}>
              <TableCell className='font-mono text-xs'>{observation.model}</TableCell>
              <TableCell>{sourceLabels[observation.source] ?? t('Unknown')}</TableCell>
              <TableCell className='tabular-nums'>{observation.success_rate.toFixed(1)}%</TableCell>
              <TableCell>{observation.latency_ms == null ? '—' : formatLatency(observation.latency_ms)}</TableCell>
              <TableCell>{observation.ttft_ms == null ? '—' : formatLatency(observation.ttft_ms)}</TableCell>
              <TableCell className='whitespace-nowrap'>
                {new Date(observation.observed_at * 1000).toLocaleString()}
              </TableCell>
              <TableCell className='whitespace-nowrap'>
                {new Date(observation.collected_at * 1000).toLocaleString()}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </section>
  )
}
