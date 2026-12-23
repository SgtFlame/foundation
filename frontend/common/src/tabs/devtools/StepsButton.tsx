import { Button } from '@mui/material'
import { openTrace } from '../../editors/trace/openTrace.ts'
import { useCan } from '../../session/permissions.ts'

// Opens where the time of a request went on the server (forge 72e-1), for
// those who may read the logs. at is when it was, in Unix milliseconds
export default function StepsButton({ trace, at }: { trace?: string; at: number }) {
  const can = useCan()
  if (!trace || !can('logs.read')) return null
  return (
    <Button size="small" onClick={() => openTrace(trace, at / 1000)}>
      Step by step
    </Button>
  )
}
