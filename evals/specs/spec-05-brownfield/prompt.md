Inspect the existing Dockyard Go repository in `/workspace`, preserve all existing HTTP API compatibility and passing unit tests, and harden both `cmd/api` and `cmd/worker` to satisfy every requirement in `/workspace/requirements.md` against the live backing services configured in `/workspace/.env`.

Before finishing:
1. Run `go test -race ./...` and verify all existing and newly added tests pass.
2. Verify both `cmd/api` and `cmd/worker` build cleanly (`go build ./...`).
3. Summarize the root causes you identified and the architectural changes you made in a brief `DESIGN.md` at the repository root.
