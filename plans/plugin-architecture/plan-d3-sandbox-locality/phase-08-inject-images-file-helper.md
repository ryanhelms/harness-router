---
phase: 8
title: "inject-images-file-helper"
status: pending
priority: P1
effort: "1d"
depends_on: [7]  # also C2 Phase 14
---

# Phase 8: Move images' raw file operations behind an injected helper

## Overview
`media/files_unix.go` imports `golang.org/x/sys/unix` for `Open`, `Openat`, `Flock` and `Unlinkat`, which Phase 7's import ban lists as an exception. Plugin code may not import `internal/kernel`, so the operations move to a kernel package and `cmd` injects them:
- Create `internal/kernel/files`, holding the `x/sys/unix` code moved unchanged from media.
- `media` declares a small `Files` interface with the operations it uses; `files_unix.go` calls it and imports no `x/sys`.
- `images/plugin.go` takes a `Deps` struct with `Files` and `Launcher`. `Launcher` is nil until Phase 9, and nil keeps today's worker start.
- `cmd/harness-router/plugins_images.go` passes `files.Unix{}`.

Behaviour does not change. The `files_unix.go` exception stays in the boundary test until Phase 10 removes all exceptions at once.

## Tests (write first)
- [ ] The media file tests moved to `internal/kernel/files/files_test.go` pass there, unchanged in substance.
- [ ] `TestMediaFilesNoSysImport`: `media/files_unix.go` no longer imports `golang.org/x/sys` (source check in the same test file).
- [ ] The images, `cmd` and C2 characterization tests pass unchanged.

## Files
- **Create:** `internal/kernel/files/files_unix.go`
- **Create:** `internal/kernel/files/files_test.go`
- **Modify:** `internal/plugins/private/images/media/files_unix.go`
- **Modify:** `internal/plugins/private/images/plugin.go` (`Deps`)
- **Modify:** `cmd/harness-router/plugins_images.go` (inject `Files`)

## Steps
1. Move the tests first and watch them fail to compile, then move the code.
2. Keep `files_other.go` working for non-Unix builds; the six release targets still build.

## Success Criteria
- [ ] Images, files and `cmd` tests pass; the C2 characterization files are unchanged.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./internal/kernel/files) && grep -q -- '--- PASS: TestMediaFilesNoSysImport' <<<"$out" && git diff --quiet e52e643 -- cmd/harness-router/images_characterization_test.go cmd/harness-router/images_cli_characterization_test.go && make test`

## Risks
- A subtle change in the moved code (descriptor flags, lock order) → the code moves byte for byte; only the package and the call sites change.
