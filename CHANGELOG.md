# Changelog

User-facing release notes for Aerial. The last 7 days are listed daily; older weeks are rolled up and frozen week-by-week.

## 2026-12-17

### Breaking / Upgrade Notes
- **Removed `/ignore_bots` Slash Command**: Configure `ChannelPolicy.IgnoreBots` in YAML instead of using the removed `/ignore_bots` Discord slash command.
- **Dedicated Database Migration Gate**: Database migrations now run in a separate `aerial-migrate` Flux Kustomization without `--allow-dirty` so core service rollouts wait for migrations to complete.

### Highlights
- **Interactive Entity Graph & Relationship Memory**: Added an interactive Entity Graph view in the Console Memory tab and automatic relationship context across Discord, voice, and background turns.
- **Unified Desktop & Cluster Updates**: Added unified update checking and orchestrated upgrades across the desktop app, VM runtime, and Aerial Core directly in Aerial Desktop.
- **Proactive Routines & Discord Commands**: Auto-provisioned built-in proactive routines—including Week Ahead, delivery tracking, and trip prep—with automatic pause on repeated failures, alongside new `/help` and `/ideas` Discord slash commands.

### Fixes
- **Entity Graph Layout & Mobile Framing**: Fixed large entity graphs rendering off-screen or in narrow vertical strips on initial load and corrected mobile telemetry bar wrapping in the Console.
- **Default Browser Live View**: Enabled WebRTC out of the box for the built-in browser stack so live-view sessions work immediately without manual setup.

## 2026-12-16

### Highlights
- **Non-Destructive Local VM Upgrades**: macOS and Linux local VMs now store state on a persistent data disk and support non-destructive runtime upgrades via the desktop app or the `aerial refresh` command.
- **Entity Graph & Memory Provenance**: Aerial now tracks relationships between people and entities across conversations and can explain the source and history of remembered facts.
- **Proactive Preferences & Watch State**: Scheduled tasks and event monitors now remember your proactive notification preferences and persist watch state across restarts.

### Fixes
- **Instant Discord Intent Detection**: The Setup Wizard now immediately detects when you enable Discord Message Content Intent without requiring you to re-paste your bot token.
- **Local Console Link Routing**: Fresh local VM installs and the Setup Wizard's "Open Console" button now route reliably to the web console.

## 2026-12-15

### Highlights
- **Desktop VM Resource Scaling**: Increased the default local desktop VM memory to 16 GiB across macOS and Linux, with automatic scaling to fit hosts with fewer CPUs or less available memory.
- **Broader GitHub Auto-Merge Support**: Automated pull request merging now works on both GitHub Free and Pro repositories once checks pass, removing the need for manual branch-protection setup or repository admin permissions.
- **Leaner Default Resource Usage**: Fresh deployments no longer spawn idle prewarmed background workers by default, reducing baseline memory and CPU consumption.

### Fixes
- **Duplicate Discord Reply Prevention**: Decoupled response delivery from turn execution and added deterministic message deduplication so transient Discord or database hiccups no longer cause duplicate replies.
- **OAuth Re-Authentication Detection**: Improved handling of rejected OAuth refresh tokens so invalid credentials are promptly flagged for re-authentication instead of being retried as temporary errors.

## 2026-12-14

### Highlights
- **Linux VM Launcher & Installer**: You can now install and run Aerial on Linux hosts via a new headless command-line launcher and one-line installer.
- **Zero-Prompt Google Cloud Quick-Launch**: Deploying to Google Cloud Shell now runs with a single zero-prompt command and reduced baseline resource requirements so the full stack fits on a 2-vCPU node.
- **Platform Quickstart Guides**: The website now provides tailored quickstart tabs for macOS, Windows, Linux Desktop, Linux Server, and Google Cloud focused on launching the Setup Wizard.

### Fixes
- **Cloud Shell & Fresh-Cluster Onboarding**: Resolved origin-mismatch errors when accessing the Setup Wizard through Cloud Shell Web Preview along with first-run provisioning and addon startup issues on fresh clusters.
- **Actionable Login Error Messages**: The Setup Wizard now surfaces clear, redacted error details when an AI engine login fails instead of a generic exit-status message.

