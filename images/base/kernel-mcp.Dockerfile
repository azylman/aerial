# syntax=docker/dockerfile:1
# Pure OS + toolchain base image for aerial-kernel-mcp (Playwright MCP via patchright-core over CDP).

FROM node:26-alpine

# Install tini init
RUN apk add --no-cache tini

# Chromium runs in the kernel-browser pod; never download browsers here
ENV PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1

# Install patchright-core and purge npm/corepack bloat
RUN --mount=type=cache,target=/root/.npm \
    npm install -g patchright-core@1.66.1 && \
    rm -rf /usr/local/lib/node_modules/npm /usr/local/bin/npm /usr/local/bin/npx /usr/local/bin/corepack

# Exclude shared_worker targets from CDP Target.setAutoAttach: attaching to them crashes Chromium
# (SharedWorkerDevToolsAgentHost "Check failed: worker_host_"). The filter keeps CDP's default browser/tab
# exclusions and the trailing {} keeps every other target type (page, iframe, worker,
# service_worker) auto-attached. Fails the build if a patchright-core bump changes the
# number of matching calls.
RUN <<'EOF'
set -e
node -e '
const fs = require("fs");
const f = "/usr/local/lib/node_modules/patchright-core/lib/coreBundle.js";
const re = /"Target\.setAutoAttach",\s*\{\s*autoAttach:\s*true,\s*waitForDebuggerOnStart:\s*true,\s*flatten:\s*true\s*\}/g;
const s = fs.readFileSync(f, "utf8");
const n = (s.match(re) || []).length;
if (n !== 4) throw new Error("expected exactly 4 Target.setAutoAttach calls in " + f + ", found " + n);
fs.writeFileSync(f, s.replace(re, "\"Target.setAutoAttach\", { autoAttach: true, waitForDebuggerOnStart: true, flatten: true, filter: [{ type: \"shared_worker\", exclude: true }, { type: \"browser\", exclude: true }, { type: \"tab\", exclude: true }, {}] }"));
'
test "$(grep -o 'type: "shared_worker", exclude: true' /usr/local/lib/node_modules/patchright-core/lib/coreBundle.js | wc -l)" = 4
grep -q 'filter: \[{ type: "shared_worker", exclude: true }, { type: "browser", exclude: true }, { type: "tab", exclude: true }, {}\]' /usr/local/lib/node_modules/patchright-core/lib/coreBundle.js
EOF

# patchright-core caches element._ariaRef directly on Chromium DOM elements, and numbers new refs
# from a module-level lastRef counter that restarts at 0 in every injected-script instance. When
# kernel-mcp restarts and reconnects to an existing kernel-browser tab over CDP, refs cached by the
# previous process would be reused by browser_snapshot (stale f<N>e<M> prefixes fail
# _jumpToAriaRefFrameIfNeeded with "Ref not found") or collide with freshly numbered refs. Tag each
# cached ref with a per-injected-script-instance epoch and regenerate any ref from another instance.
# Refs stay stable across snapshots within one process. Fails the build unless each pattern matches
# exactly once.
RUN <<'EOF'
set -e
node -e '
const fs = require("fs");
const f = "/usr/local/lib/node_modules/patchright-core/lib/coreBundle.js";
let s = fs.readFileSync(f, "utf8");
const edits = [
  ["var lastRef = 0;", "var lastRef = 0; var ariaRefEpoch = Math.random().toString(36).slice(2);"],
  ["if (!ariaRef || ariaRef.role !== ariaNode.role || ariaRef.name !== ariaNode.name)", "if (!ariaRef || ariaRef.role !== ariaNode.role || ariaRef.name !== ariaNode.name || ariaRef.epoch !== ariaRefEpoch)"],
  ["+ \"e\" + ++lastRef }", "+ \"e\" + ++lastRef, epoch: ariaRefEpoch }"],
];
for (const [from, to] of edits) {
  const n = s.split(from).length - 1;
  if (n !== 1) throw new Error("expected exactly 1 match of " + from + " in " + f + ", found " + n);
  s = s.split(from).join(to);
}
fs.writeFileSync(f, s);
'
grep -Fq 'ariaRef.epoch !== ariaRefEpoch)' /usr/local/lib/node_modules/patchright-core/lib/coreBundle.js
grep -Fq 'epoch: ariaRefEpoch }' /usr/local/lib/node_modules/patchright-core/lib/coreBundle.js
grep -Fq 'var ariaRefEpoch = Math.random()' /usr/local/lib/node_modules/patchright-core/lib/coreBundle.js
EOF

WORKDIR /app

ENV PORT=8080
EXPOSE 8080

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["node", "/usr/local/bin/entrypoint.js"]
