import { useEffect, useRef, useState } from 'react'
import { addRequest, initialState, openSession, reduce, type SessionState } from './session'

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
  const stateRef = useRef(state)
  stateRef.current = state
  const conn = useRef<ReturnType<typeof openSession>>(undefined)
  const [component, setComponent] = useState('')
  const [resource, setResource] = useState('faults')
  const [item, setItem] = useState('')

  useEffect(() => {
    let current = true // a late frame after cleanup must not touch the next screen
    const c = openSession(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/tech`, token, code, (m) => {
      if (current) setState((s) => reduce(s, m))
    })
    conn.current = c
    return () => {
      current = false
      c.close()
    }
  }, [token, code])

  function send() {
    const id = component || state.snapshot?.[0]?.id
    if (!id) return
    const base = `/sovd/v1/components/${id}`
    const path = resource === 'faults' ? `${base}/faults` : resource === 'data' ? `${base}/data` : `${base}/data/${item}`
    const [next, msg] = addRequest(stateRef.current, path)
    // append only the new exchange, so a queued response update is kept
    setState((s) => ({ ...s, exchanges: [...s.exchanges, next.exchanges[next.exchanges.length - 1]] }))
    conn.current?.send(msg)
  }

  const why = state.phase === 'ended' ? state.reason : state.phase === 'error' ? state.error : undefined
  const unauthorized = state.error === 'unauthorized'

  return (
    <div>
      <h1>{state.vin ?? 'Joining…'}</h1>
      {state.technician && <p>Connected as {state.technician}</p>}
      {why !== undefined && (
        <div role="alert">
          <p>{BANNER[why] ?? why}</p>
          {unauthorized ? (
            <button type="button" onClick={onSignIn}>Sign in again</button>
          ) : (
            <button type="button" onClick={onAnother}>Enter another code</button>
          )}
        </div>
      )}
      {state.snapshot && (
        <table>
          <thead>
            <tr><th>Component</th><th>Version</th><th>Faults</th></tr>
          </thead>
          <tbody>
            {state.snapshot.map((c) => (
              <tr key={c.id}>
                <td>{c.name}</td>
                <td>{c.version}</td>
                <td>
                  {c.faults.length === 0
                    ? 'No faults'
                    : c.faults.map((f) => <div key={f.code}>{f.code} {f.description} ({f.status})</div>)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {state.phase === 'live' && state.snapshot && (
        <form onSubmit={(e) => { e.preventDefault(); send() }}>
          <h2>Live request</h2>
          <label>
            Component
            <select value={component || state.snapshot[0]?.id} onChange={(e) => setComponent(e.target.value)}>
              {state.snapshot.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          </label>
          <label>
            Resource
            <select value={resource} onChange={(e) => setResource(e.target.value)}>
              <option value="faults">Faults</option>
              <option value="data">Data list</option>
              <option value="item">Data item</option>
            </select>
          </label>
          {resource === 'item' && (
            <label>
              Item id
              <input value={item} onChange={(e) => setItem(e.target.value)} required />
            </label>
          )}
          <button type="submit">Send</button>
        </form>
      )}
      {state.exchanges.length > 0 && <h2>Exchanges</h2>}
      {state.exchanges.map((e) => (
        <div key={e.id}>
          <p>GET {e.path} {e.status ?? 'waiting…'}</p>
          {e.body !== undefined && <pre>{JSON.stringify(e.body, null, 2)}</pre>}
        </div>
      ))}
    </div>
  )
}
