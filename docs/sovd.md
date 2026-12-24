# SOVD (Service-Oriented Vehicle Diagnostics)

A practical guide to **ASAM SOVD / ISO 17978**—why **Coil** is moving the **Raiden** platform to it, how its entity and resource model works, how it compares to classic UDS/DoIP, and how this proof of concept maps onto the standard.

- [What is SOVD?](#what-is-sovd)
- [Why SOVD instead of UDS over the internet?](#why-sovd-instead-of-uds-over-the-internet)
- [How SOVD fits into a vehicle & cloud](#how-sovd-fits-into-a-vehicle--cloud)
- [Discovery, entities & hierarchy](#discovery-entities--hierarchy)
- [Core diagnostic resources](#core-diagnostic-resources)
- [Streaming & cyclic subscriptions](#streaming--cyclic-subscriptions)
- [Typical message sequence](#typical-message-sequence)
- [Protocol conventions (errors, async, schemas)](#protocol-conventions-errors-async-schemas)
- [Security & access control in SOVD](#security--access-control-in-sovd)
- [How this PoC maps to SOVD](#how-this-poc-maps-to-sovd)

---

## What is SOVD?

**SOVD** (Service-Oriented Vehicle Diagnostics), developed by ASAM and standardized internationally as **ISO 17978**, is a modern HTTP/JSON diagnostic API for Software-Defined Vehicles (SDVs).

Instead of requiring workshop testers and cloud backends to parse raw hexadecimal byte frames using giant external description files (ODX/PDX), a vehicle running an SOVD server exposes a **self-describing REST API**. The same interface works across all three diagnostic contexts:

1. **Proximity:** A technician connected in the workshop or at end-of-line factory test.
2. **Remote:** Over-the-air diagnosis via a cloud SOVD gateway/proxy (what this PoC demonstrates).
3. **In-vehicle:** Onboard health monitors and predictive maintenance apps running inside the car.

---

## Why SOVD instead of UDS over the internet?

Classic automotive diagnostics use **UDS** (Unified Diagnostic Services, ISO 14229) carried over CAN or **DoIP** (Diagnostics over IP, ISO 13400). UDS works well inside a wired vehicle network, but is brittle over cellular links:

| Aspect | Classic UDS / DoIP | SOVD (ASAM / ISO 17978) |
|---|---|---|
| **Format** | Binary hex frames (`22 F1 90`) | Human-readable JSON with physical values and SI units (`{"value": 12.4, "unit": "V"}`) |
| **Discovery** | Testers need external ODX/PDX databases matched to exact ECU firmware | Self-describing: clients query `/version-info`, `/components`, and `/data` (plus JSON Schema) |
| **Timing** | Tight millisecond protocol timers (`P2`, `S3` tester-present keepalives) that break on mobile jitter | Tolerates cellular latency; standard HTTP/TLS semantics and `202 Accepted` for long-running work |
| **Dynamic software** | Built for static ECUs | First-class support for HPCs, containers, and OTA-updated software apps |
| **Security** | Seed-key `SecurityAccess` (`0x27`) | Modern TLS / mTLS + OAuth 2.0 / OIDC bearer tokens, scopes, and explicit entity `locks` |
| **Classic ECUs** | Native | Reached behind an in-car **Classic Diagnostic Adapter (`SOVD2UDS`)** |

> **Reality check on ODX/PDX (`SOVD2UDS`):** SOVD removes ODX/PDX from the **tester and cloud client**, not from existence. Native SOVD apps on an HPC self-describe directly, but legacy UDS/DoIP ECUs still only speak raw hex frames. To expose them over SOVD, the in-car **Classic Diagnostic Adapter (`SOVD2UDS`)** still carries ODX/PDX (or compiled diagnostic metadata) onboard to translate `/data/coolant_temp` ↔ `22 F4 05` and scale raw bytes into physical units.

---

## How SOVD fits into a vehicle & cloud

In production remote diagnostics, a **Cloud SOVD Remote Gateway / Proxy** in the **Coil** cloud sits between technicians and the **Raiden** fleet—handling vehicle wake-up (SMS/push), VIN-to-tunnel routing, token brokering, and offline queueing. Inside the Raiden, one internet-connected gateway (telematics unit or central HPC) runs the **SOVD Server** and bridges legacy ECUs via `SOVD2UDS`:

```mermaid
flowchart LR
  tech["<b>Technician</b><br/>browser / cloud client"]
  proxy["<b>Coil Cloud SOVD Gateway</b><br/>auth, VIN routing, wake-up<br/>(cmd/session in this PoC)"]
  gw["<b>Raiden Telematics / Central HPC</b><br/>In-vehicle SOVD Server<br/>+ SOVD2UDS Adapter"]
  hpc["<b>HPC Apps</b><br/>ADAS, Infotainment<br/>(native SOVD)"]
  ecu["<b>Classic ECUs</b><br/>Engine, Brakes, BMS<br/>(UDS / DoIP / CAN)"]

  tech <-->|"HTTPS / WSS<br/>OAuth 2.0 / OIDC"| proxy
  proxy <-->|"Outbound mTLS tunnel<br/>over mobile network"| gw
  gw <-->|"SOVD"| hpc
  gw <-->|"DoIP / UDS<br/>(+ onboard ODX metadata)"| ecu
```

---

## Discovery, entities & hierarchy

### Version discovery (`/version-info`)
In ASAM SOVD / ISO 17978-3, clients do **not** hardcode API paths. They start with `GET /version-info` to discover supported SOVD versions and each version's `base_uri` (typically `/v1`; `/sovd/v1` in this PoC).

### Entity model
SOVD organizes a vehicle into a navigable tree of **Entities**:

- **Areas (`/areas`):** Physical or functional zones (e.g., `powertrain`, `chassis`, `body`), which can nest **`/subareas`**.
- **Components (`/components`):** Hardware ECUs or virtualized domains (e.g., `engine`, `brakes`, `battery`), which can nest **`/subcomponents`** (e.g., virtual ECUs or containers inside an HPC).
- **Apps (`/apps`):** Dynamic software services running on an HPC OS (e.g., `navigation`, `lane_keep`).
- **Functions (`/functions`):** Cross-cutting vehicle features spanning multiple components and apps.

Every entity exposes a uniform set of sub-resources beneath its discovered base URI (shown with `/v1`):

```text
/version-info
/v1/areas/{area}/subareas
/v1/components/{component}/subcomponents
/v1/components/{component}/faults
/v1/components/{component}/data
/v1/components/{component}/data/{item}
/v1/components/{component}/data-lists
/v1/components/{component}/configurations
/v1/components/{component}/operations
/v1/components/{component}/modes
/v1/components/{component}/locks
/v1/components/{component}/cyclic-subscriptions
/v1/components/{component}/bulk-data
/v1/components/{component}/logs
/v1/updates
```

---

## Core diagnostic resources

| Resource | Typical HTTP methods | Purpose |
|---|---|---|
| **Faults** (`/faults`) | `GET`, `DELETE` | Read active/pending DTCs with status bitmasks, scopes (e.g., `user_memory`), and `environment_data` (freeze frames / extended data records). `DELETE` clears faults. |
| **Data** (`/data`, `/data/{item}`) | `GET`, `PUT` | Read or write parameters with physical values and units. Supports category filtering (`currentData`, `identData`, `sysInfo`). |
| **Data Lists** (`/data-lists`) | `GET`, `POST`, `DELETE` | Define reusable groups of data items for efficient multi-parameter reads and cyclic subscriptions. |
| **Configurations** (`/configurations`) | `GET`, `PUT`, `DELETE` | Read or update coding/variant parameters on an entity. |
| **Operations** (`/operations/{op}/executions`) | `POST`, `GET`, `DELETE` | Trigger diagnostic routines or actuator self-tests (e.g., fan test) and track execution status. |
| **Modes** (`/modes`) | `GET`, `PUT` | Manage explicit diagnostic/operational states (the SOVD replacement for UDS `0x10 DiagnosticSessionControl` and security state transitions). |
| **Locks** (`/locks`) | `POST`, `GET`, `PUT`, `DELETE` | Acquire time-bounded exclusive locks on an entity so a remote backend, workshop tester, and onboard app do not collide. |
| **Bulk Data** (`/bulk-data`) | `GET`, `POST`, `DELETE` | Transfer large binary payloads—crash dumps, traces, maps, calibration sets—via streaming/multipart rather than inline JSON. |
| **Logs** (`/logs`) | `GET` | Pull structured application and system logs from HPC software. |
| **Updates** (`/updates`) | `GET`, `POST`, `PUT` | Stage, execute, and track software/firmware updates (OTA and workshop flashing). |

---

## Streaming & cyclic subscriptions

Polling `GET /data/{item}` every `500 ms` over a cellular link wastes bandwidth and round-trips.

In **ISO 17978-3** (extending ASAM SOVD), cyclic streaming works in two steps:
1. The client creates a subscription via `POST .../cyclic-subscriptions` referencing a `data-list` (or data items), a sampling interval, and a lifetime.
2. The server returns an `event_source` URI, which the client consumes over **Server-Sent Events (`text/event-stream`)**.

*(ASAM SOVD does not define a native WebSocket streaming protocol. In remote deployments where vehicles sit behind cellular NAT and only open outbound connections, tunneling subscription frames over an outbound mTLS WebSocket—as this PoC does—is a common remote-transport adaptation.)*

Key operational constraints for live vehicle streaming:
- **Rate floor & stream caps:** Polling classic ECUs over DoIP/CAN too fast can saturate the in-car bus and drain the 12 V battery. Both the cloud gateway and the car enforce a minimum interval and a cap on concurrent streams.
- **Backpressure:** If a technician's browser stalls, stale telemetry samples should be dropped rather than queued unboundedly—control events like `not_parked` must never be delayed behind old readings.
- **Lifecycle safety:** Leaving Park, ending the session, or losing the technician's connection must cancel all active subscriptions immediately.

---

## Typical message sequence

Unlike classic UDS—which requires a stateful wire handshake (`0x10` session → `0x27` seed/key → continuous `0x3E` keepalives)—SOVD is RESTful. Read-only calls need no lock or session state; strict ordering applies only when streaming or modifying vehicle state:

```mermaid
sequenceDiagram
  autonumber
  participant C as SOVD Client
  participant S as SOVD Server (Coil Raiden)

  Note over C,S: 1. Discovery & Auth (Bearer JWT on requests)
  C->>S: GET /version-info
  S-->>C: 200 OK {base_uri: "/v1"}
  C->>S: GET /v1/components
  S-->>C: 200 OK [engine, brakes, ...]

  Note over C,S: 2. Read-only diagnostics (no lock required)
  C->>S: GET /v1/components/engine/faults
  S-->>C: 200 OK [P0301, ...]

  Note over C,S: 3. Cyclic streaming (SSE)
  C->>S: POST /v1/components/engine/cyclic-subscriptions
  S-->>C: 201 Created {id, event_source}
  C->>S: GET {event_source} (Accept: text/event-stream)
  S-->>C: SSE events (periodic data samples)
  C->>S: DELETE /v1/components/engine/cyclic-subscriptions/{id}

  Note over C,S: 4. Writes & routines (strict sequence)
  C->>S: POST /v1/components/engine/locks {lock_expiration}
  S-->>C: 201 Created {lock_id}
  C->>S: PUT /v1/components/engine/modes/{mode}
  C->>S: POST /v1/components/engine/operations/{op}/executions
  S-->>C: 202 Accepted {exec_id}
  C->>S: GET .../executions/{exec_id}
  S-->>C: 200 OK {status: "completed"}
  C->>S: DELETE /v1/components/engine/locks/{lock_id}
```

In this read-only PoC (tunneled over the car's outbound mTLS WebSocket), the flow follows the standard read-only SOVD discovery sequence and skips locks and modes:

```text
Car connects (mTLS) → code (6-digit code)
Technician joins    → joined → GET /version-info → GET /sovd/v1/components → GET .../faults
Live session        → request/response (GET) and subscribe/sample/unsubscribe
Teardown            → end / ended (e.g., owner_ended | not_parked; cancels all active streams)
```

---

## Protocol conventions (errors, async, schemas)

Three details that distinguish a spec-compliant SOVD server from an ad-hoc JSON API:

- **Standardized errors (`GenericError`):** Errors return a structured JSON body with `error_code`, `message`, and optional `vendor_code` / `parameters` so clients can handle failures programmatically.
- **Async execution (`202 Accepted`):** Long-running `/operations` and `/updates` return `202 Accepted` with an execution resource URI to poll or watch, instead of holding an HTTP connection open across cellular handoffs.
- **Schema discovery (`include-schema`):** Clients can request JSON Schema / OpenAPI definitions alongside entity and data responses so generic workshop tools can render unfamiliar parameters without pre-installed ODX files.

---

## Security & access control in SOVD

Because SOVD exposes vehicle internals over IP, it replaces legacy UDS seed-key challenges with standard web/PKI security:

- **Transport:** TLS 1.3 (and mTLS with per-vehicle certificates on the vehicle-to-cloud hop so the car's VIN is cryptographically bound to its certificate).
- **Authentication & authorization:** OAuth 2.0 / OpenID Connect tokens (e.g., Cognito with SSO + MFA) carrying role/scope claims.
- **Concurrency control (`locks`):** Time-bounded locks prevent conflicting writes when multiple diagnostic clients are active.
- **Least privilege (read-only first):** Read-only diagnostics (`GET` faults and data, plus bounded streams) can be enabled safely while write operations (`DELETE /faults`, `POST /operations`, `PUT /configurations`, `/updates`) stay blocked or gated behind stricter approvals and physical vehicle-state checks.
- **Vehicle-enforced safety:** The car—not the cloud—is the authority on physical safety preconditions (parked gear `P`, sufficient 12 V battery, owner consent).

---

## How this PoC maps to SOVD

This repository implements a **read-only subset of SOVD** tunneled over the car's outbound mTLS WebSocket (so the car never accepts inbound connections):

| Concept | Full ASAM SOVD / ISO 17978 | In this PoC |
|---|---|---|
| **Version discovery** | `GET /version-info` → dynamic `base_uri` (e.g., `/v1`) | `GET /version-info` ([sovd.go](../internal/car/sovd.go)) returning `1.0.0` + `base_uri: "/sovd/v1"`; queried automatically by the web app on `joined` |
| **Entity discovery** | `/areas`, `/components`, `/apps`, `/functions` + `/subareas`, `/subcomponents` | `GET /sovd/v1/components` ([sovd.go](../internal/car/sovd.go)) |
| **Fault snapshot** | `GET /components/{id}/faults` (status masks, `environment_data`) + `DELETE` | Read-only `GET /sovd/v1/components/{component}/faults` queried automatically for each discovered component on join |
| **Data & categories** | `GET`/`PUT /data/{item}`, `currentData`/`identData`/`sysInfo`, `/data-lists`, schemas | Read-only `GET /sovd/v1/components/{component}/data` and `/data/{item}` (OBD-II/UDS signals + inline-4 `live_engine`) |
| **Streaming** | `POST .../cyclic-subscriptions` → `event_source` over SSE (`text/event-stream`) | Remote tunnel adaptation: `subscribe` / `sample` / `unsubscribe` JSON frames over the outbound mTLS WebSocket ([protocol.go](../internal/protocol/protocol.go)), `≥500 ms`, max 5 streams, non-blocking drop under backpressure |
| **Writes, modes & locks** | `DELETE /faults`, `POST /operations` (`202 Accepted`), `PUT /configurations`, `/modes`, `/locks`, `/bulk-data`, `/updates` | Not implemented; all non-GET and write paths are blocked at the session service allowlist ([allowlist.go](../internal/session/allowlist.go), `403`) and the car's `ServeMux` (`405` for disallowed methods, `404` for unknown paths) |
| **Remote Gateway & `SOVD2UDS`** | Coil Cloud SOVD Remote Gateway + in-car SOVD Server + `SOVD2UDS` with onboard ODX metadata | `cmd/session` acts as the Coil Cloud Remote Gateway; `cmd/car` simulates a **Coil Raiden** ECU with `EngineSim` ([engine.go](../internal/car/engine.go)) and fixed fixture ([fixture.go](../internal/car/fixture.go)) |
