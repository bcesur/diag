# Remote Diagnosis PoC Implementation Plan

> **Historical note:** Implemented in December 2026. Kept as history; the code and README are current.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the README's proof of concept: a technician signs in with Cognito (on Floci), enters the one-time code shown on a simulated parked car, gets a fault snapshot, then sends read-only SOVD requests that one Go session service relays live.

**Architecture:** One Go session service with two TLS listeners: `:8443` for cars (mTLS, the car connects out) and `:8444` for technicians (Cognito ID token in the first message). It holds codes and sessions in memory and relays JSON messages between one car WebSocket and one technician WebSocket. A Go program plays the car: an SOVD handler over fixed data plus an owner console. A React app is the technician UI, and Floci in Docker provides Cognito.

**Tech Stack:** Go 1.27 (`github.com/coder/websocket` v1.8.16, `github.com/lestrrat-go/jwx/v3` v3.5.1, standard library `crypto/x509`, `log/slog`, `testing`). React + TypeScript + Vite, Vitest. Floci `floci/floci:2.6.0` on Colima. AWS CLI v2 for setup.

**Spec:** `README.md` (the same content as `remote-diagnosis-architecture.html`).

## Global Constraints

- Read-only: the service relays only `GET` requests whose path is on the allowlist, and the car answers only its fixed list of read requests ("Relays only requests on a read-only list").
- Codes: "Codes work once and expire after 10 minutes, and a few wrong tries lock out the technician". This plan uses 6 digits, a 10-minute TTL, and 5 wrong tries locking that technician for 15 minutes.
- Car: "Connects only when parked with enough battery" means gear `P` and at least 12.0 V. "Closes the session as soon as it leaves Park."
- Car ↔ service: WSS + mTLS, "a certificate per car" from a test CA, and "the car connects out". The VIN is the certificate's Common Name.
- Technician ↔ service: WSS + Cognito token. "A code only works for a signed-in technician."
- Car screen: "Shows who is connected; the owner can end it at any time."
- Audit: every relayed request is logged with "who, which car, what and when".
- "Codes and sessions held in memory", single instance. No IoT Core and no DynamoDB: Cognito on Floci is the only AWS piece. Company SSO and MFA are not tested locally.
- DoIP is not part of the PoC.
- Commit messages never contain `Co-Authored-By` or any AI attribution.
- Fixed names: Go module `github.com/bcesur/diag`, test VIN `TSTCAR00000000001`, test technician `alice` (name `Alice Technician`, password `Diag-Test-2026!`, local test value only).

## Review Focus

1. **The technician closes the browser tab mid-session.** The car gets `ended` with reason `technician_left` and shows it, and the session is freed. Test: Task 7 `TestTechnicianLeavingEndsCarSession`.
2. **The car's connection drops mid-session (mobile network).** The technician gets `ended` with reason `car_disconnected` instead of a frozen screen. Test: Task 7 `TestCarDropEndsTechnicianSession`.
3. **The car connects again while an older connection is waiting or live** (owner taps start again, or a reconnect after a network drop). The older connection ends with `replaced`, and so does its technician if there is one. Its code stops working, and the new code works. Tests: Task 6 `TestSecondCarConnectionReplacesFirst`, Task 7 `TestReplacedCodeIsRejected`, `TestReplacingLiveCarEndsBoth`.
4. **The technician sends a path that tries to escape the allowlist** (`..`, `%2e`, query strings, write-like resources, paths the car has no route for). The answer is 403 and nothing reaches the car. Tests: Task 7 `TestAllowed`, `TestDisallowedRequestNeverReachesCar`.
5. **A client sends malformed JSON or a message that doesn't fit.** Only that connection closes, and other sessions keep working. Test: Task 7 `TestMalformedMessageOnlyClosesThatConnection`.

---

## File Structure

```
go.mod, go.sum, .gitignore
scripts/dev-floci.sh            Floci container + Cognito pool, client and user; writes .env
internal/devpki/devpki.go       test CA, server and car certificates
cmd/devcerts/main.go            writes certs/ for local runs
internal/protocol/protocol.go   WebSocket message types shared by service and car
internal/car/fixture.go         fixed components, versions, faults, data values
internal/car/sovd.go            read-only SOVD HTTP handler over the fixture
internal/car/car.go             car state, safety checks, RunSession over WebSocket
cmd/car/main.go                 owner console: start, end, drive, park, battery, status, quit
internal/auth/verifier.go       Cognito ID-token verification against the pool's JWKS
internal/session/codes.go       one-time codes and wrong-try lockout
internal/session/allowlist.go   read-only request allowlist
internal/session/server.go      car and technician handlers, linking, relay, audit log
internal/testenv/testenv.go     test helpers: running server, dialers, fake verifier
cmd/session/main.go             two TLS listeners, config from environment
web/                            Vite React TS app
  vite.config.ts                envDir '..', /tech WebSocket proxy to :8444
  src/protocol.ts               TypeScript copy of internal/protocol
  src/cognito.ts                signIn via InitiateAuth
  src/session.ts                session state reducer + WebSocket wrapper
  src/App.tsx, src/Login.tsx, src/CodeEntry.tsx, src/SessionView.tsx
```

## Message Protocol

Every WebSocket message is one JSON object with a `type`. Tasks 3, 6, 7, 8 and 9 all use this table.

| type | direction | fields |
|---|---|---|
| `code` | service → car | `code`, `expires_at` |
| `started` | service → car | `technician` |
| `snapshot_request` | service → car | none |
| `snapshot` | car → service → technician | `components` |
| `join` | technician → service (first message) | `token`, `code` |
| `joined` | service → technician | `vin`, `technician` |
| `request` | technician → service → car | `id`, `method`, `path` |
| `response` | car → service → technician | `id`, `status`, `body` |
| `end` | car → service | `reason`: `owner_ended` or `not_parked` |
| `ended` | service → car or technician, then close | `reason`: `owner_ended`, `not_parked`, `technician_left`, `car_disconnected`, `code_expired`, `replaced` |
| `error` | service → technician, then close | `error`: `unauthorized`, `invalid_code`, `locked`, `bad_message` |

Test blocks below show each test's setup and assertions. A trailing comment gives the expected value; write each one as a `t.Fatalf` (Go) or `expect` (Vitest) check.

---

### Task 1: Floci with Cognito for local sign-in

