// A stats query over time (forge 72c-2): the same query read once per step,
// drawn as the monitoring pages draw figures.

import { useEffect, useState } from 'react'
import { Box, CircularProgress } from '@mui/material'
import { Logs, QueryServiceError, type StatsRangeResponse } from '../../services/Logs.ts'
import { TimeChart } from '../../ui/renderers/neon/TimeSeries.tsx'
import { linesOfStats } from './statsLines.ts'

export interface StatsChartProps {
  query: string
  start: string
  end: string
  onZoom: (start: string, end: string) => void
}

export default function StatsChart({ query, start, end, onZoom }: StatsChartProps) {
  const [got, setGot] = useState<StatsRangeResponse>()
  const [problem, setProblem] = useState('')
  useEffect(() => {
    let current = true
    setProblem('')
    Logs.statsRange({ query, start, end }).then(
      (r) => current && setGot(r),
      (err: unknown) => {
        if (!current) return
        setGot(undefined)
        setProblem(err instanceof QueryServiceError && err.queryError ? err.queryError.message : err instanceof Error ? err.message : String(err))
      },
    )
    return () => {
      current = false
    }
  }, [query, start, end])

  if (!got && !problem) return <CircularProgress size={20} sx={{ m: 2 }} />
  const step = Math.max(1, (got?.stepMs ?? 60_000) / 1000)
  return (
    <Box sx={{ flex: 1, minHeight: 0, overflow: 'auto', p: 1 }}>
      <TimeChart
        page={`logs ${query}`}
        props={{
          series: linesOfStats(got?.series ?? []),
          from: Date.parse(start) / 1000,
          to: Date.parse(end) / 1000,
          step,
          height: 280,
          label: query,
          problem,
        }}
        onZoom={(from, to) => onZoom(new Date(from * 1000).toISOString(), new Date(to * 1000).toISOString())}
      />
    </Box>
  )
}
