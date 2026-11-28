// app.panels (forge 40f): the panels other installed apps place in a host,
// such as the CRM's contact panel in Mail's thread view. The app.panels
// query lists them; each is its own UI session on the page
// <appId>/panel:<id>, opened with the host's params, so it runs in its own
// app's context. Its client actions (open a tab, a toast) go to the page
// hosting it. A panel whose page fails to open (its viewer may not use the
// app) shows nothing.
import { Suspense, useEffect, useState, useSyncExternalStore } from 'react'
import { Box, CircularProgress, Stack, Typography } from '@mui/material'
import { useQuery } from '../../../live/index.ts'
import type { RendererProps } from '../../points.ts'
import { UiSession, type UiSessionState } from '../../UiSession.ts'
import { UiRenderer } from '../../UiRenderer.tsx'

interface PanelRef {
  app: string
  id: string
  page: string
  title?: string
}

function sessionId(host: UiSession, where: string, panel: PanelRef, params: string): string {
  // A new id for new params: a session's params are fixed when it opens
  let h = 0
  for (const c of params) h = (h * 31 + c.charCodeAt(0)) | 0
  return `${host.id}_${where}_${panel.app}_${panel.id}_${(h >>> 0).toString(36)}`.replace(/[^A-Za-z0-9_-]/g, '_')
}

function Panel({ host, where, panel, params }: { host: UiSession; where: string; panel: PanelRef; params: Record<string, unknown> }) {
  const raw = JSON.stringify(params)
  const { app, id, page } = panel
  // Made in the effect, so a remount (React's strict mode) opens it again
  const [session, setSession] = useState<UiSession>()
  useEffect(() => {
    const s = new UiSession(sessionId(host, where, { app, id, page }, raw), page, JSON.parse(raw))
    s.setActionHandler((actions) => host.perform(actions))
    setSession(s)
    return () => {
      s.setActionHandler(undefined)
      s.close(true)
    }
  }, [host, where, app, id, page, raw])
  if (!session) return null
  return <PanelView session={session} panel={panel} />
}

const closed: UiSessionState = { rev: 0, status: 'opening' }

function PanelView({ session, panel }: { session: UiSession; panel: PanelRef }) {
  const state: UiSessionState = useSyncExternalStore(session.subscribe, session.getState) ?? closed
  if (state.error && !state.tree) return null
  return (
    <Box data-panel={`${panel.app}/${panel.id}`} sx={{ border: 1, borderColor: 'divider', borderRadius: 1, overflow: 'hidden' }}>
      {panel.title && (
        <Typography variant="overline" component="div" sx={{ px: 1.5, pt: 0.5, color: 'text.secondary' }}>
          {panel.title}
        </Typography>
      )}
      {state.tree ? (
        <Suspense fallback={<CircularProgress size={20} sx={{ m: 1 }} />}>
          <UiRenderer session={session} tree={state.tree} />
        </Suspense>
      ) : (
        <CircularProgress size={20} sx={{ m: 1 }} />
      )}
    </Box>
  )
}

export default function AppPanels({ props, session, path }: RendererProps) {
  const host = typeof props.host === 'string' ? props.host : ''
  const params = (props.params && typeof props.params === 'object' ? props.params : {}) as Record<string, unknown>
  const { data } = useQuery<PanelRef[]>(host ? 'app.panels' : undefined, { host })
  const panels = data ?? []
  if (panels.length === 0) return null
  return (
    <Stack direction={props.direction === 'row' ? 'row' : 'column'} spacing={1}>
      {panels.map((p) => (
        <Panel key={p.page} host={session} where={path.join('_')} panel={p} params={params} />
      ))}
    </Stack>
  )
}
