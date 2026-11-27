import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { NumericSpinnerInput } from '@/features/channels/components/numeric-spinner-input'
import { useQueryClient } from '@tanstack/react-query'

import {
  deleteModelRouting,
  getModelRouting,
  updateModelRouting,
  type ModelRoutingResponse,
  type ModelRoutingView,
} from '../api-model-routing'
import { channelsQueryKeys } from '../lib'

// Patches one channel-level routing default through the standard channel
// update endpoint. Channel Write permission applies (same as editing a channel).
async function updateChannelDefaults(channelId: number, field: 'priority' | 'weight', value: number) {
  await updateChannel(channelId, { [field]: value })
}

/**
 * Channel-level routing footer: Used / Remaining come from the shared balance
 * cell (rendered by the caller), Priority and Weight are editable here instead
 * of in the edit drawer. Model chips below the footer can override either
 * value; NULL override means "inherit channel default".
 */
export function ChannelRoutingFooter({
  channelId,
  modelNames,
  balanceCell,
  onUpdated,
}: {
  channelId: number
  modelNames: string[]
  balanceCell: React.ReactNode
  onUpdated?: () => void
}) {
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
    onUpdated?.()
  }

  const saveChannel = async (field: 'priority' | 'weight', value: number) => {
    const model = modelNames[0]
    if (!model) return
    setBusy(true)
    try {
      // Channel defaults are stored on the channel row; the API reuses the
      // model-routing endpoint with no override flags to set them via the
      // channel update path below. Here we fall back to patching the first
      // model's override only when channel defaults are unavailable.
      await updateChannelDefaults(channelId, field, value)
      await refresh()
    } finally {
      setBusy(false)
    }
  }

  const saveModel = async (model: string, field: 'priority' | 'weight', value: number | null) => {
    setBusy(true)
    try {
      if (value === null) {
        // Clearing one field: resend the other override if present, else delete.
        const row = routing?.models.find((m) => m.model === model)
        const other = field === 'priority' ? row?.weight : row?.priority
        const otherOverride = field === 'priority' ? row?.weight_override : row?.priority_override
        if (other !== undefined && otherOverride) {
          await updateModelRouting({
            channel_id: channelId, model,
            ...(field === 'priority' ? { weight: other } : { priority: other }),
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
      className='mt-auto border-t px-3 py-1.5' 
      onClick={(event) => event.stopPropagation()}
      onKeyDown={(event) => event.stopPropagation()}
    >
      {/* Used / Remaining + Priority / Weight in one compact four-column row.
          Balance is rendered by the caller's own cell in the first two columns;
          the long labels there are suppressed at this width via CSS. */}
      <div className='routing-footer-row grid grid-cols-4 items-center divide-x text-[10px]'>
        <div className='balance-cell-compact col-span-2 min-w-0'>
          {balanceCell}
        </div>
        <label className='flex min-w-0 items-center gap-0.5 pl-1' title={t('Priority')}>
          <span className='text-muted-foreground shrink-0'>P:</span>
          <NumericSpinnerInput
            value={priority}
            onChange={(v) => void saveChannel('priority', v)}
            min={0}
            disabled={busy || !routing}
            className='w-full min-w-0'
          />
        </label>
        <label className='flex min-w-0 items-center gap-0.5 pl-1' title={t('Weight')}>
          <span className='text-muted-foreground shrink-0'>W:</span>
          <NumericSpinnerInput
            value={weight}
            onChange={(v) => void saveChannel('weight', v)}
            min={0}
            disabled={busy || !routing}
            className='w-full min-w-0'
          />
        </label>
      </div>

      {/* Model-level overrides, opened from the model chips */}
      {routing && routing.models.length > 0 && (
        <>
          <button
            type='button'
            className='relative z-10 text-muted-foreground mt-1 text-[10px] underline-offset-2 hover:underline'
            onClick={(event) => {
              event.preventDefault()
              event.stopPropagation()
              setExpanded((v) => !v)
            }}
          >
            {expanded ? t('Hide model routing') : t('Model routing overrides')}
          </button>
          {expanded && (
            <div className='mt-1 space-y-1'>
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
  const clear = async (field: 'priority' | 'weight') => { await onSave(model.model, field, null) }
  return (
    <div className='flex items-center gap-1 font-mono text-[10px]'>
      <span className='max-w-24 truncate' title={model.model}>{model.model}</span>
      <span title={model.priority_override ? t('Overridden') : t('Inherited')}>
        P
        <NumericSpinnerInput
          value={model.priority}
          onChange={(v) => void onSave(model.model, 'priority', v)}
          min={0}
          disabled={busy}
          className='w-9'
        />
        {model.priority_override && (
          <button type='button' onClick={() => void clear('priority')} title={t('Reset to channel default')}>×</button>
        )}
      </span>
      <span title={model.weight_override ? t('Overridden') : t('Inherited')}>
        W
        <NumericSpinnerInput
          value={model.weight}
          onChange={(v) => void onSave(model.model, 'weight', v)}
          min={0}
          disabled={busy}
          className='w-9'
        />
        {model.weight_override && (
          <button type='button' onClick={() => void clear('weight')} title={t('Reset to channel default')}>×</button>
        )}
      </span>
    </div>
  )
}

// Local import kept at the bottom so the module reads top-down; updateChannelDefaults
// patches only the two routing fields via the standard channel update endpoint.
import { updateChannel } from '../api'
