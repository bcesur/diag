import { useEffect, useRef, useState } from 'react'
import {
  activeStreamCount,
  COMPONENTS_REQ_ID,
  DEFAULT_BASE_URI,
  FAULTS_REQ_PREFIX,
  initialState,
  MAX_STREAMS,
  openSession,
  parseBaseUri,
  reduce,
  startStream,
  stopStream,
  VERSION_INFO_REQ_ID,
  type Phase,
  type SessionState,
} from './session'
import EngineView from './EngineView'
import Sparkline from './Sparkline'

const KNOWN_ITEMS: Record<string, string[]> = {
  engine: [
    'coolant_temp',
    'engine_speed',
    'short_term_fuel_trim',
    'o2_voltage',
    'cylinder_1_misfire_count',
    'cylinder_2_misfire_count',
    'cylinder_3_misfire_count',
    'cylinder_4_misfire_count',
  ],
  brakes: ['brake_fluid_level', 'brake_line_pressure', 'lf_wheel_sensor_status'],
  battery: ['voltage', 'state_of_charge', 'current_draw'],
}

function streamLabel(path: string, baseUri: string): string {
  const prefix = `${baseUri}/components/`
  const parts = (path.startsWith(prefix) ? path.slice(prefix.length) : path).split('/')
  return parts.length === 3 ? `${parts[0]} / ${parts[2]}` : path
}

function formatTime(ts?: string): string {
  if (!ts) return 'waiting…'
  const d = new Date(ts)
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleTimeString([], { hour12: false })
}

const BANNER: Record<string, string> = {
  owner_ended: 'The owner ended the session.',
  not_parked: 'The car left Park, so the session ended.',
  car_disconnected: 'The car lost its connection.',
  replaced: 'The owner started a new session. Ask for the new code.',
  unauthorized: "Your sign-in wasn't accepted. Sign in again.",
  invalid_code: 'Wrong or expired code.',
  locked: 'Too many wrong codes. Try again in 15 minutes.',
  bad_message: 'Something went wrong. Start again.',
  connection_lost: 'Lost the connection to the session service.',
}

const STATUS: Record<Phase, string> = { joining: 'Joining', live: 'Live', ended: 'Ended', error: 'Disconnected' }

