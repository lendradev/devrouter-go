<!--
  ComboModelGrid — the combo card's member list as a nested grid.

  The card is where the operator sees the members of a combo at a glance,
  so it is where the folders have to be readable: a chip list of forty
  models says nothing about which provider owns which members, and the
  folder layout the editor produces was invisible outside the modal.

  The shape is a grid of folders, and each folder holds a grid of models:
  the folders are the grouping, the models are the members, and the two
  nest. A model is a tile, so it can be dragged between folders.

  A drag is saved as it happens: the card writes the new layout, so it
  survives a reload without an explicit save.
-->
<script lang="ts">
  import { GripVertical, Plus, X } from 'lucide-svelte'
  import { getModelCaps } from '../../lib/models'
  import {
    assignModel,
    flatIndexForGroupSlot,
    groupModels,
    parseGrouping,
    serializeGrouping,
    type GroupingState
  } from './grouping'

  interface Props {
    /** The flat list. Its order is the routing order. */
    models: string[]
    /** The stored layout, as the JSON blob the API carries. */
    grouping?: string
    /** Called when the operator changes the layout. */
    onGroupingChange: (grouping: string) => void
    /** The live-test status of a model, if it has been tested. */
    badge?: (model: string) => 'alive' | 'dead' | 'testing' | undefined
    /** The display name of a model, which may differ from its id. */
    displayName?: (model: string) => string
  }

  let { models, grouping = '', onGroupingChange, badge, displayName }: Props = $props()

  let dragging = $state<string | null>(null)
  let dropFolder = $state<string | null>(null)
  let dropValid = $state(false)
  let newFolderOpen = $state(false)
  let newFolderName = $state('')

  // The layout is derived from the stored blob, and the store is the source
  // of truth: a change elsewhere (the editor) is reflected here without a
  // local copy drifting out of step.
  const layout = $derived(parseGrouping(grouping))
  const grouped = $derived(groupModels(models, layout))

  function commit(next: GroupingState) {
    onGroupingChange(serializeGrouping(next, models))
  }

  function addFolder() {
    const name = newFolderName.trim()
    newFolderName = ''
    if (!name) return
    if (layout.groups.some((g) => g.name === name)) return
    commit({ groups: [...layout.groups, { name }], assignment: { ...layout.assignment } })
    newFolderOpen = false
  }

  function removeFolder(name: string) {
    const assignment = { ...layout.assignment }
    for (const [model, group] of Object.entries(assignment)) {
      if (group === name) delete assignment[model]
    }
    commit({ groups: layout.groups.filter((g) => g.name !== name), assignment })
  }

  function canDrop(folder: string | null): boolean {
    if (dragging === null) return false
    const current = layout.assignment[dragging] ?? null
    return current !== folder
  }

  function onDragStart(e: DragEvent, model: string) {
    dragging = model
    if (e.dataTransfer) {
      e.dataTransfer.effectAllowed = 'move'
      e.dataTransfer.setData('text/plain', model)
    }
  }

  function onDragEnd() {
    dragging = null
    dropFolder = null
    dropValid = false
  }

  function onDragOver(e: DragEvent, folder: string | null) {
    if (!canDrop(folder)) return
    e.preventDefault()
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
    dropFolder = folder
    dropValid = true
  }

  function onDragLeave(folder: string | null) {
    if (dropFolder === folder) {
      dropFolder = null
      dropValid = false
    }
  }

  /**
   * A drop moves the model into the folder it was dropped on, at the slot
   * it was dropped at. The order inside the folder follows the flat list,
   * which is the order the router uses, so the card and the router never
   * disagree about which model comes first.
   */
  function onDrop(e: DragEvent, folder: string | null, slot: number) {
    e.preventDefault()
    // The event bubbles, and a folder's own drop handler would place the
    // model at the end of the folder instead of at the tile it landed on.
    e.stopPropagation()
    const model = dragging
    dropFolder = null
    dropValid = false
    dragging = null
    if (model === null) return
    if (!canDrop(folder)) return

    const without = models.filter((m) => m !== model)
    const target = flatIndexForGroupSlot(without, layout, folder, slot)
    const next = [...without]
    next.splice(target, 0, model)
    commit(assignModel(layout, model, folder, next))
  }

  /** The badge of one model: the live-test status, if there is one. */
  function modelBadge(model: string): 'alive' | 'dead' | 'testing' | undefined {
    return badge?.(model)
  }
</script>

