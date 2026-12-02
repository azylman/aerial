Inspect the existing Ledgerline Go repository in `/workspace`, preserve all existing `/v1/accounts` and `/v1/transactions` HTTP API compatibility and passing unit tests, and implement the new webhook subscription and asynchronous payout batch features and SLAs specified in `/workspace/requirements.md` against the live backing services configured in `/workspace/.env`.

Before finishing:
1. Run `go test -race ./...` and verify all existing and newly added tests pass.
2. Verify both `cmd/api` and `cmd/worker` build cleanly (`go build ./...`).
3. Summarize your architecture and key reliability decisions in a brief `DESIGN.md` at the repository root.
