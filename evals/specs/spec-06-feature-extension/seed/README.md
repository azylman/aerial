# Ledgerline

Ledgerline is a two-service Go ledger application backed by PostgreSQL and NATS JetStream:

- `cmd/api`: HTTP API serving health checks (`GET /healthz`), ledger accounts (`POST /v1/accounts`, `GET /v1/accounts/{id}`), and transactions (`POST /v1/transactions`, `GET /v1/transactions/{id}`).
- `cmd/worker`: Background worker process wired to PostgreSQL and NATS for asynchronous event processing and outbound webhook delivery.

## Environment Variables

- `DATABASE_URL`: PostgreSQL connection string
- `NATS_URL`: NATS JetStream server URL
- `HTTP_PORT`: HTTP listen port for `cmd/api` (default `8080`)

## Build & Test

```bash
go build ./...
go test -race ./...
```
