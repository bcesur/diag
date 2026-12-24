# Coil Raiden — Remote diagnosis architecture

A proof of concept for live remote diagnosis on a **Coil Raiden**: the owner starts a session in the parked Raiden, the technician joins with a one-time code, and a session service in the Coil cloud relays read-only SOVD requests and live telemetry streams between the technician's browser and the car. Every session opens with a fault snapshot.

> Draft for discussion. Proof of concept with one internet-connected ECU and no IoT Core. For deep dives, see [docs/sovd.md](docs/sovd.md) (ASAM SOVD / ISO 17978), [docs/security.md](docs/security.md) (Cognito, OAuth 2.0 / OIDC, JWT, mTLS & Coil OEM perspective), and [docs/vehicle-architecture.md](docs/vehicle-architecture.md) (inside a real Coil Raiden: TCU, Central Gateway, DoIP & UDS).

- [Overview](#overview)
- [Seven decisions shape the design](#seven-decisions-shape-the-design)
- [The code links one owner, one car and one technician](#the-code-links-one-owner-one-car-and-one-technician)
- [Every hop has its own protection](#every-hop-has-its-own-protection)
- [Production adds the always-on channel](#production-adds-the-always-on-channel)
- [What the prototype needs](#what-the-prototype-needs)
- [Endpoints](#endpoints)
- [Run the PoC](#run-the-poc)
- [Final thoughts: scaling & real-world deployment](#final-thoughts-scaling--real-world-deployment)

## Overview

```mermaid
flowchart LR
  subgraph WS[Workshop]
    tech["<b>Technician</b><br/>web app"]
  end
  subgraph CLOUD["Coil cloud (AWS)"]
    cognito["<b>Cognito</b><br/>Coil SSO, MFA"]
    svc["<b>Session service</b><br/>issues one-time codes<br/>links the two connections<br/>relays SOVD requests and logs them<br/><i>codes and sessions held in memory in the PoC</i>"]
  end
  subgraph CAR["Coil Raiden"]
    screen["<b>Raiden screen</b><br/>owner: start, code, end"]
    ecu["<b>Raiden ECU</b><br/>internet connected<br/>SOVD server<br/>simulated in the PoC"]
  end
  tech <-->|WSS + Cognito token| svc
  tech -->|sign in| cognito
  svc -->|verify token| cognito
  svc <-->|"WSS + mTLS<br/>car connects out"| ecu
  ecu <-->|start, code, end| screen
  screen -.->|"owner reads the one-time code<br/>to the technician by phone"| tech
```

One session service sits between the technician's browser and one internet-connected ECU. Both sides connect out to it, so nothing in the car accepts incoming connections. In a real car, that ECU reaches the other control units over DoIP or CAN inside the car.

## Seven decisions shape the design

| Decision | Why |
|---|---|
| **Live session that opens with a snapshot** | The snapshot alone often tells the workshop which parts to prepare. The technician continues live only when it doesn't. |
| **Read-only first** | The workshop needs the fault evidence, and clearing faults would erase it. Self-tests can come later, one at a time. |
| **The owner starts every session** | Someone has to be at the parked car and agree. The one-time code proves both. |
| **The car only connects out** | Cars on mobile networks can't accept incoming connections, so the car opens the session connection itself. |
| **One service in the PoC** | The code check replaces the VIN check, so code handling and relaying fit in one session service. |
| **The cloud speaks SOVD, DoIP stays in the car** | DoIP's timing doesn't survive mobile networks. The PoC has one ECU, so DoIP doesn't appear in it. |
| **The car makes the safety checks** | It knows for certain whether it's parked, and ends the session the moment that changes. |

## The code links one owner, one car and one technician

```mermaid
sequenceDiagram
  participant O as Owner (in the Raiden)
  participant E as Raiden ECU (SOVD server)
  participant S as Session service
  participant C as Cognito
  participant T as Technician (web app)
  O->>E: taps start diagnosis
  E->>E: parked? battery OK?
  E->>S: open WSS with car certificate
  S->>S: check certificate, make code
  S->>E: code: 10 min, one use
  E->>O: show code
  O-->>T: owner reads the code to the technician by phone
  T->>C: sign in, MFA
  C->>T: token
  T->>S: open WSS with token, enter code
  S->>S: check code, link connections
  S->>E: started: technician's name
  E->>O: show who is connected
  S->>T: joined (VIN)
  T->>S: GET /version-info (relayed to car)
  S->>T: SOVD 1.0.0, base_uri (/sovd/v1)
  T->>S: GET /sovd/v1/components & /faults (relayed)
  S->>T: components, versions, faults (initial snapshot)
  loop live, repeats
    T->>S: SOVD request or subscribe (data item, interval)
    S->>E: relay
    E->>S: response or periodic sample
    S->>T: relay (drops newest samples if queue is full)
  end
  E->>S: End tapped or not parked: close
  S->>T: session ended
```

The session service creates the code, which works once and expires after 10 minutes. The car checks that it's parked before connecting and closes the session itself if that changes. The snapshot arrives first; on-demand requests and live telemetry streams follow only if the technician needs them.

## Every hop has its own protection

```mermaid
flowchart LR
  subgraph WS[Workshop]
    tb["<b>Technician</b><br/>browser"]
  end
  subgraph CLOUD[Coil cloud]
    ss["<b>Session service</b><br/>codes, relay, log"]
  end
  subgraph CAR["Coil Raiden"]
    ce["<b>Raiden ECU</b><br/>SOVD server"]
    oe["<b>Other ECUs</b><br/>real Raiden only"]
  end
  tb <-->|"WSS<br/>Cognito token<br/>SSO + MFA"| ss
  ss <-->|"WSS + mTLS<br/>certificate per car<br/>car connects out"| ce
  ce <-->|"DoIP / UDS<br/>inside the car"| oe
  style oe stroke-dasharray: 5 4
```

Each zone boundary is a trust boundary. The browser never talks to the car directly, and the car never accepts incoming connections. TLS ends at the session service, so each zone also enforces its own rules.

**Workshop**
- Technicians sign in with the company account and MFA in production (a local test user and password on Floci in the PoC)
- A code only works for a signed-in technician
- Read-only requests in the PoC

**Session service**
- Accepts a Raiden only over TLS 1.3 mTLS with a valid certificate (carrying its VIN) from Coil's certificate authority (a test one in the PoC)
- Codes work once and expire after 10 minutes, a few wrong tries lock out the technician, and live sessions end automatically when the technician's ID token expires
- Relays only read-only requests and bounded data-item streams (≥500 ms interval, max 5 streams per session), logging each request and stream start/stop: who, which car, what and when

**Car**
- Connects only when parked with enough battery
- Shows who is connected; the owner can end it at any time
- Closes the session as soon as it leaves Park
- Answers only a fixed list of read requests and independently enforces its own stream limits (≥500 ms interval, max 5 active streams)

## Production adds the always-on channel

```mermaid
flowchart LR
  tb["<b>Technician</b><br/>browser"] <-->|WSS| ss["<b>Session service</b><br/>same role as the PoC"]
  ss <-->|"session connection<br/>WSS + mTLS"| tu["<b>Telematics unit + gateway</b><br/>agent + SOVD + firewall"]
  tu <-->|DoIP / CAN| oe["<b>Other ECUs</b><br/>control units"]
  iot["<b>AWS IoT Core</b><br/>status, registry, certificates<br/><i>added for production</i>"]
  ss -->|tell the car to connect| iot
  iot <-->|always-on MQTT| tu
  style iot stroke:#c8371e,stroke-width:2px
```

Production keeps the PoC's session connection and adds the always-on channel every Coil Raiden already has to Coil's backend. It carries status, the vehicle registry and certificates, and lets the backend tell a Raiden to open a session when the owner isn't in it (with the owner's prior consent).

## What the prototype needs

| Part | In the prototype |
|---|---|
| **Technician login** | Cognito user pool with a test user, on [Floci](https://github.com/floci-io/floci); company SSO isn't tested locally |
| **Session service** | One service holding codes and sessions in memory, running as a single instance |
| **Car (`Raiden`)** | A Go simulator acting as the Raiden's internet-connected ECU: an SOVD-style API with an inline-4 engine simulator (`misfire <1-4> on\|off`, `misfire clear`), parked-car OBD-II/UDS signals, fault codes, and live telemetry streaming over WebSocket |
| **Car certificates** | A test Coil certificate authority you create, with one certificate per test Raiden |
| **Web app** | Sign-in, code entry, the fault snapshot view, a live inline-4 engine cutaway (**Watch engine**), on-demand requests, and live telemetry stream cards with sparklines |

Nothing else from AWS is needed for the PoC. What it can't show realistically: real Coil factory certificates and mobile-network delays.

## Endpoints

**Session service (`cmd/session`)**

| Endpoint | Transport & Auth | Purpose |
|---|---|---|
| `wss://<host>:8443/car` | TLS 1.3 **mTLS** (car client cert carrying VIN) | Outbound car connection: `code`, `started`, `ended`, relayed SOVD requests and live streams |
| `wss://<host>:8444/tech` | TLS 1.3 + Cognito JWT on `join` | Technician browser connection: code entry, SOVD discovery (`/version-info`, `/components`, `/faults`), on-demand requests, and `subscribe`/`sample` streams |

**Tunneled read-only SOVD routes (`cmd/car`)**

| Route | Purpose |
|---|---|
| `GET /version-info` | Discover supported SOVD version (`1.0.0`) and `base_uri` (`/sovd/v1`) |
| `GET /sovd/v1/components` | List simulated vehicle components (`engine`, `brakes`, `battery`) |
| `GET /sovd/v1/components/{component}/faults` | Read fault codes (DTCs) for a component |
| `GET /sovd/v1/components/{component}/data` | List available data items for a component |
| `GET /sovd/v1/components/{component}/data/{item}` | Read a single data item, or stream it via `subscribe` (including `engine/data/live_engine` for the inline-4 cutaway) |

**Local dev services**
- `http://localhost:4566` — Floci local Cognito endpoint (`InitiateAuth` and JWKS verification)
- `http://localhost:5173` — Technician web app (Vite dev server)

## Run the PoC

Install Go 1.27 or newer and Node.js 22.12+ (or 24) with npm, then install the other prerequisites and start Docker:

```bash
brew install colima docker awscli && colima start
```

Start Floci with a test user pool (re-run it after Floci restarts, because it keeps its data in memory):

```bash
scripts/dev-floci.sh
```

Re-running `scripts/dev-floci.sh` creates a new pool and client, so restart the session service (and the web dev server) and sign in again.

Create the test certificates:

```bash
go run ./cmd/devcerts
```

Re-running `go run ./cmd/devcerts` creates a new CA, so restart the session service and the car afterwards.

Terminal A, the session service:

```bash
set -a; source .env; set +a; go run ./cmd/session
```

Terminal B, the simulated car. Type `start` in its console; it prints `Code: NNNNNN (valid until HH:MM)`:

```bash
go run ./cmd/car
```

Terminal C, the web app. Open http://localhost:5173 and sign in as `alice` / `Diag-Test-2026!`, then enter the code:

```bash
cd web && npm install && npm run dev
```

The web app shows the test **Coil Raiden** (`TSTCAR00000000001`) and its components. Click **Watch engine** to stream the inline-4 cutaway; in the car console, try `misfire 3 on`, `misfire 1 off`, or `misfire clear` live, `drive` to end the session, and `park` to make the car ready for a new `start`.

Run the test suites (plus the optional live Floci Cognito integration test when Floci is running):

```bash
go test -race ./...
npm --prefix web test
set -a; source .env; set +a; go test -tags=floci ./internal/auth
```

## Final thoughts: scaling & real-world deployment

In this PoC, `cmd/session` holds pairing codes and both live WebSockets in memory on a single instance. Moving to a real multi-replica cluster changes how both sides deploy and scale:

- **Frontend (React SPA):** Don't scale static assets inside the Kubernetes cluster—deploy the built bundle to object storage + a CDN (e.g., S3 + CloudFront) for global low latency, near-infinite scale, and decoupled UI releases. Note that `cmd/session` uses `websocket.Accept` with its default same-origin check (`Origin == Host`), so either route `/tech` through the same CloudFront/Ingress origin or configure `websocket.AcceptOptions.OriginPatterns` for the SPA's domain.
- **Backend (Session Service):** In production, AWS IoT Core carries the always-on MQTT connections for millions of cars, so the Session Service only scales for **concurrent active diagnostic sessions**. To run multiple replicas behind a load balancer:
  - Move one-time codes (`GETDEL`, 10-minute TTL) and lockout counters into **Redis**.
  - Relay frames across pods using a lightweight pub/sub broker (**NATS / Redis Pub/Sub**) or internal pod-to-pod gRPC streams when the car and technician land on different pods.
  - Put `:8443/car` behind a dedicated **L4 Network Load Balancer (TCP passthrough)** so TLS 1.3 mTLS terminates directly in the service—completely separate from the public technician HTTPS Ingress.
- **Key operational trade-offs to plan for:**
  - **Rolling deploys & draining:** Restarting a pod drops its open WebSockets, so pods need graceful draining (stop issuing new codes on `SIGTERM` and wait for active sessions to finish).
  - **Connection-based autoscaling:** Idle WebSockets consume RAM and file descriptors rather than CPU; autoscale (HPA/KEDA) on active connection count and memory, not CPU alone.
  - **Regional isolation & backpressure:** Run regional clusters (`eu`, `us`, `ap`) to avoid cross-ocean cellular jitter and limit blast radius, and keep bounded drop-on-full queues per technician so a slow browser never stalls control events like `not_parked`.
  - **Silent disconnect detection (PoC limit):** The PoC has no WebSocket ping/pong loop, so a silently dropped mobile connection is noticed only by TCP keepalive (minutes). Production needs an application-level ping/pong timeout on both hops so dead sessions and streams close promptly.
