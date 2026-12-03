<!--
  ComboModelGrid — the combo card's member list as a grid of tiles.

  The card is where the operator sees the members of a combo at a glance,
  so it is where the members have to be readable: a chip list of forty
  models says nothing about which provider owns which members.

  The grid is a flat wrap of tiles. There is no folder layer: a folder was
  only ever a second way of reading the same flat order, and having two
  readings of one list made the card disagree with the editor.

  Compactness is the point. A combo card sits in a list, so every layer of
  chrome around a model is chrome the operator pays for on every combo:
  there is no box around the models and no heading above them, just the
  tiles on one wrapping line.
-->
<script lang="ts">
  import { getModelCaps } from '../../lib/models'

  interface Props {
    /** The flat list. Its order is the routing order. */
    models: string[]
    /** The live-test status of a model, if it has been tested. */
    badge?: (model: string) => 'alive' | 'dead' | 'testing' | undefined
    /** The display name of a model, which may differ from its id. */
    displayName?: (model: string) => string
  }

  let { models, badge, displayName }: Props = $props()

  /** The badge of one model: the live-test status, if there is one. */
  function modelBadge(model: string): 'alive' | 'dead' | 'testing' | undefined {
    return badge?.(model)
  }
</script>

<div class="mt-1 flex flex-col gap-2">
  {#if models.length === 0}
    <span class="text-xs text-text-muted italic">No models</span>
  {:else}
    <!-- The tiles wrap instead of sitting in a fixed number of columns.
         A fixed count gives every tile the width of the shortest one, and
         a model id is not a short thing: "nvidia/nemotron-3-ultra-50b-a55b"
         in a third of the page broke into "wild yai/ mini m3.1-fla sh". -->
    <div class="flex flex-wrap gap-1">
      {#each models as model (model)}
        {@const caps = getModelCaps(model)}
        <div
          class="flex w-fit max-w-full items-center gap-1.5 rounded bg-black/[0.03] px-1.5 py-1 transition-colors hover:bg-black/[0.07] dark:bg-white/[0.03] dark:hover:bg-white/[0.07]"
        >
          <span
            class="min-w-0 flex-1 font-mono text-[11px] leading-tight text-text-main [overflow-wrap:anywhere]"
            title={model}
          >
            {displayName ? displayName(model) : model}
          </span>
          {#if caps.vision}
            <span class="inline-flex shrink-0" title="Vision — Supports image input">
              <span class="material-symbols-outlined text-[11px] text-info-text">visibility</span>
            </span>
          {/if}
          {#if caps.reasoning}
            <span class="inline-flex shrink-0" title="Reasoning — Supports reasoning / thinking">
              <span class="material-symbols-outlined text-[11px] text-warning-text">psychology</span>
            </span>
          {/if}
          {#if modelBadge(model) === 'testing'}
            <span class="inline-flex shrink-0" title="Testing...">
              <span class="material-symbols-outlined animate-spin text-[10px] text-brand-500">progress_activity</span>
            </span>
          {:else if modelBadge(model) === 'alive'}
            <span class="inline-flex shrink-0 text-success-text" title="Alive">
              <span class="material-symbols-outlined text-[11px]">check_circle</span>
            </span>
          {:else if modelBadge(model) === 'dead'}
            <span class="inline-flex shrink-0 text-rose-600 dark:text-rose-400" title="Dead">
              <span class="material-symbols-outlined text-[11px]">cancel</span>
            </span>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
</div>
