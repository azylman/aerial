#!/usr/bin/env bash
set -euo pipefail

NAMESPACE="${SKILL_EVALS_NAMESPACE:-skill-evals}"
TIMEOUT="${SKILL_EVALS_TIMEOUT:-120s}"
DEPLOYMENTS=(postgres nats restate restate-replay)

echo "Resetting ephemeral stack in namespace ${NAMESPACE}..."
for dep in "${DEPLOYMENTS[@]}"; do
    kubectl -n "${NAMESPACE}" rollout restart "deployment/${dep}"
done

for dep in "${DEPLOYMENTS[@]}"; do
    kubectl -n "${NAMESPACE}" rollout status "deployment/${dep}" --timeout="${TIMEOUT}"
done

echo "Stack reset complete in namespace ${NAMESPACE}."
