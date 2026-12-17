---
name: travel-planning
description: >-
  Structured travel planning and itinerary verification playbook. Use when
  researching, comparing, or coordinating trips, flights, hotels, ground
  transport, passes, or event tickets. Keeps planning strictly separated from
  booking and tracks Decision, Evidence, and Provider status independently.
---

# Travel Planning

Disciplined, verification-first travel planning with zero disk-file state. Store durable traveler preferences in `coven` (`memory_store`/`memory_search`), sync confirmed legs to Google Calendar (`google`), and stage any booking or modification action via `approvals` (`stage_approval`).

## 1. Three-Axis State Machine

Track every itinerary item independently across three axes—never collapse them into a single status:

1. **Decision**: `proposed` | `selected` | `rejected`
   - User silence, acknowledgement, or follow-up questions are **never** selection.
2. **Evidence**: `unchecked` | `estimated` | `verified`
   - `verified` requires naming the live source and check timestamp.
3. **Provider status**: `not_checked` | `found` | `available` | `requested` | `held` | `waitlisted` | `confirmed` | `unknown` | `failed` | `cancelled`

**Hard invariant**: Never label an unverified item "locked in", "booked", or "confirmed". Only items with `Evidence: verified` and `Provider status: confirmed` (backed by a supplier confirmation) are confirmed.

## 2. Planning-vs-Booking Firewall

- **Stay in Planning**: Remain strictly in research/planning mode until the user explicitly asks to book.
- **Confirmed Bookings Are Immutable**: Treat existing confirmed reservations as immutable unless the user explicitly requests a change.
- **No Silent Mutations**: Never silently downgrade cabin/room class, duplicate a booking, or rebook a leg without explicit approval.
- **Source Authority Hierarchy**: Supplier confirmations > official operator/carrier sites > OTAs/aggregators > forums/reviews. Resolve conflicts in favor of the higher-authority source.
- **Pass-Savings Math**: Before recommending rail passes, city passes, or museum bundles, verify savings with exact arithmetic against point-to-point fares (including mandatory seat-reservation fees and blackout rules).
- **Event Tickets**: Compare the primary box office against resale **all-in totals** (including service/facility fees); an interactive seat map does not guarantee live checkout availability.

## 3. Domain References

Load the matching reference before quoting or comparing options:
- **Flights**: `references/flights.md` (true-cost ranking, split-ticket risk, mixed-cabin checks, child age rules, live award verification).
- **Hotels**: `references/hotels.md` (pre-search gate, all-in totals, cancellation cutoffs, direct vs. OTA tradeoffs, refundable-rate rechecks).
- **Ground Transport & Places**: `references/transport.md` (failure-mode comparison, rental-car checklist, safe leg replacement, place-discovery rules).
