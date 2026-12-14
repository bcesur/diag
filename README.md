# Remote diagnosis architecture

A proof of concept for live remote diagnosis: the owner starts a session in the parked car, the technician joins with a one-time code, and a session service relays SOVD requests between the technician's browser and the car. Every session opens with a fault snapshot.

> Draft for discussion. Proof of concept with one internet-connected ECU and no IoT Core. The architecture, with hand-drawn diagrams, is also in [remote-diagnosis-architecture.html](remote-diagnosis-architecture.html).

- [Overview](#overview)
- [Seven decisions shape the design](#seven-decisions-shape-the-design)
- [The code links one owner, one car and one technician](#the-code-links-one-owner-one-car-and-one-technician)
- [Every hop has its own protection](#every-hop-has-its-own-protection)
- [Production adds the always-on channel](#production-adds-the-always-on-channel)
- [Open questions](#open-questions)
- [What the prototype needs](#what-the-prototype-needs)
- [Run the PoC](#run-the-poc)

## Overview

```mermaid
flowchart LR
  subgraph WS[Workshop]
    tech["<b>Technician</b><br/>web app"]
  end
  subgraph CLOUD["Carmaker cloud (AWS)"]
    cognito["<b>Cognito</b><br/>company SSO, MFA"]
    svc["<b>Session service</b><br/>issues one-time codes<br/>links the two connections<br/>relays SOVD requests and logs them<br/><i>codes and sessions held in memory in the PoC</i>"]
  end
  subgraph CAR[Car]
    screen["<b>Car screen</b><br/>owner: start, code, end"]
    ecu["<b>Car ECU</b><br/>internet connected<br/>SOVD server<br/>simulated in the PoC"]
  end
  tech <-->|WSS + Cognito token| svc
  tech -->|sign in| cognito
  svc -->|verify token| cognito
  svc <-->|"WSS + mTLS<br/>car connects out"| ecu
  ecu <-->|start, code, end| screen
  screen -.->|"owner reads the one-time code<br/>to the technician by phone"| tech
```

One session service sits between the technician's browser and one internet-connected ECU. Both sides connect out to it, so nothing in the car accepts incoming connections. In a real car, that ECU reaches the other control units over DoIP inside the car.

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
  participant O as Owner (in the car)
  participant E as Car ECU (SOVD server)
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
  S->>E: snapshot: read all faults
  E->>S: faults, versions
  S->>T: snapshot
  loop live, repeats
    T->>S: SOVD request, e.g. read a value
    S->>E: relay
    E->>S: response
    S->>T: relay
  end
  E->>S: End tapped or not parked: close
  S->>T: session ended
```

The session service creates the code, which works once and expires after 10 minutes. The car checks that it's parked before connecting and closes the session itself if that changes. The snapshot arrives first; live requests follow only if the technician needs them.

## Every hop has its own protection

```mermaid
flowchart LR
  subgraph WS[Workshop]
    tb["<b>Technician</b><br/>browser"]
  end
  subgraph CLOUD[Carmaker cloud]
    ss["<b>Session service</b><br/>codes, relay, log"]
  end
  subgraph CAR[Car]
    ce["<b>Car ECU</b><br/>SOVD server"]
    oe["<b>Other ECUs</b><br/>real car only"]
  end
  tb <-->|"WSS<br/>Cognito token<br/>SSO + MFA"| ss
  ss <-->|"WSS + mTLS<br/>certificate per car<br/>car connects out"| ce
  ce <-->|"DoIP / UDS<br/>inside the car"| oe
  style oe stroke-dasharray: 5 4
```

Each zone boundary is a trust boundary. The browser never talks to the car directly, and the car never accepts incoming connections. TLS ends at the session service, so each zone also enforces its own rules.

**Workshop**
- Technicians sign in with the company account and MFA
- A code only works for a signed-in technician
- Read-only requests in the PoC

**Session service**
- Accepts a car only with a valid certificate from the carmaker's certificate authority (a test one in the PoC)
- Codes work once and expire after 10 minutes, and a few wrong tries lock out the technician
- Relays only requests on a read-only list, and logs each one: who, which car, what and when

**Car**
- Connects only when parked with enough battery
- Shows who is connected; the owner can end it at any time
- Closes the session as soon as it leaves Park
- Answers only a fixed list of read requests

## Production adds the always-on channel

```mermaid
flowchart LR
  tb["<b>Technician</b><br/>browser"] <-->|WSS| ss["<b>Session service</b><br/>same as the PoC"]
  ss <-->|"session connection<br/>WSS + mTLS"| tu["<b>Telematics unit</b><br/>agent + SOVD"]
  tu <-->|DoIP / UDS| oe["<b>Other ECUs</b><br/>control units"]
  iot["<b>AWS IoT Core</b><br/>status, registry, certificates<br/><i>added for production</i>"]
  ss -->|tell the car to connect| iot
  iot <-->|always-on MQTT| tu
  style iot stroke:#c8371e,stroke-width:2px
```

Production keeps the PoC's session connection and adds the always-on channel the car already has to the carmaker's backend. It carries status, the vehicle registry and certificates, and lets the backend tell a car to open a session when the owner isn't in it.

## Open questions

1. **Does the real telematics unit allow a second, direct connection,** or must session traffic go through the always-on channel?
2. **Which writes, if any?** Built-in self-tests that move nothing are the likeliest. Clearing faults and reprogramming stay out.
3. **What delay per request is acceptable,** and what does a real car on a mobile network actually give?
4. **How long can a session run with the ignition on** before it hits the battery limit?
5. **What does the report say when a fault code points to several possible parts?**
6. **How long should a code live,** and how many wrong tries lock out a technician?

## What the prototype needs

| Part | In the prototype |
|---|---|
| **Technician login** | Cognito user pool with a test user, on [Floci](https://github.com/floci-io/floci); company SSO isn't tested locally |
| **Session service** | One service holding codes and sessions in memory, running as a single instance |
| **Car** | A script acting as the internet-connected ECU: an SOVD-style API with test fault codes and values that connects out over WebSocket |
| **Car certificates** | A test certificate authority you create, with one certificate per test car |
| **Web app** | Sign-in, code entry, the snapshot view and a panel for live requests |

Nothing else from AWS is needed for the PoC. What it can't show realistically: real carmaker certificates and mobile-network delays.

## Run the PoC

Install Go 1.27 or newer and Node.js with npm, then install the other prerequisites and start Docker:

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

The web app shows `TSTCAR00000000001` and its components. In the car console, `drive` ends the session and `park` makes the car ready for a new `start`.
