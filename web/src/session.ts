import type { Component, Fault, Message } from './protocol'

export type Phase = 'joining' | 'live' | 'ended' | 'error'

export const MAX_STREAM_HISTORY = 30
export const MAX_STREAMS = 5
export const DEFAULT_BASE_URI = '/sovd/v1'
export const VERSION_INFO_REQ_ID = 'init:version-info'
export const COMPONENTS_REQ_ID = 'init:components'
export const FAULTS_REQ_PREFIX = 'init:faults:'

export function parseBaseUri(body: unknown): { baseUri?: string; sovdVersion?: string } {
  const info = (body as { sovd_info?: { version?: unknown; base_uri?: unknown }[] } | undefined)?.sovd_info?.[0]
  const baseUri =
    typeof info?.base_uri === 'string' && info.base_uri.startsWith('/') ? info.base_uri.replace(/\/+$/, '') : undefined
  const sovdVersion = typeof info?.version === 'string' && info.version ? info.version : undefined
  return { baseUri, sovdVersion }
}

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
  sovdVersion?: string
  baseUri: string
  snapshot?: Component[]
  exchanges: Exchange[]
  streams: Stream[]
  reason?: string
  error?: string
}

export const initialState: SessionState = { phase: 'joining', baseUri: DEFAULT_BASE_URI, exchanges: [], streams: [] }

export function startStream(s: SessionState, id: string, path: string, intervalMs: number): SessionState {
  return { ...s, streams: [...s.streams, { id, path, intervalMs, history: [] }] }
}

export function stopStream(s: SessionState, id: string): SessionState {
  return { ...s, streams: s.streams.filter((st) => st.id !== id) }
}

export function activeStreamCount(s: SessionState): number {
  if (s.phase === 'ended' || s.phase === 'error') return 0
  return s.streams.filter((st) => !st.error).length
}

export function reduce(s: SessionState, m: Message): SessionState {
  switch (m.type) {
    case 'joined':
      return { ...s, phase: 'live', vin: m.vin, technician: m.technician }
    case 'response': {
      if (m.id === VERSION_INFO_REQ_ID && m.status === 200) {
        const { baseUri, sovdVersion } = parseBaseUri(m.body)
        return { ...s, baseUri: baseUri ?? s.baseUri, sovdVersion: sovdVersion ?? s.sovdVersion }
      }
      if (m.id === COMPONENTS_REQ_ID && m.status === 200) {
        const items = (m.body as { items?: { id: string; name: string; version: string }[] } | undefined)?.items
        if (!Array.isArray(items)) return s
        const existing = new Map((s.snapshot ?? []).map((c) => [c.id, c.faults]))
        const snapshot: Component[] = items.map((c) => ({
          id: c.id,
          name: c.name,
          version: c.version,
          faults: existing.get(c.id) ?? [],
        }))
        return { ...s, snapshot }
      }
      if (m.id?.startsWith(FAULTS_REQ_PREFIX) && m.status === 200) {
        const compId = m.id.slice(FAULTS_REQ_PREFIX.length)
        const faults = (m.body as { items?: Fault[] } | undefined)?.items
        if (!Array.isArray(faults) || !s.snapshot) return s
        return {
          ...s,
          snapshot: s.snapshot.map((c) => (c.id === compId ? { ...c, faults } : c)),
        }
      }
      const matched = s.exchanges.find((e) => e.id === m.id)
      const exchanges = s.exchanges.map((e) =>
        e.id === m.id ? { ...e, status: m.status, body: m.body } : e,
      )
      let snapshot = s.snapshot
      if (m.status === 200 && matched && snapshot) {
        const prefix = `${s.baseUri}/components/`
        const suffix = '/faults'
        if (matched.path.startsWith(prefix) && matched.path.endsWith(suffix)) {
          const compId = matched.path.slice(prefix.length, -suffix.length)
          const faults = (m.body as { items?: Fault[] } | undefined)?.items
          if (compId && !compId.includes('/') && Array.isArray(faults)) {
            snapshot = snapshot.map((c) => (c.id === compId ? { ...c, faults } : c))
          }
        }
      }
      const isStreamError = (m.status ?? 0) >= 400 && s.streams.some((st) => st.id === m.id)
      if (!isStreamError) return { ...s, snapshot, exchanges }
      const errBody = m.body as { error?: string } | undefined
      const errMsg = errBody?.error || `Error (${m.status})`
      return {
        ...s,
        snapshot,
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
  ws.onopen = () => {
    if (finished) {
      ws.close()
      return
    }
    ws.send(JSON.stringify({ type: 'join', token, code }))
  }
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
      if (ws.readyState !== 0) ws.close()
    },
  }
}
