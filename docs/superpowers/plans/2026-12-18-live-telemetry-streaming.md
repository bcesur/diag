# Live Telemetry Streaming & Dashboard Implementation Plan

> **Historical note:** Implemented in December 2026. Kept as history; the code and README are current.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add live read-only telemetry streaming (`subscribe` / `sample` / `unsubscribe`) over the existing WebSockets with enriched parked-car OBD-II/UDS signals, apply a `ui-ux-pro-max` Minimalism & Swiss Style dashboard UI with inline SVG sparklines, and update `README.md` and `remote-diagnosis-architecture.html` (removing Open questions).

**Architecture:** Extend the existing JSON WebSocket protocol with `subscribe`, `sample`, and `unsubscribe`. The Go session service validates data-item paths, bounds interval (`>= 500 ms`) and concurrency (`<= 5` streams per session), audits start/stop, and drops excess samples non-blockingly under backpressure. The simulated car runs per-stream tickers over realistic drifting OBD-II/UDS fixture values and cancels all tickers immediately on `unsubscribe`, `end`, `drive`, or disconnect. The React web app displays live stream cards with a 30-sample inline SVG sparkline and zero new npm dependencies.

**Tech Stack:** Go 1.27 (`github.com/coder/websocket`, stdlib `testing`), React 19 + TypeScript + Vite 8 + Vitest 5 + `oxlint`. Zero new dependencies.

**Spec:** [docs/superpowers/specs/2026-12-18-live-telemetry-streaming-design.md](../specs/2026-12-18-live-telemetry-streaming-design.md)

## Global Constraints

- Read-only: `subscribe` is allowed only on data-item paths (`^/sovd/v1/components/[a-z0-9_]+/data/[a-z0-9_]+$`).
- Bounds: `interval_ms` defaults to `1000`, must be `>= 500` and `<= 60000`; max `5` active streams per session.
- Audit: log `stream_started` and `stream_stopped` with `technician`, `sub`, `vin`, `id`, `path`, `interval_ms`; never log individual `sample` frames.
- Backpressure: slow technician reads must drop samples instead of blocking `readCar` or delaying `ended`.
- Safety: `ActionLeavePark` and `ActionEnd` must cancel all active car stream tickers immediately.
- Frontend: `ui-ux-pro-max` Minimalism & Swiss Style tokens, `Fira Sans` / `Fira Code`, `tabular-nums`, `aria-live="polite"`, `:focus-visible`, `prefers-reduced-motion`, zero emojis, zero new npm packages.
- Existing tests (`TestComponentsListsThreeWithVersions`, `TestEngineFaults`, `TestBatteryVoltage`, `TestSnapshotHasFaultsAndVersions`, etc.) must continue to pass.
- Commit messages never contain `Co-Authored-By` or any AI attribution.

## Review Focus

1. **Slow technician stops reading while samples stream.** Excess samples are dropped in the server's bounded channel; when the car sends `end{not_parked}`, `ended` still reaches the technician without deadlocking. Test: Task 2 `TestSlowTechnicianDropsSamplesWithoutBlockingEnd`.
2. **Technician tries to stream a non-data path (`/faults`, `..`) or sub-500ms interval.** Server returns `response` `403` / `400` and nothing reaches the car, while the session stays alive. Test: Task 2 `TestSubscribeRejectsDisallowedPathAndBadInterval`.
3. **Technician opens more than 5 concurrent streams.** The 6th `subscribe` returns `response` `429`; after unsubscribing one, a new stream succeeds. Test: Task 2 `TestSubscribeCapsActiveStreamsAtFive`.
4. **Car leaves Park (`drive`) while streams are active.** All stream tickers cancel immediately, `RunSession` returns `not_parked`, and no goroutines leak under `-race`. Test: Task 3 `TestCarLeaveParkStopsActiveStreams`.
5. **Sparkline receives >30 samples, flat values (`min === max`), or non-numeric strings (`"ok"`, `"open_circuit"`).** History caps at 30 numeric points, flat lines render without `NaN` coordinates, and non-numeric streams omit the sparkline cleanly. Tests: Task 4 `session.test.ts`.

---

## File Structure

