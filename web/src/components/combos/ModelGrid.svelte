<!--
  ModelGrid — the combo editor's model list as a grid of folders.

  A long combo is a long column of rows: with forty models the operator
  scrolls past the same shape forty times and cannot see which provider owns
  which members. The grid shows the members as tiles and lets the operator
  sort them into folders, the way a file manager sorts files into folders.

  The folders are visual only. The routing order stays the flat list, and the
  grid is a view of that list: the position of a model inside its folder is
  its position in the flat list. That is why a drag both moves the model and
  reassigns its folder - the two cannot disagree, or the grid would show an
  order the router does not use.

  The drag state is the model id, not an index: a drop target is a folder plus
  a slot, and the index of a tile shifts as soon as the drag starts.
-->
<script lang="ts">
  import { Plus, X } from 'lucide-svelte'
  import ModelTile from './ModelTile.svelte'
  import {
    assignModel,
    flatIndexForGroupSlot,
    groupModels,
    type GroupingState
  } from './grouping'

  interface Props {
    /** The flat list. Its order is the routing order. */
    models: string[]
    grouping: GroupingState
    onModelsChange: (models: string[]) => void
    onGroupingChange: (grouping: GroupingState) => void
    /** The live-test status of a model, if it has been tested. */
    badge?: (model: string) => 'alive' | 'dead' | 'testing' | undefined
  }

  let { models, grouping, onModelsChange, onGroupingChange, badge }: Props = $props()

  /** The model being dragged, or null. */
  let dragging = $state<string | null>(null)
  /** The folder the pointer is over, or null for the unsorted area. */
  let dropFolder = $state<string | null>(null)
  /** Whether the pointer is over a valid drop target. */
  let dropValid = $state(false)
  /** The model being renamed. */
  let editing = $state<string | null>(null)
  let editDraft = $state('')
  /** The folder being renamed. */
  let renamingFolder = $state<string | null>(null)
  let folderDraft = $state('')
  /** The folder about to be created. */
  let newFolderOpen = $state(false)
  let newFolderName = $state('')

  const grouped = $derived(groupModels(models, grouping))

  function startRenameFolder(name: string) {
    renamingFolder = name
    folderDraft = name
    newFolderOpen = false
  }

  function commitRenameFolder() {
    const from = renamingFolder
    const to = folderDraft.trim()
    renamingFolder = null
    if (!from || !to || to === from) return
    if (grouping.groups.some((g) => g.name === to)) return
    const assignment = { ...grouping.assignment }
    for (const [model, group] of Object.entries(assignment)) {
      if (group === from) assignment[model] = to
    }
    onGroupingChange({
      groups: grouping.groups.map((g) => (g.name === from ? { name: to } : g)),
      assignment,
    })
  }

  function addFolder() {
    const name = newFolderName.trim()
    newFolderName = ''
    if (!name) return
    if (grouping.groups.some((g) => g.name === name)) return
    onGroupingChange({ groups: [...grouping.groups, { name }], assignment: { ...grouping.assignment } })
    newFolderOpen = false
  }

  function removeFolder(name: string) {
    const assignment = { ...grouping.assignment }
    for (const [model, group] of Object.entries(assignment)) {
      if (group === name) delete assignment[model]
    }
    onGroupingChange({ groups: grouping.groups.filter((g) => g.name !== name), assignment })
  }

  function removeModel(model: string) {
    onModelsChange(models.filter((m) => m !== model))
    const assignment = { ...grouping.assignment }
    delete assignment[model]
    onGroupingChange({ groups: grouping.groups, assignment })
  }

  function startEdit(model: string) {
    editing = model
    editDraft = model
  }

  function commitEdit() {
    if (editing && editDraft.trim()) {
      onModelsChange(models.map((m) => (m === editing ? editDraft.trim() : m)))
    }
    editing = null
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

  /**
   * A folder is a drop target when the dragged model's own folder is a
   * different one. Dropping a model back where it already is changes
   * nothing, so it is not a target.
   */
  function canDrop(folder: string | null): boolean {
    if (dragging === null) return false
    const current = grouping.assignment[dragging] ?? null
    return current !== folder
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
   * A drop moves the model to the slot it was dropped at and puts it in the
   * folder it was dropped into.
   *
   * The slot is a position among the folder's models, so the flat index is
   * computed with the dragged model taken out first - otherwise the model
   * would count itself and land one place off.
   */
  function onDrop(e: DragEvent, folder: string | null, slot: number) {
    e.preventDefault()
    // A tile's drop must not also reach the folder's drop: the event
    // bubbles, and the folder handler would place the model at the end of
    // the folder instead of at the tile it was dropped on.
    e.stopPropagation()
    const model = dragging
    dropFolder = null
    dropValid = false
    dragging = null
    if (model === null) return
    if (!canDrop(folder)) return

    const without = models.filter((m) => m !== model)
    const target = flatIndexForGroupSlot(without, grouping, folder, slot)
    const next = [...without]
    next.splice(target, 0, model)
    onModelsChange(next)
    onGroupingChange(assignModel(grouping, model, folder, next))
  }
</script>

<div class="flex flex-col gap-3">
  <div class="flex flex-wrap items-center justify-between gap-2">
    <p class="text-xs text-text-muted">
      {models.length} model{models.length === 1 ? '' : 's'} · drag to reorder, drop into a folder to group
    </p>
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
          class="rounded-md p-1 text-text-muted hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer"
          title="Cancel"
        >
          <X class="w-3.5 h-3.5" />
        </button>
      </div>
    {:else}
      <button
        type="button"
        onclick={() => (newFolderOpen = true)}
        class="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-text-muted hover:bg-black/5 hover:text-text-main dark:hover:bg-white/5 cursor-pointer"
      >
        <Plus class="w-3.5 h-3.5" />
        New folder
      </button>
    {/if}
  </div>

  {#if models.length === 0}
    <div class="text-center py-6 border border-dashed border-black/10 dark:border-white/10 rounded-lg bg-black/[0.01] dark:bg-white/[0.01]">
      <p class="text-xs text-text-muted">No models added yet</p>
    </div>
  {:else}
    <div class="flex max-h-[55vh] flex-col gap-3 overflow-y-auto sm:max-h-[380px]">
      <!-- The unsorted models come first: a model nobody sorted is the
           common case, and burying it under a folder would hide it. -->
      <section
        class="rounded-lg border p-2 transition-colors {dropFolder === null && dropValid
          ? 'border-brand-500 bg-brand-500/5'
          : 'border-border-subtle'}"
        ondragover={(e) => onDragOver(e, null)}
        ondragleave={() => onDragLeave(null)}
        ondrop={(e) => onDrop(e, null, 0)}
      >
        <div class="mb-1.5 flex items-center justify-between gap-2 px-1">
          <span class="text-[10px] font-medium uppercase tracking-wide text-text-muted">Unsorted</span>
          <span class="text-[10px] text-text-muted">{grouped.ungrouped.length}</span>
        </div>
        <div class="grid grid-cols-1 gap-1.5 sm:grid-cols-2 lg:grid-cols-3">
          {#each grouped.ungrouped as model, idx (model)}
            <ModelTile
              {model}
              dragging={dragging === model}
              editing={editing === model}
              {editDraft}
              onEditDraft={(v) => (editDraft = v)}
              onStartEdit={() => startEdit(model)}
              onCommitEdit={commitEdit}
              onCancelEdit={() => (editing = null)}
              onRemove={() => removeModel(model)}
              onDragStart={(e) => onDragStart(e, model)}
              onDragEnd={onDragEnd}
              onDragOver={(e) => onDragOver(e, null)}
              onDrop={(e) => onDrop(e, null, idx)}
              badge={badge?.(model)}
            />
          {/each}
        </div>
      </section>

      {#each grouped.groups as folder (folder.name)}
        <section
          class="rounded-lg border p-2 transition-colors {dropFolder === folder.name && dropValid
            ? 'border-brand-500 bg-brand-500/5'
            : 'border-border-subtle'}"
          ondragover={(e) => onDragOver(e, folder.name)}
          ondragleave={() => onDragLeave(folder.name)}
          ondrop={(e) => onDrop(e, folder.name, folder.models.length)}
        >
          <div class="mb-1.5 flex items-center justify-between gap-2 px-1">
            {#if renamingFolder === folder.name}
              <input
                autofocus
                bind:value={folderDraft}
                onblur={() => commitRenameFolder()}
                onkeydown={(e) => {
                  if (e.key === 'Enter') commitRenameFolder()
                  if (e.key === 'Escape') renamingFolder = null
                }}
                class="min-w-0 flex-1 rounded border border-brand-500/40 bg-white px-1.5 py-0.5 text-xs font-medium text-text-main outline-none dark:bg-black/20"
              />
            {:else}
              <button
                type="button"
                onclick={() => startRenameFolder(folder.name)}
                class="min-w-0 truncate text-[10px] font-medium uppercase tracking-wide text-text-muted hover:text-text-main cursor-pointer"
                title="Rename folder"
              >
                {folder.name}
              </button>
            {/if}
            <span class="flex shrink-0 items-center gap-1">
              <span class="text-[10px] text-text-muted">{folder.models.length}</span>
              <button
                type="button"
                onclick={() => removeFolder(folder.name)}
                class="rounded p-0.5 text-text-muted hover:bg-danger/10 hover:text-danger-text cursor-pointer"
                title="Remove folder"
              >
                <X class="w-3 h-3" />
              </button>
            </span>
          </div>
          <div class="grid grid-cols-1 gap-1.5 sm:grid-cols-2 lg:grid-cols-3">
            {#each folder.models as model, idx (model)}
              <ModelTile
                {model}
                dragging={dragging === model}
                editing={editing === model}
                {editDraft}
                onEditDraft={(v) => (editDraft = v)}
                onStartEdit={() => startEdit(model)}
                onCommitEdit={commitEdit}
                onCancelEdit={() => (editing = null)}
                onRemove={() => removeModel(model)}
                onDragStart={(e) => onDragStart(e, model)}
                onDragEnd={onDragEnd}
                onDragOver={(e) => onDragOver(e, folder.name)}
                onDrop={(e) => onDrop(e, folder.name, idx)}
                badge={badge?.(model)}
              />
            {/each}
          </div>
        </section>
      {/each}
    </div>
  {/if}
</div>