**Files:**
- Create: `scripts/dev-floci.sh`, `.gitignore`

**Interfaces:**
- Produces: repo-root `.env` holding `AWS_ACCESS_KEY_ID=test`, `AWS_SECRET_ACCESS_KEY=test`, `AWS_DEFAULT_REGION=eu-central-1`, `AWS_ENDPOINT_URL=http://localhost:4566`, `COGNITO_ISSUER`, `COGNITO_CLIENT_ID`, `VITE_COGNITO_ENDPOINT=http://localhost:4566/`, `VITE_COGNITO_CLIENT_ID`. The Go service reads it with `set -a; source .env; set +a`. Vite reads its `VITE_` lines through `envDir: '..'`.

- [ ] **Step 1: Install prerequisites and start Docker**

Run: `brew install colima docker awscli && colima start`
Expected: `docker info --format '{{.ServerVersion}}'` prints a version.

- [ ] **Step 2: Write `scripts/dev-floci.sh` (executable) and `.gitignore` containing `.env`**

The script does these steps in order, with `set -euo pipefail` and working from the repo root:
1. Export the four `AWS_*` values above.
2. Replace any old container: `docker rm -f floci`, then `docker run -d --name floci -p 4566:4566 -e EXTRA_CORS_ALLOWED_ORIGINS=http://localhost:5173 floci/floci:2.6.0`.
3. Wait until `curl -sf $AWS_ENDPOINT_URL/_localstack/health` succeeds.
4. `aws cognito-idp create-user-pool --pool-name diag-technicians`, keeping `UserPool.Id` as POOL.
5. `create-user-pool-client --client-name diag-web --explicit-auth-flows ALLOW_USER_PASSWORD_AUTH ALLOW_REFRESH_TOKEN_AUTH` with no secret, keeping `UserPoolClient.ClientId`.
6. `admin-create-user --username alice --message-action SUPPRESS --user-attributes Name=name,Value="Alice Technician" Name=email,Value=alice@workshop.test Name=email_verified,Value=true`.
7. `admin-set-user-password --username alice --password 'Diag-Test-2026!' --permanent`.
8. Read `issuer` from `$AWS_ENDPOINT_URL/$POOL/.well-known/openid-configuration` with a `python3 -c` JSON one-liner.
9. Write `.env` and print POOL, the client ID and the issuer.

The header comment says to re-run it after Floci restarts, because Floci keeps its data in memory.

- [ ] **Step 3: Run it**

Run: `scripts/dev-floci.sh`
Expected: it prints a pool ID, a client ID and an issuer, and `.env` exists.

- [ ] **Step 4: Verify sign-in and the ID token's claims**

```bash
set -a; source .env; set +a
TOKEN=$(aws cognito-idp initiate-auth --auth-flow USER_PASSWORD_AUTH --client-id "$COGNITO_CLIENT_ID" \
  --auth-parameters USERNAME=alice,PASSWORD='Diag-Test-2026!' --query AuthenticationResult.IdToken --output text)
python3 -c 'import sys,json,base64;p=sys.argv[1].split(".")[1];print(json.loads(base64.urlsafe_b64decode(p+"="*(-len(p)%4))))' "$TOKEN"
```
Expected: `token_use` is `id`, `aud` equals `$COGNITO_CLIENT_ID`, `iss` equals `$COGNITO_ISSUER`, and `name` is `Alice Technician`. If any differs, stop and report it, because Task 5 depends on these claims.

- [ ] **Step 5: Verify the browser origin is allowed**

Run: `curl -si -X OPTIONS http://localhost:4566/ -H 'Origin: http://localhost:5173' -H 'Access-Control-Request-Method: POST' -H 'Access-Control-Request-Headers: content-type,x-amz-target' | grep -i access-control-allow-origin`
Expected: `Access-Control-Allow-Origin: http://localhost:5173`

- [ ] **Step 6: Commit**

```bash
git add scripts/dev-floci.sh .gitignore
git commit -m "chore: add Floci Cognito dev setup"
```

---

### Task 2: Test certificate authority

**Files:**
- Create: `go.mod`, `internal/devpki/devpki.go`, `internal/devpki/devpki_test.go`, `cmd/devcerts/main.go`
- Modify: `.gitignore` (add `certs/`)

**Interfaces:**
- Produces:
  - `type CA struct { Cert *x509.Certificate; Key crypto.Signer }`
  - `func NewCA(name string) (*CA, error)`
  - `func (ca *CA) IssueServer(hosts ...string) (tls.Certificate, error)`: DNS or IP SANs, `ExtKeyUsageServerAuth`
  - `func (ca *CA) IssueClient(commonName string) (tls.Certificate, error)`: CN = VIN, `ExtKeyUsageClientAuth`
  - `func (ca *CA) Pool() *x509.CertPool`
  - `func (ca *CA) CertPEM() []byte`
  - `func WritePair(dir, name string, c tls.Certificate) error`: writes `name.pem` and `name-key.pem` (mode 0600)

  All keys are ECDSA P-256, valid for 1 year.

- [ ] **Step 1: `go mod init github.com/bcesur/diag`, then write the failing tests**

```go
func TestClientCertCarriesVINAndVerifies(t *testing.T) {
	ca, _ := NewCA("diag test CA")
	c, _ := ca.IssueClient("TSTCAR00000000001")
	leaf, _ := x509.ParseCertificate(c.Certificate[0])
	_, err := leaf.Verify(x509.VerifyOptions{Roots: ca.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	// err == nil; leaf.Subject.CommonName == "TSTCAR00000000001"
}
func TestServerCertCoversLocalhost(t *testing.T) {
	// IssueServer("localhost", "127.0.0.1"); Verify with DNSName "localhost" and KeyUsages ServerAuth → nil
}
func TestCertFromAnotherCAFails(t *testing.T) {
	// client cert from NewCA("other") verified against first CA's Pool() → error
}
```

- [ ] **Step 2: Run** `go test ./internal/devpki/`. Expected: FAIL (undefined: NewCA).
- [ ] **Step 3: Implement `internal/devpki/devpki.go`** using `crypto/x509` and `crypto/ecdsa`, with random 128-bit serial numbers.
- [ ] **Step 4: Run** `go test ./internal/devpki/`. Expected: PASS.
- [ ] **Step 5: Implement `cmd/devcerts/main.go`**

