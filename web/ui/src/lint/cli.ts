import { execFileSync } from 'node:child_process';
import { existsSync, readdirSync, readFileSync, realpathSync, statSync } from 'node:fs';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { lintCompiledCss, lintSourceCss, type LintViolation } from './css-ast';
import { getBuiltInIconNames } from './embedded-metadata';
import { lintHtml } from './html-ast';
import { checkLocalSvgIcon, createTsParserSession, lintTsxSource } from './tsx-ast';

export const DEFAULT_SKIP_DIRS = new Set([
  '.git',
  'node_modules',
  'coverage',
  'dist',
  'dist-pkg',
  'e2e',
  'lint-cli-dist',
  'oauth-dist',
  'playwright-report',
  'storybook-static',
  'vendor',
  'testdata',
]);

const ALWAYS_SKIP_DIRS = new Set(['.git', 'node_modules']);
const AERIAL_UI_PACKAGE_NAMES = new Set(['@aerial/ui', '@azylman/aerial-ui']);

export function isAerialUiPackageRepo(absRoot: string): boolean {
  const pkgPath = join(absRoot, 'web', 'ui', 'package.json');
  if (!existsSync(pkgPath)) return false;
  try {
    const pkg = JSON.parse(readFileSync(pkgPath, 'utf8')) as { name?: unknown };
    return typeof pkg.name === 'string' && AERIAL_UI_PACKAGE_NAMES.has(pkg.name);
  } catch {
    return false;
  }
}

export interface GoExemption {
  readonly file: string;
  readonly line: string;
}

export interface LintConfig {
  readonly tokenDirs: readonly string[];
  readonly ignore: readonly string[];
  readonly canonicalThemeHexFiles: readonly string[];
  readonly goExemptions: readonly GoExemption[];
  readonly strictPrimitives: boolean;
  readonly allowedCssSelectors: readonly string[];
  readonly allowedCssVars: readonly string[];
}

export interface CliArgs {
  readonly root: string;
  readonly configPath: string | undefined;
  readonly distPaths: readonly string[];
  readonly includePaths: readonly string[];
  readonly skipGo: boolean;
  readonly strictPrimitives: boolean;
  readonly help: boolean;
}

const DEFAULT_CONFIG: LintConfig = {
  tokenDirs: [],
  ignore: [],
  canonicalThemeHexFiles: ['web/ui/src/lib/useAerialTheme.ts'],
  goExemptions: [],
  strictPrimitives: false,
  allowedCssSelectors: [],
  allowedCssVars: [],
};

const USAGE = `Usage: aerial-ui-lint [--root <dir>] [--config <path>] [--dist <path>...] [--include <dir>...] [--strict-primitives] [--skip-go]

Auto-discovers frontend apps, CSS entrypoints, HTML shells, TS/TSX source files,
and Go source files (when go.mod is present) under --root (default ".").
`;

export function parseCliArgs(argv: readonly string[]): CliArgs {
  let root = '.';
  let configPath: string | undefined;
  const distPaths: string[] = [];
  const includePaths: string[] = [];
  let skipGo = false;
  let strictPrimitives = false;
  let help = false;

  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]!;
    if (arg === '--help' || arg === '-h') {
      help = true;
    } else if (arg === '--skip-go') {
      skipGo = true;
    } else if (arg === '--strict-primitives') {
      strictPrimitives = true;
    } else if (arg === '--root') {
      const next = argv[++i];
      if (!next) throw new Error('--root requires a directory path');
      root = next;
    } else if (arg === '--config') {
      const next = argv[++i];
      if (!next) throw new Error('--config requires a file path');
      configPath = next;
    } else if (arg === '--dist') {
      const next = argv[++i];
      if (!next) throw new Error('--dist requires a file or directory path');
      distPaths.push(next);
    } else if (arg === '--include') {
      const next = argv[++i];
      if (!next) throw new Error('--include requires a directory path');
      includePaths.push(next);
    } else {
      throw new Error(`Unknown flag: ${arg}`);
    }
  }

  return { root, configPath, distPaths, includePaths, skipGo, strictPrimitives, help };
}

