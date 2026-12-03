<script lang="ts">
  import Button from '../../lib/ui/Button.svelte'
  import Card from '../../lib/ui/Card.svelte'
  import Toggle from '../../lib/ui/Toggle.svelte'
  import ModelGrid from './ModelGrid.svelte'
  import { parseGrouping, serializeGrouping, type GroupingState } from './grouping'
  import type { CapacityAdapterState } from './types'

  interface Props {
    capacityAdapter: CapacityAdapterState
    onSaveAdapter: (next: CapacityAdapterState) => void
    onOpenModelPicker: (target: 'vision' | 'audio') => void
  }

  let {
    capacityAdapter,
    onSaveAdapter,
    onOpenModelPicker,
  }: Props = $props()

  function toggleAdapter(type: 'vision' | 'audioInput', enabled: boolean) {
    onSaveAdapter({
      ...capacityAdapter,
      [type]: { ...capacityAdapter[type], enabled },
    })
  }

  function toggleAdapterRoundRobin(type: 'vision' | 'audioInput', roundRobin: boolean) {
    onSaveAdapter({
      ...capacityAdapter,
      [type]: { ...capacityAdapter[type], roundRobin },
    })
  }

  function setPoolModels(type: 'vision' | 'audioInput', models: string[]) {
    onSaveAdapter({
      ...capacityAdapter,
      [type]: { ...capacityAdapter[type], models },
    })
  }

  function setPoolGrouping(type: 'vision' | 'audioInput', grouping: GroupingState) {
    const pool = capacityAdapter[type]
    onSaveAdapter({
      ...capacityAdapter,
      [type]: { ...pool, grouping: serializeGrouping(grouping, pool.models) },
    })
  }

  /**
   * The folder layout of one pool.
   *
   * It is derived rather than stored, because the layout is written back to
   * the pool whenever it changes - the pool carries the serialized blob, and
   * the editor reads it back.
   */
  function poolGrouping(type: 'vision' | 'audioInput'): GroupingState {
    return parseGrouping(capacityAdapter[type].grouping)
  }
</script>

<div class="flex flex-col gap-3">
  <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
    <div class="min-w-0">
      <p class="text-sm font-medium text-text-main">Vision Adapter</p>
      <p class="text-xs text-text-muted mt-0.5">
        Your model can't read image/audio? Auto-switches to a model in the pool below.
      </p>
    </div>
  </div>
  <div class="flex flex-col gap-4">
    <!-- Vision Adapter Card -->
    <Card padding="sm" class={`group ${!capacityAdapter.vision.enabled ? 'opacity-50' : ''}`}>
      <div class="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div class="flex min-w-0 flex-1 items-start gap-3 sm:items-center">
          <Toggle
            checked={capacityAdapter.vision.enabled}
            onChange={(v) => toggleAdapter('vision', v)}
          />

          <div class="size-8 rounded-lg bg-brand-500/10 flex items-center justify-center shrink-0">
            <span class="material-symbols-outlined text-brand-500 text-[18px]">visibility</span>
          </div>

          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5">
              <code class="font-mono text-sm font-medium text-text-main">Vision</code>
              <span class="text-[10px] text-text-muted">— images (png, jpg, webp, …)</span>
            </div>
          </div>
        </div>

        <div class="flex w-full flex-col gap-2 sm:w-auto sm:flex-row sm:items-center sm:gap-3 sm:shrink-0">
          <label class="flex items-center gap-1.5 text-xs text-text-muted cursor-pointer select-none">
            <Toggle
              checked={capacityAdapter.vision.roundRobin}
              disabled={!capacityAdapter.vision.enabled}
              onChange={(v) => toggleAdapterRoundRobin('vision', v)}
            />
            <span>Round</span>
          </label>
          <Button
            icon="add"
            variant="ghost"
            size="sm"
            onclick={() => onOpenModelPicker('vision')}
            disabled={!capacityAdapter.vision.enabled}
            title="Add Vision model"
          >
            Add Model
          </Button>
        </div>
      </div>
      <div class="mt-3">
        <ModelGrid
          models={capacityAdapter.vision.models}
          grouping={poolGrouping('vision')}
          onModelsChange={(m) => setPoolModels('vision', m)}
          onGroupingChange={(g) => setPoolGrouping('vision', g)}
        />
      </div>
    </Card>

    <!-- Audio Adapter Card -->
    <Card padding="sm" class={`group ${!capacityAdapter.audioInput.enabled ? 'opacity-50' : ''}`}>
      <div class="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div class="flex min-w-0 flex-1 items-start gap-3 sm:items-center">
          <Toggle
            checked={capacityAdapter.audioInput.enabled}
            onChange={(v) => toggleAdapter('audioInput', v)}
          />

          <div class="size-8 rounded-lg bg-brand-500/10 flex items-center justify-center shrink-0">
            <span class="material-symbols-outlined text-brand-500 text-[18px]">graphic_eq</span>
          </div>

          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5">
              <code class="font-mono text-sm font-medium text-text-main">Audio</code>
              <span class="text-[10px] text-text-muted">— audio input</span>
            </div>
          </div>
        </div>

        <div class="flex w-full flex-col gap-2 sm:w-auto sm:flex-row sm:items-center sm:gap-3 sm:shrink-0">
          <label class="flex items-center gap-1.5 text-xs text-text-muted cursor-pointer select-none">
            <Toggle
              checked={capacityAdapter.audioInput.roundRobin}
              disabled={!capacityAdapter.audioInput.enabled}
              onChange={(v) => toggleAdapterRoundRobin('audioInput', v)}
            />
            <span>Round</span>
          </label>
          <Button
            icon="add"
            variant="ghost"
            size="sm"
            onclick={() => onOpenModelPicker('audio')}
            disabled={!capacityAdapter.audioInput.enabled}
            title="Add Audio model"
          >
            Add Model
          </Button>
        </div>
      </div>
      <div class="mt-3">
        <ModelGrid
          models={capacityAdapter.audioInput.models}
          grouping={poolGrouping('audioInput')}
          onModelsChange={(m) => setPoolModels('audioInput', m)}
          onGroupingChange={(g) => setPoolGrouping('audioInput', g)}
        />
      </div>
    </Card>
  </div>
</div>