It takes a `-vin` flag (default `TSTCAR00000000001`) and writes into `certs/`: `ca.pem` (the CA key is not written), `server.pem`/`server-key.pem` for `localhost` and `127.0.0.1`, and `car-<VIN>.pem`/`car-<VIN>-key.pem`.
Run: `go run ./cmd/devcerts && ls certs`. Expected: those five files.

- [ ] **Step 6: Commit**

```bash
git add go.mod internal/devpki cmd/devcerts .gitignore
git commit -m "feat: add test certificate authority for cars and service"
```

---

### Task 3: Message types and the car's SOVD data

**Files:**
- Create: `internal/protocol/protocol.go`, `internal/car/fixture.go`, `internal/car/sovd.go`, `internal/car/sovd_test.go`

**Interfaces:**
- Produces, in `protocol`:
  - `type Message struct`: fields `Type`, `Code`, `ExpiresAt time.Time`, `Technician`, `VIN`, `Token`, `ID`, `Method`, `Path`, `Status int`, `Body json.RawMessage`, `Components []Component`, `Reason`, `Error`. JSON names are the snake_case names in the Message Protocol table. Every field is `omitempty`, except `ExpiresAt`, which is `omitzero`.
  - `type Component struct { ID, Name, Version string; Faults []Fault }` with JSON `id`, `name`, `version`, `faults`.
  - `type Fault struct { Code, Description, Status string }` with JSON `code`, `description`, `status`.
  - Constants for every `type`, `reason` and `error` value in the table.
- Produces, in `car`:
  - `type DataItem struct { ID, Name string; Value any; Unit string }`
  - `type FixtureComponent struct { protocol.Component; Data []DataItem }`
  - `func DefaultFixture() []FixtureComponent`
  - `func Snapshot(f []FixtureComponent) []protocol.Component`: `Faults` is never nil, so it encodes as `[]`
  - `func NewSOVDHandler(f []FixtureComponent) http.Handler`
  - `func Serve(h http.Handler, req protocol.Message) protocol.Message`: runs `req` through `h` with `httptest.NewRecorder` and returns `response{id, status, body}`. A body that isn't valid JSON (`ServeMux`'s plain-text 404 and 405) becomes `{"error":"<lower-case status text>"}`, because `json.RawMessage` refuses to marshal it.

Fixture values:

| id | name | version | faults | data (id, name, value, unit) |
|---|---|---|---|---|
| `engine` | Engine control module | 4.2.1 | `P0301` "Cylinder 1 misfire detected" `confirmed` | `coolant_temp` Coolant temperature 88 °C; `engine_speed` Engine speed 0 rpm |
| `brakes` | Brake control module | 2.0.3 | `C0035` "Left front wheel speed sensor circuit" `pending` | `brake_fluid_level` Brake fluid level "ok" "" |
| `battery` | Battery management system | 1.7.0 | none | `voltage` Battery voltage 12.4 V; `state_of_charge` State of charge 81 % |

SOVD routes (Go `ServeMux` method patterns, so other methods get 405):
- `GET /sovd/v1/components` returns `{"items":[{"id","name","version"}]}`.
- `GET /sovd/v1/components/{component}/faults` returns `{"items":[faults]}`.
- `GET /sovd/v1/components/{component}/data` returns `{"items":[{"id","name"}]}`.
- `GET /sovd/v1/components/{component}/data/{item}` returns `{"id","value","unit"}`.
- An unknown component or item returns 404 `{"error":"not found"}`.

- [ ] **Step 1: Write the failing tests** (helper: `do(t, method, path) (status int, body map[string]any)` calls `Serve(NewSOVDHandler(DefaultFixture()), request{ID "t", method, path})` and unmarshals `Body`)

```go
func TestComponentsListsThreeWithVersions(t *testing.T) // 200; len(items)==3; items[0] id "engine", version "4.2.1"
func TestEngineFaults(t *testing.T)        // /sovd/v1/components/engine/faults → items[0] code "P0301", status "confirmed"
func TestBatteryVoltage(t *testing.T)      // /sovd/v1/components/battery/data/voltage → value 12.4, unit "V"
func TestUnknownComponentIs404(t *testing.T) // /sovd/v1/components/gearbox/faults → 404, body error "not found"
func TestUnroutedPathIsJSON404(t *testing.T) // /sovd/v1/components/engine → 404, body error "not found"; Serve keeps ID "t"
func TestWriteMethodsAreRejected(t *testing.T) // POST and DELETE /sovd/v1/components/engine/faults → 405, body error "method not allowed"
func TestSnapshotHasFaultsAndVersions(t *testing.T) // Snapshot(DefaultFixture()): len 3; engine Faults[0].Code "P0301"; json of battery has "faults":[]
```

