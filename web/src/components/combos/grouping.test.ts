import { describe, expect, it } from 'bun:test'
import {
  addGroup,
  assignModel,
  flatIndexForGroupSlot,
  groupModels,
  moveModel,
  parseGrouping,
  removeGroup,
  renameGroup,
  serializeGrouping,
  type GroupingState
} from './grouping'

const MODELS = ['a/one', 'b/two', 'a/three', 'c/four']

describe('parseGrouping', () => {
  it('reads a well-formed grouping', () => {
    const state = parseGrouping('{"groups":[{"name":"Fast"}],"assignment":{"a/one":"Fast"}}')
    expect(state.groups).toEqual([{ name: 'Fast' }])
    expect(state.assignment).toEqual({ 'a/one': 'Fast' })
  })

  // The stored value is JSON in a database column, so a hand-edited or
  // truncated value has to degrade to empty rather than crash the editor.
  it('returns empty for unparsable input', () => {
    expect(parseGrouping('{not json')).toEqual({ groups: [], assignment: {} })
    expect(parseGrouping(undefined)).toEqual({ groups: [], assignment: {} })
    expect(parseGrouping('null')).toEqual({ groups: [], assignment: {} })
  })

  it('drops a duplicate group name', () => {
    const state = parseGrouping('{"groups":[{"name":"X"},{"name":"X"}],"assignment":{}}')
    expect(state.groups).toEqual([{ name: 'X' }])
  })

  // An assignment naming a group that does not exist would hide the model:
  // the folder it claims to be in is never rendered.
  it('drops an assignment whose group is missing', () => {
    const state = parseGrouping('{"groups":[],"assignment":{"a/one":"Ghost"}}')
    expect(state.assignment).toEqual({})
  })
})

describe('serializeGrouping', () => {
  it('drops the assignment of a model that is no longer in the list', () => {
    const state: GroupingState = {
      groups: [{ name: 'Fast' }],
      assignment: { 'a/one': 'Fast', 'a/gone': 'Fast' },
    }
    const parsed = parseGrouping(serializeGrouping(state, ['a/one']))
    expect(parsed.assignment).toEqual({ 'a/one': 'Fast' })
  })
})

describe('groupModels', () => {
  it('splits the models into their groups and the ungrouped remainder', () => {
    const state: GroupingState = {
      groups: [{ name: 'Fast' }, { name: 'Slow' }],
      assignment: { 'a/one': 'Fast', 'c/four': 'Slow' },
    }
    const result = groupModels(MODELS, state)
    expect(result.groups).toEqual([
      { name: 'Fast', models: ['a/one'] },
      { name: 'Slow', models: ['c/four'] },
    ])
    expect(result.ungrouped).toEqual(['b/two', 'a/three'])
  })

  // An empty folder is kept. Dropping it would make a folder the operator
  // just created invisible, and an invisible folder cannot be filled or
  // removed - the button would look as if it did nothing.
  it('keeps a group that holds no model', () => {
    const state: GroupingState = { groups: [{ name: 'Empty' }], assignment: {} }
    expect(groupModels(MODELS, state).groups).toEqual([{ name: 'Empty', models: [] }])
  })

  it('keeps the list order inside a group', () => {
    const state: GroupingState = {
      groups: [{ name: 'All' }],
      assignment: { 'a/one': 'All', 'b/two': 'All', 'a/three': 'All' },
    }
    expect(groupModels(MODELS, state).groups[0].models).toEqual(['a/one', 'b/two', 'a/three'])
  })
})

describe('addGroup', () => {
  it('adds a folder', () => {
    const state = addGroup({ groups: [], assignment: {} }, 'Fast')
    expect(state.groups).toEqual([{ name: 'Fast' }])
  })

  it('refuses a duplicate name', () => {
    const state = addGroup({ groups: [{ name: 'Fast' }], assignment: {} }, 'Fast')
    expect(state.groups).toEqual([{ name: 'Fast' }])
  })

  it('refuses an empty name', () => {
    const state = addGroup({ groups: [], assignment: {} }, '   ')
    expect(state.groups).toEqual([])
  })
})

describe('removeGroup', () => {
  // Removing a folder must not remove the models in it - they fall back to
  // being ungrouped, which is still in the routing order.
  it('ungroups the models instead of dropping them', () => {
    const state: GroupingState = {
      groups: [{ name: 'Fast' }, { name: 'Slow' }],
      assignment: { 'a/one': 'Fast', 'c/four': 'Slow' },
    }
    const next = removeGroup(state, 'Fast')
    expect(next.groups).toEqual([{ name: 'Slow' }])
    expect(next.assignment).toEqual({ 'c/four': 'Slow' })
  })
})

