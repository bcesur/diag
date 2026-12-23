# Live Telemetry Streaming & Dashboard Design

> **Historical note:** Implemented in December 2026. Kept as history; the code and README are current.

**Date:** 2026-12-18
**Status:** Implemented (historical design doc)

## Intent & Why

Extend the remote diagnosis PoC from on-demand request/response to live telemetry streaming over the existing WebSockets, so a workshop technician can watch parked-car OBD-II/UDS signals (such as misfire counters, fuel trim, O2 voltage, and 12 V battery sag) update in real time without polling manually. At the same time, bring the technician web UI in line with a clean, high-contrast dashboard structure (`ui-ux-pro-max` Minimalism & Swiss Style) and update `README.md` and `remote-diagnosis-architecture.html` (including removing the Open questions section).

## Goals, Non-Goals & Anti-Goals

- **Goals:**
  - Multiplex live data subscriptions (`subscribe` / `sample` / `unsubscribe`) over the existing car and technician WebSockets.
  - Enforce read-only data-item allowlisting, a minimum sample interval (`500 ms`), a max concurrent streams cap (`5` per session), audit logging on start/stop, and non-blocking sample drop under backpressure.
  - Enrich the simulated parked-car fixture with realistic OBD-II/UDS signals tied to `P0301`, `C0035`, and 12 V battery load, with subtle live drift during streams.
  - Display up to 5 simultaneous live streams with latest value, timestamp, Stop control, and an inline SVG sparkline (30-sample ring buffer) using zero new npm dependencies.
  - Remove the Open questions section from `README.md` and `remote-diagnosis-architecture.html` and document live streaming in both.
- **Non-Goals:**
  - No external charting library, no persistence/database, no write operations, no multi-instance pub/sub.
- **Anti-Goals:**
  - Slow browser reads or stalled sample writes must never delay `end{not_parked}` / `ActionLeavePark` or grow memory unboundedly.
  - Existing PoC tests (`TestBatteryVoltage`, `TestComponentsListsThreeWithVersions`, etc.) must stay green.

## Approaches Considered

1. **Option A (Selected): Live stream cards + inline SVG sparkline + enriched parked-car fixture.**
   - Reuses the existing WebSocket relay with 3 new message types, a 15-line dependency-free `<svg><polyline>` sparkline over a 30-sample ring buffer, and subtle automatic drift on numeric readings.
   - *Trade-off:* ~40 lines more UI code than plain text, zero new dependencies, and makes live telemetry movement and stop/backpressure behavior immediately visible in demos.
2. **Option B (Rejected): Plain text readout + last 5 samples table.**
   - Slightly less UI code, but harder to read trends at a glance in a PoC demo.

## Design Decisions

### 1. Protocol (`internal/protocol/protocol.go`, `web/src/protocol.ts`)
Add three message types alongside `request` / `response`:

| `type` | direction | fields |
|---|---|---|
| `subscribe` | tech → service → car | `id`, `path`, `interval_ms` |
| `sample` | car → service → tech | `id`, `ts` (RFC3339 string), `body` (`{"id","value","unit"}`) |
| `unsubscribe` | tech → service → car | `id` |

- `subscribe` failures (disallowed path, unknown/invalid interval, or exceeding max 5 streams) return a `response` with `id`, HTTP-style `status` (`400`, `403`, or `429`), and `body: {"error": "..."}` so the live session stays open.

### 2. Session Service (`internal/session/allowlist.go`, `internal/session/server.go`)
- Add `AllowedDataItem(path string) bool` matching `^/sovd/v1/components/[a-z0-9_]+/data/[a-z0-9_]+$`.
- Validate `subscribe`:
  - `id` non-empty and not already active; `AllowedDataItem(m.Path)` true; `interval_ms` defaulted to `1000` if omitted and clamped/rejected if `< 500` (reject with `400` if `< 500` or `> 60000`); max `5` active subscriptions per session (reject with `429` if exceeded).
  - Log `stream_started` (`technician`, `sub`, `vin`, `id`, `path`, `interval_ms`) and `stream_stopped` on `unsubscribe` (do not log individual `sample` frames).
- Backpressure: give each linked technician a small bounded outbound sample channel (capacity `16`) drained by a writer goroutine; when full, drop the newest/oldest sample non-blockingly so `readCar` never stalls on a slow browser and control frames (`ended`, `response`) are never blocked.

### 3. Simulated Car (`internal/car/fixture.go`, `internal/car/car.go`)
- Enrich `DefaultFixture()` while keeping existing IDs and base values intact:
  - `engine`: `coolant_temp` (`88` °C), `engine_speed` (`780` rpm), `short_term_fuel_trim` (`6.5` %), `o2_voltage` (`0.45` V), `cylinder_1_misfire_count` (`0` count)
  - `brakes`: `brake_fluid_level` (`"ok"`), `brake_line_pressure` (`0` bar), `lf_wheel_sensor_status` (`"open_circuit"`)
  - `battery`: `voltage` (`12.4` V), `state_of_charge` (`81` %), `current_draw` (`-8.5` A)
- In `RunSession`:
  - Maintain `streams map[string]context.CancelFunc`.
  - On `subscribe`, verify the component/item exists (else reply with `response` 404), start a goroutine with `time.NewTicker(interval)` that computes the next live sample (small realistic drift for numeric items; monotonic occasional increment for `cylinder_1_misfire_count`; static value for string items) and sends `sample` with a short write timeout.
  - Cancel all active streams immediately on `unsubscribe`, `ActionEnd`, `ActionLeavePark`, `ended`, or disconnect.

### 4. Frontend (`web/src/`, `ui-ux-pro-max` Minimalism & Swiss Style)
- **Design tokens (`web/src/index.css`):** CSS custom properties from `ui-ux-pro-max` dashboard preset (`--color-primary: #1E40AF`, `--color-secondary: #3B82F6`, `--color-accent: #D97706`, `--color-destructive: #DC2626`, `--color-bg: #F8FAFC`, `--color-card: #FFFFFF`, `--color-fg: #0F172A`, `--color-muted: #E9EEF6`, `--color-muted-fg: #475569`, `--color-border: #DBEAFE`), `Fira Sans` / `Fira Code` (with system fallbacks), `font-variant-numeric: tabular-nums` on telemetry values, 8px spacing rhythm, visible `:focus-visible` outlines, `prefers-reduced-motion` support, responsive down to 375px, and zero emojis.
- **State (`web/src/session.ts`):** Track `streams: Record<string, Stream>` with `id`, `path`, `intervalMs`, `latest`, `ts`, and `history: number[]` capped at `30` points. Handle `sample` messages in `reduce`, and clear active stream status when `ended` / `error` arrives.
- **UI (`web/src/SessionView.tsx`, `Login.tsx`, `CodeEntry.tsx`):**
  - Card-based layout for Login, CodeEntry, and SessionView (header bar with VIN, technician name, status badge, and **Leave session** button; fault snapshot table with status badges; Live request + Watch controls; Live streams section with value, unit, inline `<svg><polyline>` sparkline, timestamp, and **Stop** button; Exchanges list).
  - Accessibility: `aria-live="polite"` on stream status/errors, `role="img"` + `aria-label` on sparklines, stable `key={stream.id}`, and color paired with text labels for fault statuses.

### 5. Documentation (`README.md`, `remote-diagnosis-architecture.html`)
- Remove the **Open questions** section and its Table of Contents / navigation link from both [README.md](../../../README.md) and [remote-diagnosis-architecture.html](../../../remote-diagnosis-architecture.html).
- Update the overview/sequence/prototype descriptions in both files to reflect live telemetry streaming alongside on-demand SOVD requests.