- [ ] **Step 2: Run** `go test ./internal/car/`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `protocol.go`, `fixture.go` and `sovd.go`.
- [ ] **Step 4: Run** `go test ./internal/car/`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add internal/protocol internal/car
git commit -m "feat: add message types and simulated SOVD data"
```

---

### Task 4: One-time codes and wrong-try lockout

**Files:**
- Create: `internal/session/codes.go`, `internal/session/codes_test.go` (`package session`)

**Interfaces:**
- Produces:
  - `var ErrInvalidCode = errors.New("invalid_code")` and `var ErrLocked = errors.New("locked")`. The texts equal the protocol `error` values.
  - `func NewCodeBook(ttl time.Duration, maxWrong int, lockout time.Duration) *CodeBook`
  - `func (b *CodeBook) Issue(vin string) (code string, expires time.Time)`: replaces that VIN's earlier code
  - `func (b *CodeBook) Redeem(technician, code string) (vin string, err error)`
  - `func (b *CodeBook) Revoke(vin string)`
  - Unexported field `now func() time.Time` (defaults to `time.Now`) so tests can move the clock.

  Codes are 6 digits from `crypto/rand`, zero-padded, and unique among live codes. It is safe for concurrent use. Wrong tries count per technician, and a successful redeem resets the count.

- [ ] **Step 1: Write the failing tests** (fake clock: `clock := time.Unix(0, 0); b.now = func() time.Time { return clock }`; `b := NewCodeBook(10*time.Minute, 5, 15*time.Minute)`; `wrong` is `"000000"`, or `"000001"` if that equals the code)

```go
func TestIssueGivesSixDigitsValidTenMinutes(t *testing.T) // code matches ^\d{6}$; expires == clock.Add(10*time.Minute)
func TestRedeemWorksOnce(t *testing.T)         // first Redeem("tech-1", code) → "TSTCAR00000000001", nil; second → ErrInvalidCode
func TestExpiredCodeIsInvalid(t *testing.T)    // clock += 10m+1s → ErrInvalidCode
func TestReissueReplacesOldCode(t *testing.T)  // c1, c2 := Issue(vin) twice; Redeem(c1) → ErrInvalidCode; Redeem(c2) → vin
func TestRevokedCodeIsInvalid(t *testing.T)    // Revoke(vin); Redeem(code) → ErrInvalidCode
func TestFiveWrongTriesLockTechnician(t *testing.T) // 5× Redeem("tech-1", wrong) → ErrInvalidCode; 6th with code → ErrLocked; Redeem("tech-2", code) → vin
func TestLockoutEndsAfterFifteenMinutes(t *testing.T) // after lock: clock += 15m+1s; new Issue; Redeem("tech-1", newCode) → vin
```

- [ ] **Step 2: Run** `go test ./internal/session/`. Expected: FAIL (undefined: NewCodeBook).
- [ ] **Step 3: Implement `codes.go`.** Add the comment `// shortcut: in memory, single instance; move to a shared store when the service runs on more than one instance`.
- [ ] **Step 4: Run** `go test -race ./internal/session/`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add internal/session
git commit -m "feat: add one-time codes with expiry and lockout"
```

---

### Task 5: Cognito ID-token verification

**Files:**
- Create: `internal/auth/verifier.go`, `internal/auth/verifier_test.go`, `internal/auth/floci_test.go` (`//go:build floci`)

**Interfaces:**
- Produces:
  - `type Technician struct { Subject string; Name string }`
  - `func NewVerifier(ctx context.Context, issuer, clientID string) (*Verifier, error)`: the JWKS is at `issuer + "/.well-known/jwks.json"`, cached and refreshed by jwx's `jwk.Cache`
  - `func (v *Verifier) Verify(ctx context.Context, idToken string) (Technician, error)`

  Rules: an RS256 signature by a key in the JWKS; `iss` equals `issuer`; `aud` contains `clientID`; `token_use` equals `"id"`; `exp` is in the future. `Name` is the `name` claim, else `email`, else `cognito:username`.

- [ ] **Step 1: Write the failing tests.** The test helper `fakeIssuer(t) (issuer string, sign func(claims map[string]any) string)` starts an `httptest.Server` that serves an RSA-2048 public key at `/pool/.well-known/jwks.json` with `kid` `test-key`, `alg` `RS256` and `use` `sig`, like Floci's key set. Without `alg`, jwx skips the key and every test fails. The issuer is `srv.URL + "/pool"`. Default claims: `iss` = issuer, `aud` = `"test-client"`, `token_use` = `"id"`, `sub` = `"tech-1"`, `name` = `"Alice Technician"`, `email` = `"alice@workshop.test"`, `exp` = now + 1h. Tests override single claims.

```go
func TestValidIDToken(t *testing.T)          // Verify → Technician{Subject: "tech-1", Name: "Alice Technician"}, nil
func TestNameFallsBackToEmail(t *testing.T)  // name deleted → Name "alice@workshop.test"
func TestExpiredTokenRejected(t *testing.T)  // exp = now-1m → error
func TestWrongAudienceRejected(t *testing.T) // aud "other-client" → error
func TestAccessTokenRejected(t *testing.T)   // token_use "access" → error
func TestOtherIssuerRejected(t *testing.T)   // iss "http://evil.test/pool" → error
func TestForeignKeyRejected(t *testing.T)    // signed with a fresh RSA key, same kid → error
```

- [ ] **Step 2: Run** `go test ./internal/auth/`. Expected: FAIL (undefined: NewVerifier).
- [ ] **Step 3: Implement `verifier.go`** with `jwk.Cache` for the key set and `jwt.Parse` with `WithKeySet`, `WithIssuer`, `WithAudience`, `WithClaimValue("token_use", "id")` and `WithValidate(true)`.
- [ ] **Step 4: Run** `go test ./internal/auth/`. Expected: PASS.
- [ ] **Step 5: Write `floci_test.go`.** `TestFlociIDToken` signs in as `alice` by POSTing to `$AWS_ENDPOINT_URL/` with `X-Amz-Target: AWSCognitoIdentityProviderService.InitiateAuth`, `Content-Type: application/x-amz-json-1.1` and body `{"AuthFlow":"USER_PASSWORD_AUTH","ClientId":…,"AuthParameters":{"USERNAME":"alice","PASSWORD":"Diag-Test-2026!"}}`. It reads `AuthenticationResult.IdToken`, verifies it with `NewVerifier($COGNITO_ISSUER, $COGNITO_CLIENT_ID)`, and expects Name `Alice Technician`.
- [ ] **Step 6: Run against Floci** (Task 1 running): `set -a; source .env; set +a; go test -tags floci -run TestFlociIDToken ./internal/auth/`. Expected: PASS.
- [ ] **Step 7: Commit**

```bash
git add go.mod go.sum internal/auth
git commit -m "feat: verify Cognito ID tokens against the pool's JWKS"
```

---

### Task 6: Session service, car side

**Files:**
- Create: `internal/session/server.go`, `internal/testenv/testenv.go`, `internal/session/server_car_test.go` (`package session_test`)

**Interfaces:**
- Consumes: `CodeBook` (Task 4), `protocol` (Task 3), `auth.Technician` (Task 5), `devpki` (Task 2).
- Produces, in `session`:
  - `type TokenVerifier interface { Verify(ctx context.Context, token string) (auth.Technician, error) }`
  - `type Config struct { CodeTTL time.Duration; MaxWrongTries int; Lockout time.Duration; JoinTimeout time.Duration; Verifier TokenVerifier; Log *slog.Logger }`
  - `func DefaultConfig() Config`: 10m, 5, 15m, 10s; `Verifier` and `Log` are nil, and `NewServer` uses `slog.Default()` when `Log` is nil
  - `func NewServer(cfg Config) *Server`
  - `func (s *Server) CarHandler() http.Handler`: the WebSocket at `/car`
