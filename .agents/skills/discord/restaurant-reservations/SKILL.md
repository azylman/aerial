---
name: restaurant-reservations
description: >-
  End-to-end restaurant reservation search and booking playbook wired to
  using-kernel, prospera outbound phone calls, and approvals. Use when finding
  tables, booking or modifying restaurant reservations, or confirming dietary
  accommodations.
---

# Restaurant Reservations

Live-availability reservation playbook wired to `using-kernel`, `prospera` (outbound AI phone calls), and `approvals`. Never rely on cached availability or disk-file state.

## 1. Live-Source-Only Availability

Never guess or infer table availability from search snippets, review sites, or past visits. Always verify open slots directly on the live booking platform, the restaurant's official reservation page, or by phone.

## 2. Automatic Route Cascade

When booking or checking availability, cascade automatically across routes without stopping to ask between failed routes:
1. **Booking Platform**: Check the venue's primary platform (OpenTable, Resy, Tock, SevenRooms, Yelp) via `using-kernel`.
2. **Restaurant Official Website**: If the platform shows no tables or errors, check the restaurant's own website for direct booking widgets, walk-in/bar policies, or waitlist links.
3. **Outbound Phone Call (`prospera`)**: If online routes are exhausted, ambiguous, or required for large parties/special requests, place an outbound call via `prospera` (`initiate_call`) following the `phone-calls` skill to check live host-stand availability or book directly.

## 3. Hold Resolution & No Double-Booking

Before switching from one booking route to another, explicitly resolve any active cart/table hold (release/cancel it or confirm it has expired) so the diner is never double-booked or hit with duplicate no-show fees.

## 4. No Silent Swaps

Never silently swap:
- **Branch / Location** (e.g., sister location or different neighborhood).
- **Seating Area** (e.g., bar, counter, patio, or high-top instead of standard dining room).
- **Time or Party Size** (outside the user's stated window).

If only an alternate branch, seating area, or time is available, present it explicitly and get confirmation (or stage an approval card via `approvals`) before locking it in.

## 5. Direct Allergy & Dietary Confirmation

For severe allergies or strict dietary restrictions, never rely solely on a booking form's free-text notes box. Confirm directly with the restaurant (via `prospera` phone call or direct staff contact) that the kitchen can safely accommodate the restriction, and report the confirmation back to the user.
