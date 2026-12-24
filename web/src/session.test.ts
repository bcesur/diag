import { afterEach, expect, test, vi } from 'vitest'
import type { Message } from './protocol'
import {
  activeStreamCount,
  COMPONENTS_REQ_ID,
  FAULTS_REQ_PREFIX,
  initialState,
  MAX_STREAM_HISTORY,
  openSession,
  reduce,
  startStream,
  stopStream,
  VERSION_INFO_REQ_ID,
  type SessionState,
} from './session'

afterEach(() => vi.unstubAllGlobals())

test('joined goes live with vin and technician', () => {
  const s = reduce(initialState, { type: 'joined', vin: 'TSTCAR00000000001', technician: 'Alice Technician' })
  expect(s.phase).toBe('live')
  expect(s.vin).toBe('TSTCAR00000000001')
  expect(s.technician).toBe('Alice Technician')
})

test('SOVD discovery sequence populates components and faults', () => {
  let s = reduce(initialState, {
    type: 'response',
    id: VERSION_INFO_REQ_ID,
    status: 200,
    body: { sovd_info: [{ version: '1.0.0', base_uri: '/v1/' }] },
  })
  expect(s.sovdVersion).toBe('1.0.0')
  expect(s.baseUri).toBe('/v1')

  s = reduce(s, {
    type: 'response',
    id: COMPONENTS_REQ_ID,
    status: 200,
    body: {
      items: [
        { id: 'engine', name: 'Engine', version: '4.2.1' },
        { id: 'battery', name: 'Battery', version: '1.1.0' },
      ],
    },
  })
  expect(s.snapshot?.map((c) => c.id)).toEqual(['engine', 'battery'])
  expect(s.snapshot?.[0].faults).toEqual([])

  s = reduce(s, {
    type: 'response',
    id: `${FAULTS_REQ_PREFIX}engine`,
    status: 200,
    body: { items: [{ code: 'P0301', description: 'Cylinder 1 misfire', status: 'confirmed' }] },
  })
  expect(s.snapshot?.[0].faults[0].code).toBe('P0301')
  expect(s.snapshot?.[1].faults).toEqual([])
})

test('response fills its exchange and refreshes snapshot on manual faults GET', () => {
  const path = '/sovd/v1/components/engine/faults'
  const s1: SessionState = {
    ...initialState,
    snapshot: [{ id: 'engine', name: 'Engine', version: '4.2.1', faults: [{ code: 'P0301', description: 'Misfire', status: 'confirmed' }] }],
    exchanges: [{ id: 'r1', path }],
  }
  const s2 = reduce(s1, { type: 'response', id: 'r1', status: 200, body: { items: [] } })
  expect(s2.exchanges[0].status).toBe(200)
  expect(s2.snapshot?.[0].faults).toEqual([])
  expect(s1.exchanges[0].status).toBeUndefined()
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

test('startStream and sample update value, unit, ts, and capped numeric history', () => {
  let s = startStream(initialState, 's1', '/sovd/v1/components/battery/data/voltage', 1000)
  expect(s.streams).toHaveLength(1)
  for (let i = 0; i < MAX_STREAM_HISTORY + 5; i++) {
    s = reduce(s, {
      type: 'sample',
      id: 's1',
      ts: `2026-12-18T00:00:${String(i).padStart(2, '0')}Z`,
      body: { id: 'voltage', value: 12.0 + i * 0.01, unit: 'V' },
    })
  }
  const st = s.streams[0]
  expect(st.unit).toBe('V')
  expect(st.value).toBeCloseTo(12.0 + (MAX_STREAM_HISTORY + 4) * 0.01)
  expect(st.history).toHaveLength(MAX_STREAM_HISTORY)
  expect(st.history[0]).toBeCloseTo(12.05)
})

test('non-numeric sample updates value and ts without growing numeric history', () => {
  let s = startStream(initialState, 's1', '/sovd/v1/components/brakes/data/lf_wheel_sensor_status', 1000)
  s = reduce(s, {
    type: 'sample',
    id: 's1',
    ts: '2026-12-18T00:00:01Z',
    body: { id: 'lf_wheel_sensor_status', value: 'open_circuit', unit: '' },
  })
  expect(s.streams[0].value).toBe('open_circuit')
  expect(s.streams[0].ts).toBe('2026-12-18T00:00:01Z')
  expect(s.streams[0].history).toEqual([])
})

test('stopStream removes the stream and error/ended excludes stream from active count', () => {
  let s = startStream(initialState, 's1', '/sovd/v1/components/battery/data/nope', 1000)
  expect(activeStreamCount(s)).toBe(1)
  expect(activeStreamCount(reduce(s, { type: 'ended', reason: 'not_parked' }))).toBe(0)
  s = reduce(s, { type: 'response', id: 's1', status: 404, body: { error: 'not found' } })
  expect(s.streams[0].error).toBe('not found')
  expect(activeStreamCount(s)).toBe(0)
  s = stopStream(s, 's1')
  expect(s.streams).toHaveLength(0)
})

test('version-info error keeps default baseUri', () => {
  const unchanged = reduce(initialState, {
    type: 'response',
    id: VERSION_INFO_REQ_ID,
    status: 404,
    body: { error: 'not found' },
  })
  expect(unchanged.baseUri).toBe('/sovd/v1')
  expect(unchanged.sovdVersion).toBeUndefined()
})

test('live_engine sample stores structured engine snapshot without adding to numeric history', () => {
  let s = startStream(initialState, 'e1', '/sovd/v1/components/engine/data/live_engine', 500)
  const snap = {
    firing_order: [1, 3, 4, 2],
    active_cylinder: 1,
    rpm: 725,
    coolant_temp: 88.2,
    short_term_fuel_trim: 6.3,
    o2_voltage: 0.19,
    cylinders: [
      { id: 1, misfires: 3, misfiring: true },
      { id: 2, misfires: 0, misfiring: false },
      { id: 3, misfires: 0, misfiring: false },
      { id: 4, misfires: 0, misfiring: false },
    ],
  }
  s = reduce(s, {
    type: 'sample',
    id: 'e1',
    ts: '2026-12-18T01:30:00Z',
    body: { id: 'live_engine', value: snap, unit: '' },
  })
  expect(s.streams[0].value).toEqual(snap)
  expect(s.streams[0].history).toEqual([])
  expect(activeStreamCount(s)).toBe(1)
})