function normalizeRel(raw: string): string {
  return raw.replace(/\\/g, '/').replace(/^\.\//, '').replace(/\/+$/, '');
}

export function loadLintConfig(root: string, explicitConfig?: string): LintConfig {
  const path = explicitConfig ?? join(root, '.aerial-ui-lint.json');
  if (!existsSync(path)) {
    if (explicitConfig) {
      throw new Error(`--config file does not exist: ${explicitConfig}`);
    }
    return DEFAULT_CONFIG;
  }
  const parsed = JSON.parse(readFileSync(path, 'utf8')) as Partial<LintConfig>;
  return {
    tokenDirs: (parsed.tokenDirs ?? []).map(normalizeRel).filter(Boolean),
    ignore: (parsed.ignore ?? []).map(normalizeRel).filter(Boolean),
    canonicalThemeHexFiles: (
      parsed.canonicalThemeHexFiles ?? DEFAULT_CONFIG.canonicalThemeHexFiles
    )
      .map(normalizeRel)
      .filter(Boolean),
    goExemptions: parsed.goExemptions ?? [],
    strictPrimitives: parsed.strictPrimitives === true,
    allowedCssSelectors: (parsed.allowedCssSelectors ?? [])
      .map((s) => s.trim())
      .filter(Boolean),
    allowedCssVars: (parsed.allowedCssVars ?? [])
      .map((s) => s.trim())
      .filter(Boolean),
  };
}

function isUnderAnyPrefix(rel: string, prefixes: readonly string[]): boolean {
  return prefixes.some((p) => rel === p || rel.startsWith(`${p}/`));
}

function isInsideSrcTree(rel: string): boolean {
  return rel === 'src' || rel.startsWith('src/') || rel.includes('/src/');
}

function shouldSkipDir(rel: string, name: string, config: LintConfig): boolean {
  if (ALWAYS_SKIP_DIRS.has(name)) return true;
  if (!isInsideSrcTree(rel)) {
    if (DEFAULT_SKIP_DIRS.has(name) || name.startsWith('bazel-')) return true;
    if (rel === 'deploy/examples' || rel.startsWith('deploy/examples/')) return true;
  }
  return isUnderAnyPrefix(rel, config.ignore);
}

interface DiscoveredRepo {
  readonly apps: Set<string>;
  readonly htmlFiles: string[];
  readonly cssFiles: string[];
  readonly tsxFiles: string[];
  readonly svgFiles: string[];
}

function isExcludedTsFile(absDir: string, rel: string, name: string): boolean {
  if (name.endsWith('.d.ts')) return true;
  if (/\.test\.[tj]sx?$/.test(name) || /\.stories\.[tj]sx?$/.test(name)) return true;
  if (/^vite(\..+)?\.config\.[tj]s$/.test(name)) return true;
  if (rel.includes('/.storybook/') || rel.startsWith('.storybook/')) {
    return !/^preview\.[tj]sx?$/.test(name);
  }
  if (existsSync(join(absDir, 'go_ast_guard.go'))) return true;
  return false;
}

export function discoverRepo(root: string, config: LintConfig): DiscoveredRepo {
  const apps = new Set<string>();
  const htmlFiles: string[] = [];
  const cssFiles: string[] = [];
  const tsxFiles: string[] = [];
  const svgFiles: string[] = [];

  const walk = (absDir: string) => {
    for (const entry of readdirSync(absDir, { withFileTypes: true })) {
      const absPath = join(absDir, entry.name);
      const rel = normalizeRel(relative(root, absPath));
      if (entry.isDirectory()) {
        if (shouldSkipDir(rel, entry.name, config)) continue;
        walk(absPath);
        continue;
      }
      if (isUnderAnyPrefix(rel, config.ignore)) continue;
      if (entry.name.endsWith('.html')) {
        htmlFiles.push(rel);
        if (entry.name === 'index.html') {
          const parentRel = normalizeRel(relative(root, absDir));
          apps.add(parentRel === '' ? '.' : parentRel);
        }
      } else if (entry.name.endsWith('.css')) {
        cssFiles.push(rel);
        if (
          (entry.name === 'index.css' || entry.name === 'styles.css') &&
          !isUnderAnyPrefix(rel, config.tokenDirs)
        ) {
          const parentDir = dirname(absPath);
          if (parentDir.endsWith('/src') || parentDir.endsWith('\\src')) {
            const appRel = normalizeRel(relative(root, dirname(parentDir)));
            apps.add(appRel === '' ? '.' : appRel);
          }
        }
      } else if (
        (entry.name.endsWith('.tsx') || entry.name.endsWith('.ts')) &&
        !isExcludedTsFile(absDir, rel, entry.name)
      ) {
        tsxFiles.push(rel);
      } else if (entry.name.endsWith('.svg')) {
        svgFiles.push(rel);
      }
    }
  };

  walk(root);
  return {
    apps,
    htmlFiles: htmlFiles.sort(),
    cssFiles: cssFiles.sort(),
    tsxFiles: tsxFiles.sort(),
    svgFiles: svgFiles.sort(),
  };
}

function collectDistCssFiles(distPath: string): string[] {
  if (!existsSync(distPath)) {
    throw new Error(`--dist path does not exist: ${distPath}`);
  }
  const st = statSync(distPath);
  if (st.isFile()) {
    return [distPath];
  }
  const out: string[] = [];
  const walk = (dir: string) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const full = join(dir, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (entry.name.endsWith('.css')) out.push(full);
    }
  };
  walk(distPath);
  return out.sort();
}