## 2026-12-13

### Breaking / Upgrade Notes
- **Optional `rrsi-evaluator` Add-on**: Moved `rrsi-evaluator` and `rrsi-trial` manifests out of core `k8s/` into the optional `k8s/addons/rrsi-evaluator/` add-on.

### Highlights
- **Desktop Onboarding & Popover Polish**: Refined the fresh-install tray popover and onboarding checklist, simplified the status header, and set the tray popover to dismiss automatically when opening the Setup Wizard.
- **Compact Resource Profile Controls**: Streamlined the Performance settings with zone-banded CPU and memory sliders alongside a compact 3-tier quick-jump selector for Casual, Light dev, and Heavy presets.

## 2026-12-12

### Highlights
- **Aerial Desktop Controls & Tray Redesign**: Aerial Desktop now features a redesigned Bento Dock tray popover, live-streaming VM activity logs, configurable VM sizing and build concurrency settings, and a macOS keep-awake-on-power option.
- **Streamlined Setup Wizard & Settings Hub**: Returning users can jump directly to any configuration area from a new Settings and Connections hub, while first-time onboarding automatically loads Discord channels, enforces required connector fields, and provides clearer OAuth progress feedback.
- **Modernized Aerial Console**: The Aerial Console introduces a sticky glass header, a slide-over detail drawer, numeric keyboard shortcuts for switching tabs, and live cluster health and retry KPIs.

### Fixes
- **OAuth & GitHub Setup Redirects**: Fixed OAuth sign-in form submissions and GitHub App installation callbacks so connector authorizations redirect back to the Setup Wizard cleanly without dead-ends.
- **Desktop VM Recovery & Window Layout**: Fixed Aerial Desktop failing to start when a cached VM disk image is missing on disk and resolved macOS window button overlap in the Settings and Onboarding headers.

## 2026-12-11

### Highlights
- **Redesigned Aerial Desktop App**: The desktop app now runs as a native menu-bar utility with automatic Light and Dark mode syncing, state-aware tray icons, live connected-app status pills, and one-click shortcuts to your console and Discord.
- **In-Wizard Google & X Authorization**: The Setup Wizard now offers guided, one-click Google Workspace and X authorization with plain-English permission screens, live connection status, and streamlined engine sign-in.
- **Desktop Telemetry, Update Alerts, and Diagnostics**: You can now monitor live VM resource usage, cancel in-progress setup operations, receive in-app update notifications, and copy diagnostics or open log folders directly from the desktop popover.

### Fixes
- **Reliable Setup Wizard State Persistence**: The Setup Wizard now preserves onboarding progress, form inputs, and credentials across browser reloads, back/forward navigation, and service restarts while preventing stale state from carrying over to new clusters.
- **Smoother Desktop VM Startup & Relaunches**: Desktop startup now remembers your chosen resource profile, recognizes existing VMs without re-downloading disk images, retries interrupted image downloads, and surfaces port conflicts immediately.

## 2026-12-10

### Breaking / Upgrade Notes
- **Removed Web UIs & Add-ons**: Removed the Headlamp Kubernetes web UI and `agentsview` add-on manifests.

### Highlights
- **Windows Desktop Release**: Added Windows x64 desktop app builds alongside macOS so Windows users can install and run Aerial natively.
- **Desktop First-Boot & Tray Controls**: Added a dedicated first-time install view in the desktop app and updated the window to hide to the system tray on close, Escape, or clicking Hide.
- **Streamlined Setup Wizard**: Simplified onboarding with progressively collapsing steps, live Tailscale Funnel startup progress, whimsical assistant tone options, and a zero-form completion screen.

### Fixes
- **Tailscale Funnel Startup & Reachability**: Eliminated a multi-minute startup delay and split-DNS reachability errors when configuring Tailscale Funnel during setup.
- **Setup Persistence & WSL2 Cold Boot**: Preserved verified Discord bot tokens across restarts during onboarding and fixed cold-boot startup readiness on Windows/WSL2.

## 2026-12-09

