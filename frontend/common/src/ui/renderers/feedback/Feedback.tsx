// feedback.action and feedback.status (forge 68n-1): the button that opens
// the panel making a post a task, and the chip of how what a post became
// stands. The panel is the workbench's, so the button draws nothing in the
// guest client, and the chip is only a chip there. feedback.crm (forge
// 68n-2) is the button that adds a post to the reader's own CRM.

import { Button, Chip } from '@mui/material'
import type { RendererProps } from '../../points.ts'
import { crmNoteId, openFeedback, statusColors, statusLabels, useFeedbackPanel, type FeedbackStatus } from '../../../feedback/feedback.ts'
import { useCan } from '../../../session/permissions.ts'
import { useSession } from '../../../session/session.ts'
import { useLiveTenant, useQuery } from '../../../live/useQuery.ts'
import { openWorkbenchLink } from '../../../workbench/links.ts'
import { useCompact } from '../../compact.ts'
import { useUiHost } from '../../UiHostContext.ts'
import { NamedIcon } from '../mui/icons.tsx'

const str = (v: unknown) => (v === undefined || v === null ? '' : String(v))

export function FeedbackAction(p: RendererProps) {
  const tenant = useLiveTenant()
  const compact = useCompact()
  const message = str(p.props.message)
  if (!useFeedbackPanel() || !message) return null
  return (
    <Button sx={compact ? { minHeight: 44 } : undefined} startIcon={<NamedIcon name="task_alt" />} onClick={() => openFeedback({ message, tenant })}>
      {p.props.status ? 'Tasks…' : 'Make a task'}
    </Button>
  )
}

// Its words say when the post is a note already: the note has an id of the
// post's in the reader's own tenant, and its record is followed there. Then
// it opens the contact.
export function FeedbackCrm(p: RendererProps) {
  const tenant = useLiveTenant()
  const compact = useCompact()
  const session = useSession()
  const can = useCan()
  const { registry } = useUiHost()
  const message = str(p.props.message)
  const own = session.account?.tenantId || '1'
  const on = (entity: string) => `tenant:${own}/app:crm/entity:${entity}`
  const may = useFeedbackPanel() && !!message && can('record.create', on('crmContact')) && can('record.create', on('crmActivity'))
  const note = useQuery<{ contact?: string } | null>(may && p.props.quiet !== true ? 'records.get' : undefined, { entity: 'crmActivity', id: crmNoteId({ message, tenant }, own) }, { tenant: '' })
  if (!may) return null
  const contact = str(note.data?.contact)
  const open = () => (contact && registry ? void openWorkbenchLink(registry, `workbench:crmContact/${contact}`) : openFeedback({ message, tenant, into: 'crm' }))
  return (
    <Button sx={compact ? { minHeight: 44 } : undefined} startIcon={<NamedIcon name="contacts" />} onClick={open}>
      {note.data ? 'In CRM' : 'Add to CRM'}
    </Button>
  )
}

export function FeedbackStatusChip(p: RendererProps) {
  const tenant = useLiveTenant()
  const panel = useFeedbackPanel()
  const message = str(p.props.message)
  const status = str(p.props.status) as FeedbackStatus
  if (!statusLabels[status]) return null
  const open = panel && p.props.can === true && message ? () => openFeedback({ message, tenant }) : undefined
  return <Chip size="small" variant="outlined" label={statusLabels[status]} color={statusColors[status]} onClick={open} data-feedback-status={status} />
}
