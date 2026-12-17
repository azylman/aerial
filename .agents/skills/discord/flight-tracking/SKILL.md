---
name: flight-tracking
description: >-
  Live flight status monitoring, preflight briefings, disruption alerts, and
  passenger compensation playbook wired to haro PostgreSQL watch_state,
  scheduler, kernel, and approvals. Use when tracking active or upcoming
  flights, monitoring delays/gates, or handling flight disruptions and claims.
---

# Flight Tracking & Disruption Playbook

Stateful flight monitoring backed by `haro` PostgreSQL (`watch_state` via `set_watch_state` / `<WATCH_STATE>`), `scheduler` (`schedule_once`, `schedule_recurring`), `kernel` (`using-kernel`), and `approvals`. Zero disk-file ledgers.

## 1. Status Epistemology

Always distinguish and label time/status certainty accurately:
- **`scheduled`**: published timetable time (not live operational movement).
- **`estimated`**: carrier/FAA/Eurocontrol projection (subject to further slip).
- **`actual`**: confirmed gate-out, wheels-up, wheels-down, or gate-in event.

Never report an `estimated` time as `actual`, and always include the timezone (origin for departure, destination for arrival) alongside gate/terminal changes.

## 2. Stateful Deduplication in PostgreSQL (`watch_state`)

On every recurring flight-watch poll, read `<WATCH_STATE>` and update it via `set_watch_state` after evaluating live status—never write local files:
- Track `flight_number`, `flight_date`, `last_status`, `last_dep_time`, `last_arr_time`, `last_gate`, `last_terminal`, and `last_notified_at`.
- Alert **only** on material transitions: status change (on-time -> delayed/cancelled/diverted), departure/arrival slip >= 15 minutes, gate/terminal change, or boarding/check-in milestone.
- Suppress duplicate alerts when the live state matches `last_notified`.

## 3. Origin Weather & Ground-Stop Alerts

Check origin/hub operational advisories (FAA NAS Status / ground stops / Ground Delay Programs, Eurocontrol, severe origin weather) when delays emerge or inbound aircraft is late, and surface upstream systemic risk alongside the flight's own status.

## 4. 24-Hour Preflight Brief

Schedule a one-shot brief (`schedule_once`) 24 hours before departure covering:
- Online check-in window open time.
- Realistic departure buffer (transit + bag-drop cutoff + security/customs).
- Matching confirmation/PNR, terminal, and current gate/aircraft assignment.

## 5. Passenger Compensation Playbook (EU261 / UK261 / US DOT / CA APPR)

When a flight is significantly delayed, cancelled, or involuntarily bumped:
1. **Verify Regime & Eligibility**: Check route jurisdiction (EU261, UK261, US DOT automatic refund rules, Canada APPR), arrival delay threshold, cancellation notice window, and whether the carrier's claimed "extraordinary circumstances" actually exempts cash compensation (crew/maintenance issues generally do not).
2. **Cash Over Vouchers**: Default to statutory cash/bank-transfer compensation and refunds rather than expiring travel vouchers unless the voucher offers clearly superior value and the user explicitly chooses it.
3. **30-Day Follow-Up**: After filing a claim (staging any outbound claim email via `approvals`), schedule a 30-day follow-up reminder via `schedule_once` to check carrier response or escalate to the national enforcement body / DOT.