### Breaking / Upgrade Notes
- **Setup Wizard Token Removed**: Removed `SETUP_TOKEN` authentication in favor of local/LAN host allowlisting and same-origin protections.
- **Phone & SMS Add-on Now Opt-In**: Removed the Twilio voice and SMS service from default cluster manifests so fresh installs deploy it only when enabled as an opt-in add-on.

### Highlights
- **Aerial Desktop App**: Run Aerial locally on macOS and Windows (x64) with a new system-tray app featuring one-line installers, live startup progress, resource profiles, and launch-at-login preferences.
- **Redesigned Setup Wizard**: Onboard faster with a streamlined setup experience featuring token-free local access, automatic Discord bot verification with a channel picker, and an interactive kickoff chat.
- **Public Webhooks & Voice/SMS Add-ons**: Enable zero-domain public webhooks via Tailscale Funnel with automatic GitHub App wiring, and configure opt-in Twilio phone calls and SMS directly in the Setup Wizard.

### Fixes
- **Setup Wizard Sign-In & Persistence**: Fixed browser-based AI engine sign-in and ensured Discord, repository, and engine configuration states hydrate reliably across page reloads.
- **Local VM Disk Capacity**: Raised the default local virtual disk cap from 30 GiB to 60 GiB to prevent disk-pressure service evictions during initial installs.

## 2026-12-08

### Breaking / Upgrade Notes
- **GitHub App Auth & Web-Only Quickstart**: Migrated `git-sync`, `coven`, `egress-proxy`, and `infisical-bootstrap` to GitHub App authentication and removed legacy headless `GITHUB_PAT` paths from `scripts/quickstart.sh` in favor of the Web Setup Wizard.

### Highlights
- **Guided Web Setup Wizard**: A new 7-screen web Setup Wizard simplifies first-boot and Day-2 configuration with browser-based AI engine sign-in, automatic GitHub App and repository discovery, live model discovery, and a one-click Morning Brief routine.
- **One-Click Google Cloud Deployment**: You can now deploy a pre-baked, zero-trust Aerial instance to Google Cloud directly from Google Cloud Shell without managing local hardware.
- **Multi-Account OAuth & Bluesky Support**: Added multi-account OAuth support alongside a new Bluesky integration featuring image URL uploads, automatic aspect-ratio detection, and idempotent follow and unfollow actions.

### Fixes
- **Discord Approval Button Reliability**: Fixed a race condition when clicking Discord approval buttons so cards update immediately without flashing interaction failure errors.
- **Clickable Links in Discord**: Ensured URLs shared in Discord replies remain clickable instead of being wrapped in inline code backticks.

## 2026-12-07

### Breaking / Upgrade Notes
- **Browser Automation Tab Handles**: `kernel-mcp` browser tools now require an explicit `tab_id` handle from `browser_open_tab`, and legacy `amazon_*` tools have been removed.

### Highlights
- **Headless Discord Charts & Styled Tables**: Aerial now renders data visualizations, diagrams, and multi-dimensional tables directly as styled images in Discord without launching a headless browser.
- **Outbound Call & SMS Approval Controls**: Outbound phone calls and text messages to non-allowlisted numbers now require explicit approval before sending, alongside support for per-number custom instructions and automatic SMS formatting to prevent carrier rejections.
- **Isolated Multi-Tab Browser Automation**: Web automation now supports multiple isolated browser tabs concurrently with automatic idle cleanup so parallel lookups do not interfere with each other.

### Fixes
- **Cancelled Build Progress Cards**: Cancelling a build now finalizes its Discord progress card immediately, labels the card as cancelled, and marks unreached steps as cancelled instead of leaving them appearing queued or active.

## Week of 2026-11-30

### Breaking / Upgrade Notes
- **Fail-Fast PostgreSQL Configuration**: Removed the hardcoded fallback password; services configured with `POSTGRES_HOST` now require `POSTGRES_PASSWORD` (or an explicit `POSTGRES_URL`/`DATABASE_URL`) and fail fast if missing.

