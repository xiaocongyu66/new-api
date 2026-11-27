import { useCallback, useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { updateChannel } from '../api'
import {
  getModelRouting,
  type ModelRoutingResponse,
} from '../api-model-routing'
import { channelsQueryKeys } from '../lib'
import { NumericSpinnerInput } from './numeric-spinner-input'

/**
 * Channel-level routing controls, shown in the card footer: priority and
 * weight are edited here (not in the edit drawer). Used / Remaining live in
 * the card's stats grid above.
 *
 * Model chips open per-model overrides: a NULL override means "inherit the
 * channel default", an explicit value overrides it for that model only.
 */
export function ChannelRoutingFooter({ channelId }: { channelId: number }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [routing, setRouting] = useState<ModelRoutingResponse | null>(null)
  const [busy, setBusy] = useState(false)

  const load = useCallback(async () => {
    try {
      setRouting(await getModelRouting(channelId))
    } catch {
      setRouting(null)
    }
  }, [channelId])
  useEffect(() => { void load() }, [load])

  const refresh = async () => {
    await load()
    await queryClient.invalidateQueries({ queryKey: channelsQueryKeys.all })
  }

  const saveChannel = async (field: 'priority' | 'weight', value: number) => {
    setBusy(true)
    try {
      await updateChannel(channelId, { [field]: value })
      await refresh()
    } finally {
      setBusy(false)
    }
  }


  const priority = routing?.priority ?? 0
  const weight = routing?.weight ?? 0

  return (
    <div
      className='mt-auto border-t px-3 py-2'
      onClick={(event) => event.stopPropagation()}
      onKeyDown={(event) => event.stopPropagation()}
    >
      {/* Two readable columns: full labels above, generous number inputs below */}
      <div className='grid grid-cols-2 gap-2'>
        <label className='relative flex min-w-0 items-center justify-between gap-1'>
          <span className='text-muted-foreground shrink-0 text-[10px]'>{t('Priority')}</span>
          <NumericSpinnerInput
            variant='bare'
            value={priority}
            onChange={(v) => void saveChannel('priority', v)}
            min={0}
            disabled={busy || !routing}
            className='w-16 shrink-0'
          />
        </label>
        <label className='relative flex min-w-0 items-center justify-between gap-1'>
          <span className='text-muted-foreground shrink-0 text-[10px]'>{t('Weight')}</span>
          <NumericSpinnerInput
            variant='bare'
            value={weight}
            onChange={(v) => void saveChannel('weight', v)}
            min={0}
            disabled={busy || !routing}
            className='w-16 shrink-0'
          />
        </label>
      </div>

    </div>
  )
}
