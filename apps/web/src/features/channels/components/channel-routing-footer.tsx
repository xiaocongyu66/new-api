import { useCallback, useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { updateChannel } from '../api'
import {
  deleteModelRouting,
  getModelRouting,
  updateModelRouting,
  type ModelRoutingResponse,
  type ModelRoutingView,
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
  const [expanded, setExpanded] = useState(false)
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

  const saveModel = async (model: string, field: 'priority' | 'weight', value: number | null) => {
    setBusy(true)
    try {
      if (value === null) {
        const row = routing?.models.find((m) => m.model === model)
        const otherField = field === 'priority' ? 'weight' : 'priority'
        const otherValue = field === 'priority' ? row?.weight : row?.priority
        const otherOverride = field === 'priority' ? row?.weight_override : row?.priority_override
        if (otherOverride && otherValue !== undefined) {
          await updateModelRouting({
            channel_id: channelId,
            model,
            [otherField]: otherValue,
          })
        } else {
          await deleteModelRouting(channelId, model)
        }
      } else {
        await updateModelRouting({ channel_id: channelId, model, [field]: value })
      }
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
      <div className='grid grid-cols-2 gap-3'>
        <label className='flex min-w-0 flex-col gap-1'>
          <span className='text-muted-foreground text-[10px]'>{t('Priority')}</span>
          <NumericSpinnerInput
            value={priority}
            onChange={(v) => void saveChannel('priority', v)}
            min={0}
            disabled={busy || !routing}
            className='w-full'
          />
        </label>
        <label className='flex min-w-0 flex-col gap-1'>
          <span className='text-muted-foreground text-[10px]'>{t('Weight')}</span>
          <NumericSpinnerInput
            value={weight}
            onChange={(v) => void saveChannel('weight', v)}
            min={0}
            disabled={busy || !routing}
            className='w-full'
          />
        </label>
      </div>

      {/* Per-model overrides, opened from the link below the model chips */}
      {routing && routing.models.length > 0 && (
        <>
          <button
            type='button'
            className='text-muted-foreground mt-2 text-[10px] underline-offset-2 hover:underline'
            onMouseDown={(event) => {
              event.preventDefault()
              event.stopPropagation()
            }}
            onClick={(event) => {
              event.preventDefault()
              event.stopPropagation()
              setExpanded((v) => !v)
            }}
          >
            {expanded ? t('Hide model routing') : t('Model routing overrides')}
          </button>
          {expanded && (
            <div className='mt-2 space-y-2'>
              {routing.models.map((m) => (
                <ModelOverrideRow
                  key={m.model}
                  model={m}
                  busy={busy}
                  onSave={saveModel}
                />
              ))}
            </div>
          )}
        </>
      )}
    </div>
  )
}

function ModelOverrideRow({
  model,
  busy,
  onSave,
}: {
  model: ModelRoutingView
  busy: boolean
  onSave: (model: string, field: 'priority' | 'weight', value: number | null) => Promise<void>
}) {
  const { t } = useTranslation()
  return (
    <div className='flex flex-col gap-1 rounded border bg-muted/20 px-2 py-1.5'>
      <div className='flex items-center justify-between gap-2'>
        <span className='max-w-32 truncate font-mono text-[10px]' title={model.model}>
          {model.model}
        </span>
        <span className='text-muted-foreground text-[9px]'>
          {model.priority_override || model.weight_override ? t('Overridden') : t('Inherited')}
        </span>
      </div>
      <div className='grid grid-cols-2 gap-2'>
        {(['priority', 'weight'] as const).map((field) => {
          const value = field === 'priority' ? model.priority : model.weight
          const overridden = field === 'priority' ? model.priority_override : model.weight_override
          return (
            <label key={field} className='flex min-w-0 flex-col gap-0.5'>
              <span className='text-muted-foreground flex items-center justify-between text-[10px]'>
                {t(field === 'priority' ? 'Priority' : 'Weight')}
                {overridden && (
                  <button
                    type='button'
                    className='text-destructive text-[10px]'
                    title={t('Reset to channel default')}
                    onClick={(event) => {
                      event.stopPropagation()
                      void onSave(model.model, field, null)
                    }}
                  >
                    ×
                  </button>
                )}
              </span>
              <NumericSpinnerInput
                value={value}
                onChange={(v) => void onSave(model.model, field, v)}
                min={0}
                disabled={busy}
                className='w-full'
              />
            </label>
          )
        })}
      </div>
    </div>
  )
}
