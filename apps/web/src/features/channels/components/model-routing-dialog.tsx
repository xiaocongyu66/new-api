import { useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'

import {
  deleteModelRouting,
  getModelRouting,
  updateModelRouting,
  type ModelRoutingResponse,
} from '../api-model-routing'
import { NumericSpinnerInput } from './numeric-spinner-input'
import { channelsQueryKeys } from '../lib'

/**
 * Per-model routing editor. Opened by clicking a model chip on a channel card;
 * there is no repeated "model routing overrides" link on every card.
 */
export function ModelRoutingDialog({
  channelId,
  model,
  open,
  onOpenChange,
}: {
  channelId: number
  model: string | null
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [routing, setRouting] = useState<ModelRoutingResponse | null>(null)
  const [priority, setPriority] = useState(0)
  const [weight, setWeight] = useState(0)
  const [busy, setBusy] = useState(false)

  const row = routing?.models.find((m) => m.model === model)

  useEffect(() => {
    if (!open || !model) return
    getModelRouting(channelId)
      .then((data) => {
        setRouting(data)
        const found = data.models.find((m) => m.model === model)
        setPriority(found?.priority ?? data.priority)
        setWeight(found?.weight ?? data.weight)
      })
      .catch(() => setRouting(null))
  }, [open, model, channelId])

  const save = async () => {
    if (!model) return
    setBusy(true)
    try {
      await updateModelRouting({
        channel_id: channelId,
        model,
        priority: row?.priority_override ? priority : null,
        weight: row?.weight_override ? weight : null,
      })
      await queryClient.invalidateQueries({ queryKey: channelsQueryKeys.all })
      onOpenChange(false)
    } finally {
      setBusy(false)
    }
  }

  const reset = async () => {
    if (!model) return
    setBusy(true)
    try {
      await deleteModelRouting(channelId, model)
      await queryClient.invalidateQueries({ queryKey: channelsQueryKeys.all })
      onOpenChange(false)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('Model routing')}
      description={model ?? ''}
      contentHeight='auto'
      footer={
        <div className='flex w-full justify-end gap-2'>
          <Button variant='outline' onClick={() => void reset()} disabled={busy}>
            {t('Reset to channel default')}
          </Button>
          <Button onClick={() => void save()} disabled={busy}>
            {t('Save')}
          </Button>
        </div>
      }
    >
      <div className='grid grid-cols-2 gap-3 py-2'>
        <label className='flex items-center gap-2'>
          <span className='text-muted-foreground text-xs'>{t('Priority')}</span>
          <NumericSpinnerInput variant='plain' value={priority} onChange={setPriority} min={0} className='w-full' />
        </label>
        <label className='flex items-center gap-2'>
          <span className='text-muted-foreground text-xs'>{t('Weight')}</span>
          <NumericSpinnerInput variant='plain' value={weight} onChange={setWeight} min={0} className='w-full' />
        </label>
      </div>
    </Dialog>
  )
}