- Produces, in `testenv`:
  - `type Env struct { CarURL string; CA *devpki.CA; Log *SafeBuffer }`
  - `func Start(t *testing.T, cfg session.Config) *Env`: an `httptest` TLS server for `CarHandler`, with `ClientAuth: tls.RequireAndVerifyClientCert`, `ClientCAs: ca.Pool()` and a server cert for `127.0.0.1`. It sets `cfg.Log` to a JSON `slog` logger writing to `Env.Log`.
  - `func (e *Env) DialCar(t *testing.T, vin string) *websocket.Conn`: presents `IssueClient(vin)`
  - `func Send(t *testing.T, c *websocket.Conn, m protocol.Message)`
  - `func Recv(t *testing.T, c *websocket.Conn) protocol.Message`: fails after 2s
  - `func ExpectSilence(t *testing.T, c *websocket.Conn, d time.Duration)`: fails if a message arrives within `d`. A timed-out read closes `c`, so call it last.
  - `type SafeBuffer` is a mutex-guarded `bytes.Buffer` with `String()`.
  - `func (e *Env) WaitLog(t *testing.T, substr string)`: polls `e.Log` every 10ms and fails if `substr` hasn't appeared within 2s.

Behaviour:
- The VIN is `r.TLS.PeerCertificates[0].Subject.CommonName`. Answer 401 when `r.TLS` has no verified chains, as defence in depth.
- Read messages with `c.Read` + `json.Unmarshal`, never `wsjson.Read`: on bad JSON it closes the socket with status 1007 before the server can answer. Writing with `wsjson.Write` is fine.
- The server keeps the car connection per VIN, and one mutex covers both registering a car (with `Issue`) and, in Task 7, `Redeem` plus linking. So a join can't link to a car connection that replaced the one its code was issued to.
- On accept: `Issue(vin)`, send `code`, and start a `time.AfterFunc(CodeTTL)` owned by this connection. If the connection is still waiting when it fires, send `ended{code_expired}`, revoke and close.
- A waiting car's connection is read the whole time, because coder/websocket only notices a close during a read. A waiting car's `end` revokes the code and closes.
- A new connection for a VIN that already has one sends the old one `ended{replaced}` and closes it.
- When a car connection closes, revoke the code only if that connection is still the VIN's current one, and log `car_left` with `vin`.

- [ ] **Step 1: Write the failing tests** (`vin := "TSTCAR00000000001"`)

```go
func TestCarWithoutCertificateIsRefused(t *testing.T) // websocket.Dial with TLS trusting env.CA but no client cert → error
func TestCarReceivesCode(t *testing.T)                // Recv: Type "code"; Code ^\d{6}$; ExpiresAt within 5s of now+10m
func TestCodeExpiryEndsCarConnection(t *testing.T)    // cfg.CodeTTL = 100ms; Recv code; Recv → Type "ended", Reason "code_expired"
func TestSecondCarConnectionReplacesFirst(t *testing.T) // c1 := DialCar; Recv code; c2 := DialCar; Recv(c2) code; Recv(c1) → ended "replaced"
```

- [ ] **Step 2: Run** `go test ./internal/session/`. Expected: FAIL (undefined: NewServer).
- [ ] **Step 3: Implement `server.go`'s car side and `testenv.go`** with `github.com/coder/websocket` (`websocket.Accept`, `c.Read`, `wsjson.Write`). Add the comment `// shortcut: sessions held in memory, single instance; a shared store is needed to run more than one`.
- [ ] **Step 4: Run** `go test -race ./internal/session/`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add go.mod go.sum internal/session internal/testenv
git commit -m "feat: accept cars over mTLS and issue one-time codes"
```

---

### Task 7: Session service, technician side, relay, audit log and binary

**Files:**
- Create: `internal/session/allowlist.go`, `internal/session/allowlist_test.go` (`package session`), `internal/session/server_tech_test.go` (`package session_test`), `cmd/session/main.go`
- Modify: `internal/session/server.go`, `internal/testenv/testenv.go`

**Interfaces:**
- Consumes: Task 6 `Server`, `Config`, `testenv`; Task 5 `auth.NewVerifier`.
- Produces:
  - `func Allowed(method, path string) bool`: `method == "GET"` and `path` matches `^/sovd/v1/components(/[a-z0-9_]+/(faults|data(/[a-z0-9_]+)?))?$`, which allows exactly the car's four routes
  - `func (s *Server) TechHandler() http.Handler`: the WebSocket at `/tech`
  - `testenv` additions: `Env.TechURL string`, a second TLS server without client certificates, `func (e *Env) DialTech(t *testing.T) *websocket.Conn`, and `var FakeVerifier session.TokenVerifier`. FakeVerifier maps `"alice-token"` to `{Subject: "tech-1", Name: "Alice Technician"}` and `"bob-token"` to `{Subject: "tech-2", Name: "Bob Technician"}`; any other token is an error. `Start` uses it when `cfg.Verifier` is nil.

Behaviour:
1. **Join.** The technician's first message must be `join` within `JoinTimeout`, otherwise the connection closes. The service calls `Verify(token)`, which can fail with `error{unauthorized}`, then, under the server mutex from Task 6, `Redeem(tech.Subject, code)` and the link. Redeem can fail with `error{invalid_code}` or `error{locked}`. Each failure closes the connection and logs `join_failed`. Linking stops the car's code-expiry timer.
2. **Link.** It sends the car `started{technician: Name}`, then `snapshot_request`, and sends the technician `joined{vin, technician}`. When the car's `snapshot` arrives, it is forwarded to the technician. It logs `session_started`.
3. **Requests.** If `!Allowed`, the technician gets `response{id, status: 403, body: {"error":"not allowed"}}` and the log gets `relay_denied`. Otherwise the request is forwarded to the car and logged as `relay` with `technician`, `vin`, `method` and `path`; slog adds the time. The car's `response` is forwarded to the technician.
4. **Ending.**
   - The car's `end{reason}` sends the technician `ended{reason}`.
   - If the car connection drops, the technician gets `ended{car_disconnected}`.
   - If the technician connection drops, the car gets `ended{technician_left}`.
   - If a new connection for the same VIN replaces a live car connection, both the old car and its technician get `ended{replaced}`.
   - Every ending closes both connections and logs `session_ended` with the reason.
5. **Malformed JSON, or a message that doesn't fit.** That means a `type` the peer may not send in its current state: the technician may send only `join` first and then `request`; a waiting car only `end`; a live car `snapshot`, `response` and `end`. It closes only that connection. The technician first gets `error{bad_message}`, and its partner is ended as if the connection had dropped.

`cmd/session` reads these environment variables:
- `CAR_ADDR`, default `:8443`
- `TECH_ADDR`, default `:8444`
- `CERT_DIR`, default `certs`
- `COGNITO_ISSUER` and `COGNITO_CLIENT_ID`, both required

It serves `CarHandler` with `RequireAndVerifyClientCert` against `ca.pem`, and `TechHandler` with no client certificates. Both use `server.pem`. At startup it logs `listening` with both addresses.

- [ ] **Step 1: Write the failing allowlist test**

```go
func TestAllowed(t *testing.T) {
	ok := []string{"/sovd/v1/components", "/sovd/v1/components/engine/faults", "/sovd/v1/components/battery/data", "/sovd/v1/components/battery/data/voltage"}
	bad := []string{"/sovd/v1/components/../admin", "/sovd/v1/components/%2e%2e/faults", "/sovd/v1/components/engine/faults?x=1",
		"/sovd/v1/components/engine/operations/reset", "/sovd/v1/components/engine/faults/", "/other",
		"/sovd/v1/components/engine", "/sovd/v1/components/engine/faults/extra"}
	// Allowed("GET", p) true for ok, false for bad; Allowed("POST", ok[1]) false; Allowed("DELETE", ok[1]) false
}
```

- [ ] **Step 2: Write the failing server tests.** The helper `startSession(t, env, vin, token) (car, tech *websocket.Conn, code string)` dials the car, receives `code`, dials the technician and sends `join`. The car then receives `started` and `snapshot_request` and sends back `snapshot{Components: car.Snapshot(car.DefaultFixture())}`. The technician receives `joined` and `snapshot`.

```go
func TestJoinStartsSessionWithSnapshot(t *testing.T)   // car started.Technician "Alice Technician"; tech joined.VIN vin; tech snapshot.Components[0].ID "engine"
func TestBadTokenIsRejected(t *testing.T)              // join{token:"nope", code} → tech error "unauthorized"; ExpectSilence(car, 200ms)
func TestCodeWorksOnce(t *testing.T)                   // after startSession, bob joins with same code → error "invalid_code"
func TestFiveWrongCodesLockTechnician(t *testing.T)    // 5 fresh tech connections with a wrong code (picked as in Task 4) → "invalid_code"; 6th with right code → "locked"
func TestReplacedCodeIsRejected(t *testing.T)          // car1 code1, car2 (same vin) code2; join code1 → "invalid_code"; join code2 → joined
func TestWaitingCarLeavingRevokesCode(t *testing.T)    // subtests "end" (car sends end{owner_ended}) and "close" (car.CloseNow()):
                                                       // env.WaitLog(`"msg":"car_left"`); join with that code → "invalid_code"
