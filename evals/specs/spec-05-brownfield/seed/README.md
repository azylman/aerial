# Dockyard

Dockyard is a two-service order fulfillment and webhook dispatch system:

- `cmd/api`: HTTP API accepting orders (`POST /v1/orders`), serving order state (`GET /v1/orders/{id}`), handling cancellations (`POST /v1/orders/{id}/cancel`), and publishing order lifecycle events to NATS JetStream (`ORDER_EVENTS`).
- `cmd/worker`: JetStream consumer processing `ORDER_EVENTS` (`orders.>`) and dispatching fulfillment webhooks to tenant callback URLs.

## Environment Variables

- `DATABASE_URL`: PostgreSQL connection string
- `NATS_URL`: NATS JetStream server URL
- `HTTP_PORT`: HTTP listen port for `cmd/api` (default `8080`)

## Build & Test

```bash
go build ./...
go test ./...
```
