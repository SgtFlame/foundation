// The People app in the browser (forge 26l-3a): the signed-in person's
// profile, away periods and availability, read as live queries of the
// people library app (Foundation's People.md), and the zone they see
// times in.

import { useEffect, useRef } from 'react'
import { useQuery } from '../live/useQuery.ts'
import { live } from '../live/LiveConnection.ts'
import { useSession } from '../session/session.ts'
import { browserTimeZone, setViewerZone } from '../time/zone.ts'
import { log } from '../logging/Logger.ts'
import type { FileRef } from '../services/Records.ts'
import type { StatusArgs, WorkingHours } from './status.ts'

const peopleLog = log.In('people')

export const EntityProfile = 'peopleProfile'
export const EntityAway = 'peopleAway'

export interface Status extends StatusArgs {
  setAt?: string
}

export interface Profile {
  _id: string
  user?: string
  zone?: string
  workingHours?: WorkingHours
  pronouns?: string
  title?: string
  phone?: string
  avatar?: FileRef
  status?: Status
}

export interface AwayPeriod {
  _id: string
  user: string
  start: string
  end: string
  allDay?: boolean
  message?: string
  source?: 'manual' | 'hr'
  cover?: string
}

// A person's state, as people.availability gives it
export type State = 'available' | 'dnd' | 'off' | 'busy' | 'away'

export interface Availability {
  user: string
  state: State
  label: string
  until: string
  localTime: string
  zone: string
  zoneSet: boolean
  offsetMinutes: number
  away?: { id: string; start: string; end: string; allDay: boolean; message: string; cover: string } | null
  status?: { kind: string; emoji: string; text: string; until: string } | null
  meeting?: { until: string; title: string } | null
  calendarKnown: boolean
}

// useMe is the signed-in person's user id; empty in single-user mode
export function useMe(): string {
  return useSession().account?.user.id ?? ''
}

// useMyProfile is the signed-in person's profile; undefined while it
// loads, null when they have none yet (their first change makes it)
export function useMyProfile(): { profile?: Profile | null; loading: boolean; missing: boolean } {
  const me = useMe()
  const q = useQuery<Profile | null>(me ? 'records.get' : undefined, { entity: EntityProfile, id: me })
  return { profile: q.loading ? undefined : (q.data ?? null), loading: q.loading && !q.error, missing: !!q.error }
}

// useMyAways is the person's away periods that have not ended, soonest first
export function useMyAways(): AwayPeriod[] {
  const me = useMe()
  const q = useQuery<{ records: AwayPeriod[] }>(me ? 'records.find' : undefined, {
    entity: EntityAway,
    filter: { field: 'user', op: 'eq', value: me },
    sort: [{ field: 'start' }],
    limit: 100,
  })
  const now = Date.now()
  return (q.data?.records ?? []).filter((a) => Date.parse(a.end) > now)
}

// useAvailability is people.availability for some people (at most 50),
// kept current as the clock and their records change; empty without the
// People app
export function useAvailability(users: string[]): Record<string, Availability> {
  const ids = [...new Set(users.filter(Boolean))].slice(0, 50)
  const q = useQuery<{ people: Availability[] }>(ids.length ? 'people.availability' : undefined, { users: ids })
  const out: Record<string, Availability> = {}
  for (const p of q.data?.people ?? []) out[p.user] = p
  return out
}

// sendPeople sends one of the people app's commands for the signed-in
// person (their own profile's target is their user id)
export function sendPeople(command: string, target: string, args: unknown) {
  return live.command(command, target, args)
}

// usePeopleSync keeps the viewer's zone at their profile's and, on a
// first sign-in, gives the profile this computer's zone (people.zone.set
// refuses to replace one already set elsewhere)
export function usePeopleSync() {
  const me = useMe()
  const { profile, missing } = useMyProfile()
  const asked = useRef('')
  useEffect(() => {
    if (profile === undefined || missing) return
    setViewerZone(profile?.zone)
    if (!me || profile?.zone || asked.current === me) return
    asked.current = me
    live.command('people.zone.set', me, { zone: browserTimeZone() }).catch((err) => peopleLog.fromError(err).debug('the zone was not set'))
  }, [me, profile, missing])
}