### Highlights
- **Redesigned Discord Progress Cards**: Discord progress and build cards now feature a two-line ledger layout with semantic status badges, inline error details on failed steps, and automatic re-anchoring at the bottom of active threads.
- **Searchable Docs Handbook & Brand Refresh**: The public website now includes a full documentation handbook organized into six user-journey categories with instant `Cmd/Ctrl+K` search, architecture diagrams, and a refreshed XVX V-Fin visual identity.
- **Silent Dependency PR Remediation**: Failing automated dependency pull requests now attach to standalone builds for automatic remediation without triggering noisy completion alerts.
- **Per-Harness Agent Images**: Slim, engine-specific container images are now available for Claude Code, OpenAI Codex, Google Antigravity, and Muse Code to reduce deployment footprint.
- **Safer Browser Automation**: Browser tooling now supports multi-tab tracking, history back navigation, and read-only page snapshots in place of arbitrary script evaluation.

### Fixes
- **Multi-Agent Discord Cards**: Fixed frozen build cards in multi-agent deployments and eliminated duplicate Discord progress cards during rolling updates.
- **Voice Call Summaries & Language Stability**: Fixed post-call summary failures, improved mid-call memory recall, and prevented phone audio from triggering unintended language switches.

## Week of 2026-11-23

### Breaking / Upgrade Notes
- **PostgreSQL 19 Upgrade & Cutover**: Upgraded PostgreSQL to 19.0 (`pgvector` 0.8.7) with an idempotent cutover drain job to migrate existing databases and detach logical replication.
- **Single-Node Base Manifests**: Removed multi-node hardware constraints and in-cluster ARC manifests from base Kubernetes configs; fork and external CI runs now route to GitHub-hosted `ubuntu-latest` runners.

### Highlights
- **Live Progress Checklists**: Discord conversations now display live progress checklist cards with timers and seamlessly transition into build status cards when a build starts.
- **Mid-Turn Build Steering**: Active and pending build tasks can now be redirected mid-turn without interrupting or restarting the workflow.
- **Persistent Voice Sessions**: Voice interactions now preserve conversation state across turns and restarts while supporting prewarmed sessions and tool filtering.
- **One-Command Cluster Quickstart**: A new single-command bootstrap script and automatic in-cluster secrets initialization simplify deploying a single-node cluster, accompanied by a new public documentation site and handbook.
- **Atomic Task Claiming**: Agents can now atomically claim tasks so concurrent runs and scheduled heartbeats do not pick up duplicate work.

### Fixes
- **Fork PR Webhook Security & Maintainer Approval Gate**: Blocked fork-PR self-registration, spoofed `dependabot/*` branches, and forged review comments, holding fork and external PRs behind a `Maintainer Approval` gate.
- **Project-Scoped Task Numbers**: Task lists and lookups now display per-project task numbers rather than drifted global database IDs.
- **Heartbeat Run Scheduling**: Scheduled heartbeats now finalize properly upon completion instead of skipping subsequent runs for up to two hours.

## Week of 2026-11-16

### Breaking / Upgrade Notes
- **Explicit Credential Sources**: Startup now requires explicit OAuth and Codex credential source declarations in configuration, rejecting missing or unreadable enabled sources.
- **Explicit Build Dependencies**: Build definitions must now explicitly declare dependencies on every chunk instead of relying on implicit sequential chaining.

### Highlights
- **Muse Code Engine Support**: Added full support for Muse Code as a persistent agent execution engine, including session tracking, transcript indexing, and usage quota monitoring.
- **Console UI Redesign & Themes**: Redesigned the Console web interface as an installable progressive web app featuring a unified Bento overview dashboard and switchable dark and light themes.
- **Interactive Build Dependency Graphs**: Added inline, status-colored build dependency graphs with clickable chunk detail overlays across the Console overview and builds views.
- **Durable Action Retries**: Enabled durable retries for failed build actions with support for atomically updating worker instructions before re-execution.
- **Automated Secret Bootstrapping**: Streamlined fresh cluster setups by automatically generating core database, messaging, and webhook secrets and syncing them to Infisical.