```
internal/protocol/protocol.go        Add TypeSubscribe, TypeSample, TypeUnsubscribe, IntervalMS, TS
internal/car/fixture.go              Enrich parked-car OBD-II/UDS fixture + LiveValue(item, tick)
internal/car/sovd_test.go            Tests for new fixture items and LiveValue drift
internal/session/allowlist.go        Add AllowedDataItem(path)
internal/session/allowlist_test.go   TestAllowedDataItem
internal/session/server.go           Subscribe/unsubscribe validation, audit, bounded sample relay
internal/session/server_tech_test.go Streaming round-trip, bounds, 429 cap, backpressure tests
internal/car/car.go                  Per-stream tickers in RunSession + immediate cancel on stop/end
internal/car/car_test.go             Car streaming, 404 unknown item, leave-park cleanup tests
web/index.html                       Load Fira Sans & Fira Code fonts + page title
web/src/index.css                    ui-ux-pro-max Minimalism & Swiss Style tokens & responsive layout
web/src/protocol.ts                  Add interval_ms, ts to Message
web/src/session.ts                   Stream state, startStream, stopStream, sample & error handling
web/src/session.test.ts              Tests for stream state, 30-point cap, non-numeric values, errors
web/src/Sparkline.tsx                Dependency-free inline SVG polyline sparkline
web/src/Login.tsx                    Card layout using design tokens
web/src/CodeEntry.tsx                Card layout using design tokens
web/src/SessionView.tsx              Dashboard layout, Watch/Stop controls, Live streams cards
README.md                            Remove Open questions; document live telemetry streaming
remote-diagnosis-architecture.html   Remove Open questions section & nav link; document streaming
```

---

### Task 1: Protocol streaming types and enriched parked-car fixture

**Files:**
- Modify: `internal/protocol/protocol.go`, `internal/car/fixture.go`, `internal/car/sovd_test.go`

**Interfaces:**
- Produces, in `protocol`:
  - `TypeSubscribe = "subscribe"`, `TypeSample = "sample"`, `TypeUnsubscribe = "unsubscribe"`
  - `Message.IntervalMS int` (`json:"interval_ms,omitempty"`), `Message.TS string` (`json:"ts,omitempty"`)
- Produces, in `car`:
  - `DefaultFixture()` enriched with:
    - `engine`: `coolant_temp` (`88` °C), `engine_speed` (`780` rpm), `short_term_fuel_trim` (`6.5` %), `o2_voltage` (`0.45` V), `cylinder_1_misfire_count` (`0` count)
    - `brakes`: `brake_fluid_level` (`"ok"` `""`), `brake_line_pressure` (`0` bar), `lf_wheel_sensor_status` (`"open_circuit"` `""`)
    - `battery`: `voltage` (`12.4` V), `state_of_charge` (`81` %), `current_draw` (`-8.5` A)
  - `func LiveValue(item DataItem, tick int) any`: returns realistic deterministic drifted value for numeric items (`cylinder_1_misfire_count` increments every 3 ticks; `o2_voltage` oscillates smoothly between `0.15` and `0.85`; `voltage` gently sags/wobbles around base; other `int`/`float64` items gently oscillate around base rounded cleanly), and returns `item.Value` unchanged for strings.

- [ ] **Step 1: Write failing tests in `internal/car/sovd_test.go`**

```go
func TestNewParkedCarSignals(t *testing.T) {
	// GET /sovd/v1/components/engine/data/short_term_fuel_trim → 200, value 6.5, unit "%"
	// GET /sovd/v1/components/brakes/data/lf_wheel_sensor_status → 200, value "open_circuit"
	// GET /sovd/v1/components/battery/data/current_draw → 200, value -8.5, unit "A"
}
func TestLiveValue(t *testing.T) {
	// voltage float64 changes across ticks and stays within [12.0, 12.6]
	// cylinder_1_misfire_count int increases monotonically across ticks 0..9
	// o2_voltage stays within [0.10, 0.90]
	// brake_fluid_level string stays "ok"
}
```

