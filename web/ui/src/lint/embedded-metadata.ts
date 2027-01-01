import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

declare const __AERIAL_UI_EXPORTED_CSS_VARS__: readonly string[] | undefined;
declare const __AERIAL_UI_ICON_NAMES__: readonly string[] | undefined;

const CUSTOM_PROP_DEF_RE = /(?:^|[^a-zA-Z0-9_-])(--[a-zA-Z0-9_-]+)\s*:/g;
const ICON_PATHS_BLOCK_RE = /const\s+PATHS\s*=\s*\{([\s\S]*?)\}\s*as\s+const/;
const ICON_KEY_RE = /^\s*(?:'([^']+)'|"([^"]+)"|([a-zA-Z0-9_-]+))\s*:/gm;

export function stripCssComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, '');
}

export function extractCssVarDefinitions(css: string): string[] {
  const cleaned = stripCssComments(css);
  const vars = new Set<string>();
  CUSTOM_PROP_DEF_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = CUSTOM_PROP_DEF_RE.exec(cleaned)) !== null) {
    vars.add(match[1]!);
  }
  return [...vars].sort();
}

export function extractIconNamesFromSource(source: string): string[] {
  const blockMatch = ICON_PATHS_BLOCK_RE.exec(source);
  if (!blockMatch?.[1]) return [];
  const body = blockMatch[1].replace(/\/\/.*$/gm, '');
  const names = new Set<string>();
  ICON_KEY_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = ICON_KEY_RE.exec(body)) !== null) {
    names.add((match[1] ?? match[2] ?? match[3])!);
  }
  return [...names].sort();
}

let cachedExportedCssVars: ReadonlySet<string> | undefined;
let cachedBuiltInIconNames: ReadonlySet<string> | undefined;

function readRepoRelative(relFromLintDir: string): string {
  const selfDir = dirname(fileURLToPath(import.meta.url));
  return readFileSync(resolve(selfDir, relFromLintDir), 'utf8');
}

export function getExportedCssVars(): ReadonlySet<string> {
  if (cachedExportedCssVars) return cachedExportedCssVars;
  /* v8 ignore start */
  if (typeof __AERIAL_UI_EXPORTED_CSS_VARS__ !== 'undefined') {
    cachedExportedCssVars = new Set(__AERIAL_UI_EXPORTED_CSS_VARS__);
    return cachedExportedCssVars;
  }
  /* v8 ignore stop */
  const tokensCss = readRepoRelative('../../../theme/aerial-tokens.css');
  const themeCss = readRepoRelative('../styles/theme.css');
  cachedExportedCssVars = new Set([
    ...extractCssVarDefinitions(tokensCss),
    ...extractCssVarDefinitions(themeCss),
  ]);
  return cachedExportedCssVars;
}

export function getBuiltInIconNames(): ReadonlySet<string> {
  if (cachedBuiltInIconNames) return cachedBuiltInIconNames;
  /* v8 ignore start */
  if (typeof __AERIAL_UI_ICON_NAMES__ !== 'undefined') {
    cachedBuiltInIconNames = new Set(__AERIAL_UI_ICON_NAMES__);
    return cachedBuiltInIconNames;
  }
  /* v8 ignore stop */
  const iconTsx = readRepoRelative('../components/Icon/Icon.tsx');
  cachedBuiltInIconNames = new Set(extractIconNamesFromSource(iconTsx));
  return cachedBuiltInIconNames;
}
