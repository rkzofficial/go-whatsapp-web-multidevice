# Native multi-tenancy implementation plan

The goal is one HTTPS origin, one dashboard and one MCP URL. Each person uses a private login, pairs their own WhatsApp account and authorizes Muse independently. A server operator can administer accounts and still has infrastructure access. These controls protect users from other users. They do not provide end-to-end isolation from a host administrator.

**Branch status** — opt-in implementation with isolated upgrade and rollback tests. Live adoption and the first real guest pilot remain separate operations. With no shared configuration or workspace directory the server retains its original single-owner behavior. Never add guest credentials to `APP_BASIC_AUTH`. Those credentials have broad access to the application.

## 1. Device ownership and OAuth enforcement — implemented in this branch

- Each tenant has a stable internal ID, one authenticated subject and zero or more exclusively owned device slots. Duplicate assignments are rejected. An unowned slot is inaccessible.
- The immutable directory in `src/pkg/tenancy` is injected through `oauth.Config.Tenants` in integration tests. A nil policy preserves existing behavior. An empty policy grants nobody access. A configured policy requires a device inventory and disables Basic Auth on MCP.
- Consent only lists the intersection of registered slots and ownership. Bind the second step to the verified ticket subject. Reject wildcard consent, foreign device IDs and selections removed while the form was open.
- Intersect bearer permissions with current ownership on each HTTP request. Preserve existing client IDs, grants and refresh-token rotation. A legacy wildcard grant remains bounded by the owner's inventory. Newly issued grants contain explicit devices. No matching device means denial.
- Honor explicit tool arguments before headers. With neither supplied, select the only authorized registered slot if unique. Use exact slots for tenant lookups. Global phone aliases and server defaults must never choose a tenant's session.
- Regression coverage includes a restart on a synthetic OAuth database, an existing wildcard grant, refresh, removal, consent tampering and real MCP status requests through Fiber with disconnected devices.

## 2. Owner adoption and accounts

Keep one server replica on a Unix host. Preserve the working directory, storage mounts, owner credential, slot names, WhatsApp device store, OAuth store, issuer and resource URL. Use the same environment and paths for the setup command and the server. Pass the following as process environment variables through the service manager.

| Variable | Meaning |
| --- | --- |
| `GOWA_SHARED_OWNER` | Exact existing Basic Auth username. It must be the only owner. |
| `GOWA_SHARED_SLOTS` | Exact comma-separated owner inventory, e.g. `main`. |
| `GOWA_SHARED_DATABASE` | Optional private PostgreSQL URI for an empty dedicated registry. Defaults to SQLite under `storages/workspaces`. Protect any URI with credentials as a secret. |

Require a root HTTPS OAuth issuer and its /mcp resource, MCP and OAuth enabled, protected statics and authentication enabled. Disable debug logging and Chatwoot. Serve only through HTTPS, forward WebSocket upgrades and keep request bodies, cookies, authorization and transfer headers out of proxy logs. Keep the workspace directory private and persistent. Do not expose this tree through a file server.

Before changing production, run the candidate against a consistent offline copy in an isolated environment. The first command checks owner slot metadata without starting WhatsApp, HTTP or background workers. Review counts. The second creates the registry, reserves paired accounts and pins the registry identity and owner inventory. Run it once during adoption. The third starts the service.

```sh
./gowa tenant-init
./gowa tenant-init --apply
./gowa rest
```

A missing or mismatched policy blocks shared startup. The shared server locks owner slot creation and removal. A different phone requires a new workspace. The first successful reservation in whatsmeow's `PrePairCallback` pins the canonical account even if the final pairing handshake later fails. Retry with that same account. Existing owners retain their original subject and refresh-token chain. Basic authentication on MCP is disabled in shared mode. The root page is the shared browser sign-in. Owners see **WhatsApp** and **Members**. Guests see only their own connection and Muse setup. The original dashboard runs at `/index.html` inside the owner view. Browser requests for it, REST, static media and WebSockets require a same-origin owner session. Preserve the browser Origin and Sec-Fetch-Site headers at the reverse proxy. Owner sign-out invalidates the session and closes associated dashboard sockets on the next two-second check. Non-browser API clients can still send explicit Basic credentials without a browser Origin or Fetch Metadata. OAuth for Muse stays separate.

## 3. Invitation and pairing

