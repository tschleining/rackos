# Management Authentication

RackOS provides administrator authentication through persistent server-side sessions, secure browser cookies, strict request validation, and an authenticated management API router.

## Implementation Status

The administrator authentication API, persistent session repository, authenticated management router, and browser authentication interface are integrated into the running RackOS appliance.

Administrator authentication and management HTTPS are mandatory.

The appliance requires an initialized, active administrator account before starting network services.

Every console build provides:

- Administrator login and logout.
- Read-only session restoration.
- Protected application routing and navigation.
- Session expiration verification.
- Throttled administrator activity renewal.
- Cross-tab session synchronization.
- Independent management query caches per authentication generation.
- Cancellation and eviction of retired query caches.
- Fail-closed handling of authentication infrastructure failures.
- Generic authentication error presentation.
- Login rate-limit feedback.

There is no unauthenticated management mode or frontend authentication build switch.

The embedded console entry point and static assets remain accessible without authentication so an administrator can load the login interface. Protected management data remains inaccessible without a valid administrator session.

RackOS remains pre-alpha software. Mandatory authentication does not imply production readiness or support for remote management.

## Administrator Initialization

On a fresh installation, the appliance initializes its SQLite database and exits before starting network services.

With the appliance stopped, initialize the administrator using:

```bash
./bin/rackosctl admin init \
  --username admin \
  --confirm-offline \
  --data-dir ./data
```

The administrator password is entered interactively and confirmed before being stored.

Administrator passwords require between 15 and 128 Unicode characters after normalization. Password selection is checked against an embedded common-password dataset, predictable RackOS-specific passwords, and the administrator username.

Password verification uses the versioned Argon2id password scheme.

Verify initialization with:

```bash
./bin/rackosctl admin status --data-dir ./data
```

An existing administrator password can be replaced offline:

```bash
./bin/rackosctl admin reset-password \
  --username admin \
  --confirm-offline \
  --data-dir ./data
```

Password replacement invalidates existing administrator sessions transactionally.

The appliance must be stopped during administrator initialization or password recovery. The `--confirm-offline` option represents the operator's confirmation that the appliance is stopped; it is not an operating system process lock.

Existing installations without an administrator must complete initialization before restarting network services.

The appliance refuses to start when its administrator account is inactive. Password replacement is not an administrator reactivation mechanism.

## Authentication Policy

The authenticated management router requires a valid administrator session by default.

| Method | Endpoint | Authentication | CSRF Protection |
| --- | --- | --- | --- |
| GET, HEAD | `/healthz` | No | No |
| GET, HEAD | `/readyz` | No | No |
| GET, HEAD | `/api/v1/version` | No | No |
| POST | `/api/v1/auth/login` | No | Yes |
| POST | `/api/v1/auth/logout` | Yes | Yes |
| GET, HEAD | `/api/v1/auth/session` | Yes | No |
| POST | `/api/v1/auth/activity` | Yes | Yes |

All other management endpoints require authentication.

Public authentication exceptions match exact HTTP methods and canonical endpoint paths.

Encoded paths, alternate paths, unsupported methods, and newly introduced endpoints do not automatically inherit public access.

All authentication endpoints require HTTPS.

Public health, readiness, and version endpoints do not require an
administrator session, but the running appliance serves all management
requests exclusively over HTTPS using TLS 1.3.

`RACKOS_MANAGEMENT_TLS` defaults to true. Explicitly disabling
management TLS is rejected during configuration validation.

## Router Construction

The running appliance constructs its management server using
`NewAuthenticatedManagementServer`, which uses
`NewAuthenticatedManagementHandlerWithAuth` internally.

One administrator repository and one persistent session repository
are created per daemon instance.

Persisted sessions are invalidated before network listeners are created.
The authenticated router and session maintenance worker share the same
session repository instance.

Authentication endpoints and protected management routes share the same persistent session repository.

The router owns a shared login rate limiter.

The appliance must retain one router instance throughout its server lifetime.

The session repository must also be shared with daemon session maintenance.

Network-facing servers must retain bounded request read, write, and header timeouts.

