# Security Architecture: Cognito, OAuth 2.0 / OIDC, JWT & mTLS

A practical guide to how authentication, authorization, and transport encryption work across every hop in the **Coil Raiden** remote diagnosis proof of concept—and how they evolve for production at **Coil**.

- [Trust boundaries at a glance](#trust-boundaries-at-a-glance)
- [Cognito, OAuth 2.0, OIDC & JWTs](#cognito-oauth-20-oidc--jwts)
- [How the Session Service verifies JWTs](#how-the-session-service-verifies-jwts)
- [mTLS (Mutual TLS 1.3) for the Raiden](#mtls-mutual-tls-13-for-the-raiden)
- [How messages are encrypted with mTLS](#how-messages-are-encrypted-with-mtls)
- [Defense in depth (beyond transport)](#defense-in-depth-beyond-transport)
- [Coil (manufacturer) security perspective](#coil-manufacturer-security-perspective)
- [PoC vs. Production security](#poc-vs-production-security)

---

## Trust boundaries at a glance

The browser never connects directly to the car, and the car never accepts inbound connections. Every session crosses two separately authenticated **TLS 1.3** hops that meet at the Session Service (`cmd/session`) *(in local dev, Vite proxies the browser hop over localhost—see [PoC vs. Production security](#poc-vs-production-security))*:

```mermaid
flowchart LR
  tech["<b>Technician Browser</b><br/>Web app"]
  cog["<b>Amazon Cognito</b><br/>(Floci locally)<br/>OAuth 2.0 / OIDC IdP"]
  svc["<b>Coil Session Service</b><br/>:8444 /tech · :8443 /car<br/>TLS terminates here"]
  car["<b>Coil Raiden ECU</b><br/>Outbound only<br/>Client cert = VIN"]

  tech -->|"1. Sign in"| cog
  cog -->|"2. Signed JWT (ID Token)"| tech
  tech <-->|"3. WSS (TLS 1.3)<br/>JWT + 6-digit code"| svc
  svc -.->|"JWKS public keys"| cog
  svc <-->|"WSS (TLS 1.3 mTLS)<br/>Both sides present certs"| car
```

> **Why TLS terminates at the Session Service (not end-to-end encrypted):** The Session Service decrypts each hop so it can enforce the read-only SOVD allowlist, cap live stream rates and counts, bind the technician's identity to the car's VIN, and write an audit log (*who* asked *which car* for *what* and *when*).

---

## Cognito, OAuth 2.0, OIDC & JWTs

These four terms are closely related but do different jobs:

- **OAuth 2.0** is an **authorization** framework—it defines how a client obtains scoped tokens to access an API on a user's behalf without handling the user's password directly.
- **OpenID Connect (OIDC)** is an **identity layer on top of OAuth 2.0**—it adds a standardized **ID Token** proving *who* signed in (`sub`, `name`, `email`).
- **JWT (JSON Web Token)** is the compact, signed token format (`header.payload.signature`) used for OIDC ID Tokens and OAuth 2.0 Access Tokens.
- **Amazon Cognito** (emulated locally by [Floci](https://github.com/floci-io/floci)) is the **Identity Provider (IdP)** that authenticates technicians, signs JWTs with its private RSA key, and publishes the matching public keys at `/.well-known/jwks.json`.

### What this PoC does vs. Production OAuth 2.0

| Aspect | In this PoC | In Production |
|---|---|---|
| **Sign-in flow** | Direct `InitiateAuth` (`USER_PASSWORD_AUTH`) in [web/src/cognito.ts](../web/src/cognito.ts) against local Floci (`http://localhost:4566`) | **OAuth 2.0 Authorization Code Flow with PKCE** + **OIDC** (company SSO + MFA via Cognito Hosted UI / enterprise IdP) |
| **Token presented** | Cognito **ID Token** (`token_use: "id"`) sent in the WebSocket `join` message | Short-lived OAuth 2.0 **Access Token** with explicit scopes (e.g., `sovd:read`) + ID Token for user display |
| **Token lifetime** | Enforced on `join` and as a live session deadline (`context.WithDeadline`) | Same, plus refresh tokens and revocation checks |

---

## How the Session Service verifies JWTs

A JWT is **signed, not encrypted**—anyone with the token can base64-decode its JSON payload, which is why it must only travel over TLS. Security comes from verifying the **asymmetric digital signature** and claims in [internal/auth/verifier.go](../internal/auth/verifier.go):

```mermaid
sequenceDiagram
  autonumber
  participant B as Technician Browser
  participant C as Cognito / Floci
  participant S as Session Service

  Note over S,C: Startup (and background refresh)
  S->>C: GET {issuer}/.well-known/jwks.json
  C-->>S: Public keys (JWKS)

  Note over B,C: Technician sign-in
  B->>C: InitiateAuth (username, password)
  C-->>B: Signed JWT (ID Token)

  Note over B,S: Join session over WSS (TLS 1.3)
  B->>S: join {token, code}
  S->>S: Verify RS256 signature with cached JWKS<br/>Check iss, aud, token_use="id", sub, exp
  S->>S: Bound live relay with context.WithDeadline(exp)
  S-->>B: joined {vin, technician}
```

Every `join` message must pass all of these checks in `Verifier.Verify`:
1. **Signature:** Verified cryptographically against Cognito's cached public keys (`JWKS`). Because signing uses asymmetric keys, the Session Service never needs a shared secret.
2. **Issuer (`iss`):** Must match the configured Cognito User Pool URL (`COGNITO_ISSUER`).
3. **Audience (`aud`):** Must match the configured App Client ID (`COGNITO_CLIENT_ID`).
4. **Token type (`token_use`):** Must equal `"id"`.
5. **Subject (`sub`) & Expiration (`exp`):** `sub` must be non-empty, `exp` must be present and in the future.
6. **Live expiry enforcement:** After `join` succeeds, `serveTech` wraps the relay loop in `context.WithDeadline(ctx, tech.ExpiresAt)` so an open session automatically closes the moment the technician's token expires.

---

## mTLS (Mutual TLS 1.3) for the Raiden

In normal HTTPS (one-way TLS), only the **server** proves its identity with a certificate; the client is anonymous at the TLS layer.

In **mTLS (Mutual TLS)**, **both sides** present X.509 certificates signed by a mutually trusted Certificate Authority (CA) and cryptographically prove they hold the matching private key:

- **Server (`cmd/session`, port `:8443`):** Configured with `MinVersion: tls.VersionTLS13`, `ClientAuth: tls.RequireAndVerifyClientCert`, and `ClientCAs` loaded from `certs/ca.pem` ([cmd/session/main.go](../cmd/session/main.go)).
- **Raiden (`cmd/car`):** Presents its own certificate (`certs/car-<VIN>.pem` + `certs/car-<VIN>-key.pem`) and verifies the Session Service's certificate against `certs/ca.pem` ([cmd/car/main.go](../cmd/car/main.go)).
- **Cryptographic VIN binding:** `cmd/devcerts` issues ECDSA P-256 certificates ([internal/devpki/devpki.go](../internal/devpki/devpki.go)) where the Raiden's certificate has `ExtKeyUsageClientAuth` and its **VIN in the Common Name (`CN`)**. The Session Service reads the VIN directly from `r.TLS.PeerCertificates[0].Subject.CommonName`—never from an unverified JSON field—so a car cannot impersonate another VIN.
- **No certificate, no connection:** Any client connecting to `:8443/car` without a valid certificate signed by Coil's CA is rejected during the TLS handshake before any HTTP or WebSocket handler runs.

---

## How messages are encrypted with mTLS

A common misconception is that mTLS encrypts messages using the certificates' public/private keys. In reality, **TLS 1.3 uses asymmetric crypto only during the handshake** (for authentication and key agreement), and then switches to fast **symmetric AEAD encryption** for all application data:

```mermaid
sequenceDiagram
  autonumber
  participant Car as Coil Raiden ECU (car-{VIN}.pem + car-{VIN}-key.pem)
  participant Svc as Coil Session Service (server.pem + server-key.pem)

  Note over Car,Svc: Phase 1 — Ephemeral Key Exchange (ECDHE / Hybrid PQ)
  Car->>Svc: ClientHello (TLS 1.3, cipher suites, ephemeral public key share)
  Svc-->>Car: ServerHello (chosen cipher suite, ephemeral public key share)
  Note over Car,Svc: Both sides independently compute the same shared secret<br/>and derive symmetric handshake & application traffic keys

  Note over Car,Svc: Phase 2 — Mutual Authentication (encrypted under handshake keys)
  Svc-->>Car: Certificate (server.pem) + CertificateVerify (signed with server-key.pem) + Finished
  Car->>Car: Verify server.pem against ca.pem & check signature
  Car->>Svc: Certificate (car-{VIN}.pem, CN=VIN) + CertificateVerify (signed with car-{VIN}-key.pem) + Finished
  Svc->>Svc: Verify car-{VIN}.pem against ca.pem, check signature, extract VIN

  Note over Car,Svc: Phase 3 — Encrypted WebSocket Traffic (Symmetric AEAD)
  Car->>Svc: Encrypted WebSocket frames (AES-GCM / ChaCha20-Poly1305 + auth tag)
  Svc->>Car: Encrypted WebSocket frames (AES-GCM / ChaCha20-Poly1305 + auth tag)
```

Step by step:

1. **Ephemeral key exchange (with hybrid post-quantum protection):** Both sides generate fresh, throwaway key pairs just for this connection—in Go 1.24+, TLS 1.3 negotiates `X25519MLKEM768` by default (combining classical `X25519` with post-quantum `ML-KEM-768`, falling back to `X25519`/`P-256` if needed)—and exchange the public shares in `ClientHello` / `ServerHello`. Both compute the exact same shared secret; even an eavesdropper who records every handshake packet cannot derive it. Because these keys are discarded when the connection closes, TLS 1.3 provides **Perfect Forward Secrecy (PFS)**: even if `car-<VIN>-key.pem` or `server-key.pem` is stolen months later, previously recorded traffic cannot be decrypted.
2. **Mutual identity proof (`Certificate` + `CertificateVerify`):** Each side sends its X.509 certificate and a digital signature over the entire handshake transcript created with its long-term ECDSA private key. That proves two things at once:
   - The certificate was issued by the trusted CA (`ca.pem`) and is not expired.
   - The peer actually possesses the private key matching the certificate (preventing anyone from replaying a stolen public certificate).
3. **Symmetric AEAD encryption of every message:** Using keys derived via HKDF from the shared secret, TLS 1.3 encrypts every subsequent WebSocket frame (`code`, `request`, `response`, `subscribe`, `sample`, `end`) with an **AEAD cipher** (`AES-128-GCM`, `AES-256-GCM`, or `ChaCha20-Poly1305`):
   - **Confidentiality:** Payloads are ciphertext on the wire; cellular carriers or Wi-Fi observers cannot read VINs, DTCs, or live telemetry.
   - **Integrity & tamper detection:** TLS 1.3 computes a unique per-record nonce from an internal sequence counter (never sent on the wire, preventing replay attacks) and appends a cryptographic authentication tag. If even a single bit is altered in transit, decryption fails and the connection is immediately torn down.

---

## Defense in depth (beyond transport)

Transport encryption and authentication are only the outer shell. The PoC enforces multiple independent layers:

| Layer | Enforcement | Where |
|---|---|---|
| **One-time pairing code** | 6-digit code, single-use, 10-minute TTL, brute-force lockout after failed attempts | [internal/session/codes.go](../internal/session/codes.go) |
| **Read-only allowlist** | Only `GET /version-info` and the four `/sovd/v1/components...` read routes; writes (`POST`, `PUT`, `DELETE`) rejected with `403` at the session service and `405` (`404` for unknown paths) at the car | [internal/session/allowlist.go](../internal/session/allowlist.go) & [internal/car/sovd.go](../internal/car/sovd.go) |
| **Dual-side stream limits** | Minimum `500 ms` interval and max `5` concurrent streams enforced independently by both the Session Service and the Car | [internal/session/server.go](../internal/session/server.go) & [internal/car/car.go](../internal/car/car.go) |
| **Backpressure isolation** | Bounded 16-sample drop queue so a stalled browser never delays `ended` (e.g., `not_parked`) or `response` control frames | [internal/session/server.go](../internal/session/server.go) |
| **Car-enforced physical safety** | Car refuses to connect unless in Park (`Gear == "P"`) with `>= 12.0 V`, and immediately terminates the session if it leaves Park | [internal/car/car.go](../internal/car/car.go) |

---

## Coil (manufacturer) security perspective

Software engineers focus on TLS, JWTs, and API allowlists. When **Coil**'s automotive cybersecurity architects, CSMS managers, and homologation teams review remote diagnostics for the **Raiden**, they evaluate five additional dimensions:

### 1. Regulatory & legal compliance
- **UN ECE R155 (CSMS):** Mandatory for type-approval of new vehicles in the EU, UK, and Japan; South Korea has its own law based on it. Remote diagnostic backends, cellular links, and diagnostic interfaces are explicitly listed threat vectors (Annex 5). The OEM must maintain a continuous **TARA (Threat Analysis and Risk Assessment)**, vulnerability monitoring, and incident response across the car's lifetime.
- **ISO/SAE 21434:** The engineering standard behind R155—defines how risks are scored, flowed down to Tier-1 ECU suppliers, and verified through penetration testing.
- **UN ECE R156 (SUMS):** Mandatory as soon as remote diagnostics expands into remote coding or software updates (`/updates`).
- **GDPR & owner consent:** A VIN combined with fault history and live telemetry is personal data in the EU. Requiring the owner to start the session, showing who is connected, and letting the owner tap **End** at any time helps meet EU consent and transparency rules.

### 2. Physical safety outranks availability (ISO 26262 meets ISO/SAE 21434)
- In web software, a breach causes data loss or downtime. In a vehicle, a compromised diagnostic session can affect **brakes, steering, or powertrain (ASIL-D)**.
- **The car is always the final safety authority:** The vehicle's own gateway must verify safe physical state (stationary / Park, ignition state, battery voltage) and enforce a **diagnostic firewall** isolating the telematics unit from safety-critical CAN/Ethernet buses.
- **Read-only first:** Starting read-only keeps the TARA safety impact low. Enabling active actuator tests (`POST /operations`) or coding writes (`PUT /configurations`) requires much stricter safety gating and approval workflows.

### 3. Preventing fleet-wide ("Break Once, Run Everywhere") attacks
An OEM's primary concern is preventing one leaked secret or breached backend from compromising **millions of vehicles at once**:
- **Zero shared fleet secrets:** Every vehicle gets a unique identity key generated inside a **Hardware Security Module (HSM / Secure Element)** at the factory that can never be exported or cloned.
- **No unsolicited remote access:** A compromised dealership account must never be able to silently query any VIN on the road. Binding the session to an **owner-initiated one-time code** (or verified dealership work order + owner opt-in) blocks fleet-wide scanning.
- **Fleet kill switch:** If the cloud diagnostic service is compromised, the OEM must be able to globally disable remote diagnostic sessions or revoke backend trust without affecting normal driving.

### 4. The 15–20 year vehicle lifecycle
- **Offline-tolerant certificate rotation:** Cars sit in underground garages for months. Renewal protocols (EST, SCEP, or IoT Fleet Provisioning) must handle long offline periods and **real-time clock (RTC) loss** (if a dead 12 V battery resets the car's clock to 1970, standard certificate expiry checks fail).
- **Cryptographic agility:** Hardware selected today must survive algorithm deprecations and future post-quantum migration over a 15–20 year service life.

### 5. Supply chain, Right to Repair & forensic auditability
- **Tier-1 suppliers:** OEMs integrate ECUs from Bosch, Continental, ZF, and others. The OEM must own the **PKI root of trust** and verify that no legacy UDS seed-key backdoors remain exposed behind the SOVD gateway.
- **Independent workshops (EU SERMI / Right to Repair):** Under EU regulations (SERMI), OEMs must provide accredited independent mechanics access to security-related diagnostics. The OAuth 2.0 / OIDC + RBAC layer must cleanly separate **factory engineers**, **authorized dealers**, and **independent SERMI workshops**.
- **Non-repudiation:** If an accident occurs after a remote session, regulators and courts may ask for an immutable audit trail proving *who* connected, *what* was read or changed, and *that the owner consented*.

---

## PoC vs. Production security

What a production **Coil** deployment adds on top of this PoC:

- **Local dev transport vs. production TLS:** In the local PoC dev setup, the browser talks plain `ws://` to the Vite dev server (which proxies to `wss://localhost:8444/tech` with certificate verification disabled) and sends the test password to local Floci over plain `http://localhost:4566`. That stays on localhost for development only—never expose the Vite dev server on a network; production serves the web app over HTTPS/WSS with trusted CA certificates end-to-end.
- **Hardware-backed keys:** In the PoC, `certs/car-<VIN>-key.pem` sits on disk (`0600`). In a real vehicle, the private key is generated inside a **TPM / HSM / Secure Element** and can never be exported.
- **Automated certificate lifecycle:** Production fleets use short-lived certificates rotated automatically before expiry (via AWS IoT Core Fleet Provisioning, EST, or SCEP) plus revocation checking (CRL / OCSP) to block compromised ECUs.
- **OAuth 2.0 + PKCE + fine-grained RBAC:** Replace `USER_PASSWORD_AUTH` with Authorization Code + PKCE, company SSO + MFA, and scoped Access Tokens separating read-only diagnostics from gated write/flashing operations.
- **Persistent audit log & rate limiting:** Stream structured audit logs to immutable cloud storage (e.g., CloudTrail / SIEM), front `/tech` with a WAF / edge rate limiter, and enforce per-certificate connection limits inside the session service for `/car` (which receives TLS 1.3 mTLS passthrough via an L4 NLB).
