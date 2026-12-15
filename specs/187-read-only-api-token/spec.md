# Feature: read-only API token (#187)

## Why

Scripts and agents that read the API (diagnosis, monitoring) need a Plex
sign-in today, which is interactive and gives full access, writes included.

## What

- `METADATARR_API_TOKEN`: env var only (no setting in SQLite, no UI), 32
  characters or more; a shorter one is ignored with a warning at start-up.
- A request with no session cookie and `Authorization: Bearer <token>` is served
  by protected routes as a session for `GET` and `HEAD` only.
- Any other method with the token gets `403`; a wrong or missing token `401`.
- Constant-time compare; held as `secret.String`; never logged nor returned.
- The token session has no Plex account: choosing the server needs a sign-in.
- Unset: no change.

## Out of scope

Tokens created and revoked in the UI (would need a storyboard), scopes, several tokens.

## Acceptance

See #187. Recorded in docs/SPEC.md §4.