- [ ] **Step 2: Run** `go test ./internal/car/ -run 'TestNewParkedCarSignals|TestLiveValue'`. Expected: FAIL (undefined `LiveValue` / 404).
- [ ] **Step 3: Update** `internal/protocol/protocol.go` and `internal/car/fixture.go`.
- [ ] **Step 4: Run** `go test -race ./internal/car/`. Expected: PASS (including all existing tests).
- [ ] **Step 5: Commit**

```bash
git add internal/protocol/protocol.go internal/car/fixture.go internal/car/sovd_test.go
git commit -m "feat: add streaming protocol types and parked-car OBD-II/UDS fixture"
```

---

### Task 2: Session service streaming relay, bounds, audit, and backpressure

**Files:**
- Modify: `internal/session/allowlist.go`, `internal/session/allowlist_test.go`, `internal/session/server.go`, `internal/session/server_tech_test.go`

**Interfaces:**
- Produces, in `session`:
  - `func AllowedDataItem(path string) bool`: matches `^/sovd/v1/components/[a-z0-9_]+/data/[a-z0-9_]+$`
  - Constants (unexported): `minStreamIntervalMS = 500`, `maxStreamIntervalMS = 60000`, `defaultStreamIntervalMS = 1000`, `maxActiveStreams = 5`, `sampleQueueSize = 16`.
  - In `carConn`: `samples chan protocol.Message` (buffered `sampleQueueSize`, created in `link` alongside a writer goroutine that drains `samples` to `tech` until `sampleDone` is closed) and `subs map[string]string` (`id -> path`) guarded by `s.mu` (or owned exclusively by `relay`, which runs in a single goroutine).

Behaviour:
1. In `relay`, handle `TypeSubscribe`:
   - Reject with `response{id, status: 400, body: {"error":"invalid subscribe"}}` if `m.ID == ""`, duplicate `m.ID`, or `m.IntervalMS` (when non-zero) is `< 500` or `> 60000`.
   - Reject with `response{id, status: 403, body: {"error":"not allowed"}}` and log `stream_denied` if `!AllowedDataItem(m.Path)`.
   - Reject with `response{id, status: 429, body: {"error":"too many streams"}}` if `len(subs) >= 5`.
   - Default `interval := m.IntervalMS; if interval == 0 { interval = 1000 }`.
   - Record `subs[m.ID] = m.Path`, log `stream_started` (`technician`, `sub`, `vin`, `id`, `path`, `interval_ms`), forward `protocol.Message{Type: TypeSubscribe, ID: m.ID, Path: m.Path, IntervalMS: interval}` to `c.ws`.
2. In `relay`, handle `TypeUnsubscribe`:
   - If `m.ID` is in `subs`, delete it, log `stream_stopped` (`technician`, `sub`, `vin`, `id`), and forward `protocol.Message{Type: TypeUnsubscribe, ID: m.ID}` to `c.ws`. (Unknown `id` is a safe no-op.)
3. In `readCar`, handle `tech != nil && m.Type == protocol.TypeSample`:
   - Non-blocking enqueue into `c.samples`: `select { case c.samples <- m: default: }` so a slow technician drops samples instead of blocking `readCar` or `end{reason}`.
   - When `serveTech` exits (or `endTech` runs), stop the sample writer goroutine cleanly (using a `close(sampleStop)` channel protected by `sync.Once`, not closing `samples` while `readCar` might send).

- [ ] **Step 1: Write failing tests** in `allowlist_test.go` and `server_tech_test.go`:

```go
func TestAllowedDataItem(t *testing.T)
func TestSubscribeSampleUnsubscribeRoundTrip(t *testing.T)
func TestSubscribeRejectsDisallowedPathAndBadInterval(t *testing.T)
func TestSubscribeCapsActiveStreamsAtFive(t *testing.T)
func TestSlowTechnicianDropsSamplesWithoutBlockingEnd(t *testing.T)
```

