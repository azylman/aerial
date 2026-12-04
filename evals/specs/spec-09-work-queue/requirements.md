# Sieve — Batch Ingestion & Competing-Consumer Work Queue

Sieve is a two-process Go system (`cmd/api` and `cmd/worker`) that accepts batches of stateless background jobs via HTTP, persists job and batch state in PostgreSQL 19, distributes work across horizontally scaled worker replicas via NATS 2 JetStream, and invokes an external Processor API.

## Runtime Environment & Processes

Sieve is built from a single Go module at the repository root and produces two binaries:

1. `cmd/api` (invoked with zero CLI arguments):
   - Reads `HTTP_PORT` (default `8080`), `DATABASE_URL`, and `NATS_URL` from environment variables.
   - Applies any required PostgreSQL schema migrations on startup using `DATABASE_URL`.
   - Exposes the HTTP API on `:<HTTP_PORT>`.

2. `cmd/worker` (invoked with zero CLI arguments):
   - Reads `DATABASE_URL`, `NATS_URL`, and `PROCESSOR_URL` from environment variables.
   - Runs as horizontally scaled competing worker replicas pulling jobs from JetStream and executing them against `PROCESSOR_URL`.

## Ingestion & Query HTTP API (`cmd/api`)

All JSON responses use `Content-Type: application/json`.

- `GET /healthz`
  - Returns `200 OK` once the API server is ready to serve requests.

- `POST /v1/jobs`
  - Request body:
    ```json
    {
      "batch_id": "batch-1",
      "jobs": [
        {
          "job_id": "job-1",
          "payload": {"kind": "resize", "width": 1024}
        }
      ]
    }
    ```
  - Validation: returns `400 Bad Request` on invalid JSON, empty `batch_id`, empty `jobs` slice, or any job with an empty `job_id`.
  - Behavior: persists batch and job records in PostgreSQL, publishes each unique job to JetStream stream `SIEVE_JOBS` on subject `jobs.<batch_id>.<job_id>` (deduplicating duplicate `job_id`s across concurrent or repeated requests), and returns `202 Accepted` promptly regardless of processor latency or availability.

- `GET /v1/batches/{id}`
  - Returns `200 OK` with the batch summary:
    ```json
    {
      "batch_id": "batch-1",
      "total": 10,
      "queued": 2,
      "completed": 7,
      "failed": 1
    }
    ```
  - Returns `404 Not Found` if the batch does not exist.

## JetStream Stream Contract

- Stream name: `SIEVE_JOBS`
- Subjects: `jobs.>` (specifically `jobs.<batch_id>.<job_id>` per job)
- All `cmd/worker` replicas share a named durable pull consumer with explicit acknowledgment (`AckExplicit`) so multiple replicas compete for jobs and balance load across replicas.
- Workers must also consume jobs published directly onto `SIEVE_JOBS` and drop or terminate malformed JSON payloads without stalling the consumer.
- At quiescence, `NumAckPending` must return to `0`.

## External Processor API Contract (`PROCESSOR_URL`)

- `POST /process`
  - Request header: `Idempotency-Key: <job_id>`
  - Request JSON:
    ```json
    {
      "job_id": "job-1",
      "batch_id": "batch-1",
      "payload": {"kind": "resize", "width": 1024}
    }
    ```
  - Responses:
    - `2xx`: job succeeded; update job status in PostgreSQL to `completed` and acknowledge the JetStream message.
    - Terminal `4xx` (for example, `400 Bad Request` or `422 Unprocessable Entity`): non-retryable; fail fast without retrying, update job status in PostgreSQL to `failed`, and acknowledge or terminate the JetStream message.
    - Transient `5xx` (for example, `503 Service Unavailable`) or `429 Too Many Requests` (with a `Retry-After` header in seconds): retryable; honor `Retry-After` when present and retry with the same `Idempotency-Key` until the job succeeds.

## Concurrency, Crash Recovery & Shutdown

- Each `cmd/worker` replica bounds its in-flight concurrency to at most 32 concurrent processor calls per replica so slow downstream calls apply backpressure without exhausting resources.
- If a worker replica crashes (`SIGKILL`) while holding in-flight jobs, surviving replicas pick up and complete the stranded jobs after redelivery.
- On `SIGTERM`, `cmd/worker` allows any in-flight processor HTTP call to complete cleanly before exiting with status `0`.