describe('renameGroup', () => {
  it('moves every model that was in the folder', () => {
    const state: GroupingState = {
      groups: [{ name: 'Fast' }],
      assignment: { 'a/one': 'Fast', 'b/two': 'Fast' },
    }
    const next = renameGroup(state, 'Fast', 'Quick')
    expect(next.groups).toEqual([{ name: 'Quick' }])
    expect(next.assignment).toEqual({ 'a/one': 'Quick', 'b/two': 'Quick' })
  })

  it('refuses a name that is already taken', () => {
    const state: GroupingState = {
      groups: [{ name: 'Fast' }, { name: 'Slow' }],
      assignment: {},
    }
    expect(renameGroup(state, 'Fast', 'Slow').groups).toEqual([
      { name: 'Fast' },
      { name: 'Slow' },
    ])
  })
})

describe('assignModel', () => {
  it('moves a model into a folder', () => {
    const state: GroupingState = { groups: [{ name: 'Fast' }], assignment: {} }
    const next = assignModel(state, 'a/one', 'Fast', MODELS)
    expect(next.assignment).toEqual({ 'a/one': 'Fast' })
  })

  it('takes a model out of a folder', () => {
    const state: GroupingState = {
      groups: [{ name: 'Fast' }],
      assignment: { 'a/one': 'Fast' },
    }
    const next = assignModel(state, 'a/one', null, MODELS)
    expect(next.assignment).toEqual({})
  })

  it('refuses an unknown folder', () => {
    const state: GroupingState = { groups: [{ name: 'Fast' }], assignment: {} }
    expect(assignModel(state, 'a/one', 'Ghost', MODELS).assignment).toEqual({})
  })

  it('refuses a model that is not in the list', () => {
    const state: GroupingState = { groups: [{ name: 'Fast' }], assignment: {} }
    expect(assignModel(state, 'a/gone', 'Fast', MODELS).assignment).toEqual({})
  })
})

describe('moveModel', () => {
  it('moves a model to a new position', () => {
    expect(moveModel(MODELS, 0, 2)).toEqual(['b/two', 'a/three', 'a/one', 'c/four'])
  })

  it('leaves the input alone', () => {
    const input = [...MODELS]
    moveModel(input, 0, 3)
    expect(input).toEqual(MODELS)
  })

  it('clamps an out-of-range target', () => {
    expect(moveModel(MODELS, 0, 99)).toEqual(['b/two', 'a/three', 'c/four', 'a/one'])
  })

  it('does nothing for an out-of-range source', () => {
    expect(moveModel(MODELS, 9, 0)).toEqual(MODELS)
  })
})

describe('flatIndexForGroupSlot', () => {
  // The grid shows groups, but the routing order is flat, so a drop target
  // has to be translated into a flat index.
  const state: GroupingState = {
    groups: [{ name: 'Fast' }, { name: 'Slow' }],
    assignment: { 'a/one': 'Fast', 'c/four': 'Slow' },
  }

  it('maps a slot in the first group past the ungrouped models', () => {
    // Ungrouped: b/two, a/three. Fast: a/one. Slow: c/four.
    expect(flatIndexForGroupSlot(MODELS, state, 'Fast', 0)).toBe(2)
  })

  it('maps a slot in the second group past the first group', () => {
    expect(flatIndexForGroupSlot(MODELS, state, 'Slow', 0)).toBe(3)
  })

  it('maps a slot among the ungrouped models', () => {
    expect(flatIndexForGroupSlot(MODELS, state, null, 1)).toBe(1)
  })
})

describe('round trip', () => {
  // The layout is stored as a JSON string in a database column, so the
  // serialize/parse pair has to be lossless for a layout the editor produced.
  it('survives a serialize/parse round trip', () => {
    const state: GroupingState = {
      groups: [{ name: 'Fast' }, { name: 'Slow' }],
      assignment: { 'a/one': 'Fast', 'c/four': 'Slow' },
    }
    const parsed = parseGrouping(serializeGrouping(state, MODELS))
    expect(parsed).toEqual(state)
  })

  // An empty layout must not become a layout with an empty group in it.
  it('round-trips an empty layout to an empty layout', () => {
    const state: GroupingState = { groups: [], assignment: {} }
    const parsed = parseGrouping(serializeGrouping(state, MODELS))
    expect(parsed).toEqual(state)
  })
})

describe('flatIndexForGroupSlot with the dragged model removed', () => {
  // The drop handler removes the dragged model from the list before asking
  // where it should land. The layout it asks with still names the model,
  // so the grouping it computes is the grouping of a list that is one
  // shorter - and the index it answers has to account for that.
  const state: GroupingState = {
    groups: [{ name: 'Fast' }, { name: 'Slow' }],
    assignment: { 'a/one': 'Fast', 'c/four': 'Slow' },
  }

  it('places a model dropped on the first group after the ungrouped ones', () => {
    // The list without 'c/four': a/one (Fast), b/two, a/three.
    const without = ['a/one', 'b/two', 'a/three']
    // Slot 0 of "Fast": the group holds a/one, so the slot is before it.
    const idx = flatIndexForGroupSlot(without, state, 'Fast', 0)
    expect(idx).toBe(2)
  })
})
