/**
 * The grouping model behind the combo editor's model grid.
 *
 * A group is a folder the operator drags models into. It is purely visual:
 * the routing order stays flat and global, exactly as the sort dropdown
 * already produces. That is why the whole thing reduces to one ordered list
 * of models plus a map from model to group name.
 *
 * Two rules keep the model lossless, which matters because the same list is
 * what gets sent to the server:
 *
 *   1. The order of `models` is the routing order. Nothing here may reorder
 *      it behind the operator's back.
 *   2. A model belongs to at most one group, and a model not in any group is
 *      still in the list - it is simply ungrouped.
 *
 * The group list itself is ordered by first appearance, so a group keeps its
 * place when a model is dragged out of it.
 */

/** One folder in the model grid. */
export interface ModelGroup {
  /** The folder's label. Two groups may not share one. */
  name: string
}

/**
 * The group assignment: which models sit in which folder.
 *
 * A model that appears in no entry is ungrouped. The map is keyed by model
 * id, so one model can only be in one folder - which is the file-manager
 * behaviour the operator asked for.
 */
export type ModelGrouping = Record<string, string>

/** The ordered folders, in the order they are shown. */
export interface GroupingState {
  groups: ModelGroup[]
  assignment: ModelGrouping
}

/** The name of the group every model starts in when the operator makes one. */
export const DEFAULT_GROUP_NAME = 'Group 1'

/**
 * Reads a grouping out of whatever was persisted.
 *
 * The persisted form is JSON, so a hand-edited or truncated value can be
 * anything. Every part is therefore validated rather than trusted: a group
 * without a usable name is dropped, and an assignment naming a group that
 * does not exist is dropped with it.
 */
export function parseGrouping(raw: string | undefined | null): GroupingState {
  const empty: GroupingState = { groups: [], assignment: {} }
  if (!raw) return empty
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return empty
  }
  if (!parsed || typeof parsed !== 'object') return empty
  const obj = parsed as Record<string, unknown>

  const groups: ModelGroup[] = []
  const seen = new Set<string>()
  const rawGroups = Array.isArray(obj.groups) ? obj.groups : []
  for (const g of rawGroups) {
    const name = typeof g === 'string' ? g : typeof (g as ModelGroup)?.name === 'string' ? (g as ModelGroup).name : ''
    const trimmed = name.trim()
    if (!trimmed || seen.has(trimmed)) continue
    seen.add(trimmed)
    groups.push({ name: trimmed })
  }

  const assignment: ModelGrouping = {}
  const rawAssignment = obj.assignment
  if (rawAssignment && typeof rawAssignment === 'object') {
    for (const [model, group] of Object.entries(rawAssignment as Record<string, unknown>)) {
      if (typeof group !== 'string') continue
      if (!seen.has(group)) continue
      assignment[model] = group
    }
  }

  return { groups, assignment }
}

/**
 * Serializes a grouping for storage.
 *
 * Only the models still in the list keep their assignment: a model that was
 * removed has no folder to be in, and leaving it behind would resurrect it
 * the next time a model with the same id is added.
 */
export function serializeGrouping(state: GroupingState, models: string[]): string {
  const present = new Set(models)
  const assignment: ModelGrouping = {}
  for (const [model, group] of Object.entries(state.assignment)) {
    if (!present.has(model)) continue
    if (!state.groups.some((g) => g.name === group)) continue
    assignment[model] = group
  }
  return JSON.stringify({ groups: state.groups, assignment })
}

/**
 * The models of each group, in the order they appear in the list, plus the
 * models that belong to no group.
 *
 * The ungrouped models come first, under a folder of their own, because a
 * model the operator never sorted is the common case and burying it under a
 * group would hide it.
 */
export interface GroupedModels {
  /** The groups that actually hold at least one model, in folder order. */
  groups: { name: string; models: string[] }[]
  /** The models in no folder, in list order. */
  ungrouped: string[]
}

