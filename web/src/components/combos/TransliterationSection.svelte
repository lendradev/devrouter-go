<!--
  TransliterationSection — the operator's transliteration adapter.

  An answer that arrives in a script English and Indonesian cannot be written
  in is rendered in Latin script on its way out. The words are preserved: this
  is transliteration, not translation, so a Russian answer comes back as
  Russian written in Latin letters.

  The section is off until the operator names the models that do the work and
  the models whose answers may be touched. Both lists are separate on purpose:
  the pool is who renders, the targets are what gets rendered.

  The glossary is the zero-token part. A phrase the operator has listed is
  replaced directly, so a response the glossary covers costs no model call at
  all — that is the cheapest way to keep a recurring phrase from being paid
  for on every response.
-->
<script lang="ts">
  import { X } from 'lucide-svelte'
  import Button from '../../lib/ui/Button.svelte'
  import Card from '../../lib/ui/Card.svelte'
  import Toggle from '../../lib/ui/Toggle.svelte'
  import ModelGrid from './ModelGrid.svelte'
  import { TRANSLITERATION_CONVENTIONS, type TransliterationState } from './types'

  interface Props {
    transliteration: TransliterationState
    onSave: (next: TransliterationState) => void
    onOpenModelPicker: (target: 'translit' | 'translitTarget') => void
  }
  let { transliteration, onSave, onOpenModelPicker }: Props = $props()

  /** The glossary row being edited: the source phrase. */
  let editingPhrase = $state<string | null>(null)
  /** The rendering being typed for the edited phrase. */
  let phraseDraft = $state('')

  function patch(next: Partial<TransliterationState>) {
    onSave({ ...transliteration, ...next })
  }

  function startEditPhrase(phrase: string) {
    editingPhrase = phrase
    phraseDraft = transliteration.glossary[phrase] ?? ''
  }

  function commitPhrase() {
    if (editingPhrase === null) return
    const glossary = { ...transliteration.glossary }
    const value = phraseDraft.trim()
    if (value) {
      glossary[editingPhrase] = value
    } else {
      delete glossary[editingPhrase]
    }
    patch({ glossary })
    editingPhrase = null
    phraseDraft = ''
  }

  function removePhrase(phrase: string) {
    const glossary = { ...transliteration.glossary }
    delete glossary[phrase]
    patch({ glossary })
  }

  const phraseEntries = $derived(
    Object.entries(transliteration.glossary).sort((a, b) => a[0].localeCompare(b[0])),
  )
  const hasTargets = $derived(
    transliteration.targetModels.length > 0 || transliteration.targetCombos.length > 0,
  )
  const ready = $derived(transliteration.enabled && transliteration.models.length > 0 && hasTargets)