- [ ] **Step 2: Run** `go test ./internal/session/`. Expected: FAIL.
- [ ] **Step 3: Implement** `allowlist.go` and `server.go` streaming support.
- [ ] **Step 4: Run** `go test -race ./internal/session/`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add internal/session
git commit -m "feat: relay bounded telemetry streams with backpressure and audit logs"
```

---

### Task 3: Simulated car live streaming tickers and cleanup

**Files:**
- Modify: `internal/car/car.go`, `internal/car/car_test.go`

**Interfaces:**
- Consumes: Task 1 `protocol.TypeSubscribe`, `TypeSample`, `TypeUnsubscribe`, `car.LiveValue`.
- Behaviour in `RunSession`:
  - Keep `streams := map[string]context.CancelFunc{}` and a `stopAll` helper called on `defer`, `ActionEnd`, `ActionLeavePark`, and `TypeEnded`.
  - On `TypeSubscribe`: look up `{component}` and `{item}` from `m.Path` (`/sovd/v1/components/{component}/data/{item}`) in `c.Fixture`. If missing, send `response{id: m.ID, status: 404, body: {"error":"not found"}}`. Otherwise cancel any prior stream with `m.ID`, default `interval` to `1000ms` if `<= 0`, start a goroutine with `time.NewTicker(interval)` (emitting an initial sample immediately at tick 0, then on each tick) sending `protocol.Message{Type: TypeSample, ID: m.ID, TS: time.Now().UTC().Format(time.RFC3339), Body: json({"id", "value": LiveValue(item, tick), "unit"})}` with `writeTimeout`.
  - On `TypeUnsubscribe`: cancel and delete `streams[m.ID]`.

- [ ] **Step 1: Write failing tests** in `internal/car/car_test.go`:

```go
func TestCarStreamsSamplesAndStopsOnUnsubscribe(t *testing.T)
func TestCarStreamUnknownItemReturns404(t *testing.T)
func TestCarLeaveParkStopsActiveStreams(t *testing.T)
```

- [ ] **Step 2: Run** `go test ./internal/car/`. Expected: FAIL.
- [ ] **Step 3: Implement** stream lifecycle in `internal/car/car.go`.
- [ ] **Step 4: Run** `go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add internal/car/car.go internal/car/car_test.go
git commit -m "feat: emit live telemetry samples in simulated car with park-leave cleanup"
```

---

### Task 4: Frontend protocol and stream state reducer

**Files:**
- Modify: `web/src/protocol.ts`, `web/src/session.ts`, `web/src/session.test.ts`

**Interfaces:**
- Produces, in `web/src/protocol.ts`:
  - `Message.interval_ms?: number`, `Message.ts?: string`
- Produces, in `web/src/session.ts`:
  - `export const MAX_STREAM_HISTORY = 30`
  - `export const MAX_STREAMS = 5`
  - `export interface Stream { id: string; path: string; intervalMs: number; value?: unknown; unit?: string; ts?: string; history: number[]; error?: string }`
  - `SessionState.streams: Stream[]` (initialized to `[]` in `initialState`)
  - `export function startStream(s: SessionState, id: string, path: string, intervalMs: number): SessionState`
  - `export function stopStream(s: SessionState, id: string): SessionState`
  - In `reduce`:
    - `sample`: update matching stream's `value`, `unit`, `ts`; if `typeof value === 'number'`, append to `history` keeping the last `MAX_STREAM_HISTORY` (`30`) numbers.
    - `response`: if `m.id` matches a stream and `(m.status ?? 0) >= 400`, store the error message on that stream (so the UI shows why a watch failed, e.g. 404/429).

- [ ] **Step 1: Write failing tests** in `web/src/session.test.ts`:
  - `startStream` + `sample` updates value/unit/ts and appends numeric history
  - `sample` caps numeric history at 30 points
  - `sample` with string value (`"open_circuit"`) updates value/ts without adding to numeric `history`
  - `stopStream` removes the stream
  - error `response` (404/429) for a stream id sets `stream.error`

- [ ] **Step 2: Run** `npm --prefix web test`. Expected: FAIL.
- [ ] **Step 3: Implement** `web/src/protocol.ts` and `web/src/session.ts`.
- [ ] **Step 4: Run** `npm --prefix web test`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add web/src/protocol.ts web/src/session.ts web/src/session.test.ts
git commit -m "feat: add live stream state and 30-sample ring buffer to web app"
```

---

### Task 5: Dashboard UI (`ui-ux-pro-max` Minimalism & Swiss Style) and inline SVG sparkline

**Files:**
- Create: `web/src/Sparkline.tsx`
- Modify: `web/index.html`, `web/src/index.css`, `web/src/Login.tsx`, `web/src/CodeEntry.tsx`, `web/src/SessionView.tsx`

