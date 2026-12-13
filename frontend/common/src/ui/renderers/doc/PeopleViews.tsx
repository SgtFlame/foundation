// people.name and people.card (forge 26l-3b): the primitives' renderers,
// over PeopleName and PeopleCard
import type { TypographyProps } from '@mui/material'
import type { RendererProps } from '../../points.ts'
import { useUiHost } from '../../UiHostContext.ts'
import { PeopleName, type NameBadge } from '../../../people/PeopleName.tsx'
import { PeopleCard } from '../../../people/PeopleCard.tsx'
import { AwayBanner } from '../../../people/AwayBanner.tsx'

const str = (v: unknown) => (typeof v === 'string' ? v : typeof v === 'number' ? String(v) : undefined)

// badges given as a prop (forge 68j-2): objects with a name, others dropped
const badgesOf = (v: unknown): NameBadge[] | undefined =>
  Array.isArray(v)
    ? v.filter((b): b is Record<string, unknown> => !!b && typeof b === 'object' && typeof (b as Record<string, unknown>).name === 'string')
        .map((b) => ({ name: b.name as string, icon: str(b.icon), color: str(b.color) }))
    : undefined

export function PeopleNameView(p: RendererProps) {
  const { registry } = useUiHost()
  return (
    <PeopleName user={str(p.props.user)} name={str(p.props.name) ?? ''} agent={str(p.props.agent)} agentEntity={str(p.props.agentEntity)}
      variant={(str(p.props.variant) as TypographyProps['variant']) ?? 'body2'} color={str(p.props.color)} bold={p.props.bold === true} dot={p.props.dot !== false} badges={badgesOf(p.props.badges)} registry={registry} />
  )
}

export function PeopleCardView(p: RendererProps) {
  const { registry } = useUiHost()
  return <PeopleCard user={str(p.props.user)} name={str(p.props.name)} agent={str(p.props.agent)} agentEntity={str(p.props.agentEntity)} registry={registry} />
}

// people.away (forge 26l-3c): the away banner over a composer
export function PeopleAwayView(p: RendererProps) {
  const raw = Array.isArray(p.props.people) ? (p.props.people as unknown[]) : []
  const people = raw
    .map((x) => (x && typeof x === 'object' ? (x as Record<string, unknown>) : {}))
    .map((x) => ({ user: str(x.user) ?? '', name: str(x.name) }))
    .filter((x) => x.user)
  return <AwayBanner people={people} />
}
