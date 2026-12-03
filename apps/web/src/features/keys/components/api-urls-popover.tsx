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
import { ChevronDown, Copy, Server } from 'lucide-react'
import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import type { SystemStatus } from '@/features/auth/types'
import { useApiInfo } from '@/features/dashboard/hooks/use-status-data'
import { useStatus } from '@/hooks/use-status'
import { copyToClipboard } from '@/lib/copy-to-clipboard'

type ResolvedEndpoint = {
  url: string
  description: string
}

function resolveServerAddress(status: SystemStatus | null) {
  const configuredAddress =
    status?.server_address ??
    status?.serverAddress ??
    status?.data?.server_address ??
    status?.data?.serverAddress

  return typeof configuredAddress === 'string' && configuredAddress
    ? configuredAddress
    : window.location.origin
}

function joinRoute(base: string, route: string): string {
  if (!route) return base
  if (/^https?:\/\//i.test(route)) return route.replace(/\/+$/, '')
  const normalizedRoute = route.startsWith('/') ? route : `/${route}`
  return `${base}${normalizedRoute}`.replace(/\/+$/, '')
}

/**
 * Lists every API address published by the console and the routes configured
 * for it, so the key page can show multiple URLs without taking list space.
 */
export function ApiUrlsPopover() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { items } = useApiInfo()

  const endpoints = useMemo<ResolvedEndpoint[]>(() => {
    const base = resolveServerAddress(status).replace(/\/+$/, '')
    const seen = new Set<string>()
    const resolved: ResolvedEndpoint[] = []

    const push = (url: string, description: string) => {
      const trimmed = url.replace(/\/+$/, '')
      if (!trimmed || seen.has(trimmed)) return
      seen.add(trimmed)
      resolved.push({ url: trimmed, description })
    }

    push(base, t('Default'))

    for (const info of items) {
      if (!info?.url) continue
      push(
        joinRoute(info.url.replace(/\/+$/, ''), info.route),
        info.description || info.route
      )
    }

    return resolved
  }, [items, status, t])

  const handleCopy = useCallback(
    async (url: string) => {
      const ok = await copyToClipboard(url)
      if (ok) toast.success(t('Copied'))
    },
    [t]
  )

  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant='outline'
            size='sm'
            className='h-8 w-fit gap-1.5 self-start'
          />
        }
      >
        <Server />
        <span>{t('API Addresses')}</span>
        <span className='bg-muted text-muted-foreground rounded-md px-1.5 py-0.5 text-[11px] tabular-nums'>
          {endpoints.length}
        </span>
        <ChevronDown className='opacity-60' />
      </PopoverTrigger>
      <PopoverContent
        align='start'
        className='w-80 max-w-[calc(100vw-2rem)] p-2'
      >
        <div className='flex flex-col gap-1'>
          {endpoints.map((endpoint) => (
            <div
              key={endpoint.url}
              data-api-url={endpoint.url}
              className='hover:bg-muted/60 flex items-start gap-2 rounded-md px-2 py-1.5'
            >
              <div className='min-w-0 flex-1'>
                <div className='truncate font-mono text-xs'>{endpoint.url}</div>
                {endpoint.description && (
                  <div className='text-muted-foreground truncate text-[11px]'>
                    {endpoint.description}
                  </div>
                )}
              </div>
              <Button
                variant='ghost'
                size='icon-sm'
                onClick={() => void handleCopy(endpoint.url)}
                aria-label={t('Copy to clipboard')}
                className='shrink-0'
              >
                <Copy />
              </Button>
            </div>
          ))}
        </div>
      </PopoverContent>
    </Popover>
  )
}