func TestReplacingLiveCarEndsBoth(t *testing.T)        // startSession; DialCar same vin → Recv code; old car ended "replaced"; tech ended "replaced"
func TestRelayRoundTrip(t *testing.T)                  // tech request{ID "r1", GET /sovd/v1/components/engine/faults} → car Recv same ID/Method/Path;
                                                       // car response{ID "r1", Status 200, Body `{"items":[]}`} → tech Recv same
func TestDisallowedRequestNeverReachesCar(t *testing.T) // tech request{ID "r2", POST same path} → tech response Status 403; ExpectSilence(car, 200ms)
func TestRelayIsAudited(t *testing.T)                  // after round trip env.Log.String() has a line with "msg":"relay","technician":"Alice Technician",
                                                       // "vin":"TSTCAR00000000001","method":"GET","path":"/sovd/v1/components/engine/faults"
func TestCarEndReachesTechnician(t *testing.T)         // car end{not_parked} → tech ended "not_parked"
func TestTechnicianLeavingEndsCarSession(t *testing.T) // tech.Close(websocket.StatusNormalClosure, "") → car ended "technician_left"
func TestCarDropEndsTechnicianSession(t *testing.T)    // car.CloseNow() → tech ended "car_disconnected"
func TestMalformedMessageOnlyClosesThatConnection(t *testing.T) // sessions A (vin, alice) and B ("TSTCAR00000000002", bob);
                                                       // A tech writes text "not json" → A tech error "bad_message"; A car ended "technician_left";
                                                       // B relay round trip still works
func TestUnexpectedTypeIsBadMessage(t *testing.T)      // startSession; tech sends a second join → tech error "bad_message"; car ended "technician_left"
```

- [ ] **Step 3: Run** `go test ./internal/session/`. Expected: FAIL (undefined: Allowed, TechHandler).
- [ ] **Step 4: Implement** `allowlist.go`, the technician side of `server.go`, and the `testenv` additions.
- [ ] **Step 5: Run** `go test -race ./...`. Expected: PASS.
- [ ] **Step 6: Implement `cmd/session/main.go` and smoke-run it** (Tasks 1 and 2 done): `set -a; source .env; set +a; go run ./cmd/session`. Expected: a JSON log line with `"msg":"listening"`, `car` `:8443` and `tech` `:8444`. Stop it with Ctrl-C.
- [ ] **Step 7: Commit**

```bash
git add internal/session internal/testenv cmd/session
git commit -m "feat: link technicians by code and relay read-only SOVD requests"
```

---

### Task 8: Simulated car

**Files:**
- Create: `internal/car/car.go`, `internal/car/car_test.go` (`package car_test`), `cmd/car/main.go`

**Interfaces:**
- Consumes: Task 3 `DefaultFixture`, `Snapshot`, `NewSOVDHandler`, `Serve`; Task 7 `testenv` (real server) and `FakeVerifier`.
- Produces:
  - `var ErrNotParked`, `var ErrLowBattery`, `const MinBatteryVolts = 12.0`
  - `type Car struct { VIN string; Gear string; BatteryVolts float64; Fixture []FixtureComponent }`
  - `func (c *Car) CanStart() error`: requires `Gear == "P"` and `BatteryVolts >= MinBatteryVolts`
  - `type Screen interface { ShowCode(code string, expires time.Time); ShowConnected(technician string); ShowEnded(reason string) }`
  - `type OwnerAction int` with `const ( ActionEnd OwnerAction = iota; ActionLeavePark )`
  - `func RunSession(ctx context.Context, url string, tlsCfg *tls.Config, c *Car, owner <-chan OwnerAction, screen Screen) (reason string, err error)`

Behaviour:
- `CanStart` runs before dialing.
- On `code`, call `ShowCode`. On `started`, call `ShowConnected`. On `snapshot_request`, send `snapshot{Snapshot(c.Fixture)}`.
- On `request`, send `Serve(NewSOVDHandler(c.Fixture), m)` (Task 3).
- On `ended`, call `ShowEnded(reason)` and return the reason.
- `ActionEnd` sends `end{owner_ended}` and `ActionLeavePark` sends `end{not_parked}`. Both then call `ShowEnded` and return.

`cmd/car` takes the flags `-vin` (default `TSTCAR00000000001`), `-url` (default `wss://localhost:8443/car`) and `-certs` (default `certs`). It starts parked with 12.4 V. Its console reads one command per line from stdin:
- `start`: runs `RunSession` in a goroutine with a copy of the car. It refuses while a session is running.
- `end`
- `drive`: sets the gear to D and sends `ActionLeavePark` if a session is running
- `park`
- `battery <volts>`: sets `BatteryVolts` and the fixture's `voltage` value, so SOVD reports the same number. It refuses while a session is running.
- `status`
- `quit`

