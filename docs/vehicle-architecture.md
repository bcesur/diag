# Inside a Real Coil Raiden: ECUs, Buses, DoIP/UDS & Why It Matters to This PoC

In our proof of concept, `cmd/car` is a single Go process simulating a **Coil Raiden**'s powertrain, brakes, and battery. In a real production **Coil Raiden**, those are separate computers wired across multiple internal networks. This guide explains **which ECU the Coil cloud actually talks to**, **how the ECUs talk to each other**, and **how those physical realities shaped this PoC**.

- [Which ECU are we actually talking to?](#which-ecu-are-we-actually-talking-to)
- [How ECUs talk inside the car](#how-ecus-talk-inside-the-car)
- [Tracing one request: PoC vs. Real Car](#tracing-one-request-poc-vs-real-car)
- [How vehicle E/E architecture is evolving](#how-vehicle-ee-architecture-is-evolving)
- [Why this matters to our PoC](#why-this-matters-to-our-poc)

---

## Which ECU are we actually talking to?

**You never talk directly to the Engine ECU or Brakes ECU over the internet.**

In a real vehicle, there is a strict boundary between the cellular modem and safety-critical control units:

1. **TCU (Telematics Control Unit / Connectivity Module):** Holds the eSIM/5G modem, the Raiden's hardware-backed mTLS certificate (HSM), and opens the outbound TLS 1.3 tunnel to **Coil's cloud**.
2. **Central Gateway (CGW) or Central HPC (High-Performance Computer):** Sits directly behind the TCU (or is combined with it in newer Software-Defined Vehicles). It acts as the **diagnostic firewall**, runs the **SOVD Server + `SOVD2UDS` adapter**, checks vehicle safety preconditions (gear = Park, 12 V battery OK), and routes requests onto the internal vehicle buses.
3. **Domain / Classic ECUs:** Engine Control Unit (ECM), Brakes/ABS, Battery Management System (BMS), Body Control Module (BCM). None of them have internet access—they only speak internal automotive protocols (**UDS over CAN-FD or DoIP**).

```mermaid
flowchart LR
  cloud["<b>Coil Cloud</b><br/>Session Service / SOVD Gateway"]

  subgraph CAR["Inside a Real Coil Raiden"]
    tcu["<b>TCU (Telematics)</b><br/>5G / LTE modem + HSM<br/>Outbound mTLS tunnel"]
    cgw["<b>Central Gateway / HPC</b><br/>SOVD Server + SOVD2UDS<br/>Diagnostic Firewall + ODX"]

    subgraph HPC_NET["Automotive Ethernet (DoIP / SOME/IP)"]
      adas["<b>ADAS HPC</b><br/>Native SOVD / DoIP"]
      ivi["<b>Infotainment / Screen</b><br/>Owner UI: Start, Code, End"]
    end

    subgraph CAN_NET["CAN / CAN-FD Buses (UDS over ISO-TP)"]
      ecm["<b>Engine ECU (ECM)</b><br/>UDS (ISO 14229)"]
      abs["<b>Brakes / ABS</b><br/>UDS (ISO 14229)"]
      bms["<b>Battery (BMS)</b><br/>UDS (ISO 14229)"]
    end
  end

  cloud <-->|"WSS + TLS 1.3 mTLS<br/>SOVD (JSON)"| tcu
  tcu <-->|"Automotive Ethernet"| cgw
  cgw <-->|"SOVD / DoIP"| adas
  cgw <-->|"Internal IPC / Ethernet"| ivi
  cgw <-->|"CAN-FD / UDS"| ecm
  cgw <-->|"CAN-FD / UDS"| abs
  cgw <-->|"CAN-FD / UDS"| bms
```

---

## How ECUs talk inside the car

Different ECUs inside a car use different buses and protocols depending on speed, cost, and safety requirements:

| Bus / Protocol | Standard | Where it's used | What it carries |
|---|---|---|---|
| **UDS (Unified Diagnostic Services)** | ISO 14229 | Almost every classic ECU (Engine, Brakes, BMS, Body) | Binary diagnostic commands: read data by ID (`0x22`), read DTCs (`0x19`), clear DTCs (`0x14`), routine control (`0x31`) |
| **CAN / CAN-FD + ISO-TP** | ISO 11898 / ISO 15765-2 | Powertrain, chassis, body buses (500 kbps – 5 Mbps) | Real-time control signals + UDS diagnostic frames (ISO-TP splits/reassembles UDS messages longer than 7 or 62 bytes) |
| **Automotive Ethernet + DoIP** | ISO 13400 | Backbone between OBD-II port, TCU, Central Gateway, and HPCs (100 Mbps – 10 Gbps) | **UDS carried over TCP/IP (`port 13400`)**—used for high-speed diagnostics and ECU flashing |
| **SOME/IP or Native SOVD** | AUTOSAR / ISO 17978 | Modern High-Performance Computers (ADAS, Infotainment, Zonal Masters) | Service-oriented RPC and native HTTP/JSON SOVD diagnostics |

> **Do ECUs use DoIP between themselves?**
> - **Between the Central Gateway and high-speed ECUs/HPCs** (or from a workshop tester plugged into the OBD-II Ethernet pins): **Yes, DoIP over Automotive Ethernet** is standard.
> - **Between the Central Gateway and classic powertrain/chassis/body ECUs** (Engine, ABS, BMS): usually **CAN / CAN-FD with ISO-TP**, because CAN is cheap, deterministic, and battle-tested for real-time control. The Central Gateway bridges DoIP/SOVD on the Ethernet side to UDS on the CAN side.

---

## Tracing one request: PoC vs. Real Car

Here is what happens when a technician requests `GET /sovd/v1/components/engine/data/coolant_temp` in a real car versus our PoC:

```mermaid
sequenceDiagram
  autonumber
  participant Tech as Technician Browser
  participant Cloud as Coil Session Service
  participant GW as Raiden TCU + Central Gateway (SOVD2UDS)
  participant ECM as Engine ECU (Classic UDS)

  Tech->>Cloud: GET /sovd/v1/components/engine/data/coolant_temp
  Cloud->>GW: Relay over mTLS WebSocket (JSON)
  GW->>GW: Look up "coolant_temp" in onboard ODX metadata<br/>-> Engine ECU (0x7E0), UDS DID 0xF405
  GW->>ECM: CAN-FD / DoIP: UDS 22 F4 05 (ReadDataByIdentifier)
  ECM-->>GW: CAN-FD / DoIP: UDS 62 F4 05 80 (raw byte 0x80 = 128)
  GW->>GW: Apply ODX formula: 128 - 40 = 88 °C
  GW-->>Cloud: 200 OK {"id":"coolant_temp","value":88,"unit":"°C"}
  Cloud-->>Tech: Relay JSON response
```

- **In a real Coil Raiden:** Steps 3–6 happen inside the Central Gateway's **`SOVD2UDS` adapter** using onboard ODX metadata, translating human-readable SOVD JSON into raw hex UDS frames on CAN-FD or DoIP.
- **In our PoC:** `cmd/car` collapses the Raiden's TCU, Central Gateway, and all three ECUs (`engine`, `brakes`, `battery`) into one Go process backed by `EngineSim` ([internal/car/engine.go](../internal/car/engine.go)) and `DefaultFixture()` ([internal/car/fixture.go](../internal/car/fixture.go)).

---

## How vehicle E/E architecture is evolving

Car manufacturers are actively migrating across three generations of Electrical/Electronic (E/E) architecture:

1. **Classic Distributed (70–100+ ECUs):** One small microcontroller per function (window, seat, engine, ABS), wired over many CAN buses meeting at a simple Central Gateway. Everything speaks UDS.
2. **Domain-Based (today's mainstream):** ECUs grouped under a few Domain Controllers (Powertrain, Chassis, ADAS, Infotainment) connected via an Automotive Ethernet backbone (DoIP) with a Central Gateway.
3. **Zonal / Central HPC (Software-Defined Vehicles):** 1–3 powerful Central HPCs run containerized software (native SOVD), while Zonal Controllers act as I/O hubs for local sensors/actuators and legacy UDS sub-ECUs.

SOVD is designed to work across **both** worlds: native HTTP/JSON for HPC apps, and `SOVD2UDS` translation for every remaining classic ECU.

---

## Why this matters to our PoC

Even though `cmd/car` simulates the vehicle in memory, **almost every constraint in this PoC comes directly from real in-vehicle hardware limits**:

| Design choice in this PoC | Real-world vehicle reason |
|---|---|
| **Minimum `500 ms` stream interval & max `5` concurrent streams** | Polling classic ECUs over CAN/DoIP with UDS `0x22` every `50 ms` saturates the in-car bus, increases ECU CPU load, and drains the 12 V battery while parked. |
| **Car-enforced `Gear == "P"` and `>= 12.0 V` checks** | In a real car, the Central Gateway reads gear state from the Powertrain CAN bus and voltage from the BMS before opening or keeping a remote session alive. |
| **Outbound-only mTLS WebSocket from the car** | The car's TCU sits behind carrier-grade cellular NAT and cannot accept inbound TCP connections—it must dial out. |
| **SOVD on the cloud hop, never raw UDS/DoIP** | UDS has tight millisecond timers (`P2`, `S3` tester-present keepalives) that break over cellular latency and jitter. Keeping UDS/DoIP inside the car avoids those failures. |
| **Single `cmd/car` process in the PoC** | Lets us prove the end-to-end cloud relay, mTLS identity, Cognito auth, SOVD discovery (`GET /version-info` → `/components` → `/faults`), and live technician UI without physical CAN/DoIP hardware. |
