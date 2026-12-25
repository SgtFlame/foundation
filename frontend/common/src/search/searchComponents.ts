// The theme's part of list search (forge 89i): with these in an app's theme,
// every dropdown (<Select>, <TextField select>, mui.select) offers a search
// once it is long, and every Autocomplete finds its options by the same
// index, best first, with nothing to add where they are used.

import type { AutocompleteProps, ThemeOptions } from '@mui/material'
import { ListIndex, words } from './listIndex.ts'
import SearchMenuList from './SearchMenuList.tsx'

type Filter = NonNullable<AutocompleteProps<unknown, false, false, false>['filterOptions']>

// For a Select that sets MenuProps of its own
export const searchMenu = { slots: { list: SearchMenuList } }

const indexes = new WeakMap<object, { labels: string; index: ListIndex }>()

// searchOptions is the options that answer what is typed, best first
export const searchOptions: Filter = (options, { inputValue, getOptionLabel }) => {
  if (words(inputValue).length === 0) return options
  const labels = options.map(getOptionLabel)
  const said = labels.join('\n')
  let kept = indexes.get(options)
  if (kept?.labels !== said) {
    kept = { labels: said, index: new ListIndex(labels.map((title, i) => ({ id: String(i), title }))) }
    indexes.set(options, kept)
  }
  return kept.index.search(inputValue).map((i) => options[Number(i)])
}

// searchGrouped is searchOptions for an Autocomplete with groupBy, whose
// options must stay beside the others of their group: a group stands where
// its best option does
export function searchGrouped<T>(groupBy: (option: T) => string): (options: T[], state: { inputValue: string; getOptionLabel: (o: T) => string }) => T[] {
  return (options, state) => {
    const groups = new Map<string, T[]>()
    for (const o of (searchOptions as unknown as (options: T[], state: { inputValue: string; getOptionLabel: (o: T) => string }) => T[])(options, state)) {
      const g = groupBy(o)
      groups.set(g, [...(groups.get(g) ?? []), o])
    }
    return [...groups.values()].flat()
  }
}

export const searchComponents: ThemeOptions['components'] = {
  MuiSelect: { defaultProps: { MenuProps: searchMenu } },
  MuiAutocomplete: { defaultProps: { filterOptions: searchOptions } },
}