</script>
<div class="flex flex-col gap-3">
  <div class="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
    <div class="min-w-0">
      <p class="text-sm font-medium text-text-main">Transliteration Adapter</p>
      <p class="mt-0.5 text-xs text-text-muted">
        Renders answers written in a non-Latin script in Latin script. The wording is
        preserved — only the letters change.
      </p>
    </div>
    <Toggle checked={transliteration.enabled} onChange={(v) => patch({ enabled: v })} />
  </div>

  <div class="flex flex-col gap-4" class:opacity-50={!transliteration.enabled}>
    <!-- Who renders -->
    <Card padding="sm" class={!transliteration.enabled ? 'opacity-50' : ''}>
      <div class="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div class="flex min-w-0 flex-1 items-start gap-3">
          <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-brand-500/10">
            <span class="material-symbols-outlined text-brand-500 text-[18px]">translate</span>
          </div>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5">
              <code class="font-mono text-sm font-medium text-text-main">Transliterator pool</code>
              <span class="text-[10px] text-text-muted">— the models that do the rendering</span>
            </div>
            <p class="mt-0.5 text-xs text-text-muted">
              A rendering is cached per sentence, so a repeated sentence is never paid for
              twice. With no model in the pool the feature stays off.
            </p>
          </div>
        </div>
        <div class="flex w-full shrink-0 flex-col gap-2 sm:w-auto sm:flex-row sm:items-center sm:gap-3">
          <label class="flex cursor-pointer select-none items-center gap-1.5 text-xs text-text-muted">
            <Toggle
              checked={transliteration.roundRobin}
              disabled={!transliteration.enabled}
              onChange={(v) => patch({ roundRobin: v })}
            />
            <span>Round</span>
          </label>
          <Button
            icon="add"
            variant="ghost"
            size="sm"
            onclick={() => onOpenModelPicker('translit')}
            disabled={!transliteration.enabled}
            title="Add transliteration model"
          >
            Add Model
          </Button>
        </div>
      </div>
      <div class="mt-3">
        <ModelGrid
          models={transliteration.models}
          onModelsChange={(m) => patch({ models: m })}
        />
      </div>
    </Card>

    <!-- What gets rendered -->
    <Card padding="sm" class={!transliteration.enabled ? 'opacity-50' : ''}>
      <div class="flex min-w-0 flex-col gap-2">
        <div class="flex min-w-0 flex-1 items-start gap-3">
          <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-brand-500/10">
            <span class="material-symbols-outlined text-brand-500 text-[18px]">target</span>
          </div>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5">
              <code class="font-mono text-sm font-medium text-text-main">Applies to</code>
              <span class="text-[10px] text-text-muted">— whose answers may be rendered</span>
            </div>
            <p class="mt-0.5 text-xs text-text-muted">
              A model or combo that is not listed is served byte for byte.
            </p>
          </div>
          <Button
            size="sm"
            onclick={() => onOpenModelPicker('translitTarget')}
            disabled={!transliteration.enabled}
            title="Add a model or combo whose answers may be rendered"
          >
            Add Target
          </Button>
        </div>
        {#if hasTargets}
          <div class="flex flex-wrap gap-1.5 pl-11">
            {#each transliteration.targetModels as target (target)}
              <span
                class="inline-flex items-center gap-1 rounded-md bg-brand-500/10 px-2 py-0.5 font-mono text-[11px] text-brand-500"
              >
                {target}
                <button
                  type="button"
                  onclick={() => patch({ targetModels: transliteration.targetModels.filter((m) => m !== target) })}
                  class="rounded p-0.5 text-brand-500/70 hover:bg-brand-500/10 hover:text-brand-500 cursor-pointer"
                  title="Remove"
                >
                  <X class="w-3 h-3" />
                </button>
              </span>
            {/each}
            {#each transliteration.targetCombos as target (target)}
              <span
                class="inline-flex items-center gap-1 rounded-md bg-success/10 px-2 py-0.5 font-mono text-[11px] text-success-text"
              >
                {target}
                <span class="text-[9px] uppercase tracking-wide opacity-70">combo</span>
                <button
                  type="button"
                  onclick={() => patch({ targetCombos: transliteration.targetCombos.filter((m) => m !== target) })}
                  class="rounded p-0.5 text-success-text/70 hover:bg-success/10 hover:text-success-text cursor-pointer"
                  title="Remove"
                >
                  <X class="w-3 h-3" />
                </button>
              </span>
            {/each}
          </div>
        {:else}
          <p class="pl-11 text-xs text-text-muted">
            No target selected yet — the adapter stays dormant.
          </p>
        {/if}
      </div>
    </Card>

    <!-- Convention and instruction -->
    <Card padding="sm" class={!transliteration.enabled ? 'opacity-50' : ''}>
      <div class="flex flex-col gap-4">
        <div class="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div class="flex min-w-0 flex-1 items-start gap-3">
            <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-brand-500/10">
              <span class="material-symbols-outlined text-brand-500 text-[18px]">abc</span>
            </div>
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-1.5">
                <code class="font-mono text-sm font-medium text-text-main">Convention</code>
                <span class="text-[10px] text-text-muted">— how the source words are written in Latin</span>
              </div>
            </div>
          </div>
          <select
            class="w-full rounded-md border border-line bg-surface px-2 py-1.5 text-xs text-text-main sm:w-auto"
            value={transliteration.convention}
            disabled={!transliteration.enabled}
            onchange={(e) => patch({ convention: e.currentTarget.value })}
          >
            {#each TRANSLITERATION_CONVENTIONS as conv (conv.value)}
              <option value={conv.value} title={conv.hint}>{conv.label}</option>
            {/each}
          </select>
        </div>
        <div class="flex min-w-0 flex-col gap-2">
          <label class="text-xs font-medium text-text-main" for="translit-instruction">
            Instruction
          </label>
          <textarea
            id="translit-instruction"
            rows="4"
            class="w-full rounded-md border border-line bg-surface px-2 py-1.5 font-mono text-xs text-text-main"
            placeholder="Romanize Chinese with pinyin and no tones. Keep the original in parentheses after the romanization. Do not translate the meaning."
            disabled={!transliteration.enabled}
            value={transliteration.instruction}
            oninput={(e) => patch({ instruction: e.currentTarget.value })}
          ></textarea>
          <p class="text-[11px] text-text-muted">
            Your instruction wins over the built-in one. Editing it invalidates the cached
            renderings, because they were produced under different rules.
          </p>
        </div>
      </div>
    </Card>

    <!-- Glossary -->
    <Card padding="sm" class={!transliteration.enabled ? 'opacity-50' : ''}>
      <div class="flex min-w-0 flex-col gap-3">
        <div class="flex min-w-0 flex-1 items-start gap-3">
          <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-brand-500/10">
            <span class="material-symbols-outlined text-brand-500 text-[18px]">book</span>
          </div>
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1.5">
              <code class="font-mono text-sm font-medium text-text-main">Glossary</code>
              <span class="text-[10px] text-text-muted">— source phrase to preferred rendering</span>
            </div>
            <p class="mt-0.5 text-xs text-text-muted">
              Replaced directly, with no model call and no tokens. The longest matching
              phrase wins.
            </p>
          </div>
        </div>
        {#if phraseEntries.length > 0}
          <div class="flex flex-col gap-1.5">
            {#each phraseEntries as [phrase, rendering] (phrase)}
              <div class="flex items-center gap-2 rounded-md bg-surface px-2 py-1.5">
                <code class="min-w-0 flex-1 truncate font-mono text-xs text-text-main">
                  {phrase}
                </code>
                <span class="text-text-muted">→</span>
                <code class="min-w-0 flex-1 truncate font-mono text-xs text-text-muted">
                  {rendering}
                </code>
                <button
                  class="material-symbols-outlined text-text-muted hover:text-text-main text-[16px]"
                  title="Edit"
                  onclick={() => startEditPhrase(phrase)}
                >
                  edit
                </button>
                <button
                  class="material-symbols-outlined text-text-muted hover:text-error text-[16px]"
                  title="Remove"
                  onclick={() => removePhrase(phrase)}
                >
                  delete
                </button>
              </div>
            {/each}
          </div>
        {/if}
        {#if editingPhrase !== null}
          <div class="flex flex-col gap-2 rounded-md border border-line px-2 py-2">
            <span class="font-mono text-xs text-text-main">{editingPhrase} →</span>
            <input
              class="rounded-md border border-line bg-surface px-2 py-1.5 font-mono text-xs text-text-main"
              placeholder="preferred Latin rendering"
              value={phraseDraft}
              oninput={(e) => (phraseDraft = e.currentTarget.value)}
              onkeydown={(e) => {
                if (e.key === 'Enter') commitPhrase()
                if (e.key === 'Escape') {
                  editingPhrase = null
                  phraseDraft = ''
                }
              }}
            />
            <div class="flex gap-2">
              <Button size="sm" variant="ghost" onclick={commitPhrase}>Save</Button>
              <Button
                size="sm"
                variant="ghost"
                onclick={() => {
                  editingPhrase = null
                  phraseDraft = ''
                }}
              >
                Cancel
              </Button>
            </div>
          </div>
        {:else}
          <p class="text-xs text-text-muted">
            Add a phrase from the settings API to pin its rendering.
          </p>
        {/if}
      </div>
    </Card>

    {#if transliteration.enabled && !ready}
      <p class="text-xs text-warning">
        The adapter is on but not yet complete: name a transliterator, and pick the models
        or combos whose answers it applies to.
      </p>
    {/if}
  </div>
</div>
