# Realistic Inline-4 Engine Simulation & Live Cutaway View Design

> **Historical note:** Implemented in December 2026. Kept as history; the code and README are current.

**Date:** 2026-12-18
**Status:** Implemented (historical design doc)

## Intent & Why

Make the remote diagnosis PoC feel like a real workshop engine inspection: simulate an inline-4 engine where individual cylinders may or may not misfire in realistic intermittent bursts (with coupled RPM stumbles, fuel-trim compensation, and O2 sensor response), let the operator toggle misfires live from `cmd/car`, and display a technical inline-4 SVG engine cutaway in the technician web app.

## Goals, Non-Goals & Anti-Goals

- **Goals:**
  - Thread-safe inline-4 `EngineSim` (Cylinders 1–4, firing order `1-3-4-2`) with per-cylinder misfire toggles, realistic intermittent bursts (not fixed periodic increments), and coupled physical effects on `engine_speed`, `short_term_fuel_trim`, and `o2_voltage`.
  - Live `cmd/car` console commands that work mid-session (`misfire <1-4> on|off`, `misfire clear`) and show active misfiring cylinders in `status`.
  - Expose `/sovd/v1/components/engine/data/live_engine` as one atomic SOVD data item (using only 1 of the session service's 5 stream slots) while keeping scalar items (`cylinder_1_misfire_count` .. `cylinder_4_misfire_count`, `engine_speed`, `coolant_temp`, `short_term_fuel_trim`, `o2_voltage`) backed by the same `EngineSim`.
  - Build a clean, dependency-free technical inline-4 SVG cutaway (`EngineView.tsx`) matching the existing `ui-ux-pro-max` Minimalism & Swiss Style console tokens, with one-click **Watch engine / Stop** control, per-cylinder `MISFIRE` / `OK` status badges, firing-order highlight, and live RPM / coolant / fuel-trim / O2 readouts.
- **Non-Goals:**
  - No 3D WebGL engine, no new Go or npm dependencies, no relaxing the session service's 5-stream cap or read-only allowlist.
- **Anti-Goals:**
  - Never rely on color alone for misfire state; respect `prefers-reduced-motion`; keep all existing Go and web tests green.

## Approaches Considered

1. **Option A (Selected): Shared `EngineSim` + single composite `live_engine` stream + inline-4 SVG cutaway.**
   - All 4 cylinders + RPM, coolant, fuel trim, and O2 arrive together in one `sample` frame (`500 ms`), using 1 of the 5 allowed streams so RPM stumbles and cylinder misfire flashes stay synchronized.
2. **Option B (Rejected): 7 separate scalar streams, raising `maxActiveStreams` to 10.**
   - Sends 7× more frames, desynchronizes RPM from cylinder counters, and weakens the server's 5-stream cap.

## Design Decisions

### 1. Car Engine Simulator (`internal/car/engine.go`, `internal/car/fixture.go`, `internal/car/car.go`, `cmd/car/main.go`)
- `type CylinderState struct { ID int; Misfires int; Misfiring bool }` (JSON `id`, `misfires`, `misfiring`).
- `type EngineSnapshot struct { FiringOrder []int; ActiveCylinder int; RPM int; CoolantTemp float64; ShortTermFuelTrim float64; O2Voltage float64; Cylinders [4]CylinderState }` (JSON snake_case).
- `type EngineSim struct` (mutex-protected):
  - `NewEngineSim()` starts with Cylinder 1 fault enabled (`faults[0] = true`, matching `P0301`) and Cylinders 2–4 healthy (`false`).
  - `SetMisfire(cyl int, on bool) error` (validates `1..4`) and `ClearMisfires()` (disables all 4 and keeps or resets? Disables active faults; `ResetCounters()` optional — clearing faults stops new misfires immediately while keeping cumulative count visible, or `misfire clear` disables all 4 faults so `misfiring` becomes `false` and RPM/fuel trim stabilize).
  - `Step() EngineSnapshot` advances the firing cycle (`1 → 3 → 4 → 2`):
    - For each cylinder with fault enabled, an intermittent burst pattern (deterministic pseudo-random / burst cadence so some ticks fire cleanly and bursts of 1–3 misfires occur naturally) decides whether `misfiring` is true this tick and increments `misfires`.
    - Coupled readings: healthy idle RPM ~`780 ± 8 rpm`, drops `45–75 rpm` per misfiring cylinder (`~710–735 rpm` stumble); healthy `short_term_fuel_trim` settles toward `0.0 ± 0.8%`, climbs `+4.5%` to `+9.5%` while misfiring; `o2_voltage` oscillates `0.15–0.85 V` and dips toward `0.15–0.25 V` on misfire (unburned oxygen); `coolant_temp` drifts gently around `88.0 °C`.
  - `Car.Engine *EngineSim` (if `nil`, `RunSession` creates a default `NewEngineSim()`). `cmd/car` owns one `*EngineSim`, passes it into `Car`, and mutates it live via `misfire <1-4> on|off` and `misfire clear` even while a session is running (mutex-safe!).
  - `DefaultFixture()` adds `cylinder_2_misfire_count`, `cylinder_3_misfire_count`, `cylinder_4_misfire_count`, and `live_engine` to `engine.Data`.
  - When streaming `/sovd/v1/components/engine/data/live_engine`, `streamItem` calls `engine.Step()` and sends `{"id":"live_engine","value":snap,"unit":""}`. Scalar engine items (`engine_speed`, `cylinder_N_misfire_count`, etc.) read from `engine.Current()` when `engine != nil`.

### 2. Web UI (`web/src/EngineView.tsx`, `web/src/SessionView.tsx`, `web/src/index.css`)
- **Component:** `EngineView` receives the `live_engine` stream (if active), `isLive`, `onWatch`, `onStop`, and `canWatch`.
- **Visual design (`ui-ux-pro-max` Minimalism & Swiss Style):**
  - Clean technical SVG schematic of an inline-4 block (`viewBox="0 0 520 190"`): intake rail, 4 numbered cylinder chambers (`CYL 1`..`CYL 4`) with piston/spark plug glyphs, firing order indicator (`1-3-4-2`), and exhaust manifold.
  - Cylinder state uses both color and text:
    - Active misfire (`misfiring === true`): danger border/fill (`--color-danger` / `--color-danger-bg`), `MISFIRE` label, and bold tabular count.
    - Historical misfires (`misfires > 0`, currently firing OK): warning border (`--color-warning`) with `INTERMITTENT` / count.
    - Healthy (`misfires === 0`): neutral/success styling with `OK` label and subtle highlight on the current firing cylinder (static under `prefers-reduced-motion`).
  - Right-hand telemetry strip (`tabular-nums`): RPM (with `STUMBLE` badge when `< 750`), Coolant temp, Short-term fuel trim, O2 sensor voltage, and live timestamp.
  - One-click **Watch engine** button subscribes to `/sovd/v1/components/engine/data/live_engine` at `500 ms` (using 1 stream slot); **Stop** unsubscribes. `live_engine` renders in `EngineView` instead of raw JSON in the generic `Live streams` row list.
