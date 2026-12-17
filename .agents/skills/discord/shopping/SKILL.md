---
name: shopping
description: >-
  Product research, live price/stock verification, used-goods valuation,
  checkout verification, and relational gift planning wired to using-kernel,
  create-payment-credential, approvals, and coven Postgres RELATIONSHIP_CONTEXT.
  Use when researching purchases, comparing deals, valuing used items, or
  planning gifts.
---

# Shopping & Gift Planning

Verification-first shopping playbook wired to `using-kernel`, `create-payment-credential`, `approvals`, and `coven` PostgreSQL `<RELATIONSHIP_CONTEXT>`. Never store preferences or watchlists in disk files.

## 1. Requirements & Live Page Verification

- **Required Attributes vs. Soft Preferences**: Separate hard requirements (size, compatibility, voltage, delivery deadline, budget cap) from soft preferences (color, brand, aesthetics). Filter hard constraints first and state any trade-offs explicitly.
- **Distrust Search Snippets**: Never quote price, stock, or shipping speed from search-engine snippets or cached cards. Open the live merchant page via `kernel` (`using-kernel`) to verify current availability and total price.
- **Default Variant != User Choice**: Product pages often load a default size, color, capacity, or third-party seller that differs from the user's request. Explicitly select and verify the exact variant, seller, and condition before quoting or adding to cart.
- **Check `<merchant>/agents.md`**: When shopping on a merchant domain, check whether `<merchant>/agents.md` (or documented agent/API guidance) exists and respect merchant-published agent policies.

## 2. Deal Discipline & Checkout-Drift Recheck

- **2% / $1 Deal Filter**: Ignore trivial discounts under 2% or $1—do not frame noise as a meaningful sale.
- **Buy-Now vs. Wait Discipline**: Weigh historical price cycles, upcoming seasonal events, and return/price-adjustment policies against immediate need before recommending buying now vs. waiting.
- **Checkout-Drift Recheck**: Immediately before any purchase, re-verify the live cart/checkout screen for item, variant, quantity, shipping speed, tax, promo codes, and final total. Only proceed to payment (`create-payment-credential`) or approval (`approvals`) after confirming zero drift.

## 3. Used-Goods Valuation & Safe Exchange

- **Sold Listings Only**: Value used items from completed **sold** listings (matching condition, accessories, and model year)—never active asking prices.
- **Safe-Exchange Note**: For local/peer-to-peer purchases, remind the buyer to meet in a well-lit public location (or police-station exchange zone), inspect/test the item before paying, and avoid irreversible off-platform payment transfers to unverified sellers.

## 4. Two-Round Relational Gift Planning

Leverage `coven` PostgreSQL `<RELATIONSHIP_CONTEXT>` (and `memory_search` if needed) rather than asking the user to repeat known recipient details:
- **Round 1 (Context & Constraints)**: Confirm the occasion, budget range, delivery deadline, and any gaps not already in `<RELATIONSHIP_CONTEXT>` (e.g., recent hobbies, sizes, allergies, or items already owned).
- **Round 2 (Curated Shortlist)**: Present 3–5 verified, in-stock options across distinct angles, each with live price, delivery window, and a brief rationale tied to the recipient's context.
