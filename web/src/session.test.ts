import { afterEach, expect, test, vi } from 'vitest'
import type { Message } from './protocol'
import { addRequest, initialState, openSession, reduce } from './session'

afterEach(() => vi.unstubAllGlobals())

test('joined goes live with vin and technician', () => {
  const s = reduce(initialState, { type: 'joined', vin: 'TSTCAR00000000001', technician: 'Alice Technician' })
  expect(s.phase).toBe('live')
  expect(s.vin).toBe('TSTCAR00000000001')
  expect(s.technician).toBe('Alice Technician')
})

test('snapshot is stored', () => {
  const s = reduce(initialState, {
    type: 'snapshot',
    components: [{ id: 'engine', name: 'Engine', version: '1', faults: [] }],
  })
  expect(s.snapshot?.[0].id).toBe('engine')
})

test('response fills its exchange', () => {
  const path = '/sovd/v1/components/engine/faults'
  const [s1, msg] = addRequest(initialState, path)
  expect(msg).toEqual({ type: 'request', id: 'r1', method: 'GET', path })
  expect(initialState.exchanges).toHaveLength(0)
  const s2 = reduce(s1, { type: 'response', id: 'r1', status: 200, body: { items: [] } })
  expect(s2.exchanges[0].status).toBe(200)
  expect(s1.exchanges[0].status).toBeUndefined()
  expect(addRequest(s2, path)[1].id).toBe('r2')
})

test('ended keeps the reason', () => {
  const s = reduce(initialState, { type: 'ended', reason: 'not_parked' })
  expect(s.phase).toBe('ended')
  expect(s.reason).toBe('not_parked')
})

test('error keeps the error', () => {
  const s = reduce(initialState, { type: 'error', error: 'invalid_code' })
  expect(s.phase).toBe('error')
  expect(s.error).toBe('invalid_code')
})

class FakeSocket {
  static last: FakeSocket
  sent: string[] = []
  url: string
  onopen: (() => void) | null = null
  onmessage: ((e: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  constructor(url: string) {
    this.url = url
    FakeSocket.last = this
  }
  send(d: string) {
    this.sent.push(d)
  }
  close() {}
}

function open() {
  vi.stubGlobal('WebSocket', FakeSocket)
  const onMessage = vi.fn<(m: Message) => void>()
  const session = openSession('ws://x/tech', 't', '123456', onMessage)
  return { session, onMessage, sock: FakeSocket.last }
}

test('sends join on open', () => {
  const { sock } = open()
  sock.onopen!()
  expect(JSON.parse(sock.sent[0])).toEqual({ type: 'join', token: 't', code: '123456' })
})

test('a drop before ended reports connection_lost', () => {
  const { sock, onMessage } = open()
  sock.onclose!()
  expect(onMessage).toHaveBeenCalledWith({ type: 'error', error: 'connection_lost' })
})

test('frames after ended are ignored', () => {
  const { sock, onMessage } = open()
  sock.onmessage!({ data: JSON.stringify({ type: 'ended', reason: 'owner_ended' }) })
  sock.onmessage!({ data: JSON.stringify({ type: 'joined', vin: 'V', technician: 'T' }) })
  expect(onMessage).toHaveBeenCalledTimes(1)
})

test('no connection_lost after ended or close()', () => {
  const a = open()
  a.sock.onmessage!({ data: JSON.stringify({ type: 'ended', reason: 'owner_ended' }) })
  a.sock.onclose!()
  expect(a.onMessage).toHaveBeenCalledTimes(1)

  const b = open()
  b.session.close()
  b.sock.onclose!()
  expect(b.onMessage).not.toHaveBeenCalled()
})