export function groupModels(models: string[], state: GroupingState): GroupedModels {
  const ungrouped: string[] = []
  const buckets = new Map<string, string[]>()
  for (const g of state.groups) buckets.set(g.name, [])

  for (const model of models) {
    const group = state.assignment[model]
    if (group && buckets.has(group)) {
      buckets.get(group)!.push(model)
    } else {
      ungrouped.push(model)
    }
  }

  const groups: { name: string; models: string[] }[] = []
  for (const g of state.groups) {
    // An empty folder is kept. Dropping it would make a folder the
    // operator just created invisible, and an invisible folder cannot be
    // filled or removed - it would look as if the button did nothing.
    groups.push({ name: g.name, models: buckets.get(g.name) ?? [] })
  }
  return { groups, ungrouped }
}

/** Adds a folder and returns the new state. A duplicate name is refused. */
export function addGroup(state: GroupingState, name: string): GroupingState {
  const trimmed = name.trim()
  if (!trimmed) return state
  if (state.groups.some((g) => g.name === trimmed)) return state
  return { groups: [...state.groups, { name: trimmed }], assignment: { ...state.assignment } }
}

/** Removes a folder. The models inside it become ungrouped, never dropped. */
export function removeGroup(state: GroupingState, name: string): GroupingState {
  const assignment: ModelGrouping = {}
  for (const [model, group] of Object.entries(state.assignment)) {
    if (group !== name) assignment[model] = group
  }
  return {
    groups: state.groups.filter((g) => g.name !== name),
    assignment,
  }
}

/** Renames a folder, moving every model that was in it. */
export function renameGroup(state: GroupingState, from: string, to: string): GroupingState {
  const trimmed = to.trim()
  if (!trimmed || from === trimmed) return state
  if (state.groups.some((g) => g.name === trimmed)) return state
  const assignment: ModelGrouping = {}
  for (const [model, group] of Object.entries(state.assignment)) {
    assignment[model] = group === from ? trimmed : group
  }
  return {
    groups: state.groups.map((g) => (g.name === from ? { name: trimmed } : g)),
    assignment,
  }
}

/**
 * Moves a model into a folder, or out of every folder when `group` is null.
 *
 * Moving a model that is not in the list is a no-op: the caller passes the
 * live list, and a model that was removed in the meantime has nowhere to go.
 */
export function assignModel(
  state: GroupingState,
  model: string,
  group: string | null,
  models: string[]
): GroupingState {
  if (!models.includes(model)) return state
  if (group !== null && !state.groups.some((g) => g.name === group)) return state
  const assignment = { ...state.assignment }
  if (group === null) {
    delete assignment[model]
  } else {
    assignment[model] = group
  }
  return { groups: state.groups, assignment }
}

/**
 * Moves a model to a new position in the flat list.
 *
 * The routing order is the list order, so this is the one operation that
 * changes it. The index is interpreted against the list the caller sees -
 * the flat one - not against any grouping.
 */
export function moveModel(models: string[], from: number, to: number): string[] {
  const arr = [...models]
  if (from < 0 || from >= arr.length) return arr
  const target = Math.max(0, Math.min(to, arr.length - 1))
  if (target === from) return arr
  const [moved] = arr.splice(from, 1)
  arr.splice(target, 0, moved)
  return arr
}

/**
 * Moves a model from one flat position to another, expressed in terms of the
 * position it would take in the flat list.
 *
 * The grid shows groups, so a drop target is a group and a slot within it.
 * This turns that into the flat index the routing order uses.
 */
export function flatIndexForGroupSlot(
  models: string[],
  state: GroupingState,
  group: string | null,
  slot: number
): number {
  const grouped = groupModels(models, state)
  if (group === null) {
    // Ungrouped models sit first in the flat order, so a slot among them is
    // that slot's index directly.
    return Math.max(0, Math.min(slot, grouped.ungrouped.length))
  }
  const bucket = grouped.groups.find((g) => g.name === group)
  if (!bucket) return models.length
  const before = grouped.ungrouped.length
  const inGroup = grouped.groups
    .slice(0, grouped.groups.findIndex((g) => g.name === group))
    .reduce((n, g) => n + g.models.length, 0)
  return Math.max(0, Math.min(before + inGroup + slot, models.length))
}
