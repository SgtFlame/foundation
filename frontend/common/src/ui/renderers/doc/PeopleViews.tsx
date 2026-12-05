// people.name and people.card (forge 26l-3b): the primitives' renderers,
// over PeopleName and PeopleCard
import type { TypographyProps } from '@mui/material'
import type { RendererProps } from '../../points.ts'
import { useUiHost } from '../../UiHostContext.ts'
import { PeopleName } from '../../../people/PeopleName.tsx'
import { PeopleCard } from '../../../people/PeopleCard.tsx'

const str = (v: unknown) => (typeof v === 'string' ? v : typeof v === 'number' ? String(v) : undefined)

export function PeopleNameView(p: RendererProps) {
  const { registry } = useUiHost()
  return (
    <PeopleName user={str(p.props.user)} name={str(p.props.name) ?? ''} agent={str(p.props.agent)} agentEntity={str(p.props.agentEntity)}
      variant={(str(p.props.variant) as TypographyProps['variant']) ?? 'body2'} color={str(p.props.color)} bold={p.props.bold === true} dot={p.props.dot !== false} registry={registry} />
  )
}

export function PeopleCardView(p: RendererProps) {
  const { registry } = useUiHost()
  return <PeopleCard user={str(p.props.user)} name={str(p.props.name)} agent={str(p.props.agent)} agentEntity={str(p.props.agentEntity)} registry={registry} />
}