<div class="mt-1 flex flex-col gap-2">
  {#if newFolderOpen}
    <div class="flex items-center gap-1.5">
      <input
        autofocus
        bind:value={newFolderName}
        onkeydown={(e) => {
          if (e.key === 'Enter') addFolder()
          if (e.key === 'Escape') newFolderOpen = false
        }}
        placeholder="Folder name"
        class="min-w-0 flex-1 rounded-md border border-brand-500/40 bg-white px-2 py-1 font-mono text-xs text-text-main outline-none dark:bg-black/20"
      />
      <button
        type="button"
        onclick={addFolder}
        class="rounded-md px-2 py-1 text-xs font-medium text-brand-500 hover:bg-brand-500/10 cursor-pointer"
      >
        Add
      </button>
      <button
        type="button"
        onclick={() => (newFolderOpen = false)}
        class="rounded-md px-1 text-xs text-text-muted hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer"
      >
        Cancel
      </button>
    </div>
  {:else}
    <button
      type="button"
      onclick={() => (newFolderOpen = true)}
      class="inline-flex w-fit items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-text-muted hover:bg-black/5 hover:text-text-main dark:hover:bg-white/5 cursor-pointer"
      title="Add a folder and sort the models into it"
    >
      <Plus class="w-3 h-3" />
      Folder
    </button>
  {/if}

  {#if models.length === 0}
    <span class="text-xs text-text-muted italic">No models</span>
  {:else}
    <!-- The unsorted models come first: a model nobody sorted is the
         common case, and burying it under a folder would hide it. -->
    <section
      class="rounded-lg border p-1.5 transition-colors {dropFolder === null && dropValid
        ? 'border-brand-500 bg-brand-500/5'
        : 'border-border-subtle'}"
      ondragover={(e) => onDragOver(e, null)}
      ondragleave={() => onDragLeave(null)}
      ondrop={(e) => onDrop(e, null, 0)}
    >
      <div class="mb-1 flex items-center justify-between gap-2 px-0.5">
        <span class="text-[9px] font-medium uppercase tracking-wide text-text-muted">Unsorted</span>
        <span class="text-[9px] text-text-muted">{grouped.ungrouped.length}</span>
      </div>
      <div class="grid grid-cols-2 gap-1 sm:grid-cols-3">
        {#each grouped.ungrouped as model, idx (model)}
          {@const caps = getModelCaps(model)}
          <div
            class="group/tile flex min-w-0 items-center gap-1 rounded-md border border-transparent bg-black/[0.02] px-1.5 py-1 transition-colors hover:bg-black/[0.04] dark:bg-white/[0.02] dark:hover:bg-white/[0.04] {dragging === model ? 'opacity-40' : ''}"
            draggable="true"
            ondragstart={(e) => onDragStart(e, model)}
            ondragend={onDragEnd}
            ondragover={(e) => onDragOver(e, null)}
            ondrop={(e) => onDrop(e, null, idx)}
          >
            <GripVertical class="w-3 h-3 shrink-0 cursor-grab text-text-muted active:cursor-grabbing" />
            <span class="min-w-0 flex-1 truncate font-mono text-[11px] text-text-main" title={model}>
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
    </section>

    {#each grouped.groups as folder (folder.name)}
      <section
        class="rounded-lg border p-1.5 transition-colors {dropFolder === folder.name && dropValid
          ? 'border-brand-500 bg-brand-500/5'
          : 'border-border-subtle'}"
        ondragover={(e) => onDragOver(e, folder.name)}
        ondragleave={() => onDragLeave(folder.name)}
        ondrop={(e) => onDrop(e, folder.name, folder.models.length)}
      >
        <div class="mb-1 flex items-center justify-between gap-2 px-0.5">
          <span class="min-w-0 truncate text-[9px] font-medium uppercase tracking-wide text-text-muted">
            {folder.name}
          </span>
          <span class="flex shrink-0 items-center gap-1">
            <span class="text-[9px] text-text-muted">{folder.models.length}</span>
            <button
              type="button"
              onclick={() => removeFolder(folder.name)}
              class="rounded p-0.5 text-text-muted hover:text-danger-text cursor-pointer"
              title="Remove folder"
            >
              <X class="w-2.5 h-2.5" />
            </button>
          </span>
        </div>
        <div class="grid grid-cols-2 gap-1 sm:grid-cols-3">
          {#each folder.models as model, idx (model)}
            {@const caps = getModelCaps(model)}
            <div
              class="group/tile flex min-w-0 items-center gap-1 rounded-md border border-transparent bg-black/[0.02] px-1.5 py-1 transition-colors hover:bg-black/[0.04] dark:bg-white/[0.02] dark:hover:bg-white/[0.04] {dragging === model ? 'opacity-40' : ''}"
              draggable="true"
              ondragstart={(e) => onDragStart(e, model)}
              ondragend={onDragEnd}
              ondragover={(e) => onDragOver(e, folder.name)}
              ondrop={(e) => onDrop(e, folder.name, idx)}
            >
              <GripVertical class="w-3 h-3 shrink-0 cursor-grab text-text-muted active:cursor-grabbing" />
              <span class="min-w-0 flex-1 truncate font-mono text-[11px] text-text-main" title={model}>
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
      </section>
    {/each}
  {/if}
</div>
