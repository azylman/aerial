# Style, Clarity, and Structural Patterns

## ASD-STE100 Simplified Technical English Rules

Apply these core ASD-STE100 principles to eliminate ambiguity for both human readers and automated agents:

1. **One instruction per sentence**: Never chain multiple actions with "and then" or semicolons in a procedural step.
   - *Before:* Open `config.yaml`, update the port to `8080`, save the file, and restart the service.
   - *After:*
     1. Open `config.yaml` and set `port` to `8080`.
     2. Save the file.
     3. Restart the service.
2. **Short sentences**: Keep procedural sentences to **≤20 words** and descriptive sentences to **≤25 words**. Split compound clauses into two sentences or a bulleted list.
3. **Active voice**: Name the actor performing the action. Use imperative mood ("Run", "Set", "Verify") for user actions.
   - *Before:* The configuration is reloaded automatically when a change is detected by the server.
   - *After:* The server reloads the configuration automatically when it detects a change.
4. **One word, one meaning**: Use a single canonical term for each concept across the entire documentation set. Do not alternate between "service", "daemon", "worker", and "process" for the same component.
5. **Avoid noun clusters**: Break up chains of three or more stacked nouns ("database connection pool timeout configuration value" → "timeout for the database connection pool").

---

## Google Developer Documentation Style Guide Rules

### Voice, Tense, and Person

- **Second person ("you")**: Address the reader directly. Avoid "we", "the user", or "one".
- **Present tense**: Write "The command returns JSON" instead of "The command will return JSON." Reserve future tense for genuinely asynchronous or scheduled future events.
- **Sentence case for headings**: Capitalize only the first word and proper nouns in headings (`Configure TLS certificates`, not `Configure TLS Certificates`).

### Semantic Formatting

Use formatting consistently so readers can scan syntax at a glance:

| Element | Formatting | Example |
| :--- | :--- | :--- |
| Identifiers, symbols, types, JSON/YAML keys | Inline code (`` ` ``) | `max_retries`, `http.Handler` |
| File paths, directories, extensions | Inline code (`` ` ``) | `config/settings.yaml`, `.env` |
| Commands, CLI flags, environment variables | Inline code (`` ` ``) | `make test`, `--dry-run`, `PORT` |
| HTTP methods, routes, status codes | Inline code (`` ` ``) | `POST /v1/jobs`, `200 OK` |
| UI labels, buttons, tabs, menu items | **Bold** | Select **Settings** > **API Keys**, then click **Create**. |
| User-supplied placeholders | `<UPPER_SNAKE_CASE>` (in code spans inside commands) | `curl https://<HOST>/healthz` |
| Emphasis on a key constraint | *Italics* (sparingly) or admonition callout | Run this command *before* rotating the key. |

### Banned Dismissive and Filler Words

Remove words that minimize task difficulty or add noise without meaning:

- **Dismissive adverbs**: `simply`, `just`, `easily`, `obviously`, `clearly`, `merely`, `straightforward`, `trivial`, `of course`.
- **Hedging / filler**: `basically`, `actually`, `in order to` (use `to`), `please note that` (state the note directly), `it is recommended that` (use `We recommend` or imperative `Use`).

*Before:* Simply run the migration script to easily update your schema.
*After:* Run the migration script to update your schema.

### Descriptive Link Text

Link text must make sense out of context (critical for screen-reader link lists and skimming):

- *Before:* For more information, [click here](https://example.com/config).
- *After:* Read the [Configuration Reference](https://example.com/config) for all supported keys.
- Never use raw URLs as visible link text unless the URL itself is the data being documented (such as an API endpoint).

---

## Inverted Pyramid and Progressive Disclosure

### Inverted Pyramid

Put the most important information in the first sentence of every page and every section:

- **Before (buried lead):**
  > Over the past several releases, managing background jobs has required coordinating multiple queues and retry policies. Because transient network errors can happen at any time, the runtime includes a scheduler that handles retries. This page explains how to configure retry backoff.
- **After (Inverted Pyramid):**
  > Configure retry backoff in `config.yaml` to control how long the runtime waits between failed job attempts.

### Pre-Action Warnings

Always place conditions and warnings *before* the action:

- **Before:**
  > Run `db reset --force` to clear the local database. Warning: this deletes all local data permanently.
- **After:**
  > **Warning:** This command permanently deletes all local database data.
  >
  > Run `db reset --force` to clear the local database.

### Progressive Disclosure

Structure complex topics in layers:

1. **Layer 1 (Default path)**: The 80% use case with minimal required configuration.
2. **Layer 2 (Common options)**: Concise table or subsections for frequent customizations.
3. **Layer 3 (Advanced / Edge cases)**: Collapsible details (`<details>`) or linked Reference/Explanation pages so core workflows stay scannable.