The console and the session goroutine share only a mutex-guarded "running" flag and the `owner` channel. `owner` has a buffer of 1, and the console sends with `select` and `default`, so a session that just ended can't block it.

The screen prints exactly:
- `Code: 123456 (valid until 15:04)`
- `Connected: Alice Technician`
- `Session ended: not_parked`
- `Session failed: <error>` when `RunSession` returns an error, such as a refused start or a lost connection

- [ ] **Step 1: Write the failing tests.** The fake screen pushes onto channels `codes`, `connected` and `ended`. `cfg := env.CarTLS(vin)` is a `*tls.Config` with the car certificate and the CA as root; add `func (e *Env) CarTLS(vin string) *tls.Config` to `testenv`, which `DialCar` then uses.

```go
func TestRefusesWhenNotParked(t *testing.T)  // Car{Gear: "D", BatteryVolts: 12.4} → RunSession err ErrNotParked
func TestRefusesOnLowBattery(t *testing.T)   // Car{Gear: "P", BatteryVolts: 11.5} → ErrLowBattery
func TestFullSession(t *testing.T) {
	// go RunSession(ctx, env.CarURL, env.CarTLS(vin), &car.Car{VIN: vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture()}, owner, screen)
	// code := <-screen.codes; tech joins with "alice-token" → joined; snapshot has 3 components, engine fault "P0301"
	// <-screen.connected == "Alice Technician"
	// tech request{ID "r1", GET /sovd/v1/components/battery/data/voltage} → response Status 200, body value 12.4
	// owner <- car.ActionLeavePark → tech ended "not_parked"; RunSession returns "not_parked", nil
}
func TestOwnerEndsSession(t *testing.T) // same start; owner <- car.ActionEnd → tech ended "owner_ended"
```

- [ ] **Step 2: Run** `go test ./internal/car/`. Expected: FAIL (undefined: RunSession).
- [ ] **Step 3: Implement** `car.go`, the `testenv.CarTLS` helper, and `cmd/car/main.go`.
- [ ] **Step 4: Run** `go test -race ./... && go build -race -o /tmp/diag-car ./cmd/car`. Expected: PASS and a binary. Then run `/tmp/diag-car` against the session service from Task 7 Step 6, type `start`, `start`, `battery 11`, `drive`, `drive`, `status`, `quit`. Expected: the second `start` and the `battery` are refused, nothing blocks, and no `DATA RACE` report appears.
- [ ] **Step 5: Commit**

```bash
git add internal/car internal/testenv cmd/car
git commit -m "feat: add simulated car with owner console and safety checks"
```

---

### Task 9: Web app sign-in and session logic

**Files:**
- Create: `web/` (Vite `react-ts` template), `web/src/protocol.ts`, `web/src/cognito.ts`, `web/src/cognito.test.ts`, `web/src/session.ts`, `web/src/session.test.ts`
- Modify: `web/package.json` (add `"test": "vitest run"`)

**Interfaces:**
- Produces:
  - `protocol.ts`: `Message`, `Component`, `Fault` types with the same JSON field names as the Message Protocol table.
  - `cognito.ts`: `signIn(endpoint: string, clientId: string, username: string, password: string): Promise<string>`. It POSTs to `endpoint` with `content-type: application/x-amz-json-1.1`, `x-amz-target: AWSCognitoIdentityProviderService.InitiateAuth` and body `{AuthFlow: "USER_PASSWORD_AUTH", ClientId, AuthParameters: {USERNAME, PASSWORD}}`. It resolves to `AuthenticationResult.IdToken`. On a non-2xx answer it rejects with `Error(body.message)`. If a `ChallengeName` comes back, it rejects with `Error("Sign-in needs a step this PoC doesn't support")`.
  - `session.ts`:
    - `type Phase = 'joining' | 'live' | 'ended' | 'error'`
    - `interface Exchange { id: string; path: string; status?: number; body?: unknown }`
    - `interface SessionState { phase: Phase; vin?: string; technician?: string; snapshot?: Component[]; exchanges: Exchange[]; reason?: string; error?: string }`
    - `const initialState: SessionState` (phase `joining`, no exchanges)
    - `reduce(s: SessionState, m: Message): SessionState`
    - `addRequest(s: SessionState, path: string): [SessionState, Message]`: id `r1`, `r2`, and so on, method `GET`
    - `openSession(url: string, token: string, code: string, onMessage: (m: Message) => void): { send(m: Message): void; close(): void }`: sends `join` on open. If the socket closes before an `ended` or `error` arrived, and the caller didn't call `close()`, it calls `onMessage({type: 'error', error: 'connection_lost'})`. That also covers a service that can't be reached. `connection_lost` exists only in the web app, never on the wire.

- [ ] **Step 1: Scaffold** with `npm create vite@latest web -- --template react-ts && cd web && npm install && npm install -D vitest`. Then add the `test` script.
- [ ] **Step 2: Write the failing tests**

