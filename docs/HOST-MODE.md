# Host app mode (in-house build, not in this repository)

atlas is built to run **standalone** on your Mac (`atlas`, `127.0.0.1:4720`, no login). Everything in the README works in that mode, and you can ignore this page.

The author also runs atlas as an app inside a self-hosted *Witems* shell — a personal app host that is not public. That **host app mode** is built only in the author's in-house build (Go build tag `witems`). Its sources — the server (`internal/witems`), the summary and full-copy upload (`internal/publish`, `internal/fullsync`), the Module Federation remote (`web/src/witems`) and the container image (`Dockerfile`) — are **not part of this repository**, and the public repository publishes no image. The public binary has no such routes (`make check-public` checks it).

## What the mode does (documentation only)

- **It never collects.** Repositories and connectors stay on the Mac. The Mac sends either a summary of confirmed cards or a read-only copy of a whole workspace; secrets and credentials are stripped before sending.
- Source registration, sync and pull are refused in this mode (`403 STANDALONE_ONLY`); received cards are read-only.
- Only the shell's owner account may call the API: every request is checked against the shell's auth service.
- The Mac uploads with a revocable **Mac link token** that only opens the upload paths (`/v1/collect/…`). The server stores its SHA-256 only. See [SECURITY.md](../SECURITY.md) §6 (Korean: [SECURITY.ko.md](../SECURITY.ko.md) §6) for exactly what is and is not sent.

## What is in this repository

The build-tag seams: untagged code never names the in-house packages; tagged code adds itself from `init` (see [ARCHITECTURE.md](ARCHITECTURE.md) §6 and §7, *Build tags*). `internal/collector` (the Mac-side collector settings) and `internal/collectnow` (the "collect now" action) are here.
