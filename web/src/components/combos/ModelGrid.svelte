<!--
  ModelGrid — the combo editor's model list as a grid of tiles.

  A long combo is a long column of rows: with forty models the operator
  scrolls past the same shape forty times and cannot see which provider owns
  which members. The grid shows the members as tiles instead.

  The list is flat. The routing order stays the flat model list, and the
  grid is a view of that list: a tile's position in the wrap is its position
  in the list. A drag therefore only moves the model - there is no folder to
  drop it into, because a folder was only ever a second way of reading the
  same order.
-->
<script lang="ts">
  import ModelTile from './ModelTile.svelte'

  interface Props {
    /** The flat list. Its order is the routing order. */
    models: string[]
    onModelsChange: (models: string[]) => void
    /** The live-test status of a model, if it has been tested. */
    badge?: (model: string) => 'alive' | 'dead' | 'testing' | undefined
  }

  let { models, onModelsChange, badge }: Props = $props()

  /** The model being dragged, or null. */
  let dragging = $state<string | null>(null)
  /** The model being renamed. */
  let editing = $state<string | null>(null)
  let editDraft = $state('')

  function removeModel(model: string) {
    onModelsChange(models.filter((m) => m !== model))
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
  }

  function onDragOver(e: DragEvent, model: string) {
    if (dragging === null || dragging === model) return
    e.preventDefault()
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
  }

  /**
   * A drop puts the model at the position of the tile it landed on.
   *
   * The dragged model is taken out of the list first, otherwise it would
   * count itself and land one place off.
   */
  function onDrop(e: DragEvent, model: string) {
    e.preventDefault()
    e.stopPropagation()
    const dragged = dragging
    dragging = null
    if (dragged === null || dragged === model) return

    const without = models.filter((m) => m !== dragged)
    const target = without.indexOf(model)
    if (target < 0) return
    const next = [...without]
    next.splice(target, 0, dragged)
    onModelsChange(next)
  }
</script>

<div class="flex flex-col gap-3">
  <p class="text-xs text-text-muted">
    {models.length} model{models.length === 1 ? '' : 's'} · drag to reorder
  </p>

  {#if models.length === 0}
    <div class="text-center py-6 border border-dashed border-black/10 dark:border-white/10 rounded-lg bg-black/[0.01] dark:bg-white/[0.01]">
      <p class="text-xs text-text-muted">No models added yet</p>
    </div>
  {:else}
    <div class="flex max-h-[55vh] flex-wrap content-start gap-1.5 overflow-y-auto sm:max-h-[380px]">
      {#each models as model (model)}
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
          onDragOver={(e) => onDragOver(e, model)}
          onDrop={(e) => onDrop(e, model)}
          badge={badge?.(model)}
        />
      {/each}
    </div>
  {/if}
</div>
