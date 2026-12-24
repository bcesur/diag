import type { Stream } from './session'

export const LIVE_ENGINE_PATH = '/sovd/v1/components/engine/data/live_engine'

export interface CylinderState {
  id: number
  misfires: number
  misfiring: boolean
  faulty?: boolean
}

export interface EngineSnapshot {
  firing_order: number[]
  active_cylinder: number
  rpm: number
  coolant_temp: number
  short_term_fuel_trim: number
  o2_voltage: number
  cylinders: CylinderState[]
}

function asEngineSnapshot(v: unknown): EngineSnapshot | undefined {
  if (!v || typeof v !== 'object') return undefined
  const s = v as Partial<EngineSnapshot>
  if (!Array.isArray(s.cylinders) || s.cylinders.length !== 4 || typeof s.rpm !== 'number') return undefined
  return s as EngineSnapshot
}

function formatTime(ts?: string): string {
  if (!ts) return '—'
  const d = new Date(ts)
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleTimeString([], { hour12: false })
}

const DEFAULT_CYLINDERS: CylinderState[] = [
  { id: 1, misfires: 0, misfiring: false, faulty: false },
  { id: 2, misfires: 0, misfiring: false, faulty: false },
  { id: 3, misfires: 0, misfiring: false, faulty: false },
  { id: 4, misfires: 0, misfiring: false, faulty: false },
]

export default function EngineView({
  stream,
  isLive,
  canWatch,
  onWatch,
  onStop,
}: {
  stream?: Stream
  isLive: boolean
  canWatch: boolean
  onWatch: () => void
  onStop: (id: string, hasError: boolean) => void
}) {
  const snap = asEngineSnapshot(stream?.value)
  const cylinders = snap?.cylinders ?? DEFAULT_CYLINDERS
  const activeCyl = snap?.active_cylinder ?? 0
  const misfiringIds = cylinders.filter((c) => c.misfiring).map((c) => c.id)
  const summary = !snap
    ? 'Inline-4 engine cutaway, not streaming'
    : misfiringIds.length > 0
      ? `Inline-4 engine at ${snap.rpm} rpm, misfire on cylinder ${misfiringIds.join(', ')}`
      : `Inline-4 engine at ${snap.rpm} rpm, all four cylinders firing normally`

  return (
    <section className="card">
      <div className="engine-head">
        <div>
          <h2>Engine live view</h2>
          <p className="stream-meta">
            Inline-4 · Firing order {(snap?.firing_order ?? [1, 3, 4, 2]).join('-')}
            {stream?.ts && ` · ${formatTime(stream.ts)}`}
          </p>
        </div>
        {isLive &&
          (stream ? (
            <button type="button" className="secondary" onClick={() => onStop(stream.id, Boolean(stream.error))}>
              {stream.error ? 'Dismiss' : 'Stop engine'}
            </button>
          ) : (
            <button type="button" onClick={onWatch} disabled={!canWatch}>
              Watch engine
            </button>
          ))}
      </div>

      {stream?.error && (
        <p role="alert" style={{ marginBottom: '0.75rem' }}>
          {stream.error}
        </p>
      )}

      <div className="engine-grid">
        <svg className="engine-svg" viewBox="0 0 520 192" role="img" aria-label={summary}>
          {/* Intake manifold */}
          <rect x="20" y="10" width="480" height="16" rx="4" className="eng-manifold" />
          <text x="32" y="21" className="eng-rail-label">INTAKE MANIFOLD</text>

          {/* Exhaust manifold */}
          <rect x="20" y="166" width="480" height="16" rx="4" className="eng-manifold" />
          <text x="32" y="177" className="eng-rail-label">EXHAUST MANIFOLD · O2</text>

          {cylinders.map((c, idx) => {
            const x = 24 + idx * 120
            const isFiring = activeCyl === c.id
            const isFaulty = Boolean(c.faulty)
            const stateClass = c.misfiring
              ? 'cyl-misfire'
              : isFaulty
                ? 'cyl-intermittent'
                : 'cyl-ok'
            const badge = c.misfiring ? 'MISFIRE' : isFaulty ? 'INTERMITTENT' : snap ? 'OK' : 'IDLE'
            // Piston stroke offset by firing phase (1&4 paired, 2&3 paired), kept clear of the count label
            const pistonY = (idx === 0 || idx === 3) === (activeCyl === 1 || activeCyl === 4) ? 88 : 104

            return (
              <g key={c.id} className={`cyl ${stateClass}${isFiring ? ' cyl-firing' : ''}`}>
                {/* Intake & exhaust runners */}
                <line x1={x + 42} y1="26" x2={x + 42} y2="38" className="eng-runner" />
                <line x1={x + 70} y1="154" x2={x + 70} y2="166" className="eng-runner" />

                {/* Cylinder wall */}
                <rect x={x} y="38" width="112" height="116" rx="8" className="cyl-box" />

                {/* Spark plug & combustion zone */}
                <line x1={x + 56} y1="32" x2={x + 56} y2="48" className="eng-plug" />
                <circle cx={x + 56} cy="52" r="4" className="cyl-spark" />

                {/* Piston */}
                <rect x={x + 22} y={pistonY} width="68" height="14" rx="3" className="eng-piston" />
                <line x1={x + 56} y1={pistonY + 14} x2={x + 56} y2="132" className="eng-rod" />

                {/* Labels */}
                <text x={x + 56} y="70" textAnchor="middle" className="cyl-title">CYL {c.id}</text>
                <text x={x + 56} y="83" textAnchor="middle" className="cyl-badge">{badge}</text>
                <text x={x + 56} y="148" textAnchor="middle" className="cyl-count">{c.misfires} cnt</text>
              </g>
            )
          })}
        </svg>

        <dl className="engine-metrics">
          <div>
            <dt>Engine speed</dt>
            <dd className="mono">
              {snap ? `${snap.rpm} rpm` : '—'}
              {snap && snap.rpm < 750 && <span className="tag confirmed">Stumble</span>}
            </dd>
          </div>
          <div>
            <dt>Coolant temp</dt>
            <dd className="mono">{snap ? `${snap.coolant_temp.toFixed(1)} °C` : '—'}</dd>
          </div>
          <div>
            <dt>Short-term fuel trim</dt>
            <dd className="mono">
              {snap ? `${snap.short_term_fuel_trim >= 0 ? '+' : ''}${snap.short_term_fuel_trim.toFixed(1)} %` : '—'}
            </dd>
          </div>
          <div>
            <dt>O2 sensor</dt>
            <dd className="mono">{snap ? `${snap.o2_voltage.toFixed(2)} V` : '—'}</dd>
          </div>
        </dl>
      </div>
    </section>
  )
}
