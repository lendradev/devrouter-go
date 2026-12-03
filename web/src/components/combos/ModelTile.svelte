<!--
  ModelTile — one model in the combo editor's grid.

  The tile is a drag handle, a name, the capability badges, and the remove
  button. It is used by both the unsorted area and the folders, so the two
  cannot drift apart.
-->
<script lang="ts">
  import { GripVertical, X } from 'lucide-svelte'
  import { getModelCaps } from '../../lib/models'

  interface Props {
    model: string
    /** Dimmed while this tile is the one being dragged. */
    dragging?: boolean
    /** The model being renamed, so the tile can show an input instead. */
    editing?: boolean
    editDraft?: string
    onEditDraft?: (value: string) => void
    onStartEdit?: () => void
    onCommitEdit?: () => void
    onCancelEdit?: () => void
    onRemove?: () => void
    onDragStart?: (e: DragEvent) => void
    onDragEnd?: () => void
    onDragOver?: (e: DragEvent) => void
    onDrop?: (e: DragEvent) => void
    /**
     * A short status shown on the tile: "alive", "dead" or "testing".
     *
     * The live-test result is a status, not arbitrary content, so it is a
     * named value rather than a snippet: the tile decides what it looks like.
     */
    badge?: 'alive' | 'dead' | 'testing'
  }

  let {
    model,
    dragging = false,
    editing = false,
    editDraft = '',
    onEditDraft,
    onStartEdit,
    onCommitEdit,
    onCancelEdit,
    onRemove,
    onDragStart,
    onDragEnd,
    onDragOver,
    onDrop,
    badge,
  }: Props = $props()

  const caps = $derived(getModelCaps(model))
</script>

<div
  class="group/tile flex w-fit max-w-full items-center gap-1.5 rounded-md border border-transparent bg-black/[0.02] px-2 py-1 transition-colors hover:bg-black/[0.04] dark:bg-white/[0.02] dark:hover:bg-white/[0.04] {dragging ? 'opacity-40' : ''}"
  draggable="true"
  ondragstart={onDragStart}
  ondragend={onDragEnd}
  ondragover={onDragOver}
  ondrop={onDrop}
>
  <GripVertical class="w-3.5 h-3.5 shrink-0 cursor-grab text-text-muted active:cursor-grabbing" />
  {#if editing}
    <input
      autofocus
      value={editDraft}
      oninput={(e) => onEditDraft?.(e.currentTarget.value)}
      onblur={() => onCommitEdit?.()}
      onkeydown={(e) => {
        if (e.key === 'Enter') onCommitEdit?.()
        if (e.key === 'Escape') onCancelEdit?.()
      }}
      class="min-w-0 flex-1 rounded border border-brand-500/40 bg-white px-1.5 py-0.5 font-mono text-xs text-text-main outline-none dark:bg-black/20"
    />
  {:else}
    <button
      type="button"
      onclick={() => onStartEdit?.()}
      class="min-w-0 flex-1 cursor-text rounded px-1 py-0.5 text-left font-mono text-xs text-text-main hover:bg-black/5 dark:hover:bg-white/5 [overflow-wrap:anywhere]"
      title="Click to rename"
    >
      {model}
    </button>
  {/if}
  {#if caps.vision}
    <span class="inline-flex shrink-0" title="Vision — Supports image input">
      <span class="material-symbols-outlined text-[13px] text-info-text">visibility</span>
    </span>
  {/if}
  {#if caps.reasoning}
    <span class="inline-flex shrink-0" title="Reasoning — Supports reasoning / thinking">
      <span class="material-symbols-outlined text-[13px] text-warning-text">psychology</span>
    </span>
  {/if}
  {#if badge === 'testing'}
    <span class="inline-flex shrink-0" title="Testing...">
      <span class="material-symbols-outlined animate-spin text-[12px] text-brand-500">progress_activity</span>
    </span>
  {:else if badge === 'alive'}
    <span class="inline-flex shrink-0 text-success-text" title="Alive">
      <span class="material-symbols-outlined text-[13px]">check_circle</span>
    </span>
  {:else if badge === 'dead'}
    <span class="inline-flex shrink-0 text-rose-600 dark:text-rose-400" title="Dead">
      <span class="material-symbols-outlined text-[13px]">cancel</span>
    </span>
  {/if}
  <button
    type="button"
    onclick={() => onRemove?.()}
    class="shrink-0 rounded p-0.5 text-text-muted opacity-0 transition-all hover:bg-danger/10 hover:text-danger-text group-hover/tile:opacity-100 cursor-pointer"
    title="Remove"
  >
    <X class="w-3.5 h-3.5" />
  </button>
</div>
