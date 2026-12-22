// feedback.action and feedback.status (forge 68n-1): the button that opens
// the panel making a post a task, and the chip of how what a post became
// stands. The panel is the workbench's, so the button draws nothing in the
// guest client, and the chip is only a chip there.

import { Button, Chip } from '@mui/material'
import type { RendererProps } from '../../points.ts'
import { openFeedback, statusColors, statusLabels, useFeedbackPanel, type FeedbackStatus } from '../../../feedback/feedback.ts'
import { useLiveTenant } from '../../../live/useQuery.ts'
import { useCompact } from '../../compact.ts'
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

export function FeedbackStatusChip(p: RendererProps) {
  const tenant = useLiveTenant()
  const panel = useFeedbackPanel()
  const message = str(p.props.message)
  const status = str(p.props.status) as FeedbackStatus
  if (!statusLabels[status]) return null
  const open = panel && p.props.can === true && message ? () => openFeedback({ message, tenant }) : undefined
  return <Chip size="small" variant="outlined" label={statusLabels[status]} color={statusColors[status]} onClick={open} data-feedback-status={status} />
}
