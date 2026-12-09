---
phase: 1
title: "add-rpc-codec"
status: pending
priority: P1
effort: "1d"
depends_on: []
---

# Phase 1: Add the JSON-RPC codec in `sdk/go/rpc`

## Overview
One codec for both ends of the process protocol in `sdk/schema/v0.1/openrpc.json`: the kernel's process host and the plugin's `serve.Run`. It lives in `sdk/go` because the root module already depends on it and plugins cannot import `internal/`.
- **Framing:** one JSON-RPC 2.0 message per line (NDJSON), UTF-8. No `Content-Length` headers: every language reads lines with its standard library.
- **Peer:** both sides send requests and match responses by `id`. Notifications and batches are refused in 0.1.
- **Limits:** a frame larger than the limit (default 1 MiB) is refused before it is parsed; the reader resynchronises at the next newline.
- **Errors:** a failed call is a JSON-RPC error whose `data` is the common `Error`; codes map one to one.
- **Strictness:** unknown top-level members, a wrong `jsonrpc` value or a duplicate `id` fail the frame.

## Tests (write first)
- [ ] `TestFrameRoundTrip` and `TestFrameLimit`: an oversized line is refused, the next line is read.
- [ ] `TestPeerBidirectional`: each side calls the other while a call of its own is pending.
- [ ] `TestPeerRefusesNotificationAndBatch`.
- [ ] `TestErrorMapping`: every `ErrorCode` survives a round trip.
- [ ] `TestPeerCloseFailsPending`: closing the peer fails every pending call with `unavailable`.

## Files
- **Create:** `sdk/go/rpc/frame.go`
- **Create:** `sdk/go/rpc/peer.go`
- **Create:** `sdk/go/rpc/frame_test.go`
- **Create:** `sdk/go/rpc/peer_test.go`

## Steps
1. Write the failing tests.
2. Use `bufio.Reader` with a bounded read, not `bufio.Scanner`'s default buffer.
3. Never log a frame body: it may hold a prompt.

## Success Criteria
- [ ] `sdk/go` tests pass with `-race`.

## Verify
`cd ~/GitHub/ryanhelms/harness-router/sdk/go && out=$(GOWORK=off go test -mod=readonly -race -count=1 -v ./rpc) && grep -q -- '--- PASS: TestFrameLimit' <<<"$out" && grep -q -- '--- PASS: TestPeerBidirectional' <<<"$out" && cd .. && make test`

## Risks
- The package becomes permanent public API at the next tag → keep the exported surface to `Peer`, `NewPeer`, `Call`, `Handle`, `Error` and `Close`; review it in D4 Phase 10.
