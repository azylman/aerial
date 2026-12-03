# Diátaxis Framework and Page Templates

## Diátaxis 4-Quadrant Matrix

Every technical document belongs to one primary quadrant. Mixing quadrants dilutes usefulness—for example, embedding deep architectural essays inside a quickstart tutorial slows down newcomers, while hiding required CLI flags inside narrative prose frustrates operators.

| Quadrant | User Goal | Tone & Voice | Preferred Visual Form | Common Anti-Patterns |
| :--- | :--- | :--- | :--- | :--- |
| **Tutorial** | Learn by doing a guided, safe exercise | Encouraging, concrete, teacher-like; second person ("you") | Step cards, explicit checkpoints, expected terminal/UI output after each step | Branching into optional flags; explaining theory mid-step; assuming unstated setup |
| **How-to Guide** | Accomplish a specific real-world task | Direct, practical, imperative | Numbered steppers, concise prerequisites list, pre-action warnings before risky steps | Teaching basic concepts from scratch; omitting rollback or verification steps |
| **Reference** | Look up exact facts while working | Neutral, terse, encyclopedic | Dense specification tables (name, type, default, required, description), minimal syntax snippets | Long narrative paragraphs; burying defaults in prose; mixing opinionated advice with facts |
| **Explanation** | Understand why the system works this way | Analytical, discursive, architectural | Accessible SVG diagrams, data-flow illustrations, trade-off comparisons, narrative prose | Step-by-step CLI instructions; exhaustive flag tables; ungrounded speculation |

### Choosing the Right Quadrant

- Ask: **Is the reader studying or working?**
  - Studying + practical → **Tutorial**
  - Studying + theoretical → **Explanation**
  - Working + practical → **How-to Guide**
  - Working + theoretical/lookup → **Reference**
- When a page naturally touches another quadrant, keep the primary quadrant pure and link out (for example, link from a How-to Guide to a Reference table for all optional parameters, or to an Explanation page for design trade-offs).

---

## The Good Docs Project Section Templates

Use these canonical skeletons as starting points. Omit optional sections only when they genuinely do not apply.

### 1. Tutorial Template

````markdown
# <Action-Oriented Title: Build/Deploy/Run X>

<Inverted Pyramid lead: 1–2 sentences stating what the reader will build and learn.>

## What you will build

<Brief summary of the concrete outcome and estimated completion time.>

## Prerequisites

- <Required tool, version, or account>
- <Link to installation guide if needed>

## Step 1: <Concrete action>

<One instruction per sentence.>

```bash
<exact command>
```

**Checkpoint:** <Exact expected output or observable state confirming success.>

## Step 2: <Next concrete action>

...

## Clean up

<Commands to remove temporary resources created during the tutorial.>

## Next steps

- <Link to a related How-to Guide or Explanation>
````

### 2. How-to Guide Template

```markdown
# How to <Accomplish Specific Goal>

<Inverted Pyramid lead: 1–2 sentences stating the goal and when to use this procedure.>

## Prerequisites

- <Required permissions, running services, or prior configuration>

> **Warning:** <Place destructive or irreversible impact warnings BEFORE the steps.>

## Procedure

1. <First action in imperative mood.>
2. <Second action with exact command or UI path.>
3. <Third action.>

## Verify the result

<Exact command, HTTP check, or UI indicator proving the change succeeded.>

## Rollback (if applicable)

<Concise steps to revert the change safely.>

## Related links

- <Link to Reference documentation>
```

### 3. Reference Template

````markdown
# <Component / API / Configuration> Reference

<Inverted Pyramid lead: 1 sentence stating what this reference covers and its source of truth.>

## Overview

<2–3 neutral sentences on scope, file location, or endpoint base URL.>

## Parameters / Fields / Flags

| Name | Type | Default | Required | Description |
| :--- | :--- | :--- | :--- | :--- |
| `example_key` | `string` | `""` | No | Concise description of behavior and valid values. |

## Example

```yaml
# Minimal, valid, copy-pasteable example
example_key: "value"
```

## Errors / Exit Codes (if applicable)

| Code | Meaning | Resolution |
| :--- | :--- | :--- |
| `400` | Invalid request payload | Validate required fields against the schema. |
````

### 4. Explanation Template

```markdown
# <Concept or Architecture Topic>

<Inverted Pyramid lead: 1–2 sentences summarizing the concept and why it matters.>

## Context and problem

<Why this design exists and what constraints shaped it.>

## How it works

<Accessible SVG diagram or structured narrative walking through the mental model.>

## Design trade-offs

- **<Choice A> vs. <Choice B>**: <Why the chosen approach fits the system's constraints.>

## Related documentation

- <Link to How-to Guide for applying this concept>
- <Link to Reference for exact configuration keys>
```

### 5. Troubleshooting Template

```markdown
# Troubleshoot <Component or Failure Mode>

<Inverted Pyramid lead: 1 sentence naming the symptoms covered by this page.>

## Symptom: <Exact error message or observable behavior>

**Cause:** <Verified root cause.>

**Resolution:**

1. <Diagnostic check to confirm the cause.>
2. <Concrete fix.>
3. <Verification step confirming recovery.>
```
