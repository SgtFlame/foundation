// guide.lesson (forge 170k-7): a guided lesson in a lessons channel. Its
// readers, guests too, read the published guide the lesson names (the
// guide.lesson query, in the page's tenant) as a list of steps with their
// narration, and listen to it (the whole lesson or one step, through
// guide.clip with the lesson). In the workbench, where the guide player is
// mounted, Start in Axiom plays the guide over the learner's own Axiom; a
// run that reaches the last step raises done, for the page to mark the
// lesson done. The guest client has no player, so it only reads and
// listens.

import { useEffect, useMemo, useRef, useState } from 'react'
import { Alert, Box, Button, IconButton, Stack, Tooltip, Typography } from '@mui/material'
import PlayArrowIcon from '@mui/icons-material/PlayArrow'
import StopIcon from '@mui/icons-material/Stop'
import HeadphonesIcon from '@mui/icons-material/Headphones'
import SchoolIcon from '@mui/icons-material/School'
import type { RendererProps } from '../../points.ts'
import { useQuery, useLiveTenant } from '../../../live/useQuery.ts'
import { guideClips } from '../../../guides/player/clips.ts'
import type { GuideRef } from '../../../guides/player/load.ts'
import { calloutText, narrationText, plainMarks, type GuideContent, type GuideStep } from '../../../guides/player/machine.ts'
import { playGuide, usePlayerHost } from '../../../guides/player/run.ts'

const str = (v: unknown) => (v === undefined || v === null ? '' : String(v))
// a step with no clip is shown for this long while listening
const SILENT_MS = 1500

function stepText(step: GuideStep): string {
  return narrationText(step) || plainMarks(calloutText(step))
}

export default function GuideLesson(p: RendererProps) {
  const lesson = str(p.props.lesson)
  const tenant = useLiveTenant()
  const q = useQuery<(GuideContent & { id: string; version: number }) | null>(lesson ? 'guide.lesson' : undefined, { lesson })
  const guide = q.data ?? undefined
  const host = usePlayerHost()
  const ref: GuideRef = useMemo(() => ({ id: guide?.id ?? '', lesson, tenant }), [guide?.id, lesson, tenant])
  const clipsOf = useMemo(() => guideClips(ref), [ref])
  // which step is heard now (-1 none), and whether the whole lesson plays
  const [hearing, setHearing] = useState(-1)
  const run = useRef(0)
  const audio = useRef<HTMLAudioElement | null>(null)
  const emit = useRef(p.emit)
  emit.current = p.emit
  const handles = useRef(p.handles)
  handles.current = p.handles

  const stop = () => {
    run.current++
    audio.current?.pause()
    audio.current = null
    setHearing(-1)
  }
  useEffect(() => stop, [])
  // A new version stops what plays: its steps may have moved
  useEffect(() => stop(), [guide?.version])

  // listen plays the steps from..to (inclusive) in order
  const listen = async (from: number, to: number) => {
    if (!guide) return
    stop()
    const mine = run.current
    for (let i = from; i <= to && run.current === mine; i++) {
      setHearing(i)
      const { urls } = await clipsOf(guide.steps[i]).catch(() => ({ urls: [] as string[] }))
      if (run.current !== mine) return
      if (urls.length === 0) await new Promise((r) => setTimeout(r, SILENT_MS))
      for (const url of urls) {
        if (run.current !== mine) return
        await new Promise<void>((resolve) => {
          const a = new Audio(url)
          audio.current = a
          a.onended = () => resolve()
          a.onerror = () => resolve()
          a.play().catch(() => resolve())
        })
      }
    }
    if (run.current === mine) {
      setHearing(-1)
      if (from === 0 && to === guide.steps.length - 1 && handles.current('listened')) emit.current('listened', {})
    }
  }

  const start = async () => {
    if (!guide) return
    stop()
    if (handles.current('started')) emit.current('started', {})
    await playGuide(guide, {
      id: guide.id,
      source: ref,
      workspace: p.props.workspace === true,
      onEnd: (r) => {
        if (r.completed && handles.current('done')) emit.current('done', {})
      },
    })
  }

  if (!lesson) return null
  if (q.error) return <Alert severity="warning">{q.error.message || 'This lesson cannot be read.'}</Alert>
  if (q.loading) return <Typography variant="body2" color="text.secondary">Loading the lesson…</Typography>
  if (!guide) return <Alert severity="info">This lesson's guide has not been published yet.</Alert>

  const whole = hearing >= 0
  return (
    <Box data-guide-lesson={lesson} sx={{ border: 1, borderColor: 'divider', borderRadius: 1, p: 1.5 }}>
      <Stack direction="row" spacing={1} sx={{ alignItems: 'center', mb: 1, flexWrap: 'wrap', rowGap: 1 }}>
        <SchoolIcon fontSize="small" color="primary" />
        <Typography variant="subtitle2" sx={{ flex: 1, minWidth: 120 }}>
          {str(p.props.title) || guide.title} · {guide.steps.length} {guide.steps.length === 1 ? 'step' : 'steps'}
        </Typography>
        {whole ? (
          <Button size="small" startIcon={<StopIcon />} onClick={stop}>Stop</Button>
        ) : (
          <Button size="small" startIcon={<HeadphonesIcon />} onClick={() => void listen(0, guide.steps.length - 1)} disabled={guide.steps.length === 0}>Listen</Button>
        )}
        {host && (
          <Button size="small" variant="contained" startIcon={<PlayArrowIcon />} onClick={() => void start()} disabled={guide.steps.length === 0}>
            Start in Axiom
          </Button>
        )}
      </Stack>
      {guide.description && <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>{guide.description}</Typography>}
      <Box component="ol" sx={{ m: 0, pl: 0, listStyle: 'none' }}>
        {guide.steps.map((s, i) => (
          <Box component="li" key={s.id} data-step={s.id} aria-current={hearing === i ? 'step' : undefined}
            sx={{ display: 'flex', gap: 1, alignItems: 'flex-start', py: 0.75, px: 1, borderRadius: 1, bgcolor: hearing === i ? 'action.selected' : undefined }}>
            <Typography variant="body2" color="text.secondary" sx={{ minWidth: 22, pt: 0.5 }}>{i + 1}.</Typography>
            <Box sx={{ flex: 1, minWidth: 0 }}>
              {s.title && <Typography variant="body2" sx={{ fontWeight: 600 }}>{s.title}</Typography>}
              <Typography variant="body2">{stepText(s)}</Typography>
            </Box>
            <Tooltip title={hearing === i ? 'Stop' : 'Listen to this step'}>
              <IconButton size="small" aria-label={hearing === i ? 'Stop' : `Listen to step ${i + 1}`} onClick={() => (hearing === i ? stop() : void listen(i, i))}>
                {hearing === i ? <StopIcon fontSize="small" /> : <PlayArrowIcon fontSize="small" />}
              </IconButton>
            </Tooltip>
          </Box>
        ))}
      </Box>
      {!host && (
        <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mt: 1 }}>
          Open this lesson in Axiom to do it step by step.
        </Typography>
      )}
    </Box>
  )
}
