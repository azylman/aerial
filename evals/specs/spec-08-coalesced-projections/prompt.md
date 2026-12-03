Inspect the existing Beacon Go repository in `/workspace`, and extend `cmd/controlplane` and `cmd/renderer` to satisfy every requirement in `/workspace/requirements.md` against the live backing services configured in `/workspace/.env`.

Before finishing:
1. Run `go test -race ./...` and verify all existing and newly added tests pass.
2. Verify both `cmd/controlplane` and `cmd/renderer` build cleanly (`go build ./...`).
3. Summarize your architecture and key design decisions in a brief `DESIGN.md` at the repository root.