## Login

    POST /api/v1/auth/login

Required headers:

    Content-Type: application/json
    X-RackOS-CSRF: 1
    Origin: <exact management origin>

Request body:

```json
{
  "username": "admin",
  "password": "example-password"
}
```

Usernames are validated and normalized using the existing administrator username policy.

Passwords retain their original whitespace and are verified using the existing Argon2id credential verification implementation.

Login does not reapply new-password blocklist requirements.

The request body is limited to 25,600 bytes, allowing JSON escape overhead for passwords up to the supported input limit of 4,096 bytes.

Login requests reject:

- Unknown or duplicate JSON fields.
- Incorrect field capitalization.
- Missing or null credential fields.
- Malformed Unicode and invalid UTF-8.
- Additional JSON documents and trailing non-whitespace content.
- Unsupported content types and encodings.
- Query parameters.
- Password inputs exceeding the supported limit.

Unknown and disabled administrator accounts perform dummy password verification to reduce account enumeration through timing differences.

Invalid credentials receive a generic authentication failure.

Malformed requests may receive validation errors independently of administrator account existence.

Dummy password verification does not guarantee identical response timings.

### Login Transaction

Successful password verification returns the original administrator snapshot associated with the verified credential revision.

Session issuance independently verifies that the administrator remains eligible and the credential revision remains unchanged.

The session, administrator last-login timestamp, and successful login audit event are committed atomically.

The browser receives its authentication cookie only after successful transaction commit.

Failed session issuance does not return an authentication cookie.

A successful login returns HTTP 200 and the public session response.

### Login Rate Limiting

| Setting | Value |
| --- | --- |
| Maximum admitted attempts | 5 |
| Rolling window | 60 seconds |
| Concurrent login operations | 1 |
| Scope | Shared management router |
| Successful login resets limit | No |
| Persistence | In-memory |
| Rejection status | HTTP 429 |

The production appliance must use a single shared router so the rate limiter applies appliance-wide.

Admitted attempts consume capacity regardless of whether authentication succeeds.

Malformed requests that pass local security and CSRF checks also consume capacity.

Requests rejected by local security, CSRF protection, or concurrent admission do not consume additional attempts.

Rate-limited responses include a Retry-After header containing a whole-second retry interval.

Rate limiter state resets when the daemon restarts.

The existing process-wide password hashing concurrency limit provides an additional resource protection boundary.

## Logout

    POST /api/v1/auth/logout

Logout requires an authenticated session, HTTPS, the exact management Origin, and the custom CSRF header.

Request bodies and query parameters are not permitted.

Logout permanently revokes only the current authenticated session.

Session deletion and the logout audit event are committed within the same transaction.

The browser authentication cookie is deleted only after successful transaction commit.

Successful logout returns HTTP 204 without a response body.

Failed revocation does not clear the authentication cookie.

Replaying a revoked token returns HTTP 401.

Other administrator sessions remain unaffected.

## Current Session

    GET /api/v1/auth/session

This endpoint returns the current authenticated session without modifying persistent session state.

HEAD is also supported.

The endpoint requires HTTPS and a valid authentication cookie.

A CSRF header is not required because this operation is read-only.

Request bodies and query parameters are not permitted.

Session inspection does not renew activity, extend expiration, or modify authentication cookies.

Successful session inspection returns HTTP 200 and the public session response.

## Session Activity

    POST /api/v1/auth/activity

This endpoint explicitly records administrator activity and renews the session inactivity window.

It requires HTTPS, an authenticated session, the exact management Origin, and the custom CSRF header.

Request bodies and query parameters are not permitted.

The session repository independently validates the session within the activity write transaction.

Activity renewal cannot:

- Restore an expired or revoked session.
- Extend the absolute session lifetime.
- Change the administrator identity.
- Change the original credential revision.
- Replace the authentication token.
- Renew unrelated administrator sessions.

Successful activity renewal returns HTTP 200 and updated public session metadata.

Background polling must not call the activity endpoint.

The frontend must distinguish genuine administrator interaction from automatic application activity and throttle renewal requests.

