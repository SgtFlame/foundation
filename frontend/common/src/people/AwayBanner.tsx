// The away banner (forge 26l-3c): for each of some people who is away or
// on Do not disturb, who, until when and their away message, so a person
// writing to them knows they will read it later. Nothing while everyone
// is around, or without the People app. Messaging shows it over a direct
// conversation's composer (people.away).

import { Alert, Stack } from '@mui/material'
import { useStatusOf } from './availabilityStore.ts'
import { quiet } from '../notifications/notificationText.ts'

export interface AwayPerson {
  user: string
  name?: string
}

export function AwayBanner({ people }: { people: AwayPerson[] }) {
  if (people.length === 0) return null
  return (
    <Stack spacing={0.5} sx={{ px: 1 }}>
      {people.slice(0, 10).map((p) => (
        <AwayLine key={p.user} person={p} />
      ))}
    </Stack>
  )
}

function AwayLine({ person }: { person: AwayPerson }) {
  const a = useStatusOf(person.user)
  if (!a || !quiet(a.state)) return null
  const who = person.name || 'They'
  const message = a.away?.message || (a.status?.kind !== 'dnd' ? '' : a.status?.text) || ''
  return (
    <Alert severity="info" variant="outlined" data-away={person.user} sx={{ py: 0 }}>
      <strong>{who}</strong> {a.state === 'dnd' ? 'is not to be disturbed' : 'is away'}: {a.label}
      {message ? ` · “${message}”` : ''}
      {a.state === 'dnd' ? '. Your message waits; they are not notified until then.' : ''}
    </Alert>
  )
}
