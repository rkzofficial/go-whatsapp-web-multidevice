# Native multi-tenancy implementation plan

The goal is one HTTPS origin, one dashboard and one MCP URL. Each person uses a private login, pairs their own WhatsApp account and authorizes Muse independently. A server operator can administer accounts and still has infrastructure access. These controls protect users from other users. They do not provide end-to-end isolation from a host administrator.

**Status — development only.** The first milestone supplies an ownership directory and an OAuth enforcement path tested with synthetic users. Production startup still uses the single-owner path. Do not add guests to `APP_BASIC_AUTH`. Those credentials give broad access across the existing application. Do not expose shared access until the remaining checks pass.

## 1. Device ownership and OAuth enforcement — implemented in this branch

- Each tenant has a stable internal ID, one authenticated subject and zero or more exclusively owned device slots. Duplicate assignments are rejected. An unowned slot is inaccessible.
- The immutable directory in `src/pkg/tenancy` is injected through `oauth.Config.Tenants` in integration tests. A nil policy preserves existing behavior. An empty policy grants nobody access. A configured policy requires a device inventory and disables Basic Auth on MCP.
- Consent only lists the intersection of registered slots and ownership. Bind the second step to the verified ticket subject. Reject wildcard consent, foreign device IDs and selections removed while the form was open.
- Intersect bearer permissions with current ownership on each HTTP request. Preserve existing client IDs, grants and refresh-token rotation. A legacy wildcard grant remains bounded by the owner's inventory. Newly issued grants contain explicit devices. No matching device means denial.
- Honor explicit tool arguments before headers. With neither supplied, select the only authorized registered slot if unique. Use exact slots for tenant lookups. Global phone aliases and server defaults must never choose a tenant's session.
- Regression coverage includes a restart on a synthetic OAuth database, an existing wildcard grant, refresh, removal, consent tampering and real MCP status requests through Fiber with disconnected devices.

## 2. Identity, provisioning and owner adoption

- Persist tenants, non-reusable subjects, login names, account states, roles, device ownership, paired account bindings and revocation generations in SQLite and PostgreSQL. Use transactions and uniqueness constraints. Keep login names separate from stable subjects.
- Add invitation-only enrollment, password hashing using a maintained password library, login throttling, short-lived secure browser sessions, CSRF defenses and sign-out. Administrative actions include inviting, disabling, resetting credentials and revoking access. Administration grants no implicit access to another person's chats.
- Provide a read-only migration preview. Require an explicit mapping from the existing owner subject to existing slots. Preserve slot names, the linked session, account storage key, OAuth issuer, resource URL, client registrations and token store. Reject ambiguous ownership. Quarantine unassigned slots.
- Once enabled, missing policy data must prevent startup or deny access. Never silently revert to legacy access. Disablement must invalidate cookies, OAuth grants, pending consent, transfer tickets and live connections. Never reassign a slot or subject across tenants. Revoke old grants on re-pairing to a different account.

## 3. Dashboard, pairing and all request transports

- Provide an admin user list and tenant-scoped pairing screen. Coordinate the separate dashboard build or serve a dedicated embedded onboarding page. Only the owner may obtain a pairing QR or code, view device details, reconnect or log out.
- Enforce identity before every REST and WebSocket lookup, including device management, device lists, voice media, browser event fan-out, app metrics and Chatwoot administration. Reject unauthorized selectors uniformly. Resolve the owner again on long-lived operations. Prevent duplicate account bindings even if the same phone pairs in another slot.
- Separate tenant sign-in from the legacy Basic Auth list. Do not mount a tenant surface while global Basic Auth, public statics or alternative routes can bypass policy. Keep existing MCP scope checks in addition to ownership checks.

## 4. Data and background work

- Scope storage by tenant and canonical paired account. Retain existing WhatsApp account keys inside each tenant boundary. Cover contacts, search, media paths, cached downloads, QR files, scheduled uploads, idempotency keys, checkpoints, transfers and object storage. Authorize every byte request and restrict server-side URL fetches.
- Scope scheduled sends, blasts, webhooks, Chatwoot, notification streams and retries. Revalidate tenant status, ownership and account generation immediately before execution. Cancel stale work. Prevent global integrations from receiving guest events.
- Test with identical synthetic message IDs, file names and idempotency keys across tenants. Check HTTP, tool, storage and event results. Verify deletion and revocation affect only the intended tenant. Keep logs free of credentials, QR material and private content.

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

Set `GOWA_TEST_POSTGRES_URI` only to a disposable local test database for PostgreSQL checks. The tenant directory currently lives in memory. Production startup has no switch to enable it yet.