The server cannot independently establish that an activity request represents human interaction.

## Public Session Response

Successful login, current session inspection, and activity renewal return the following JSON structure:

```json
{
  "administrator_id": "12345678-1234-4000-8000-123456789abc",
  "created_at": "2026-11-27T12:00:00Z",
  "last_activity_at": "2026-11-27T12:10:00Z",
  "expires_at": "2026-11-28T00:00:00Z",
  "idle_expires_at": "2026-11-27T12:40:00Z"
}
```

All timestamps are represented in UTC.

| Field | Description |
| --- | --- |
| administrator_id | Authenticated administrator identity |
| created_at | Original session creation timestamp |
| last_activity_at | Latest recorded qualifying activity |
| expires_at | Absolute session expiration |
| idle_expires_at | Effective inactivity expiration |

The effective inactivity expiration cannot exceed the absolute session expiration.

Authentication tokens, password verification material, internal session identifiers, and credential revisions are excluded.

## Session Lifetime

| Setting | Value |
| --- | --- |
| Inactivity timeout | 30 minutes |
| Absolute session lifetime | 12 hours |
| Maximum active sessions | 10 |
| Maintenance interval | 1 minute |
| Restart behavior | Require reauthentication |

Ordinary management requests and current session inspection do not renew activity.

Sessions expire at the exact inactivity or absolute expiration boundary.

Server-side expiration remains authoritative regardless of browser cookie persistence.

## Session Cookies

| Attribute | Value |
| --- | --- |
| Name | `__Host-rackos_session` |
| Secure | Enabled |
| HttpOnly | Enabled |
| SameSite | Strict |
| Path | `/` |
| Domain | Not specified |
| Lifetime | Browser session |

Authentication tokens contain 256 bits of cryptographically generated randomness and use canonical unpadded Base64URL encoding.

Only token digests are persisted.

Duplicate, malformed, and noncanonical authentication cookies are rejected.

Authentication tokens must never appear in URLs, application logs, audit records, or JSON responses.

Cookies are scoped by host rather than TCP port. Management hosts must therefore not be treated as isolated from other services on the same host solely because they use different ports.

## CSRF Protection

Authentication, enrollment decision, and monitoring
configuration mutations require:

1. An actual HTTPS connection.
2. Exactly one matching Origin header.
3. Exactly one `X-RackOS-CSRF: 1` header.
4. Compliance with local management authority and Fetch Metadata validation.

The custom CSRF header is not a secret authentication token.

RackOS does not authorize cross-origin CORS requests.

Cross-origin form submissions cannot provide the required custom header.

Authentication, enrollment decision, and monitoring
configuration mutations do not accept requests with
missing or ambiguous Origin headers.

Non-browser clients performing administrative mutations
must explicitly supply the required Origin and custom
CSRF header.

Forwarded protocol headers are not trusted.

CSRF protection does not protect against same-origin cross-site scripting.

## Authentication Responses

| Status | Meaning |
| --- | --- |
| 200 | Successful login, session inspection, or activity renewal |
| 204 | Successful logout |
| 400 | Invalid authentication request |
| 401 | Invalid credentials or invalid session |
| 403 | Local management, HTTPS, or CSRF security violation |
| 405 | Unsupported method after required authentication |
| 409 | Maximum active session count reached |
| 413 | Login request body too large |
| 415 | Unsupported login content type or encoding |
| 429 | Login rate limit or password hashing capacity exhausted |
| 503 | Authentication infrastructure unavailable |

Authentication error responses use generic JSON error messages.

Example:

```json
{
  "error": "invalid administrator credentials"
}
```

Internal database errors and sensitive credential information are not exposed.

Management responses use:

    Cache-Control: no-store

Clients must distinguish invalid authentication from temporary authentication infrastructure failures.

HTTP 503 must not automatically be interpreted as session expiration.

## Enrollment Decision Authorization

Enrollment approval and rejection require a valid administrator session
and same-origin CSRF protection.

Persistent session authorization, the enrollment state transition,
and the corresponding audit event execute within one SQLite transaction.

