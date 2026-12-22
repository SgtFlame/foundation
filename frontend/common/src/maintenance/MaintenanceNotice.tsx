// Tells the person of a planned pause of the whole server (forge 23d-7b,
// documentation/ControlPlane.md › Maintenance notices): a banner over the
// top of the page some minutes before, again in the last minute, and
// "back shortly" over the page while the server is silent because of it.
// The page below stays as it is, half-written text included. Mounted once,
// by the workbench and by the guest client.

import { useEffect, useMemo, useState } from 'react'
import { Alert, Backdrop, Box, CircularProgress, Paper, Typography } from '@mui/material'
import { live, useQuery } from '../live/index.ts'
import { useViewerZone } from '../time/zone.ts'
import { clockOf, phaseOf, textOf, type NoticeResult } from './notice.ts'

// The server is silent once it has said nothing for this long, though asked
// every tick
const silentAfter = 4000

function MaintenanceNotice() {
  const { data } = useQuery<NoticeResult>('maintenance.notice')
  const notice = data?.notice
  // This computer's clock may be wrong: count by the server's
  const offset = useMemo(() => (data ? Date.parse(data.now) - Date.now() : 0), [data])
  const [now, setNow] = useState(() => Date.now())
  const [silent, setSilent] = useState(false)
  const [closed, setClosed] = useState('')
  const zone = useViewerZone()

  useEffect(() => {
    if (!notice) return
    const start = Date.parse(notice.startsAt)
    const tick = () => {
      const at = Date.now()
      setNow(at)
      // From a little before, so that a quiet connection is not taken for a
      // silent server as the pause begins
      if (at + offset < start - 2 * silentAfter) return
      live.probe()
      setSilent(live.getStatus() !== 'open' || at - live.lastHeard() > silentAfter)
    }
    // at once too: the page may have been open for hours without a tick
    const first = setTimeout(tick, 0)
    const timer = setInterval(tick, 1000)
    return () => {
      clearTimeout(first)
      clearInterval(timer)
      setSilent(false)
    }
  }, [notice, offset])

  const phase = phaseOf(notice, now + offset, silent)
  if (!notice || phase === 'none') return null
  if (phase === 'away') {
    return (
      <Backdrop open sx={{ zIndex: (t) => t.zIndex.tooltip + 1 }}>
        <Paper role="status" sx={{ p: 3, m: 2, display: 'flex', gap: 2, alignItems: 'center' }}>
          <CircularProgress size={24} aria-hidden />
          <Box>
            <Typography variant="h6" component="p">Down for maintenance, back shortly</Typography>
            <Typography variant="body2" color="text.secondary">This page goes on by itself. Leave it open.</Typography>
          </Box>
        </Paper>
      </Backdrop>
    )
  }
  // Closed before the last minute, it comes back for it
  const key = `${notice.id}|${phase === 'soon' ? 'soon' : 'final'}`
  if (closed === key) return null
  return (
    <Box sx={{ position: 'fixed', top: 8, left: 0, right: 0, px: 1, display: 'flex', justifyContent: 'center', zIndex: (t) => t.zIndex.snackbar, pointerEvents: 'none' }}>
      <Alert
        severity={phase === 'soon' ? 'info' : 'warning'}
        variant="filled"
        // the countdown is not read out every second
        role={phase === 'final' ? 'timer' : 'status'}
        onClose={() => setClosed(key)}
        sx={{ pointerEvents: 'auto', boxShadow: 6 }}
      >
        {textOf(notice, phase, now + offset, clockOf(notice.startsAt, zone))}
      </Alert>
    </Box>
  )
}

export default MaintenanceNotice
