import type { Component, Message } from './protocol'

export type Phase = 'joining' | 'live' | 'ended' | 'error'

export const MAX_STREAM_HISTORY = 30
export const MAX_STREAMS = 5

export interface Exchange {
  id: string
  path: string
  status?: number
  body?: unknown
}

export interface Stream {
  id: string
  path: string
  intervalMs: number
  value?: unknown
  unit?: string
  ts?: string
  history: number[]
  error?: string
}

export interface SessionState {
  phase: Phase
  vin?: string
  technician?: string
  snapshot?: Component[]
  exchanges: Exchange[]
  streams: Stream[]
  reason?: string
  error?: string
}

export const initialState: SessionState = { phase: 'joining', exchanges: [], streams: [] }

export function startStream(s: SessionState, id: string, path: string, intervalMs: number): SessionState {
  return { ...s, streams: [...s.streams, { id, path, intervalMs, history: [] }] }
}

export function stopStream(s: SessionState, id: string): SessionState {
  return { ...s, streams: s.streams.filter((st) => st.id !== id) }
}

export function activeStreamCount(s: SessionState): number {
  return s.streams.filter((st) => !st.error).length
}

export function reduce(s: SessionState, m: Message): SessionState {
  switch (m.type) {
    case 'joined':
      return { ...s, phase: 'live', vin: m.vin, technician: m.technician }
    case 'snapshot':
      return { ...s, snapshot: m.components }
    case 'response': {
      const exchanges = s.exchanges.map((e) =>
        e.id === m.id ? { ...e, status: m.status, body: m.body } : e,
      )
      const isStreamError = (m.status ?? 0) >= 400 && s.streams.some((st) => st.id === m.id)
      if (!isStreamError) return { ...s, exchanges }
      const errBody = m.body as { error?: string } | undefined
      const errMsg = errBody?.error || `Error (${m.status})`
      return {
        ...s,
        exchanges,
        streams: s.streams.map((st) => (st.id === m.id ? { ...st, error: errMsg } : st)),
      }
    }
    case 'sample': {
      const body = m.body as { value?: unknown; unit?: string } | undefined
      return {
        ...s,
        streams: s.streams.map((st) => {
          if (st.id !== m.id) return st
          const val = body?.value
          const history =
            typeof val === 'number' && Number.isFinite(val)
              ? [...st.history, val].slice(-MAX_STREAM_HISTORY)
              : st.history
          return { ...st, value: val, unit: body?.unit ?? st.unit, ts: m.ts, history, error: undefined }
        }),
      }
    }
    case 'ended':
      return { ...s, phase: 'ended', reason: m.reason }
    case 'error':
      return { ...s, phase: 'error', error: m.error }
    default:
      return s
  }
}

export function openSession(
  url: string,
  token: string,
  code: string,
  onMessage: (m: Message) => void,
): { send(m: Message): void; close(): void } {
  const ws = new WebSocket(url)
  let finished = false // ended/error seen, or the caller closed
  ws.onopen = () => ws.send(JSON.stringify({ type: 'join', token, code }))
  ws.onmessage = (e) => {
    if (finished) return
    const m: Message = JSON.parse(e.data)
    if (m.type === 'ended' || m.type === 'error') finished = true
    onMessage(m)
  }
  ws.onclose = () => {
    if (!finished) onMessage({ type: 'error', error: 'connection_lost' })
  }
  return {
    send: (m) => ws.send(JSON.stringify(m)),
    close: () => {
      finished = true
      ws.close()
    },
  }
}