export default function SessionView({
  token,
  code,
  onAnother,
  onSignIn,
}: {
  token: string
  code: string
  onAnother: () => void
  onSignIn: () => void
}) {
  const [state, setState] = useState<SessionState>(initialState)
  const seq = useRef(0)
  const conn = useRef<ReturnType<typeof openSession>>(undefined)
  const [component, setComponent] = useState('')
  const [resource, setResource] = useState('faults')
  const [item, setItem] = useState('')
  const [intervalMs, setIntervalMs] = useState(1000)

  useEffect(() => {
    let current = true // a late frame after cleanup must not touch the next screen
    let baseUri = DEFAULT_BASE_URI
    const c = openSession(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/tech`, token, code, (m) => {
      if (!current) return
      setState((s) => reduce(s, m))
      if (m.type === 'joined') {
        c.send({ type: 'request', id: VERSION_INFO_REQ_ID, method: 'GET', path: '/version-info' })
      } else if (m.type === 'response' && m.id === VERSION_INFO_REQ_ID) {
        if (m.status === 200) {
          baseUri = parseBaseUri(m.body).baseUri ?? baseUri
        }
        c.send({ type: 'request', id: COMPONENTS_REQ_ID, method: 'GET', path: `${baseUri}/components` })
      } else if (m.type === 'response' && m.id === COMPONENTS_REQ_ID && m.status === 200) {
        const items = (m.body as { items?: { id: string }[] } | undefined)?.items
        if (Array.isArray(items)) {
          for (const comp of items) {
            c.send({
              type: 'request',
              id: `${FAULTS_REQ_PREFIX}${comp.id}`,
              method: 'GET',
              path: `${baseUri}/components/${comp.id}/faults`,
            })
          }
        }
      }
    })
    conn.current = c
    return () => {
      current = false
      c.close()
    }
  }, [token, code])

  const liveEnginePath = `${state.baseUri}/components/engine/data/live_engine`

  function send() {
    const id = component || state.snapshot?.[0]?.id
    if (!id) return
    const trimmed = item.trim()
    if (resource === 'item' && !trimmed) return
    const base = `${state.baseUri}/components/${id}`
    const path = resource === 'faults' ? `${base}/faults` : resource === 'data' ? `${base}/data` : `${base}/data/${trimmed}`
    const rid = `r${++seq.current}` // counted here, not from state, so two quick sends never share an id
    setState((s) => ({ ...s, exchanges: [{ id: rid, path }, ...s.exchanges] }))
    conn.current?.send({ type: 'request', id: rid, method: 'GET', path })
  }

  function watch() {
    const id = component || state.snapshot?.[0]?.id
    const trimmed = item.trim()
    if (!id || !trimmed || activeStreamCount(state) >= MAX_STREAMS) return
    const path = `${state.baseUri}/components/${id}/data/${trimmed}`
    if (state.streams.some((st) => !st.error && st.path === path)) return
    const sid = `s${++seq.current}`
    setState((s) => startStream(s, sid, path, intervalMs))
    conn.current?.send({ type: 'subscribe', id: sid, path, interval_ms: intervalMs })
  }

  function unwatch(sid: string, hasError: boolean) {
    setState((s) => stopStream(s, sid))
    if (!hasError) conn.current?.send({ type: 'unsubscribe', id: sid })
  }

  function watchEngine() {
    if (activeStreamCount(state) >= MAX_STREAMS) return
    if (state.streams.some((st) => !st.error && st.path === liveEnginePath)) return
    const sid = `s${++seq.current}`
    setState((s) => startStream(s, sid, liveEnginePath, 500))
    conn.current?.send({ type: 'subscribe', id: sid, path: liveEnginePath, interval_ms: 500 })
  }

  const activeComp = component || state.snapshot?.[0]?.id || ''
  const trimmedItem = item.trim()
  const watchPath = activeComp && trimmedItem ? `${state.baseUri}/components/${activeComp}/data/${trimmedItem}` : ''
  const activeCount = activeStreamCount(state)
  const engineStream = state.streams.find((st) => st.path === liveEnginePath)
  const hasActiveEngine = Boolean(engineStream && !engineStream.error)
  const genericStreams = state.streams.filter((st) => st.path !== liveEnginePath)
  const canWatch =
    resource === 'item' &&
    trimmedItem !== '' &&
    activeCount < MAX_STREAMS &&
    !state.streams.some((st) => !st.error && st.path === watchPath)

  const why = state.phase === 'ended' ? state.reason : state.phase === 'error' ? state.error : undefined
  const unauthorized = state.error === 'unauthorized'

  return (
    <div className="stack">
      <header className="session-head">
        <div>
          <div className="title-row">
            <h1 className="vin">{state.vin ?? (state.phase === 'error' ? 'Unable to join' : 'Joining…')}</h1>
            {(state.vin || state.phase === 'error') && (
              <span className={`status ${state.phase}`}>{STATUS[state.phase]}</span>
            )}
          </div>
          {state.technician && (
            <p className="lead">
              Connected as {state.technician}
              {state.sovdVersion && ` · SOVD ${state.sovdVersion}`}
            </p>
          )}
        </div>
        {why === undefined && <button type="button" className="secondary" onClick={onAnother}>Leave session</button>}
      </header>
      {why !== undefined && (
        <div role="alert" className={state.phase === 'ended' ? 'notice' : undefined}>
          <p>{BANNER[why] ?? why}</p>
          {unauthorized ? (
            <button type="button" onClick={onSignIn}>Sign in again</button>
          ) : (
            <button type="button" onClick={onAnother}>Enter another code</button>
          )}
        </div>
      )}
      {state.snapshot && (
        <section className="card">
          <h2>Fault snapshot</h2>
          <table>
            <thead>
              <tr><th>Component</th><th>Version</th><th>Faults</th></tr>
            </thead>
            <tbody>
              {state.snapshot.map((c) => (
                <tr key={c.id}>
                  <td className="name">{c.name}</td>
                  <td className="mono muted">{c.version}</td>
                  <td>
                    {c.faults.length === 0 ? (
                      <span className="ok">No faults</span>
                    ) : (
                      <ul className="faults">
                        {c.faults.map((f) => (
                          <li key={f.code} className="fault">
                            <code>{f.code}</code> <span>{f.description}</span> <span className={`tag ${f.status}`}>{f.status}</span>
                          </li>
                        ))}
                      </ul>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
      {state.snapshot && (
        <EngineView
          stream={engineStream}
          isLive={state.phase === 'live'}
          canWatch={activeCount < MAX_STREAMS && !engineStream}
          onWatch={watchEngine}
          onStop={unwatch}
        />
      )}
      {state.phase === 'live' && state.snapshot && (
        <form className="card request" onSubmit={(e) => { e.preventDefault(); send() }}>
          <h2>Live request</h2>
          <label>
            Component
            <select
              name="component"
              value={component || state.snapshot[0]?.id}
              onChange={(e) => {
                setComponent(e.target.value)
                setItem('')
              }}
            >
              {state.snapshot.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </label>
          <label>
            Resource
            <select name="resource" value={resource} onChange={(e) => setResource(e.target.value)}>
              <option value="faults">Faults</option>
              <option value="data">Data list</option>
              <option value="item">Data item</option>
            </select>
          </label>
          {resource === 'item' && (
            <>
              <label>
                Item id
                <input
                  name="item"
                  value={item}
                  onChange={(e) => setItem(e.target.value)}
                  list="known-items"
                  placeholder="e.g. voltage"
                  required
                />
                <datalist id="known-items">
                  {(KNOWN_ITEMS[activeComp] ?? []).map((name) => (
                    <option key={name} value={name} />
                  ))}
                </datalist>
              </label>
              <label>
                Interval
                <select name="interval" value={intervalMs} onChange={(e) => setIntervalMs(Number(e.target.value))}>
                  <option value={500}>500 ms</option>
                  <option value={1000}>1000 ms</option>
                  <option value={2000}>2000 ms</option>
                </select>
              </label>
            </>
          )}
          <div className="request-actions">
            <button type="submit">Send</button>
            {resource === 'item' && (
              <button type="button" className="secondary" onClick={watch} disabled={!canWatch}>
                Watch
              </button>
            )}
          </div>
        </form>
      )}
      {genericStreams.length > 0 && (
        <section className="card">
          <div className="streams-head">
            <h2>Live streams</h2>
            <span className="stream-meta">
              {state.phase === 'live'
                ? `${activeCount} / ${MAX_STREAMS} active${hasActiveEngine ? ' (incl. engine)' : ''}`
                : 'Stopped'}
            </span>
          </div>
          <ul className="streams">
            {genericStreams.map((st) => (
              <li key={st.id} className="stream-row">
                <div>
                  <div className="stream-name mono">{streamLabel(st.path, state.baseUri)}</div>
                  <div className="stream-meta">
                    every {st.intervalMs} ms
                    {!st.error && ` · ${formatTime(st.ts)}`}
                    {st.error && (
                      <>
                        {' · '}
                        <span className="tag confirmed" role="status">
                          {st.error}
                        </span>
                      </>
                    )}
                  </div>
                </div>
                <div className="stream-val">
                  {st.value !== undefined ? String(st.value) : '—'}
                  {st.unit && <span className="stream-unit">{st.unit}</span>}
                </div>
                <Sparkline values={st.history} label={`${streamLabel(st.path, state.baseUri)} trend`} />
                {state.phase === 'live' && (
                  <button type="button" className="secondary" onClick={() => unwatch(st.id, Boolean(st.error))}>
                    {st.error ? 'Dismiss' : 'Stop'}
                  </button>
                )}
              </li>
            ))}
          </ul>
        </section>
      )}
      {state.exchanges.length > 0 && (
        <section className="card">
          <h2>Exchanges</h2>
          <ol reversed className="exchanges">
            {state.exchanges.map((e) => (
              <li key={e.id}>
                <div className="exchange-line">
                  <span className="method">GET</span> <code>{e.path}</code>{' '}
                  <span className={`http ${e.status === undefined ? '' : e.status < 300 ? 'ok' : 'bad'}`}>{e.status ?? 'waiting…'}</span>
                </div>
                {e.body !== undefined && <pre>{JSON.stringify(e.body, null, 2)}</pre>}
              </li>
            ))}
          </ol>
        </section>
      )}
    </div>
  )
}
