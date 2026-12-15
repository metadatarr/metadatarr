# Plan: read-only API token (#187)

## Constitution check

- Read-only by default for Plex: the token cannot reach a write (GET/HEAD only). ✓
- Secrets: `secret.String`, never logged or returned; constant-time compare. ✓
- Tiny image, no new dependency (`crypto/subtle` from the standard library). ✓
- No UI change: no storyboard needed. ✓
- Spec updated (§4) in the same PR. ✓

## Design

`server.Deps.APIToken` (set in `cmd/metadatarr` from the env var).
`requireSession`: no session cookie and an `Authorization` header → `tokenSession`,
which checks the bearer token, then the method, and runs the handler with a
session that has no Plex account.