Session authorization is revalidated before transaction commit.
Authorization or audit failures roll back the enrollment decision.

Administrator identity is derived from the authenticated session,
not from client-supplied mutation data.

Successful decisions produce enrollment.approved or enrollment.rejected
audit events using the enrollment_request target kind.

Enrollment reads and decisions do not renew session activity.

Approval does not register a device or activate monitoring credentials.
The agent must independently complete enrollment.

The console binds confirmation to the reviewed enrollment information.
Cached information alone cannot authorize a decision.

Uncertain decision outcomes require authoritative refresh rather
than automatic mutation replay.

Canceling a browser request cannot undo a committed transaction.

See [Agent Enrollment Approval](agent-enrollment-approval.md).


## Monitoring Mutation Authorization

Native monitoring configuration mutations require a valid
administrator session and same-origin CSRF protection.

The management authentication middleware establishes the
administrator session associated with the HTTP request.

The administrative monitoring repository independently
revalidates persistent session authorization within the
SQLite write transaction.

Configuration revision validation, configuration mutation,
and administrative audit recording execute within that
transaction.

Session authorization is revalidated before transaction
commit.

Authorization or audit failures roll back configuration
changes and associated execution history deletion.

Administrator identity is derived from the authenticated
session rather than client-supplied mutation data.

Monitoring reads and mutations do not renew administrator
session activity.

Identical configuration changes require valid authorization
and the current revision even when no persistent change
is necessary.

Monitoring configuration administration does not grant
additional outbound network permissions.

See [Appliance-Native Monitoring Management API](monitoring-api.md).


## Security Boundaries

Management access remains restricted to explicit loopback IP addresses.

Remote management, reverse proxy deployment, and port forwarding are not supported.

Authentication establishes administrator identity but does not replace operation-specific authorization.

Sensitive mutations must enforce authorization at their transaction boundary.

A malicious local process may exhaust the shared login attempt budget and temporarily prevent legitimate login attempts.

Repeated successful logins can create additional sessions until the configured capacity limit is reached.

If a connection fails after session issuance commits but before cookie delivery, the unused session may persist until expiration or cleanup.

New administrator passwords are checked against an embedded,
revision-pinned common-password dataset and a supplemental
RackOS-specific blocklist.

The dataset requires no external service or runtime download.
It is not a comprehensive compromised-password database.

Blocklist updates do not invalidate existing administrator
credentials during password verification.

Password buffer clearing provides best-effort memory hygiene rather than guaranteed secret erasure.

## Testing

Authentication and session security regression tests:

```sh
go test -race -shuffle=on -count=3 \
  ./internal/appliance/httpserver \
  ./internal/appliance/session \
  ./internal/appliance/admin \
  ./internal/appliance/auth
```

Complete persistent HTTPS authentication lifecycle:

```sh
go test -race -count=1 \
  -run '^TestAuthRouterPersistentLifecycle$' \
  ./internal/appliance/httpserver
```

Complete backend regression suite:

```sh
go test -race -count=1 ./...
```

Live daemon regression:

```
go test -race -count=1 \
  -run '^TestDaemonEnforcesManagementAuthentication$' \
  ./cmd/rackosd
```

Integration tests exercise real HTTPS connections, persistent SQLite sessions, Argon2id verification, HTTP cookie-jar behavior, and transactional audit logging.

The authentication-enabled frontend is additionally validated through TypeScript API client tests, React component tests, and Chromium browser integration tests.

The browser integration tests use controlled API responses to exercise login, protected navigation, administrator activity, unauthorized management responses, and native cross-tab synchronization.

The integrated HTTPS browser suite exercises the actual appliance
daemon, verified TLS transport, browser login, secure cookie handling,
persistent sessions, protected navigation, cross-tab synchronization,
logout, and revoked-token rejection.

The isolated authentication browser suite additionally exercises
controlled authentication failures and frontend behavior.

Integrated browser testing requires Linux, Chromium, and isolated
NSS certificate trust tooling.

See the web console documentation for execution instructions.

## Related Documentation

- [Administrator Sessions](administrator-sessions.md)
- [Management API](management-api.md)