1. The operator signs in at `/` and selects **Members** (or opens `/portal` directly) with the existing owner credentials. Create an invitation and share the username, portal URL and one-time code privately. The code expires after 30 minutes.
2. The guest opens **Accept an invitation**, enters the code and chooses a password. Sign in, then use **Show QR code** or phone pairing. Only scan with the intended WhatsApp account. Check the connected status.
3. In the guest's Muse account add the same HTTPS MCP URL ending in `/mcp`. Use OAuth with a separate registration or the connector's supported public client flow. Sign in as the guest and grant only the required scopes for `main`. Never copy an owner's tokens, private client credentials or connector files.
4. Start with read-only status. Check the owner independently before enabling any automation. No message or test send is needed.

Guest passwords use bcrypt. Browser sessions expire after four hours. The portal uses Secure, HttpOnly, SameSite=Strict cookies, origin and CSRF checks and a login rate limiter. Sign out ends the browser session. **Revoke** rotates the guest subject, closes their worker and invalidates existing sessions, pending consent, bearer grants and transfers. The same password can sign back in. **Reset** also requires a new invitation and password. **Disable** stops access until an operator resets the account. These actions preserve workspace data and invalidate pending scheduled work on the next start. A send already handed to WhatsApp cannot be recalled. A reset code controls access to the existing workspace. Give it only to the same verified person.

## 4. Isolation model

The parent serves the owner and verifies grants. An authenticated guest goes to a separate process of the same binary over a private Unix socket. Caller headers cannot select a worker or inject a grant. A guest can use only the portal, its linked-status WebSocket, OAuth, scoped MCP and expiring transfer capabilities. A transfer token authorizes byte access by itself. Protect it like a password.

Each active guest consumes one worker process, separate SQLite WhatsApp and application stores, local files, journal, idempotency state and scheduler. PostgreSQL is supported for the registry independently of those stores. Guest workers receive no owner integration settings. They expose no public port, general REST API, Blast, Chatwoot, public media, S3 or operator webhooks. A worker checks its subject and account binding before scheduled dispatch. The parent monitors workers and restarts active ones. The dashboard uses `Login`, `LoginWithCode` and `Status` for the private slot. DeviceManager.EnsureClient installs the pairing callback before the client connects.

This is application isolation for invited users. Workers share the host OS user and host resources. Operators with host or reset access are trusted. Use separate VMs for hostile workloads. A shared registry does not make this a multi-replica service.

## 5. Rollout gates

1. Run two-user isolation tests on both database engines and an isolated staging instance using fake clients and synthetic data. No production WhatsApp session may be connected to staging.
2. Rehearse owner adoption using synthetic versions of existing grants. Verify token refresh, scoped status, device selection, checkpoints and rollback. No history import, account re-link or change to Muse automations is part of this project.
3. Before any live change, review the migration preview and coordinate rollout separately. Keep a private rollback point and the previous image. Verify public authentication, the original linked session and existing Muse access before inviting a guest.
4. If any check fails, close guest access first. Never restore an unrestricted legacy binary over a store containing guest sessions. Restore the owner-only configuration and compatible state before restarting. Validate the owner again.
5. Pilot one invitation, verify isolation in both directions, then enable additional invitations.

## Development checks

Run from `src` with the repository Go toolchain.

```sh
go test -tags purego ./pkg/tenancy ./ui/mcp/... ./cmd
go test -tags sqlite_fts5 ./...
go vet -tags sqlite_fts5 ./...
```

For an offline rehearsal, use absolute paths to the candidate and optionally a previous owner-only build. The test creates a disposable directory, local HTTP listener, synthetic credentials and unpaired devices. It checks token continuity, checkpoint continuity, duplicate identifiers across guest stores, authorization, revocation, WebSocket closure, restart, missing-policy refusal and rollback to a separate owner-only snapshot.

```sh
stage=$(mktemp -d)
go build -tags purego -o "$stage/gowa" .
export GOWA_TEST_BINARY="$stage/gowa"
# Optionally set GOWA_BASELINE_BINARY to the previous executable.
python3 ../tools/test_multitenancy.py
# Set GOWA_TEST_POSTGRES_URI only to a disposable local PostgreSQL database.
go test -count=1 -tags purego ./pkg/tenancy ./cmd -run 'TestAccountLifecycle|TestGuestPostgresRehearsal'
```

During real rollback restore the matching owner-only state before running the previous image. A restored snapshot cannot include writes or OAuth rotations made after it was taken. Verify Muse and reconcile any pending work before resuming. Never run two live replicas against the same WhatsApp session.
