# Device Administration

RackOS provides local administrative commands through
`rackosctl` for managing registered devices and their
associated agent credentials.

Administrator-approved enrollment is managed through the
authenticated HTTPS management console.

Device revocation and removal remain local CLI operations.

## Commands

| Command | Description |
| --- | --- |
| `devices list` | List registered devices |
| `devices show --id ID` | Retrieve device information |
| `devices revoke --id ID` | Revoke an agent credential |
| `devices remove --id ID --confirm` | Permanently remove a device |

## Data Directory

Device administrative commands operate on an existing
appliance database.

The default data directory is `./data`.

The directory can be overridden using the `RACKOS_DATA_DIR`
environment variable or the `--data-dir` command-line flag.

Commands reject missing appliance databases rather than
initializing a new installation.

## List Devices

```bash
rackosctl devices list
```

Returns a JSON array of registered devices, including their
identities, platform information, agent versions, timestamps,
and current online or offline status.

An empty device list returns an empty JSON array.

Pending and approved enrollment requests are not registered
devices and do not appear in this list.

## Retrieve Device Information

```bash
rackosctl devices show --id DEVICE_ID
```

Returns a JSON representation of the specified device.

Enrollment request identities are distinct from registered
device identities and cannot be substituted for them.

## Revoke Agent Credentials

Stop the appliance before performing this operation.

```bash
rackosctl devices revoke --id DEVICE_ID
```

Revocation invalidates the device's existing agent credential.

The device registration and historical timestamps are
preserved.

Subsequent authenticated agent requests are rejected,
including requests sent over existing mutually
authenticated TLS connections.

Revocation also prevents certificate provisioning
and renewal.

A previously issued client certificate cannot bypass
bearer credential revocation.

The agent terminates when authentication is rejected and
requires administrator intervention.

The device becomes offline once its last successful heartbeat
is at least 90 seconds old.

Credential revocation cannot currently be reversed.

Retrying an earlier completed enrollment cannot reactivate
the revoked credential.

## Remove a Device

Stop the appliance before performing this operation.

```bash
rackosctl devices remove --id DEVICE_ID --confirm
```

Device removal permanently deletes the registration and
its associated agent credential.

The `--confirm` flag is required to prevent accidental
removal.

An agent whose registered certificate has expired or
whose private key has been lost also requires fresh
enrollment when certificate recovery is no longer
possible.

Deleting local certificate state does not reset the
appliance's registered certificate identity.

Removal cannot be undone.

Completed enrollment records preserve their historical
device identities independently of the registered device.

Removing a device does not reopen its enrollment request,
and completion retries cannot recreate the registration.

## Re-enrollment

An agent whose credential has been revoked or whose
registration has been removed requires fresh enrollment
to reconnect.

An agent whose registered certificate has expired or
whose private key has been lost also requires fresh
enrollment when certificate recovery is no longer
possible.

Deleting local certificate state does not reset the
appliance's registered certificate identity.

A new invitation, a new agent state directory, and explicit
administrator approval are required.

Successful re-enrollment creates a new device identity.

Existing revoked registrations may be removed separately.

The agent must not overwrite an existing completed identity
during enrollment.

## Enrollment Administration

Enrollment invitations are managed using the local CLI.

Create an invitation:

```bash
rackosctl enrollment create --ttl 15m --data-dir ./data
```

The secret invitation is written to standard output.
Its public identity and expiration information are written
to standard error.

Capture or transfer invitation credentials securely.
Do not include them in command-line arguments, logs,
screenshots, or diagnostic output.

Revoke an unused, unexpired invitation:

```bash
rackosctl enrollment revoke --id TOKEN_ID --data-dir ./data
```

TOKEN_ID is the public invitation identity, not the
secret invitation credential.

Once an invitation has been consumed, the corresponding
pending request has its own independent enrollment deadline.

Revoking an invitation is not a mechanism for rejecting
an already submitted enrollment request.

### Approving and Rejecting Requests

Sign in to the local HTTPS management console and open
the Enrollments page.

Review the request and independently verify its full
enrollment identity with the intended agent.

Approval authorizes the agent to complete enrollment.
It does not immediately create a device or activate its
monitoring credential.

Rejection is terminal. A rejected request cannot be
reopened or completed.

Pending requests expire 24 hours after successful
submission. Approval does not extend this deadline.

Administrator decisions and their corresponding audit
events are recorded transactionally.

### Recovering a Terminal Enrollment

Rejected and expired enrollment requests may retain
local recovery credentials on the enrolling agent.

On the agent, run:

```bash
rackos-agent enroll-discard \
  --confirm REQUEST_ID \
  --state-dir DIR
```

The command verifies the terminal state with the original
appliance before removing local recovery information.

Pending, approved, completed, unknown, and unauthenticated
requests cannot be discarded through this command.

Terminal discard does not revoke a registered device,
remove a completed agent identity, or delete appliance
enrollment history.

See [Agent Enrollment Approval](agent-enrollment-approval.md)
for interrupted enrollment recovery and local state security.

## Security

- Device revocation and removal remain local CLI operations.
- Local CLI access relies on operating system filesystem
  permissions.
- Browser enrollment decisions require a valid administrator
  session and same-origin CSRF protection.
- Enrollment authorization and decision audit recording
  are transactional.
- Credential secrets and hashes are excluded from device
  and enrollment information responses.
- Device removal requires explicit confirmation.
- Database operations use parameterized SQL.
- Administrative commands have bounded database operation
  deadlines.
- Device, inventory, and performance management endpoints
  remain read-only.

## Current Limitations

- No multi-administrator role management.
- No browser-based device revocation or removal.
- No comprehensive audit coverage for local device
  administration commands.
- No revoked credential restoration.
- No automatic agent bearer credential rotation.
- No administrative certificate reset command.
- No bulk device administration or enrollment approval.
- No remote management access.
- Appliance shutdown before destructive device operations
  is recommended but not automatically enforced.
- Revocation does not immediately override heartbeat-based
  device status.
- Terminal enrollment history does not yet have an automatic
  retention or deletion policy.

## Related Documentation

- [Agent Enrollment Approval](agent-enrollment-approval.md)
- [Agent Protocol](agent-protocol.md)
- [Management Authentication](management-authentication.md)
- [Management API](management-api.md)