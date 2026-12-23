// A stats query's results as a chart's lines (forge 72c-2)

import type { StatsSeries } from '../../services/Logs.ts'

export interface StatsLine {
  key: string
  label: string
  points: [number, number][]
}

// Lines are named by what the figure is by, and by which figure it is when
// the query asks for several or for no more than one number
export function linesOfStats(series: StatsSeries[]): StatsLine[] {
  const several = series.some((s) => s.name !== series[0].name)
  return series
    .map((s) => {
      const by = Object.entries(s.fields).map(([, value]) => value || 'none')
      const label = several || by.length === 0 ? [...by, s.name].join(' ') : by.join(' ')
      return { key: JSON.stringify([s.name, ...Object.entries(s.fields).sort(([a], [b]) => (a < b ? -1 : 1))]), label, points: s.points }
    })
    .sort((a, b) => a.label.localeCompare(b.label))
}

// Whether the query ends in stats, which alone has a figure for each moment
export const endsInStats = (query: string): boolean => /\|\s*(stats\b|count\(|by\s*\()/i.test(query)