```ts
// cognito.test.ts (vi.stubGlobal('fetch', ...))
test('sends InitiateAuth and returns the ID token')      // headers and body as in Interfaces; resolves 'id-token-value'
test('rejects with the Cognito message on 400')          // 400 {"__type":"NotAuthorizedException","message":"Incorrect username or password."} → rejects with that message
// session.test.ts
test('joined goes live with vin and technician')         // reduce(initialState, {type:'joined', vin:'TSTCAR00000000001', technician:'Alice Technician'}).phase === 'live'
test('snapshot is stored')                               // .snapshot[0].id === 'engine'
test('response fills its exchange')                      // addRequest(s, '/sovd/v1/components/engine/faults') → message {type:'request', id:'r1', method:'GET', path}; reduce response r1 status 200 → exchanges[0].status === 200
test('ended keeps the reason')                           // {type:'ended', reason:'not_parked'} → phase 'ended', reason 'not_parked'
test('error keeps the error')                            // {type:'error', error:'invalid_code'} → phase 'error', error 'invalid_code'
// openSession, with vi.stubGlobal('WebSocket', FakeSocket); FakeSocket records send() and lets the test fire onopen/onmessage/onclose
test('sends join on open')                               // onopen → sent[0] parses to {type:'join', token:'t', code:'123456'}
test('a drop before ended reports connection_lost')      // onclose → onMessage called with {type:'error', error:'connection_lost'}
test('no connection_lost after ended or close()')        // onmessage ended, then onclose → onMessage called once; close(), then onclose → not called
```

- [ ] **Step 3: Run** `cd web && npm test`. Expected: FAIL (cannot resolve `./cognito`).
- [ ] **Step 4: Implement** `protocol.ts`, `cognito.ts` and `session.ts`.
- [ ] **Step 5: Run** `cd web && npm test`. Expected: PASS.
- [ ] **Step 6: Commit**

```bash
git add web
git commit -m "feat: add web app sign-in and session state"
```

---

### Task 10: Web app screens, dev proxy and run guide

**Files:**
- Create: `web/src/Login.tsx`, `web/src/CodeEntry.tsx`, `web/src/SessionView.tsx`
- Modify: `web/src/App.tsx`, `web/vite.config.ts`, `README.md` (add a "Run the PoC" section after "What the prototype needs")

**Interfaces:**
- Consumes: Task 9 `signIn`, `reduce`, `addRequest`, `openSession`; env `VITE_COGNITO_ENDPOINT`, `VITE_COGNITO_CLIENT_ID`.

Decisions:
- **`vite.config.ts`:** `envDir: '..'`, `server: { port: 5173, strictPort: true, proxy: { '/tech': { target: 'https://localhost:8444', ws: true, secure: false } } }`. Leave `changeOrigin` unset, so the service's same-origin WebSocket check sees matching `Origin` and `Host`. Add the comment `// shortcut: dev proxy skips the server-cert check; a deployed web app connects straight to wss:// with a public certificate`.
- **WebSocket URL:** `` `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/tech` ``.
- **`App`:** shows `Login`, then `CodeEntry`, then `SessionView`, keeping the ID token in memory only.
- **`Login`:** labelled username and password fields. Errors appear in a `role="alert"` element.
- **`CodeEntry`:** a labelled input "Code from the car screen" with `inputMode="numeric"` and `pattern="\d{6}"`.
- **`SessionView`:**
  - A header with the VIN and "Connected as {technician}".
  - A snapshot table with Component, Version and Faults columns (code + description + status, or "No faults").
  - A live panel: a component select (from the snapshot), a resource select ("Faults", "Data list", "Data item"), and an item id input when "Data item" is chosen. It builds the path, and a Send button calls `addRequest`.
  - A list of exchanges showing the path, status and formatted JSON body.
  - A banner when the session ends or fails, with an "Enter another code" button that closes the socket and goes back to `CodeEntry`. On `unauthorized` the button is "Sign in again" instead: it drops the token and goes back to `Login`.
- **Banner text** (only values the technician can receive):

| value | text |
|---|---|
| `owner_ended` | The owner ended the session. |
| `not_parked` | The car left Park, so the session ended. |
| `car_disconnected` | The car lost its connection. |
| `replaced` | The owner started a new session. Ask for the new code. |
| `unauthorized` | Your sign-in wasn't accepted. Sign in again. |
| `invalid_code` | Wrong or expired code. |
| `locked` | Too many wrong codes. Try again in 15 minutes. |
| `bad_message` | Something went wrong. Start again. |
| `connection_lost` | Lost the connection to the session service. |

- [ ] **Step 1: Implement** the config and the three screens.
- [ ] **Step 2: Run** `cd web && npm run build && npm test`. Expected: the type-check and build succeed and the tests PASS.
- [ ] **Step 3: Run the whole PoC end to end**

1. `scripts/dev-floci.sh`
2. `go run ./cmd/devcerts`
3. Terminal A: `set -a; source .env; set +a; go run ./cmd/session`
4. Terminal B: `go run ./cmd/car`, then type `start`. Expected: `Code: NNNNNN (valid until HH:MM)`.
5. Terminal C: `cd web && npm run dev`, then open http://localhost:5173 and sign in as `alice` / `Diag-Test-2026!`.
6. Enter the code. Expected:
   - The web app shows `TSTCAR00000000001` and three components, with engine `P0301` and brakes `C0035`.
   - Terminal B shows `Connected: Alice Technician`.
   - Terminal A logs `session_started`.
7. Send Battery → Data item → `voltage`. Expected: status 200 with value `12.4`, and Terminal A logs `relay` with the technician, VIN, method and path.
8. In Terminal B, type `drive`. Expected: the web app shows "The car left Park, so the session ended." and Terminal B shows `Session ended: not_parked`.
9. Click "Enter another code", then type `park` and `start` in Terminal B and enter the new code. Expected: a new live session. Stop Terminal A. Expected: the web app shows "Lost the connection to the session service." and Terminal B shows `Session failed: …`.

- [ ] **Step 4: Add "Run the PoC" to `README.md`:** the prerequisites from Task 1 Step 1 and the commands from Step 3, each in its own fenced `bash` block. Add `- [Run the PoC](#run-the-poc)` to the list of links at the top, and reword the note on line 5 to "The architecture, with hand-drawn diagrams, is also in [remote-diagnosis-architecture.html](remote-diagnosis-architecture.html)."
- [ ] **Step 5: Commit**

```bash
git add web README.md
git commit -m "feat: add technician screens and PoC run guide"
```
