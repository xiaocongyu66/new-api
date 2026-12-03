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
import { Copy, Loader2, Trash2, X } from 'lucide-react'
import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { copyToClipboard } from '@/lib/copy-to-clipboard'

import type { ApiKey } from '../types'
import { ApiKeysMultiDeleteDialog } from './api-keys-multi-delete-dialog'
import { useApiKeys } from './api-keys-provider'

type ApiKeysBulkActionsProps = {
  selected: ApiKey[]
  onClear: () => void
}

export function ApiKeysBulkActions({
  selected,
  onClear,
}: ApiKeysBulkActionsProps) {
  const { t } = useTranslation()
  const { resolveRealKeysBatch } = useApiKeys()
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false)
  const [isCopying, setIsCopying] = useState(false)

  const handleBatchCopy = useCallback(async () => {
    if (selected.length === 0) return

    setIsCopying(true)
    try {
      const keysMap = await resolveRealKeysBatch(selected.map((key) => key.id))

      const lines: string[] = []
      for (const apiKey of selected) {
        const realKey = keysMap[apiKey.id]
        if (realKey) {
          lines.push(`${apiKey.name}\t${realKey}`)
        }
      }

      if (lines.length > 0) {
        const ok = await copyToClipboard(lines.join('\n'))
        if (ok) {
          toast.success(t('Copied {{count}} key(s)', { count: lines.length }))
        } else {
          toast.error(t('Failed to copy keys'))
        }
      }
    } catch {
      toast.error(t('Failed to copy keys'))
    } finally {
      setIsCopying(false)
    }
  }, [selected, resolveRealKeysBatch, t])

  if (selected.length === 0) return null

  return (
    <>
      <div className='bg-muted/60 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2'>
        <span className='text-sm font-medium'>
          {selected.length} {t('selected')}
        </span>
        <div className='flex items-center gap-1.5'>
          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  variant='outline'
                  size='icon'
                  className='size-8'
                  onClick={handleBatchCopy}
                  disabled={isCopying}
                  aria-label={t('Copy selected keys')}
                />
              }
            >
              {isCopying ? (
                <Loader2 className='size-4 animate-spin' />
              ) : (
                <Copy className='size-4' />
              )}
            </TooltipTrigger>
            <TooltipContent>
              <p>{t('Copy selected keys')}</p>
            </TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  variant='destructive'
                  size='icon'
                  onClick={() => setShowDeleteConfirm(true)}
                  className='size-8'
                  aria-label={t('Delete selected API keys')}
                />
              }
            >
              <Trash2 />
            </TooltipTrigger>
            <TooltipContent>
              <p>{t('Delete selected API keys')}</p>
            </TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  variant='ghost'
                  size='icon'
                  onClick={onClear}
                  className='size-8'
                  aria-label={t('Clear selection')}
                />
              }
            >
              <X />
            </TooltipTrigger>
            <TooltipContent>
              <p>{t('Clear selection')}</p>
            </TooltipContent>
          </Tooltip>
        </div>
      </div>

      <ApiKeysMultiDeleteDialog
        open={showDeleteConfirm}
        onOpenChange={setShowDeleteConfirm}
        ids={selected.map((key) => key.id)}
        onDeleted={onClear}
      />
    </>
  )
}
