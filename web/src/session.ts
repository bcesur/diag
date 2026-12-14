import type { Component, Message } from './protocol'

export type Phase = 'joining' | 'live' | 'ended' | 'error'

export interface Exchange {
  id: string
  path: string
  status?: number
  body?: unknown
}

export interface SessionState {
  phase: Phase
  vin?: string
  technician?: string
  snapshot?: Component[]
  exchanges: Exchange[]
  reason?: string
  error?: string
}

export const initialState: SessionState = { phase: 'joining', exchanges: [] }

export function reduce(s: SessionState, m: Message): SessionState {
  switch (m.type) {
    case 'joined':
      return { ...s, phase: 'live', vin: m.vin, technician: m.technician }
    case 'snapshot':
      return { ...s, snapshot: m.components }
    case 'response':
      return {
        ...s,
        exchanges: s.exchanges.map((e) =>
          e.id === m.id ? { ...e, status: m.status, body: m.body } : e,
        ),
      }
    case 'ended':
      return { ...s, phase: 'ended', reason: m.reason }
    case 'error':
      return { ...s, phase: 'error', error: m.error }
    default:
      return s
  }
}

export function addRequest(s: SessionState, path: string): [SessionState, Message] {
  const id = `r${s.exchanges.length + 1}`
  return [
    { ...s, exchanges: [...s.exchanges, { id, path }] },
    { type: 'request', id, method: 'GET', path },
  ]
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