### Fixes
- **Plain-Text Sanitizer False Positives**: Fixed the output sanitizer mistakenly redacting ordinary English phrases following the words "basic" or "bearer" while preserving credential redaction.
- **Discord Context & Build Card Behavior**: Prevented truncation of full-length Discord messages in agent context and restored automatic channel sinking for long-running build status cards.

## Week of 2026-11-09

### Breaking / Upgrade Notes
- **Vanilla Console UI & Vision Route Retired**: Removed the legacy vanilla console UI (the React console is now served at `/console/`) and retired the old vision UI route.
- **Explicit Service URLs Required**: Removed silent `*.aerial` DNS and default URL fallbacks across core services (`haro`, `eri`, `synapse`, `coven`, `vanadis`, `ollama`, `kernel-mcp`, `docket-mcp`); unconfigured URLs now fail fast.
- **PostgreSQL `river_*` Tables Removed**: Replaced River job processing with NATS JetStream and dropped `public.river_*` tables via migration.

### Highlights
- **OpenAI Codex Engine Support**: Added first-class support for OpenAI Codex as an execution engine alongside Antigravity and Claude Code, complete with transcript indexing and usage quota tracking.
- **React Console & Docket View**: Replaced the legacy console with the faster React interface at `/console/` and introduced a read-only Docket tab for searching tasks and viewing dependency graphs.
- **Cross-Stack Transcript Search**: Enabled searching, inspecting, and counting conversation transcripts across all stacks with unified tool filtering.
- **Live Configuration Reloading**: Added automatic configuration reloading so setting updates take effect without restarting services or interrupting active sessions.
- **Turnkey Single-Node Quickstart**: Decoupled base deployment manifests into a portable single-node k3s configuration with a documented quickstart guide.

### Fixes
- **Security Hardening (`discord-mcp` & `vanadis`)**: Prevented `discord-mcp` from forwarding absolute-form request URIs to arbitrary hosts and fixed a path traversal check in `vanadis`.
- **Claude Rate-Limit Handling**: Prevented Claude turns from delivering synthetic rate-limit or placeholder messages as normal replies, routing them to quota-pause handling instead.
- **Docket Task Pagination**: Fixed task lookups, linking, and updates failing for items beyond the first 50 tasks by properly paging through all project tasks.

## Week of 2026-11-02

### Breaking / Upgrade Notes
- **Channel Build Notification Policy**: Update any `block_build_cards` entries in your channel configuration to `no_build_updates`, as the old key has been removed and build completion prompts now redirect to the system channel when enabled.
- **Nomad & Hangar Retirement**: Removed `hangar` and legacy Nomad job definitions in favor of Kubernetes (k3s), Flux CD, and Synapse.
- **Explicit Service URLs & `/secrets` Mounts**: Removed hardcoded `.aerial` URL fallbacks (`synapse_url`, `vanadis_url`, `haro_url`, `coven_url`) and switched shared secrets to `/secrets` mounts and scoped ESO secrets.
- **Host Storage Path Consolidation**: Consolidated persistent cluster volume host paths from `/var/lib/docker/volumes/` onto `/var/lib/aerial/`.

### Highlights
- **Claude Code Execution Engine**: Aerial now supports Claude Code as an execution engine alongside Antigravity, complete with configurable reasoning effort, session management, and normalized token usage tracking.
- **New React Console Preview**: The renamed Console web interface now offers a complete React-based experience at `/console/next/` covering Telemetry, Active Tasks, Schedules, Memory Archive, and Build Queue views.
- **Docket Issue Tracker Integration**: Added the Docket issue tracker integration with full-text and semantic search plus dependency-aware task readiness checks.
- **Richer Discord Status Cards**: Build and PR status cards now display start times, completion duration, and per-environment rollout progress, and automatically resurface after 45 minutes of thread inactivity.
- **Inline Replies & Component Context**: Aerial now attaches inline Discord replies when newer messages arrive mid-turn and extracts readable text from rich Discord component cards across replies, history, and search.

### Fixes
- **Hot-Reload Model Configuration**: Updating model selections in `config.yaml` now takes effect immediately on reload without requiring a service restart.
- **Unfiltered Discord Channel History**: Restored assistant messages to Discord channel history context so agents have full visibility into recent conversations.

