# Security Policy

## Supported Versions

Security updates are applied to the latest `main` branch of `azylman/aerial`. Older commits or unmaintained forks are not supported.

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public GitHub issues, discussions, or pull requests.**

Report vulnerabilities privately using GitHub Private Vulnerability Reporting:

- [Submit a GitHub Security Advisory](https://github.com/azylman/aerial/security/advisories/new)

Include as much of the following as possible to help triage the issue quickly:

- A clear description of the vulnerability and its potential impact.
- Affected service(s), MCP server(s), manifest(s), or workflow(s).
- Step-by-step reproduction instructions or a minimal proof of concept.
- Any suggested mitigation or patch, if available.

## Scope

Security reports are in scope for all components in `azylman/aerial`, including:

- **Ingress & Webhook Verification**: Signature validation, authentication, and request routing in `eri`, `synapse`, and Gateway API configurations.
- **Pre-Tool Secret Guardrails & Sandboxing**: Secret redaction, read-only mount enforcement, and child-process environment scrubbing.
- **MCP Servers**: Input validation, authorization boundaries, and transport security across `mcp/*`.
- **Kubernetes Manifests**: RBAC permissions, network policies, pod security contexts, and External Secrets Operator integrations in `k8s/`.
- **GitHub Actions Workflows**: Workflow permissions, token scoping, and pull request target handling in `.github/workflows/`.

## Trust Model & Out of Scope

Aerial is designed as a **self-hosted, single-operator (or trusted-household) system** where configured administrators (`admin_users`) are trusted principals with intentional access to infrastructure, agent tools, and cluster operations.

The following are generally **out of scope** unless they demonstrate a concrete privilege-escalation or boundary bypass:

- **Expected Admin Capabilities**: Actions performed by an authenticated admin user (such as executing shell commands, editing repositories, or invoking privileged MCP tools).
- **Operator Misconfiguration**: Exposing internal-only LAN services (such as log/trace stores, Restate admin, or unauthenticated internal endpoints) directly to the public internet, or disabling default authentication, TLS, or RBAC controls.
- **Third-Party Upstream Issues**: Vulnerabilities solely in upstream LLM providers, Kubernetes, or third-party dependencies without an Aerial-specific exploit path.
- **Low-Signal / Automated Reports**: Unverified scanner dumps, theoretical findings without a working proof of concept, or denial-of-service/rate-limit reports against self-hosted deployments.

## Triage & Disclosure Expectations

- **Acknowledgement**: Reports are reviewed on a best-effort basis, typically within a few days.
- **Coordination**: We will work with you through the private GitHub Security Advisory thread to validate the issue, develop a fix, and coordinate disclosure once a patch is merged to `main`.
- **Credit**: Reporters will be credited in the advisory unless they prefer to remain anonymous.
- **No Bug Bounty**: `azylman/aerial` is a community open-source project and does not currently offer paid bug bounties or monetary rewards.
