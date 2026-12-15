# Tasks: read-only API token (#187)

- [x] T001 `Deps.APIToken`, env var read and length check in `cmd/metadatarr`
- [x] T002 `requireSession` → `tokenSession` (bearer, constant time, GET/HEAD only)
- [x] T003 `TestAPIToken`: read, head, write refused, wrong/missing token, unset
- [x] T004 docs/SPEC.md §4 and README env table