## Week of 2026-10-26

### Breaking / Upgrade Notes
- **Unified Configuration Keys**: Replace any legacy `brain_*` YAML keys and `BRAIN_*` environment variables with their `eri_*` and `ERI_URL` equivalents, as fallback support has been removed.
- **Strict YAML Service Configuration**: Non-secret operational settings for voice, memory, and dashboard services must now be declared in YAML configuration files rather than environment variables.
- **Service Renames (`synapse` & `github-runner`)**: Replaced `webhooks-router` with `synapse` and renamed `roborev-runner` to `github-runner`.
- **Shared Docker Volume & Config Decoupling**: Moved core and static workloads from host bind-mounts to the `aerial-share` Docker volume and Hangar bundles, moved `agentsview` data into `aerial-brain-data`, and moved `postgres-backup.nomad` to `aerial-config`.

### Highlights
- **Autonomous Voice Calls**: Aerial can now place and receive phone calls with natural conversational voice, live Discord transcription, and downloadable audio recordings attached to post-call summaries.
- **Real-Time Build & Deployment Cards**: Discord status cards now stream live execution steps, CI check progress, and post-merge deployment status while automatically sinking to the bottom of active threads.
- **Persistent Camera Watches & Rich Media**: Standing camera event watches stay active across triggers without re-registration, and Discord replies now natively attach audio files and internal images.
- **Zero-Downtime Canary Deployments**: Core services and Discord message handling now support zero-downtime canary rollouts and automatic session recovery without dropping active conversations.
- **Unprivileged Agent Isolation & Secret Redaction**: Agent execution now runs as an unprivileged user with credential-free environments and automatic secret redaction across outbound Discord messages.

### Fixes
- **Voice Call Audio & Conversation Handling**: Fixed silent audio streams, unrecognized caller speech, premature voicemail detection during active human conversations, and missing memory or calendar lookups on unbriefed questions.
- **Discord Formatting & Short Directives**: Preserved nested list formatting across split messages, included media attachments in reply history, and ensured brief directives are no longer ignored by ambient message filtering.

## Week of 2026-10-19

### Breaking / Upgrade Notes
- **Service Renames & Layout Consolidation**: Consolidated core services under `services/`, renaming `brain` to `eri`, `memory-mcp` to `coven`, and `scheduler-mcp` to `haro`.
- **Database Schema Migrations**: Dropped legacy `category`, `importance`, and `last_decayed_at` columns from `facts`, flattened `messages.metadata` into typed columns, and added tables for schedules, triggers, and voice.

### Highlights
- **Discord Math Formatting**: Mathematical expressions in Discord replies are now automatically converted from raw LaTeX into readable Unicode and clean code blocks.
- **Discord `/quota` Command**: A new `/quota` slash command lets you check remaining model usage quotas and reset countdowns directly in Discord.
- **Per-Channel Effort Levels**: Discord channels can now be configured with individual effort settings (`low`, `medium`, or `high`) to balance response speed and depth.
- **Smarter Memory & Skill Learning**: Long-term memory now consolidates related facts, excludes temporary states and sensitive credentials, and turns repeated multi-step workflows into reusable skills.
- **Activity-Based Memory Dashboard**: The memory dashboard now surfaces reinforcement counts, activity tiers, and node search to better reflect how often memories are used.

### Fixes
- **Empty Replies After Subagent Tasks**: Fixed an issue where Discord replies could come back empty after delegating work to a subagent.
- **Clean `/interrupt` Cancellation**: Fixed `/interrupt` and `/rotate` in Discord so canceling an active response stops it immediately without triggering unwanted retries.

## Week of 2026-10-12

### Highlights
- **Autonomous Build Queue & Live Status Cards**: Introduced the Vanadis multi-chunk build queue with live, in-place Discord status cards that display build titles, PR links, and real-time chunk progress without extra chat noise.
- **Dashboard Build Queue View**: Added a Build Queue view and detail overlay to the dashboard featuring live polling, status filters, search, Markdown rendering, and collapsible chunk instructions.
- **Concurrent Background & Chat Execution**: Separated background task queues from primary chat turns so builds and interactive conversations in the same Discord thread run concurrently without blocking each other.
- **Public Browser Session Viewer**: Added a public browser entrypoint with streaming support for viewing live browser sessions through the session viewer UI.
- **Medium-Effort Execution Tier**: Added a dedicated medium-effort tier for intermediate tasks and updated scheduled jobs and build chunks to default to medium effort.

