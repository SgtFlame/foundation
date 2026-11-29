// A time as mui.text shows it (forge 40h follow-up): an RFC 3339 value in
// the viewer's own zone and language, relative ("3 hours ago", "in 2 days")
// or as a date, a time or both. Kept free of React for `yarn test`.

export type TimeFormat = 'relative' | 'dateTime' | 'date' | 'time'

const units: [Intl.RelativeTimeFormatUnit, number][] = [
  ['year', 365 * 24 * 3600],
  ['month', 30 * 24 * 3600],
  ['week', 7 * 24 * 3600],
  ['day', 24 * 3600],
  ['hour', 3600],
  ['minute', 60],
]

// timeText is '' for a value that is not a time, so a bad value shows
// nothing rather than "Invalid Date"
export function timeText(value: unknown, format: TimeFormat = 'dateTime', now: Date = new Date(), locale?: string, timeZone?: string): string {
  if (typeof value !== 'string' || value === '') return ''
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return ''
  switch (format) {
    case 'relative': {
      const secs = Math.round((d.getTime() - now.getTime()) / 1000)
      const rtf = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' })
      for (const [unit, size] of units) {
        if (Math.abs(secs) >= size) return rtf.format(Math.trunc(secs / size), unit)
      }
      return rtf.format(0, 'minute')
    }
    case 'date':
      return d.toLocaleDateString(locale, { dateStyle: 'medium', timeZone })
    case 'time':
      return d.toLocaleTimeString(locale, { timeStyle: 'short', timeZone })
    default:
      return d.toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short', timeZone })
  }
}
