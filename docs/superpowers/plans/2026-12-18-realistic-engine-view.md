# Realistic Inline-4 Engine Simulation & Live Cutaway View Plan

> **Historical note:** Implemented in December 2026. Kept as history; the code and README are current.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a thread-safe inline-4 engine simulator with intermittent per-cylinder misfire bursts, coupled RPM/fuel-trim/O2 physics, live `cmd/car` misfire commands, and a technical SVG inline-4 engine cutaway view in the technician web app.

**Architecture:** `internal/car/engine.go` owns a mutex-guarded `EngineSim` (Cylinders 1–4, firing order `1-3-4-2`) shared between `cmd/car` console commands and `car.RunSession`. Streaming `/sovd/v1/components/engine/data/live_engine` calls `EngineSim.Step()` to emit all 4 cylinders and coupled engine metrics in one atomic `sample` frame (using 1 of the session service's 5 stream slots). `web/src/EngineView.tsx` renders an accessible, Swiss-style inline-4 SVG cutaway and telemetry strip with a one-click **Watch engine / Stop** control.

**Tech Stack:** Go 1.27 (stdlib only, existing `coder/websocket`), React 19 + TypeScript + Vite 8 + Vitest 5 + `oxlint`. Zero new dependencies.

**Spec:** [docs/superpowers/specs/2026-12-18-realistic-engine-view-design.md](../specs/2026-12-18-realistic-engine-view-design.md)

## Global Constraints

- Server stream cap (`maxActiveStreams = 5`) and read-only `AllowedDataItem` remain unchanged.
- `EngineSim` must be safe for concurrent calls (`go test -race ./...`) while `cmd/car` toggles misfires mid-session.
- Existing tests (`TestComponentsListsThreeWithVersions`, `TestEngineFaults`, `TestBatteryVoltage`, `TestNewParkedCarSignals`, `TestLiveValue`, etc.) must stay green.
- Frontend uses existing `ui-ux-pro-max` Minimalism & Swiss Style CSS tokens, `tabular-nums`, text+color status labels (`MISFIRE` / `INTERMITTENT` / `OK`), `prefers-reduced-motion`, zero emojis, zero new npm packages.
- Commit messages never contain `Co-Authored-By` or any AI attribution.

## Review Focus

1. **Toggling `misfire <1-4> on|off` or `misfire clear` in `cmd/car` while `live_engine` is actively streaming.** Must be race-free under `-race` and reflect on the next sample without restarting the session. Test: Task 2 `TestCarLiveEngineStreamReflectsLiveMisfireToggle`.
2. **All cylinders healthy (`ClearMisfires`).** Zero new misfires occur, `misfiring` is `false` for all 4 cylinders, RPM stays steady around ~780 rpm, and fuel trim stays near `0%`. Test: Task 1 `TestEngineSimHealthyVsMisfire`.
3. **Intermittent misfire burst realism.** An enabled cylinder does NOT misfire on 100% of ticks (some ticks fire cleanly, bursts occur intermittently) and couples to an RPM dip and O2 drop when `misfiring == true`. Test: Task 1 `TestEngineSimIntermittentBurstsAndCoupledPhysics`.
4. **Invalid cylinder numbers (`0`, `5`, `"abc"`) in `SetMisfire` / `cmd/car`.** Rejected cleanly with an error/usage message, never panicking or indexing out of bounds. Test: Task 1 `TestEngineSimInvalidCylinder`.
5. **Filtering `live_engine` out of generic `Live streams` list while still counting it toward `MAX_STREAMS` (`5`).** `EngineView` renders `live_engine`, `activeStreamCount` still counts it so total active streams cannot exceed 5, and `Stop` unsubscribes cleanly. Test: Task 3 `session.test.ts` + `oxlint`/`tsc`/`vitest`.

---

## File Structure

```
internal/car/engine.go        EngineSim, CylinderState, EngineSnapshot, intermittent burst & coupled physics
internal/car/engine_test.go   Unit tests for EngineSim (healthy, intermittent bursts, coupled physics, bounds, race)
internal/car/fixture.go       Add cylinder_2..4_misfire_count and live_engine to engine Data
internal/car/car.go           Car.Engine *EngineSim, streamItem reads EngineSim for live_engine & engine scalars
internal/car/car_test.go      TestCarLiveEngineStreamReflectsLiveMisfireToggle
cmd/car/main.go               Live misfire <1-4> on|off, misfire clear, and status showing misfiring cylinders
web/src/EngineView.tsx        Technical inline-4 SVG cutaway, cylinder states, telemetry strip, Watch/Stop
web/src/SessionView.tsx       Mount EngineView, hide live_engine from generic stream rows while sharing stream cap
web/src/index.css             Swiss-style styles for .engine-panel, .engine-svg, .engine-metrics, cylinder states
web/src/session.test.ts       Tests for live_engine structured sample payload in stream state
```

---

### Task 1: Thread-safe `EngineSim` and enriched `engine` fixture items

**Files:**
- Create: `internal/car/engine.go`, `internal/car/engine_test.go`
- Modify: `internal/car/fixture.go`

**Interfaces:**
- Produces, in `car`:
  - `type CylinderState struct { ID int \`json:"id"\`; Misfires int \`json:"misfires"\`; Misfiring bool \`json:"misfiring"\` }`
  - `type EngineSnapshot struct { FiringOrder []int \`json:"firing_order"\`; ActiveCylinder int \`json:"active_cylinder"\`; RPM int \`json:"rpm"\`; CoolantTemp float64 \`json:"coolant_temp"\`; ShortTermFuelTrim float64 \`json:"short_term_fuel_trim"\`; O2Voltage float64 \`json:"o2_voltage"\`; Cylinders [4]CylinderState \`json:"cylinders"\` }`
  - `func NewEngineSim() *EngineSim`: Cylinder 1 misfire enabled by default (`faults[0] = true`), Cylinders 2–4 healthy.
  - `func (e *EngineSim) SetMisfire(cyl int, on bool) error`: validates `1 <= cyl <= 4`.
  - `func (e *EngineSim) ClearMisfires()`: sets all 4 faults to `false`.
  - `func (e *EngineSim) FaultyCylinders() []int`: returns sorted 1-based cylinder numbers currently configured to misfire.
  - `func (e *EngineSim) Step() EngineSnapshot`: advances tick & firing order (`1, 3, 4, 2`), applies deterministic intermittent burst pattern per faulty cylinder (fires cleanly on some ticks, misfires in bursts of 1–2 ticks on others), computes coupled RPM (`~780` healthy, drops `~55` per misfiring cylinder), short-term fuel trim (`~0%` healthy, `+5%..+9%` when misfiring), O2 voltage (`0.15..0.85 V`, dips `~0.18 V` on misfire), and coolant temp (`~88.0 °C`), and stores the latest snapshot.
  - `func (e *EngineSim) Current() EngineSnapshot`: returns latest snapshot without advancing.
  - `DefaultFixture()`: adds `cylinder_2_misfire_count`, `cylinder_3_misfire_count`, `cylinder_4_misfire_count` (all `0 count`) and `live_engine` to `engine.Data`.

- [ ] **Step 1: Write failing tests** in `internal/car/engine_test.go`:
  - `TestEngineSimInvalidCylinder` (`SetMisfire(0, true)` and `SetMisfire(5, true)` return error)
  - `TestEngineSimHealthyVsMisfire` (`ClearMisfires()` → 20 steps have 0 misfires, `Misfiring == false` for all 4, RPM in `[760, 800]`, fuel trim in `[-2, 2]`)
  - `TestEngineSimIntermittentBurstsAndCoupledPhysics` (default Cyl 1 enabled → over 30 steps, Cyl 1 has both `Misfiring == true` and `Misfiring == false` ticks, `Misfires > 0`, Cyl 2–4 stay at `0`, and ticks with `Misfiring == true` have lower RPM and higher fuel trim than healthy ticks)
  - `TestEngineSimMultiCylinder` (`SetMisfire(3, true)` → both Cyl 1 and Cyl 3 accumulate misfires while Cyl 2 and 4 stay at `0`)
- [ ] **Step 2: Run** `go test ./internal/car/ -run TestEngineSim`. Expected: FAIL (undefined `NewEngineSim`).
- [ ] **Step 3: Implement** `internal/car/engine.go` and update `internal/car/fixture.go`.
- [ ] **Step 4: Run** `go test -race ./internal/car/`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add internal/car/engine.go internal/car/engine_test.go internal/car/fixture.go
git commit -m "feat: add thread-safe inline-4 EngineSim with intermittent misfire physics"
```

---

### Task 2: Wire `EngineSim` into `car.RunSession` and live `cmd/car` console commands

**Files:**
- Modify: `internal/car/car.go`, `internal/car/car_test.go`, `cmd/car/main.go`

**Interfaces:**
- Consumes: Task 1 `EngineSim`, `NewEngineSim`, `EngineSnapshot`.
- Produces:
  - `Car.Engine *EngineSim` (optional; `RunSession` defaults to `NewEngineSim()` if nil).
  - In `streamItem`: when `item.ID == "live_engine"`, emit `engine.Step()`; for `cylinder_1..4_misfire_count`, `engine_speed`, `coolant_temp`, `short_term_fuel_trim`, `o2_voltage`, read from `engine.Current()` (or `engine.Step()` when no `live_engine` stream is active, keeping `LiveValue` fallback for non-engine items like `battery/voltage`).
  - In `cmd/car/main.go`:
    - Create `engine := car.NewEngineSim()` and attach to `c.Engine`.
    - Add commands (allowed both idle and during an active session!):
      - `misfire <1-4> on|off`
      - `misfire clear`
    - Update `status` output to include active misfiring cylinders (e.g. `misfire: [1]` or `misfire: none`).
    - Update unknown-command help text to include `misfire <1-4> on|off, misfire clear`.

- [ ] **Step 1: Write failing test** in `internal/car/car_test.go`:
  - `TestCarLiveEngineStreamReflectsLiveMisfireToggle`: start `RunSession` with an `EngineSim`, subscribe to `/sovd/v1/components/engine/data/live_engine` at `500 ms`, read a sample verifying `cylinders` length 4, call `engine.SetMisfire(3, true)` and `engine.SetMisfire(1, false)` **while streaming**, wait for subsequent samples, and verify `cylinders[2].misfires` increases (or `engine.FaultyCylinders()` is `[3]`).
- [ ] **Step 2: Run** `go test ./internal/car/ -run TestCarLiveEngineStreamReflectsLiveMisfireToggle`. Expected: FAIL.
- [ ] **Step 3: Implement** `internal/car/car.go` and `cmd/car/main.go`.
- [ ] **Step 4: Run** `go test -race -count=1 ./... && go build ./...`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add internal/car/car.go internal/car/car_test.go cmd/car/main.go
git commit -m "feat: wire live_engine stream and live misfire commands into car simulator"
```

---

### Task 3: Inline-4 SVG `EngineView` and `SessionView` integration

**Files:**
- Create: `web/src/EngineView.tsx`
- Modify: `web/src/SessionView.tsx`, `web/src/index.css`, `web/src/session.test.ts`

**Interfaces:**
- `export const LIVE_ENGINE_PATH = '/sovd/v1/components/engine/data/live_engine'`
- `export interface CylinderState { id: number; misfires: number; misfiring: boolean }`
- `export interface EngineSnapshot { firing_order: number[]; active_cylinder: number; rpm: number; coolant_temp: number; short_term_fuel_trim: number; o2_voltage: number; cylinders: CylinderState[] }`
- `EngineView({ stream, isLive, canWatch, onWatch, onStop })`:
  - Renders a `.card` section with header `"Engine live view"` (`Inline-4 · Firing order 1-3-4-2`) and a **Watch engine** / **Stop** button.
  - Renders a clean technical inline-4 SVG cutaway (`viewBox="0 0 520 190"`, `role="img"`, descriptive `aria-label`): intake manifold bar at top, 4 numbered cylinder chambers (`CYL 1`..`CYL 4`) with spark-plug + piston glyphs, exhaust manifold at bottom.
  - Each cylinder displays both visual state and explicit text label:
    - `misfiring`: danger stroke/fill + `MISFIRE` badge + tabular count
    - `misfires > 0 && !misfiring`: warning stroke + `INTERMITTENT` badge + tabular count
    - `misfires === 0`: success/neutral + `OK` badge + `0 cnt`
    - Active firing cylinder gets a subtle ring/highlight (static under `prefers-reduced-motion`).
  - Right-hand telemetry strip (`tabular-nums`): RPM (with `STUMBLE` tag when `< 750`), Coolant temp (`°C`), Short-term fuel trim (`%`), O2 sensor (`V`), and last update time.
  - In `SessionView.tsx`:
    - Mount `<EngineView />` right after the Fault snapshot card when `state.snapshot` is present.
    - Exclude `LIVE_ENGINE_PATH` from the generic `Live streams` row list (so it doesn't show raw `[object Object]`), while keeping it in `state.streams` so `activeStreamCount` still respects `MAX_STREAMS` (`5`).

- [ ] **Step 1: Add test** in `web/src/session.test.ts` verifying a `sample` for `live_engine` stores the structured `EngineSnapshot` object in `stream.value` without polluting numeric `history`.
- [ ] **Step 2: Implement** `web/src/EngineView.tsx`, `web/src/SessionView.tsx`, and `web/src/index.css`.
- [ ] **Step 3: Run** `npm --prefix web run lint && npm --prefix web test && npm --prefix web run build` and `go test -race -count=1 ./...`. Expected: `0` warnings, `0` errors, all tests PASS.
- [ ] **Step 4: Commit**

```bash
git add web/src/EngineView.tsx web/src/SessionView.tsx web/src/index.css web/src/session.test.ts
git commit -m "feat: add realistic inline-4 SVG EngineView with live misfire visualization"
```