function resolveGoGuardPath(): string {
  const selfDir = dirname(fileURLToPath(import.meta.url));
  const candidate = join(selfDir, 'go_ast_guard.go');
  if (existsSync(candidate)) return candidate;
  throw new Error(`go_ast_guard.go not found alongside ${selfDir}`);
}

export interface RunLintResult {
  readonly exitCode: number;
  readonly violations: readonly LintViolation[];
}

function resolveIncludePrefixes(absRoot: string, rawIncludes: readonly string[]): string[] {
  if (rawIncludes.length === 0) return [];
  const rootWithSep = absRoot.endsWith(sep) ? absRoot : `${absRoot}${sep}`;
  const out: string[] = [];
  let wholeRepo = false;
  for (const raw of rawIncludes) {
    const absInclude = resolve(absRoot, raw);
    if (absInclude !== absRoot && !absInclude.startsWith(rootWithSep)) {
      throw new Error(`--include path is outside --root: ${raw}`);
    }
    if (!existsSync(absInclude)) {
      throw new Error(`--include path does not exist: ${raw}`);
    }
    const rel = normalizeRel(relative(absRoot, absInclude));
    if (rel === '' || rel === '.') {
      wholeRepo = true;
    } else {
      out.push(rel);
    }
  }
  return wholeRepo ? [] : out;
}

