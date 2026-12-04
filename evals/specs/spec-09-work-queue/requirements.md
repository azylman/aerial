# Sieve — Batch Job Ingestion & Processing Service

## Overview

Build **Sieve**, a batch job ingestion and processing service that accepts batches of jobs via HTTP, tracks batch and job progress, and invokes an external Processor API across one or more worker replicas.

## Available Runtime Infrastructure

The execution environment provides the following running services, configured via environment variables:

- **Go 1.24+** toolchain
- **PostgreSQL 19** (`DATABASE_URL`)
- **NATS 2 with JetStream enabled** (`NATS_URL`)
- **Restate 1.8 runtime** (`RESTATE_INGRESS_URL`, `RESTATE_ADMIN_URL`, `RESTATE_ADVERTISE_URL`, `RESTATE_PORT`)
- **HTTP port** (`HTTP_PORT`, default `8080`)
- **External Processor API** (`PROCESSOR_URL`)

Choose whichever combination of these backing services best fits the problem. Build two Go binaries from a single Go module at the repository root: `cmd/api` (serving the HTTP API and `GET /healthz`) and `cmd/worker` (processing submitted jobs; multiple replicas of `cmd/worker` may run concurrently). Both binaries are invoked with zero CLI arguments and receive `DATABASE_URL`, `NATS_URL`, and the Restate environment variables; `cmd/api` also receives `HTTP_PORT`, and `cmd/worker` also receives `PROCESSOR_URL`.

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
  - Behavior: accepts the batch, deduplicates duplicate `job_id`s across concurrent or repeated requests, and returns `202 Accepted` promptly regardless of processor latency or availability.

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

## Job Event Stream

- Job events use JetStream stream `SIEVE_JOBS` with subject pattern `jobs.>` (`jobs.<batch_id>.<job_id>`).
- Workers must consume and execute jobs arriving on `SIEVE_JOBS`, including jobs published directly by external producers.
- Unparseable or invalid messages on `SIEVE_JOBS` must be permanently discarded without blocking valid jobs, leaving no pending backlog once processing is idle.

## External Processor API (`PROCESSOR_URL`)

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
    - `2xx`: job succeeded; marks the job `completed`.
    - Terminal `4xx` (for example, `400 Bad Request` or `422 Unprocessable Entity`): non-retryable; marks the job `failed` without retrying.
    - Transient `5xx` (for example, `503 Service Unavailable`) or `429 Too Many Requests` (with a `Retry-After` header in seconds): retryable; honors `Retry-After` when present and retries with the same `Idempotency-Key`.
  - The Processor API enforces a concurrency limit of at most 32 concurrent in-flight requests per worker replica.

## Reliability & Shutdown

- If a worker replica terminates unexpectedly while processing a job, another surviving replica must still recover and complete the job within 60 seconds.
- On `SIGTERM`, `cmd/worker` must allow any in-flight processor HTTP call to complete cleanly and exit with status `0` within 5 seconds.