### Fixes
- **Cold Thread Resume Timeouts**: Fixed timeout errors when resuming inactive Discord threads by routing thread history summarization to a lightweight pre-warmed pool.
- **Stalled Build Status Updates**: Fixed an issue where background worker PRs could fail to link to their parent Discord thread, preventing stalled build status cards and chunk advancement.

## Week of 2026-10-05

### Breaking / Upgrade Notes
- **PostgreSQL 18.6 Upgrade**: Upgraded PostgreSQL from 16 to 18.6 (`pgvector/pgvector:pg18`) on a fresh `aerial-postgres-18-data` volume; existing deployments must migrate and restore data.
- **Dynamic Proxy & Port 8089 Removal**: Migrated `proxy` and `victoriametrics` off host bind-mounts and decommissioned static host port `8089` in favor of `edge-proxy`.

### Highlights
- **Local Timezone Support**: All timestamps, message histories, and scheduled context are now presented in your configured local timezone instead of UTC.
- **Cleaner Multi-Step Responses**: Intermediate tool-call chatter and thinking text are now filtered out so you only receive the final answer.
- **Smarter Ambient Reply Detection**: Message classification now focuses on direct intent, reducing false activations during unrelated background conversations.

### Fixes
- **Conversation Context Continuity**: Fixed an issue where rotating to a new session could drop recent thread history or trigger prematurely after a single turn.
- **Rate-Limit Session Recovery**: Prevented transient rate-limit warnings from indefinitely blocking normal session rotation in long-running conversations.

## Week of 2026-09-28

### Breaking / Upgrade Notes
- **Fail-Fast Configuration Startup**: Deployments without a valid configuration file now fail to start rather than silently falling back to hardcoded default settings.

### Highlights
- **Low-Latency Voice Streaming**: Voice requests now stream sentence by sentence for faster, real-time audio playback on wall kiosks.
- **Native Discord Slash Commands**: Added native Discord slash commands and consolidated channel modes for instant control without cluttering conversation threads.
- **Memory-Aware Voice Responses**: Voice interactions now automatically incorporate saved household routines, family context, and locations when answering questions.
- **Direct Gemini Voice Engine**: Added an optional direct Gemini API voice engine with configurable tool allowlisting and live configuration hot-reloading.
- **Cross-Restart Session Continuity**: Ongoing conversations now resume their existing sessions after service restarts to preserve context.

### Fixes
- **Error-Time Response Recovery**: Preserved completed text and voice responses instead of discarding them when transient rate-limit or API errors occur at the end of a turn.
- **Cold-Start Context & Recovery**: Retained recent channel history on thread cold starts and prevented superseded messages from re-triggering after restarts.

## Week of 2026-09-21

### Breaking / Upgrade Notes
- **Modular Rule Directories**: Custom rules must be migrated from monolithic `GEMINI.md` and `AGENTS.md` files into modular `rules/` subdirectories, as legacy monolithic fallbacks have been removed.
- **Configuration & Environment Cleanup**: Removed deprecated `git_sync` and `classifier_model` settings in favor of `low_effort_model`, and split `GEMINI_API_KEY` into `GEMINI_HARNESS_API_KEY` and `AGY_GEMINI_API_KEY`.

### Highlights
- **Real-Time Voice Query Streaming**: Added a low-latency voice query endpoint with live progress streaming for voice hubs and kiosk interfaces.
- **Local Ollama Support for Triage & Titling**: Added optional local Ollama support for ambient message triage and Discord thread title generation, which can now be configured independently from cloud relevance classification.
- **Cleaner Discord Messages**: Suppressed automatic link preview cards across all outgoing and edited Discord messages while keeping inline hyperlinks clickable.
- **Per-Channel Token Usage Dashboard**: Added a dedicated Grafana dashboard and channel-level metrics to monitor LLM token consumption and burn rates across Discord channels.