**Interfaces:**
- `Sparkline({ values, label }: { values: number[]; label: string })`:
  - Renders nothing when `values.length < 2`.
  - Renders `<svg className="sparkline" viewBox="0 0 120 28" role="img" aria-label={label}>` with a `<polyline>` normalized across `[min, max]` (flat centered line at `y = 14` when `min === max`) and a terminal `<circle>` on the latest point.
- Design system (`ui-ux-pro-max` Minimalism & Swiss Style, density 8/10):
  - `web/index.html`: `<title>Remote Diagnosis</title>` + Google Fonts link for `Fira Sans` (400, 500, 600, 700) and `Fira Code` (400, 500, 600).
  - `web/src/index.css`: CSS custom properties (`--color-primary: #1E40AF`, `--color-secondary: #3B82F6`, `--color-accent: #D97706`, `--color-destructive: #DC2626`, `--color-bg: #F8FAFC`, `--color-card: #FFFFFF`, `--color-fg: #0F172A`, `--color-muted: #E9EEF6`, `--color-muted-fg: #475569`, `--color-border: #DBEAFE`), 8px spacing scale, `tabular-nums` for values/codes/timestamps, `:focus-visible` ring, `prefers-reduced-motion` media query, responsive grid down to `375px`, `cursor: pointer` on buttons, zero emojis.
  - `web/src/Login.tsx` & `web/src/CodeEntry.tsx`: centered `.card` container with crisp form hierarchy.
  - `web/src/SessionView.tsx`:
    - Header bar with VIN (`Fira Code`), technician name, phase badge, and **Leave session** button.
    - Fault snapshot card with status badges (`confirmed` red, `pending` amber, `No faults` muted).
    - Live request card: Component select, Resource select, Item id input (with `<datalist>` suggestions from common signals or free input), Interval select (`500 ms`, `1000 ms`, `2000 ms`) + **Watch** button when `resource === 'item'` (disabled when 5 active streams exist or path already watched).
    - Live streams card (`aria-live="polite"`): one row per stream showing label, tabular latest value + unit, `<Sparkline />`, formatted time, inline error if any, and **Stop** button (sends `unsubscribe` and calls `stopStream`).
    - Exchanges card below.

- [ ] **Step 1: Implement** `web/index.html`, `web/src/index.css`, `web/src/Sparkline.tsx`, `web/src/Login.tsx`, `web/src/CodeEntry.tsx`, and `web/src/SessionView.tsx`.
- [ ] **Step 2: Run** `npm --prefix web run lint && npm --prefix web test && npm --prefix web run build`. Expected: `0` warnings, `0` errors, all tests PASS, build succeeds.
- [ ] **Step 3: Commit**

```bash
git add web
git commit -m "feat: add live stream cards, SVG sparklines, and Swiss dashboard styling"
```

---

### Task 6: Update `README.md` and `remote-diagnosis-architecture.html`

**Files:**
- Modify: `README.md`, `remote-diagnosis-architecture.html`

- [ ] **Step 1: Update `README.md`**:
  - Remove `- [Open questions](#open-questions)` from the Table of Contents and delete the entire `## Open questions` section.
  - Update the intro, sequence diagram (`loop live, repeats` noting on-demand SOVD requests and live telemetry streams `subscribe` / `sample` / `unsubscribe`), security bullets, and "What the prototype needs" / "Run the PoC" to mention live telemetry streaming alongside on-demand requests.
- [ ] **Step 2: Update `remote-diagnosis-architecture.html`**:
  - Remove `<a href="#questions">Open questions</a>` from `<nav>` and delete `<section class="band" id="questions">...</section>`.
  - Update the overview/sequence/prototype copy and SVG labels to stay in sync with `README.md`.
- [ ] **Step 3: Verify** full Go + web suite (`go test -race -count=1 ./...`, `go build ./...`, `npm --prefix web run lint && npm --prefix web test && npm --prefix web run build`).
- [ ] **Step 4: Commit**

```bash
git add README.md remote-diagnosis-architecture.html
git commit -m "docs: remove open questions and document live telemetry streaming"
```