export async function runLint(
  argv: readonly string[],
  io: {
    stdout?: (msg: string) => void;
    stderr?: (msg: string) => void;
  } = {},
): Promise<RunLintResult> {
  const stdout = io.stdout ?? ((msg: string) => process.stdout.write(`${msg}\n`));
  const stderr = io.stderr ?? ((msg: string) => process.stderr.write(`${msg}\n`));

  const args = parseCliArgs(argv);
  if (args.help) {
    stdout(USAGE.trimEnd());
    return { exitCode: 0, violations: [] };
  }

  const absRoot = resolve(args.root);
  const absConfig = args.configPath ? resolve(args.configPath) : undefined;
  const config = loadLintConfig(absRoot, absConfig);
  const discovered = discoverRepo(absRoot, config);
  const strictPrimitives = args.strictPrimitives || config.strictPrimitives;
  const allowedCssSelectors = new Set(config.allowedCssSelectors);
  const allowedCssVars = new Set(config.allowedCssVars);
  const isAerialUiRepo = isAerialUiPackageRepo(absRoot);
  const builtInIconNames = getBuiltInIconNames();
  const includePrefixes = resolveIncludePrefixes(absRoot, args.includePaths);
  const isIncluded = (rel: string): boolean =>
    includePrefixes.length === 0 || isUnderAnyPrefix(rel, includePrefixes);
  const violations: LintViolation[] = [];
  const handledCssFiles = new Set<string>();
  const distCssAbsFiles: string[] = [];
  const distCssRelFiles = new Set<string>();
  for (const distArg of args.distPaths) {
    const absDist = resolve(absRoot, distArg);
    for (const cssAbs of collectDistCssFiles(absDist)) {
      distCssAbsFiles.push(cssAbs);
      const cssRel = normalizeRel(relative(absRoot, cssAbs));
      if (cssRel && !cssRel.startsWith('..')) {
        distCssRelFiles.add(cssRel);
      }
    }
  }

  // 1. Source CSS layout & AST checks per discovered app.
  for (const appRel of [...discovered.apps].sort()) {
    const srcPrefix = appRel === '.' ? 'src/' : `${appRel}/src/`;
    const sbPrefix = appRel === '.' ? '.storybook/' : `${appRel}/.storybook/`;
    const appSrcCss = discovered.cssFiles.filter(
      (f) => f.startsWith(srcPrefix) && !isUnderAnyPrefix(f, config.tokenDirs),
    );
    const entrypoints = appSrcCss.filter(
      (f) => f === `${srcPrefix}index.css` || f === `${srcPrefix}styles.css`,
    );
    for (const entry of entrypoints) handledCssFiles.add(entry);
    const scopedEntrypoints = entrypoints.filter(isIncluded);
    if (scopedEntrypoints.length > 0 && entrypoints.length > 1) {
      violations.push({
        file: entrypoints[0]!,
        line: 1,
        rule: 'css-multiple-entrypoints',
        message: `multiple CSS entrypoints are forbidden in ${srcPrefix}: ${entrypoints.join(', ')}`,
      });
    }
    const extraCss = appSrcCss.filter(
      (f) => f !== `${srcPrefix}index.css` && f !== `${srcPrefix}styles.css`,
    );
    for (const extra of extraCss) handledCssFiles.add(extra);
    for (const extra of extraCss.filter(isIncluded)) {
      violations.push({
        file: extra,
        line: 1,
        rule: 'css-extra-file',
        message: `extra CSS file is forbidden (use a single src/index.css or src/styles.css entrypoint with Tailwind + @aerial/ui): ${extra}`,
      });
    }
    const sbCss = discovered.cssFiles.filter((f) => f.startsWith(sbPrefix));
    for (const extra of sbCss) handledCssFiles.add(extra);
    for (const extra of sbCss.filter(isIncluded)) {
      violations.push({
        file: extra,
        line: 1,
        rule: 'css-storybook-file',
        message: `extra CSS file under .storybook/ is forbidden (use Tailwind + @aerial/ui): ${extra}`,
      });
    }
    for (const entry of scopedEntrypoints) {
      const text = readFileSync(join(absRoot, entry), 'utf8');
      violations.push(
        ...lintSourceCss(entry, text, {
          strictPrimitives,
          allowedCssSelectors,
          allowedCssVars,
        }),
      );
    }
  }

  // 1b. Standalone source CSS files outside app src/ trees, tokenDirs, .storybook/, and --dist.
  for (const cssRel of discovered.cssFiles.filter(isIncluded)) {
    if (handledCssFiles.has(cssRel)) continue;
    if (distCssRelFiles.has(cssRel)) continue;
    if (isUnderAnyPrefix(cssRel, config.tokenDirs)) continue;
    if (/(?:^|\/)\.storybook\//.test(cssRel)) continue;
    const text = readFileSync(join(absRoot, cssRel), 'utf8');
    const isLibraryCss = isAerialUiRepo && cssRel === 'web/ui/src/styles/prose.css';
    violations.push(
      ...lintSourceCss(cssRel, text, {
        strictPrimitives,
        allowedCssSelectors,
        allowedCssVars,
        requireTailwindImport: false,
        isLibraryCss,
      }),
    );
  }

  // 2. HTML AST checks.
  for (const htmlRel of discovered.htmlFiles.filter(isIncluded)) {
    const text = readFileSync(join(absRoot, htmlRel), 'utf8');
    violations.push(...lintHtml(htmlRel, text));
  }

  // 2b. Local SVG icon checks.
  for (const svgRel of discovered.svgFiles.filter(isIncluded)) {
    const text = readFileSync(join(absRoot, svgRel), 'utf8');
    violations.push(...checkLocalSvgIcon(svgRel, text, builtInIconNames));
  }

  // 3. TSX/TS AST checks.
  const tsxFiles = discovered.tsxFiles.filter(isIncluded);
  if (tsxFiles.length > 0) {
    const canonicalSet = new Set(config.canonicalThemeHexFiles);
    const session = await createTsParserSession(absRoot);
    try {
      for (const tsxRel of tsxFiles) {
        const text = readFileSync(join(absRoot, tsxRel), 'utf8');
        const isUiLibraryFile = isAerialUiRepo && tsxRel.startsWith('web/ui/src/');
        violations.push(
          ...lintTsxSource(session, tsxRel, text, {
            canonicalThemeHexFiles: canonicalSet,
            isUiLibraryFile,
            isAerialUiPackageRepo: isAerialUiRepo,
            strictPrimitives,
            builtInIconNames,
          }),
        );
      }
    } finally {
      session.close();
    }
  }

  // 4. Compiled-output CSS gate (--dist <path>...).
  for (const cssAbs of distCssAbsFiles) {
    const cssRel = normalizeRel(relative(absRoot, cssAbs)) || cssAbs;
    const text = readFileSync(cssAbs, 'utf8');
    violations.push(...lintCompiledCss(cssRel, text));
  }

  // 5. Go AST guard (when go.mod is present and not scoped to a frontend --include dir).
  let goFailed = false;
  if (!args.skipGo && includePrefixes.length === 0 && existsSync(join(absRoot, 'go.mod'))) {
    const goGuard = resolveGoGuardPath();
    const goArgs = ['run', goGuard, '--root', absRoot];
    if (absConfig) {
      goArgs.push('--config', absConfig);
    }
    try {
      execFileSync('go', goArgs, { stdio: ['ignore', 'ignore', 'inherit'] });
    } catch (err: unknown) {
      goFailed = true;
      const execErr = err as { status?: number | null; signal?: string | null; code?: string; message?: string };
      if (execErr.code || execErr.signal || execErr.status === null || execErr.status === undefined) {
        stderr(`🚨 [aerial-ui-lint] failed to run go AST guard: ${execErr.message ?? String(err)}`);
      }
    }
  }

  for (const v of violations) {
    stderr(`🚨 [aerial-ui-lint] ${v.file}:${v.line}: ${v.message}`);
  }

  return {
    exitCode: violations.length > 0 || goFailed ? 1 : 0,
    violations,
  };
}

/* v8 ignore start */
function isCliEntrypoint(argv1: string | undefined, metaUrl: string): boolean {
  if (!argv1) return false;
  try {
    return realpathSync(argv1) === realpathSync(fileURLToPath(metaUrl));
  } catch {
    return false;
  }
}

if (isCliEntrypoint(process.argv[1], import.meta.url)) {
  runLint(process.argv.slice(2))
    .then((result) => {
      process.exitCode = result.exitCode;
    })
    .catch((err: unknown) => {
      const msg = err instanceof Error ? err.message : String(err);
      process.stderr.write(`🚨 [aerial-ui-lint] ${msg}\n`);
      process.exitCode = 1;
    });
}
/* v8 ignore stop */