### Fixes
- **Fewer Uninvited Discord Wakeups**: Prevented false-positive responses triggered by plain-text name matches or peer-to-peer replies by resolving user mentions and recognizing conversations directed at other participants.
- **Reliable Replies & Error Notices**: Fixed silent message drops during quota limits, stopped internal system tags from appearing in Discord replies, and ensured authentication failures are reported accurately instead of as timeouts.

## Week of 2026-09-14

### Highlights
- **Unified Landing Portal**: Introduces a customizable root homepage that auto-discovers Aerial services, supports user-defined section ordering, and hot-reloads configuration changes automatically.
- **OpenObserve Log Explorer**: Upgrades log exploration to OpenObserve with passwordless local access, a matching cyberpunk theme, and built-in natural-language log querying.
- **Multi-Repository Deployment HUD**: Enhances the status dashboard to monitor concurrent CI and deployment pipelines across multiple repositories with live status cards and an ongoing-deploy indicator.
- **Faster Persistent Agent Sessions**: Replaces cold-start command invocations with persistent streaming sessions and smart rotation guardrails, reducing response latency and preventing runaway context growth.

### Fixes
- **Startup Database Migration Crash**: Resolves a startup crash loop on existing databases by deferring index creation until after column migrations complete.
- **False-Positive Discord Mentions**: Prevents accidental bot wakeups when role or user mentions are quoted inside code blocks or backticks by matching structured Discord mention metadata instead of raw text.

## Week of 2026-09-07

### Highlights
- **Live Discord Thread Progress**: Discord threads now display real-time status updates while Aerial works through multi-step tasks.
- **Discord Role Mention Support**: Mentioning Aerial's Discord role now wakes the assistant directly, matching Discord's default `@Aerial` autocomplete behavior.
- **Automatic Media Attachments**: Generated images and media are now automatically attached to replies even when inline formatting tags are omitted.
- **Adaptive Memory Lifecycle**: Long-term memory now reinforces frequently mentioned facts while gradually aging out stale, temporary details.
- **Tiered Model Effort Routing**: Routine scheduled tasks and background summaries now run on a faster, lighter model, preserving capacity for complex conversations.

### Fixes
- **Cleaner Discord Replies**: Suppressed internal background-wait notices and intermediate tool chatter so only the final response is delivered to Discord.
- **Resilient Restart & Stream Recovery**: Prevented container restarts and interrupted response streams from exhausting retry limits or causing premature failure messages.

## Week of 2026-08-31

### Breaking / Upgrade Notes
- **PostgreSQL Persistence Migration**: Aerial now stores state and semantic memory in PostgreSQL with pgvector instead of embedded SQLite, so existing deployments must run the new database service when upgrading.
- **Removed Configuration Options**: Removed deprecated `allow_system_ops`, `max_session_turns`, `timeout_minutes`, `memory.fact_extraction`, and `typing_indicator` configuration fields.

### Highlights
- **Native Discord Image Delivery**: Aerial now attaches referenced and generated images directly to Discord messages as native media attachments.
- **Permet Command HUD & Observability**: The web dashboard features the redesigned Permet Command HUD v3.0 alongside a unified Grafana and metrics stack for monitoring system health and sync status.
- **Configurable Channel Wake Modes**: New channel wake policies let you choose whether Aerial responds to all messages, direct mentions only, or AI-classified ambient relevance.
- **Intelligent Quota Lockout Handling**: When API quota limits are reached, Aerial immediately notifies you instead of failing silently and automatically retries once the cooldown ends.
- **Unlimited Memory View**: The dashboard memory view now displays all stored facts sorted by importance without artificial pagination limits.

### Fixes
- **Conversation Memory Continuity**: Fixed a session persistence bug that caused Aerial to lose conversation context between Discord messages and treat each turn as a blank slate.
- **Graceful Restart Turn Recovery**: Prevented container restarts and updates from sending false failure notices to Discord, allowing interrupted turns to resume cleanly.
