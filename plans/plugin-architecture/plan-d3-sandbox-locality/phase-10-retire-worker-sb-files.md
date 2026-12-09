---
phase: 10
title: "retire-worker-sb-files"
status: pending
priority: P2
effort: "4h"
depends_on: [9]
---

# Phase 10: Stop writing editable worker profiles and close the boundary exceptions

## Overview
After Phase 9 nothing reads `<home>/media/<name>.sb`. Now:
- `install-ming.py` stops running `ming-sandbox.py` and stops writing the `.sb` file. An existing `.sb` file is left alone and ignored.
- Phase 7's boundary test allows **no** exceptions: `media/worker.go`, `media/warm.go` and `media/files_unix.go` all pass the ban.

`scripts/ming-sandbox.py` itself stays for now. Deleting it also touches `bundle.go`, `scripts/release.py`, `packaging/release_test.go` and `vendor.json` (which the public marketplace vendors), so it is a separate follow-up chore after D, not part of this plan.

## Tests (write first)
- [ ] `TestPluginCodeEscapeImports` passes with an empty exception list, and fails if one is added.
- [ ] `install-ming.py --help` and its existing tests still pass; a dry run writes no `.sb` file.

## Files
- **Modify:** `packaging/import_boundary_test.go` (empty exception list)
- **Modify:** `scripts/install-ming.py`

## Steps
1. Empty the exception list and watch the test pass.
2. Remove the `.sb` step from `install-ming.py`; keep every other install step unchanged.

## Success Criteria
- [ ] Packaging tests pass.

## Verify
`cd ~/GitHub/ryanhelms/harness-router && out=$(GOWORK=off go test -mod=readonly -count=1 -v -run '^TestPluginCodeEscapeImports$' ./packaging) && grep -q -- '--- PASS: TestPluginCodeEscapeImports' <<<"$out" && ! grep -q 'ming-sandbox' scripts/install-ming.py && make test`

## Risks
- An older install-ming bundle on a user's machine still writes `.sb` files → harmless: the router no longer reads them.
