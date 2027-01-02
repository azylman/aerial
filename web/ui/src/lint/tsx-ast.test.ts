// @vitest-environment node
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import {
  checkLocalSvgIcon,
  classifyDisallowedUiOverride,
  createClassicTsSession,
  createTsParserSession,
  isAllowedStyleProp,
  isArbitraryBackdrop,
  isArbitraryBorderWidth,
  isArbitraryFilter,
  isArbitraryInset,
  isArbitraryMotion,
  isArbitraryOpacity,
  isArbitraryOutline,
  isArbitraryPxTypography,
  isArbitraryShadow,
  isArbitrarySpacing,
  isArbitraryStroke,
  isArbitraryTypography,
  isArbitraryZIndex,
  isColorOpacityModifier,
  isDarkVariant,
  isDisallowedBlur,
  isDisallowedDisabledOpacity,
  isDisallowedDuration,
  isAnyDuration,
  isDisallowedZIndex,
  isDisallowedEase,
  isDisallowedRadius,
  isDisallowedRingOffset,
  isDisallowedShadow,
  isRawBwColor,
  isRawGlassUtility,
  lintTsxSource,
  matchDuplicateBuiltInIconName,
  normalizeIconName,
  type TsParserSession,
} from './tsx-ast';

let session: TsParserSession;

beforeAll(async () => {
  session = await createTsParserSession(process.cwd());
});

afterAll(() => {
  session.close();
});

describe('isAllowedStyleProp', () => {
  it('allows layout/geometry properties, padding*/margin*, and --* custom properties', () => {
    for (const prop of [
      'width',
      'maxHeight',
      'max-height',
      'top',
      'left',
      'inset',
      'transform',
      'transitionDelay',
      'animationDelay',
      'opacity',
      'display',
      'gridTemplateColumns',
      'flexBasis',
      'aspectRatio',
      'zIndex',
      'pointerEvents',
      'overflow',
      'paddingTop',
      'padding-bottom',
      'marginInlineStart',
      'gap',
      'rowGap',
      'columnGap',
      'order',
      'willChange',
      'objectPosition',
      'clipPath',
      'colorScheme',
      '--ae-mx',
      '--zone-warn-pct',
    ]) {
      expect(isAllowedStyleProp(prop), prop).toBe(true);
    }
  });

  it('rejects visual properties by default', () => {
    for (const prop of [
      'color',
      'background',
      'backgroundColor',
      'background-color',
      'borderColor',
      'boxShadow',
      'fontFamily',
      'fontSize',
      'borderRadius',
      'fill',
      'stroke',
    ]) {
      expect(isAllowedStyleProp(prop), prop).toBe(false);
    }
  });
});

describe('lintTsxSource', () => {
  it('passes valid layout styles, --* vars, comments, private fields, regexes, prose refs, and url(#id)', () => {
    const src = `
      // #ff0000 font-["X"] var(--bg-base) style={{ color: "red" }} bg-emerald-400 el.style.color = "red"
      /* oklch(0.5 0.1 120) */
      class Demo {
        #abc = 1;
        parse_rgb(a: number, b: number, c: number) { return a + b + c; }
      }
      export const Good = ({ p, el }: { p: number; el: HTMLElement }) => {
        const r = /["']/g;
        const okStyle = { width: \`\${p}%\`, '--ae-x': p } as React.CSSProperties;
        const computed = () => ({ paddingTop: 4, marginBottom: 4 });
        if (el.style.color === 'red') el.style.colorScheme = 'dark';
        el.style.setProperty('--ae-mx', '0px');
        el.style.setProperty('max-height', '100px');
        return (
          <div
            id="abc"
            data-r={r.source}
            className="font-sans bg-surface text-ink border-ok-border rounded-lg rounded-[inherit] min-h-[44px]"
            style={{ ...okStyle, ...computed(), left: 0, gridTemplateColumns: '1fr', transform: 'scale(1)' }}
          >
            <a href="#abc">PR #412 Order #4819</a>
            <svg><path fill="none" stroke="currentColor" /><rect fill="url(#abc)" className="stroke-accent" /></svg>
          </div>
        );
      };
    `;
    expect(lintTsxSource(session, 'app/src/Good.tsx', src)).toEqual([]);
  });

  it('allows canonical #181825 and #eff1f5 only inside useAerialTheme.ts', () => {
    const ok = 'export const AERIAL_THEME_COLORS = { dark: "#181825", light: "#eff1f5" } as const;\n';
    expect(lintTsxSource(session, 'web/ui/src/lib/useAerialTheme.ts', ok)).toEqual([]);

    const bad = 'export const BAD = "#211c30";\n';
    expect(lintTsxSource(session, 'web/ui/src/lib/useAerialTheme.ts', bad)).toHaveLength(1);
    expect(lintTsxSource(session, 'web/ui/src/lib/other.ts', ok)).toHaveLength(2);
  });

  it('catches inline style objects, local style bindings, helper functions, spreads, and DOM mutations', () => {
    const src = `
      const localBad = { backgroundColor: 'red', width: 10 };
      const helperArrow = () => ({ borderColor: 'blue' });
      function helperFn(flag: boolean) {
        const inner = () => 'ignored';
        void inner;
        if (flag) return { fontFamily: 'sans-serif' };
        return { boxShadow: 'none' };
      }
      export const Bad = (el: HTMLElement, cond: boolean) => {
        el.style.color = 'red';
        el.style['backgroundColor'] = 'blue';
        el.style.setProperty('border-color', 'green');
        const shorthandColor = 'x';
        const merged = cond ? localBad : helperFn(cond);
        return (
          <div>
            <div style={merged} />
            <div style={helperArrow()} />
            <div style={{ color: 'x', shorthandColor, ['fontSize']: 12, ...(cond ? { fill: 'x' } : {}) } as any} />
          </div>
        );
      };
    `;
    const hits = lintTsxSource(session, 'app/src/BadStyles.tsx', src);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"backgroundColor"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"borderColor"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"fontFamily"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"boxShadow"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"color"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"fontSize"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"fill"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-dom-style-mutation' && v.message.includes('style.color'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-dom-style-mutation' && v.message.includes("style['backgroundColor']"))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-dom-style-set-property' && v.message.includes('border-color'))).toBe(true);
  });

  it('resolves member/element style access and useMemo callbacks while allowing layout-only members', () => {
    const src = `
      const card = { color: 'red', width: 10 };
      const styles = {
        card,
        box: { backgroundColor: 'blue' },
        layout: { width: '100%', gap: 8 },
      };
      const notObj = 1;
      const dyn = 'box';
      export const Members = ({ flag, fn }: { flag: boolean; fn: () => object }) => {
        const memoBad = useMemo(() => ({ borderColor: 'green' }), []);
        const reactMemoBad = React.useMemo(() => { return { fontFamily: 'serif' }; }, [flag]);
        const memoOk = useMemo(() => ({ padding: 4 }), []);
        return (
          <div style={styles.layout}>
            <div style={styles.card} />
            <div style={styles['box']} />
            <div style={styles['missing']} />
            <div style={styles[dyn]} />
            <div style={(notObj as any).a} />
            <div style={memoBad} />
            <div style={reactMemoBad} />
            <div style={memoOk} />
            <div style={useMemo(() => ({ boxShadow: 'none' }), [])} />
            <div style={useMemo(fn, [])} />
          </div>
        );
      };
    `;
    const hits = lintTsxSource(session, 'app/src/Members.tsx', src);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"color"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"backgroundColor"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"borderColor"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"fontFamily"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"boxShadow"'))).toBe(true);
    expect(hits.some((v) => v.message.includes('"width"') || v.message.includes('"padding"'))).toBe(false);
  });

  it('catches hex, color functions, font-[...], rounded-[...], Tailwind palette classes/vars, legacy vars, and SVG named colors', () => {
    const src = `
      export const Bad = () => (
        <div className="bg-[#181825] shadow-[0_0_0_1px_#abc] text-[rgb(10_20_30)] border-[oklch(0.6_0.2_290)] font-['Inter'] rounded-[26px] rounded-t-[var(--ae-radius-xl)] bg-emerald-400 text-pink-700/80 border-[var(--color-sky-500)]">
          <span className="text-[var(--bg-card)] bg-[var(--mm-bg)] border-[var(--hud-border)] font-[\\"Geist\\"]">PR #abc color: #412</span>
          <svg>
            <path fill="red" stroke={'rebeccapurple'} />
            <stop stopColor="oklab(0.5 0.1 -0.1)" />
            <circle fill="#4285F4" stroke="rgba(255, 0, 0, 0.5)" />
          </svg>
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/BadLiterals.tsx', src);
    const rules = new Set(hits.map((v) => v.rule));
    expect(rules.has('tsx-hex-color')).toBe(true);
    expect(rules.has('tsx-color-fn')).toBe(true);
    expect(rules.has('tsx-font-arbitrary')).toBe(true);
    expect(rules.has('tsx-arbitrary-radius')).toBe(true);
    expect(rules.has('tsx-tailwind-palette')).toBe(true);
    expect(rules.has('tsx-tailwind-palette-var')).toBe(true);
    expect(rules.has('tsx-legacy-var')).toBe(true);
    expect(rules.has('tsx-svg-named-color')).toBe(true);
    expect(
      hits
        .filter((v) => v.rule === 'tsx-svg-named-color')
        .every((v) => v.message.includes('Tailwind fill-*/stroke-* classes') && !v.message.includes('var(--ae-*)')),
    ).toBe(true);
  });

  it('supports classic TypeScript createSourceFile session adapter', () => {
    const scriptKinds: Array<{ fileName: string; scriptKind: number }> = [];
    const childNode = {
      kind: session.syntaxKind.StringLiteral,
      pos: 0,
      end: 9,
      text: '#ff0000',
    };
    const classic = createClassicTsSession({
      ScriptTarget: { Latest: 99 },
      ScriptKind: { TS: 3, TSX: 4 },
      SyntaxKind: session.syntaxKind,
      createSourceFile: (
        fileName: string,
        text: string,
        _target: number,
        _setParent: boolean,
        scriptKind: number,
      ) => {
        scriptKinds.push({ fileName, scriptKind });
        return {
          kind: 0,
          pos: 0,
          end: text.length,
          fileName,
          getLineAndCharacterOfPosition: () => ({ line: 0, character: 0 }),
        };
      },
      forEachChild: (node: { kind: number }, visitor: (child: typeof childNode) => void) => {
        if (node.kind === 0) visitor(childNode);
      },
    });
    const tsHits = lintTsxSource(classic, 'file.ts', 'export const x = "#ff0000";');
    const tsxHits = lintTsxSource(classic, 'file.tsx', 'export const x = "#ff0000";');
    expect(scriptKinds).toEqual([
      { fileName: 'file.ts', scriptKind: 3 },
      { fileName: 'file.tsx', scriptKind: 4 },
    ]);
    expect(tsHits.map((v) => v.rule)).toEqual(['tsx-hex-color']);
    expect(tsxHits.map((v) => v.rule)).toEqual(['tsx-hex-color']);
    classic.close();
  });

  it('handles edge cases: empty style prop, circular refs, dynamic keys, unclosed color fn, and empty SVG attrs', () => {
    expect(isAllowedStyleProp('')).toBe(true);
    const src = `
      function noReturn() { const n = 1; void n; }
      const circA: any = { ...circB, width: 1 };
      const circB: any = { ...circA, height: 2 };
      const dynKey = 'x';
      export const Edge = (el: HTMLElement, props: { style: any }, d: string) => {
        el.style[d] = 'x';
        el.style['width'] = '10px';
        el.style.width = '10px';
        el.style.setProperty(d, 'x');
        el.style.setProperty('height', '10px');
        const badFn = 'rgb(10, 20';
        void noReturn;
        void badFn;
        return (
          <div style={{ ...circA, [dynKey]: 1, ...props.style } as any}>
            <div style={props.style} />
            <div style={circB!} />
            <div style={circA satisfies object} />
            <div style={(circA)} />
            <div style={<object>circA} />
            <div style={{ width: 1 } && undefined} />
            <div style={missingFn()} />
            <div style={missingIdent} />
            <svg><path fill="" stroke="currentColor" /><circle fill="url(#g1)" stopColor="rgb(1, 2, 3)" /></svg>
            <span className="text-ink">{''}</span>
          </div>
        );
      };
    `;
    const hits = lintTsxSource(session, 'app/src/Edge.tsx', src);
    expect(hits.some((v) => v.rule === 'tsx-color-fn')).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-dom-style-mutation')).toBe(false);
    expect(hits.some((v) => v.rule === 'tsx-dom-style-set-property')).toBe(false);
    expect(hits.some((v) => v.rule === 'tsx-svg-named-color')).toBe(false);
  });

  it('checks template spans, arrow body forms, non-string keys, and non-identifier callees', () => {
    expect(isAllowedStyleProp('padding')).toBe(true);
    expect(isAllowedStyleProp('margin')).toBe(true);
    const src = `
      const blockArrow = (flag: boolean) => { if (flag) return { color: 'red' }; return { backgroundColor: 'blue' }; };
      const nonObjArrow = () => 42;
      const nonCallStyle = () => ({ margin: 2 });
      const tpl = (a: string, b: string) => \`head #ff0000 \${a} mid #00ff00 \${b} tail #0000ff\`;
      export const Extra = (flag: boolean, a: string, b: string) => {
        void tpl(a, b);
        void nonObjArrow;
        const k = 1;
        return (
          <div style={flag ? blockArrow(flag) : nonCallStyle()}>
            <div style={(() => ({ padding: 1 }))()} />
            <div style={{ [\`color\`]: 'red', [k]: 2, border: 'none' } as any} />
            <div style={flag && { opacity: 0.5 }} />
            <svg><path fill="rgba(1, 2, 3, 0.5)" stroke={'currentColor'} /></svg>
          </div>
        );
      };
    `;
    const hits = lintTsxSource(session, 'app/src/Extra.tsx', src);
    expect(hits.filter((v) => v.rule === 'tsx-hex-color')).toHaveLength(3);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"color"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"backgroundColor"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-inline-style-prop' && v.message.includes('"border"'))).toBe(true);
    expect(hits.some((v) => v.rule === 'tsx-svg-named-color')).toBe(false);
  });

  it('falls back to CLI module resolution when root lacks package.json', async () => {
    const fallback = await createTsParserSession('/nonexistent-root-for-ts-loader');
    try {
      expect(lintTsxSource(fallback, 'x.ts', 'export const a = 1;')).toEqual([]);
    } finally {
      fallback.close();
    }
  });

  it('enforces tsx-ui-component-override across named, aliased, compound, namespace, and helper className patterns', () => {
    const src = `
      import {
        Badge,
        Card,
        Field as AerialField,
        Skeleton as Skel,
        Accordion,
        cn,
        type ButtonProps,
      } from '@aerial/ui';
      import * as UI from '@azylman/aerial-ui';
      import { Button } from '@azylman/aerial-ui/button';
      import type { DialogProps } from '@aerial/ui/dialog';
      import { LocalCard } from './LocalCard';

      const BAD_CLS = 'bg-surface border rounded-xl shadow-md';
      const OK_CLS = 'mt-2 w-full max-w-md flex flex-col gap-3';
      const LOOKUP: Record<string, string> = {
        a: 'px-2 py-1',
        b: 'text-xs font-semibold leading-tight tracking-wide',
      };
      const STATIC_LOOKUP = {
        picked: 'bg-accent',
        unpicked: 'shadow-xl',
      };
      const shortCls = 'outline-dashed';
      const SHORTHAND_LOOKUP = { shortCls };
      const clsFn = (flag: boolean) => flag ? 'opacity-50' : 'h-8';
      const conciseStr = () => 'bg-canvas';
      const conciseHelper = (x: string) => cn('p-6', x);

      export const Consumer = ({ active, keyName }: { active: boolean; keyName: string }) => {
        void (null as unknown as ButtonProps | DialogProps);
        const flag = 'rounded';
        const memoBad = useMemo(() => 'bg-danger', []);
        return (
          <div className="bg-surface p-4 rounded-xl border text-xs">
            <LocalCard className="bg-surface p-4 rounded-xl border text-xs" />
            <Card className={OK_CLS} />
            <Card className={cn(flag === 'rounded' && 'mt-2', 'w-full')} />
            <Skel className="h-4 min-h-8 size-8 w-full" />
            <UI.Skeleton className="h-10 w-24" />
            <Badge className="p-2 px-1.5 py-0.5 pt-1 pr-1 pb-1 pl-1 ps-1 pe-1" />
            <AerialField.Label className="text-xs text-ink font-semibold uppercase italic underline antialiased" />
            <Accordion.Item className="divide-y ring ring-accent inset-ring inset-ring-accent outline outline-1 backdrop-blur-sm fill-current stroke-current drop-shadow" />
            <UI.Card className="sm:bg-surface hover:!border-border focus-visible:rounded-md dark:shadow-lg" />
            <Button className="h-8 h-auto size-8 min-h-10 [&_ol]:list-decimal [&>svg]:w-4" />
            <Card className={BAD_CLS} />
            <Card className={cn('mt-2', { 'from-surface': active, 'via-surface': false, 'to-surface': active })} />
            <Card className={\`flex \${active ? 'inset-shadow' : 'normal-case'} lowercase capitalize not-italic line-through no-underline\`} />
            <Card className={LOOKUP[keyName]} />
            <Card className={STATIC_LOOKUP.picked} />
            <Card className={SHORTHAND_LOOKUP.shortCls} />
            <Card className={clsFn(active)} />
            <Card className={conciseStr()} />
            <Card className={conciseHelper('mt-2')} />
            <Card className={['bg-warn', active && 'p-5'].filter(Boolean).join(' ')} />
            <Card className={UI.cn('bg-info')} />
            <Card className={memoBad} />
          </div>
        );
      };
    `;
    const hits = lintTsxSource(session, 'services/console/ui/src/Consumer.tsx', src)
      .filter((v) => v.rule === 'tsx-ui-component-override');

    const msgs = hits.map((v) => v.message);
    for (const expectedToken of [
      '"p-2"',
      '"px-1.5"',
      '"py-0.5"',
      '"pt-1"',
      '"pr-1"',
      '"pb-1"',
      '"pl-1"',
      '"ps-1"',
      '"pe-1"',
      '"text-xs"',
      '"text-ink"',
      '"font-semibold"',
      '"uppercase"',
      '"italic"',
      '"underline"',
      '"antialiased"',
      '"divide-y"',
      '"ring"',
      '"ring-accent"',
      '"inset-ring"',
      '"inset-ring-accent"',
      '"outline"',
      '"outline-1"',
      '"outline-dashed"',
      '"backdrop-blur-sm"',
      '"fill-current"',
      '"stroke-current"',
      '"drop-shadow"',
      '"sm:bg-surface"',
      '"hover:!border-border"',
      '"focus-visible:rounded-md"',
      '"dark:shadow-lg"',
      '"h-8"',
      '"h-auto"',
      '"size-8"',
      '"min-h-10"',
      '"[&_ol]:list-decimal"',
      '"[&>svg]:w-4"',
      '"bg-surface"',
      '"bg-accent"',
      '"bg-canvas"',
      '"bg-danger"',
      '"bg-warn"',
      '"bg-info"',
      '"p-5"',
      '"p-6"',
      '"border"',
      '"rounded-xl"',
      '"shadow-md"',
      '"from-surface"',
      '"via-surface"',
      '"to-surface"',
      '"inset-shadow"',
      '"normal-case"',
      '"lowercase"',
      '"capitalize"',
      '"not-italic"',
      '"line-through"',
      '"no-underline"',
      '"px-2"',
      '"py-1"',
      '"leading-tight"',
      '"tracking-wide"',
      '"opacity-50"',
    ]) {
      expect(msgs.some((m) => m.includes(expectedToken)), `expected violation for ${expectedToken}`).toBe(true);
    }

    // Must not flag Skeleton heights/sizes, unselected static keys, plain elements, LocalCard, or comparisons
    for (const allowed of ['"h-4"', '"h-10"', '"min-h-8"', '"rounded"', '"shadow-xl"']) {
      expect(msgs.some((m) => m.includes(allowed)), `unexpected violation for ${allowed}`).toBe(false);
    }
    expect(msgs.some((m) => m.includes('<LocalCard>'))).toBe(false);
    expect(msgs.some((m) => m.includes('<div>'))).toBe(false);
    expect(msgs.some((m) => m.includes('<Skel>'))).toBe(false);
    expect(msgs.some((m) => m.includes('<UI.Skeleton>'))).toBe(false);
    expect(msgs.some((m) => m.includes('<AerialField.Label>'))).toBe(true);
    expect(msgs.some((m) => m.includes('<Accordion.Item>'))).toBe(true);
    expect(msgs.some((m) => m.includes('<UI.Card>'))).toBe(true);

    // Every allowed layout class on a @aerial/ui component must produce zero violations
    const allowedLayoutSrc = `
      import { Card } from '@aerial/ui';
      export const LayoutOnly = () => (
        <Card className="m-2 mx-auto mt-1 mb-3 w-full w-fit w-auto w-screen min-w-0 max-w-lg max-h-full max-h-screen max-h-dvh max-h-none h-full size-full min-h-0 min-h-full min-h-screen flex inline-flex flex-1 grow shrink-0 basis-0 grid grid-cols-2 col-span-2 row-span-1 gap-2 space-y-2 items-center justify-between self-start place-items-center content-start order-1 relative absolute fixed sticky inset-0 top-0 right-0 bottom-0 left-0 z-10 overflow-hidden hidden block inline-block sr-only truncate align-middle pointer-events-none select-none cursor-pointer text-left text-center text-right text-start text-end data-[state=open]:mt-2" />
      );
    `;
    expect(
      lintTsxSource(session, 'services/console/ui/src/LayoutOnly.tsx', allowedLayoutSrc).filter(
        (v) => v.rule === 'tsx-ui-component-override',
      ),
    ).toEqual([]);
  });

  it('skips tsx-ui-component-override inside web/ui/src/ and handles type-only imports, helper forms, scoping, and classifier edge cases', () => {
    expect(classifyDisallowedUiOverride('!border', false)).toBe('visual skinning override');
    expect(classifyDisallowedUiOverride('bg-surface!', false)).toBe('background override');
    expect(classifyDisallowedUiOverride('data-[state=open]:!border-border', false)).toBe('border override');
    expect(classifyDisallowedUiOverride('[&[data-open]_svg]:mt-2', false)).toBe('arbitrary child selector');
    expect(classifyDisallowedUiOverride('[padding:0]', false)).toBe('arbitrary property override');
    expect(classifyDisallowedUiOverride('[background:transparent]', false)).toBe('arbitrary property override');
    expect(classifyDisallowedUiOverride('data-[state=open]:mt-2', false)).toBe(null);

    const internalSrc = `
      import { Card } from '@aerial/ui';
      export const Internal = () => (
        <Card className="bg-surface p-4 rounded-xl border text-xs bg-(--ae-status-dot-color)">
          <svg><rect fill="var(--ae-surface)" /></svg>
        </Card>
      );
    `;
    expect(
      lintTsxSource(session, 'web/ui/src/components/Demo.tsx', internalSrc, { isUiLibraryFile: true }),
    ).toEqual([
      expect.objectContaining({ rule: 'tsx-disallowed-radius' }),
    ]);
    const nonLibraryAppHits = lintTsxSource(session, 'web/ui/src/App.tsx', internalSrc);
    expect(nonLibraryAppHits.some((v) => v.rule === 'tsx-ui-component-override')).toBe(true);
    expect(nonLibraryAppHits.some((v) => v.rule === 'tsx-css-var')).toBe(true);

    const typeOnlySrc = `
      import '@aerial/ui/styles.css';
      import { type Card } from '@aerial/ui';
      export const NonUi = (Card: any) => <Card className="bg-surface p-4" />;
    `;
    expect(
      lintTsxSource(session, 'app/src/NonUi.tsx', typeOnlySrc).filter(
        (v) => v.rule === 'tsx-ui-component-override',
      ),
    ).toEqual([]);

    const scopeSrc = `
      import { Card } from '@aerial/ui';
      import * as UI from '@aerial/ui';
      const moduleBad = 'bg-danger';
      const shadowedOuter = 'bg-warn';
      const arrCls = 'bg-shadow-arr';
      const uninitCls = 'bg-shadow-uninit';
      const err = 'bg-shadow-catch';
      const self = 'bg-shadow-self';
      const loopCls = 'bg-loop-outer';
      const shadowedFn = () => 'bg-info';
      const shadowedStyle = { color: 'red' };
      const shadowedObj = { a: 'bg-accent' };
      const otherNs = { cn: (s: string) => s };
      const fnSelf: any = () => fnSelf();
      export const Producer = () => {
        const cls = 'bg-surface';
        return <div className={cls} />;
      };
      export const ShadowedParam = (cls: string) => <Card className={cls} />;
      export const ShadowedCallAndStyle = (
        shadowedFn: () => string,
        shadowedStyle: object,
        shadowedObj: { a: string },
      ) => (
        <div style={shadowedStyle}>
          <Card className={shadowedFn()} />
          <Card className={shadowedObj.a} />
          <Card className={UI.notHelper('bg-canvas')} />
          <Card className={otherNs.cn('bg-muted')} />
          <Card className={fnSelf()} />
        </div>
      );
      export const ShadowedLocal = (props: { shadowedOuter: string }, items: string[]) => {
        const { shadowedOuter } = props;
        const [, arrCls] = items;
        let uninitCls: string | undefined;
        const selfFn = function self() {
          return <Card className={self as any} />;
        };
        void selfFn;
        try {
          for (const loopCls of items) {
            void loopCls;
          }
          for (let loopCls = 0; loopCls < 1; loopCls += 1) {
            void loopCls;
          }
          for (const loopCls in props) {
            void loopCls;
          }
          return <Card className={loopCls} />;
        } catch (err) {
          return <Card className={err as any} />;
        }
        return (
          <>
            <Card className={shadowedOuter} />
            <Card className={arrCls} />
            <Card className={uninitCls} />
          </>
        );
      };
      export const UsesModule = () => {
        const localBad = 'border';
        const blockMemo = useMemo(() => { return 'bg-surface'; }, []);
        return (
          <>
            <Card className={moduleBad} />
            <Card className={localBad} />
            <Card className={blockMemo} />
          </>
        );
      };
    `;
    const scopeHits = lintTsxSource(session, 'app/src/Scope.tsx', scopeSrc);
    expect(scopeHits.filter((v) => v.rule === 'tsx-inline-style-prop')).toEqual([]);
    const scopeTokens = scopeHits
      .filter((v) => v.rule === 'tsx-ui-component-override')
      .map((v) => v.message.match(/"([^"]+)"/)?.[1]);
    expect(scopeTokens).toEqual(['bg-loop-outer', 'bg-danger', 'border', 'bg-surface']);

    const extraForms = `
      import { Card, cn } from '@aerial/ui';
      import * as UI from '@aerial/ui';
      const arr = ['bg-elevated', 'mt-2'];
      const circA: any = circB;
      const circB: any = circA;
      const extraMap = { 'shadow-sm': true };
      const map = { a: 'rounded-lg', b: 'shadow-2xl', ...extraMap };
      const spreadBase = { inherited: 'bg-canvas', skipped: 'shadow-xl' };
      const spreadMap = { ...spreadBase };
      const innerCard = { root: 'bg-accent', other: 'drop-shadow' };
      const nestedStyles = { ...{ card: innerCard } };
      const nestedShorthand = { innerCard };
      const BAD_KEY = 'bg-surface';
      const border = 'mt-2';
      const nonObj = 42;
      const getUnknown = () => 'unknown';
      export const Forms = ({ a, b, c, flag }: { a?: string; b?: string; c?: boolean; flag?: boolean }) => (
        <>
          <Card id="no-cls" />
          <Card className />
          <Card className={arr.join(' ')} />
          <Card className={cn(['border', 'gap-2'], { ...extraMap, b, [BAD_KEY]: !!c, [border]: !!flag, get ignored() { return 1; } })} />
          <Card className={\`\${c ? 'opacity-50' : ''} \${a}\`} />
          <Card className={\`font-bold\`} />
          <Card className={a || 'p-3'} />
          <Card className={b ?? 'tracking-wide'} />
          <Card className={'mt-2 ' + 'px-3'} />
          <Card className={map['a']} />
          <Card className={map.missing} />
          <Card className={spreadMap.inherited} />
          <Card className={nestedStyles.card.root} />
          <Card className={nestedShorthand.innerCard.root} />
          <Card className="[padding:0] [background:transparent]" />
          <Card className={nonObj.x} />
          <Card className={{ 'bg-muted': true } as any} />
          <Card className={circA} />
          <Card className={getUnknown()} />
          <Card className={unknownCall()} />
          <Card className={missingIdent} />
          <Card className={flag ? 'mt-2' : 'bg-surface'} />
          <Card className={"  mt-2\\nleading-none  "} />
          <Card className={''} />
          <Card className={123 as any} />
          <Card className={(a === 'bg-muted-compare') as any} />
          <svg:rect />
          <UI />
          <UI.Field.Label className="text-sm" />
          <Card className={\`mt-2 \${a} mid \${b} end\`} />
          <div className="bg-surface" />
        </>
      );
    `;
    const tokens = lintTsxSource(session, 'app/src/Forms.tsx', extraForms)
      .filter((v) => v.rule === 'tsx-ui-component-override')
      .map((v) => v.message.match(/"([^"]+)"/)?.[1])
      .sort();
    expect(tokens).toEqual([
      '[background:transparent]',
      '[padding:0]',
      'bg-accent',
      'bg-accent',
      'bg-canvas',
      'bg-elevated',
      'bg-surface',
      'bg-surface',
      'border',
      'font-bold',
      'leading-none',
      'opacity-50',
      'p-3',
      'px-3',
      'rounded-lg',
      'shadow-sm',
      'text-sm',
      'tracking-wide',
    ]);
  });

  it('enforces tsx-css-var outside @aerial/ui including Tailwind v4 parenthesized shorthand', () => {
    const src = `
      import { cn } from '@aerial/ui';
      const LOCAL_CLASS = 'fill-[var(--ae-surface)] font-[family-name:var(--font-mono)] bg-(--ae-accent)';
      export const Vars = ({ pct }: { pct: number }) => (
        <div
          className={cn(LOCAL_CLASS, 'bg-[image:var(--ae-ambient-backdrop)] hover:border-(color:--ae-ok-border)')}
          style={{ '--progress': pct, width: 'var(--ae-panel-w)' } as React.CSSProperties}
        >
          <span className={\`border-[var( --ae-glass-hairline )]\`} />
          <svg><path stroke="var(--ae-accent)" /></svg>
        </div>
      );
    `;
    const appHits = lintTsxSource(session, 'app/src/Vars.tsx', src).filter(
      (v) => v.rule === 'tsx-css-var',
    );
    expect(appHits.map((v) => v.message.match(/var\(([^)]+)\)/)?.[1])).toEqual([
      '--ae-surface',
      '--font-mono',
      '--ae-accent',
      '--ae-ambient-backdrop',
      '--ae-ok-border',
      '--ae-panel-w',
      '--ae-glass-hairline',
      '--ae-accent',
    ]);
  });

  it('enforces tsx-color-opacity-modifier everywhere including @aerial/ui without fractional false positives', () => {
    for (const bad of [
      'bg-accent/12',
      'border-ok/45',
      'border-t-accent/30',
      'border-x-ink/10',
      'ring-accent/40',
      'bg-black/60',
      'bg-white/20',
      'bg-canvas/80',
      'text-ink-muted/60',
      'text-ink/[0.65]',
      'bg-surface/12.5',
      'bg-[var(--ae-accent)]/50',
      'bg-(--ae-accent)/50',
      'hover:bg-(color:--ae-ok)/45',
      'hover:bg-accent/12',
      'dark:border-ok/45',
      'sm:ring-accent/40',
      'data-[state=open]:bg-surface/60',
      '!bg-black/60',
      'bg-white/20!',
      'outline-accent/50',
      'divide-border/50',
      'fill-ok/30',
      'stroke-accent/50',
      'from-accent/20',
      'via-info/10',
      'to-transparent/0',
      'decoration-ink/40',
      'accent-accent/70',
      'caret-accent/70',
      'shadow-accent/25',
      'placeholder-ink-muted/50',
    ]) {
      expect(isColorOpacityModifier(bad), bad).toBe(true);
    }

    for (const ok of [
      'w-1/2',
      'top-1/2',
      'translate-x-1/2',
      'aspect-16/9',
      'leading-6',
      'text-sm/6',
      'text-xs/relaxed',
      'text-base/7',
      'text-2xl/tight',
      'text-[13px]/5',
      'text-[length:var(--ae-text)]/5',
      'text-(length:--ae-size)/5',
      'bg-(--ae-status-dot-color)',
      'bg-linear-to-r',
      'bg-size-[20px_20px]',
      'bg-[url(/images/foo.png)]',
      'bg-linear-45/oklch',
      'border-spacing-1/2',
      'border-spacing-x-1/2',
      'bg-scrim',
      'bg-surface-muted',
      'border-ok-border',
      'ring-accent-ring',
      'text-ink-subtle',
    ]) {
      expect(isColorOpacityModifier(ok), ok).toBe(false);
    }

    const src = `
      export const Opacity = () => (
        <div className="w-1/2 top-1/2 translate-x-1/2 aspect-16/9 leading-6 text-sm/6 text-xs/relaxed bg-linear-to-r bg-size-[20px_20px] bg-(--ae-status-dot-color) bg-accent/12 bg-(--ae-accent)/50 dark:hover:border-ok/45 text-ink-muted/60" />
      );
    `;
    const libHits = lintTsxSource(session, 'web/ui/src/components/Demo.tsx', src, {
      isUiLibraryFile: true,
    }).filter((v) => v.rule === 'tsx-color-opacity-modifier');
    expect(libHits.map((v) => v.message.match(/"([^"]+)"/)?.[1])).toEqual([
      'bg-accent/12',
      'bg-(--ae-accent)/50',
      'dark:hover:border-ok/45',
      'text-ink-muted/60',
    ]);
  });

  it('enforces arbitrary typography, border width, shadow, backdrop, and raw glass rules outside @aerial/ui', () => {
    for (const bad of [
      'text-[13px]',
      'text-[13px]/5',
      'md:text-[13px]/[18px]',
      'text-[length:var(--ae-text)]/5',
      'text-[13px]/relaxed',
      'text-[13px]/(--ae-leading)',
      'md:text-[0.85rem]',
      '!text-[11px]',
      'leading-[1.35]',
      'hover:leading-[1.2]!',
      'tracking-[0.04em]',
      'dark:tracking-[-0.02em]',
    ]) {
      expect(isArbitraryTypography(bad), bad).toBe(true);
    }
    for (const ok of ['text-sm', 'text-xs/5', 'text-ink', 'leading-snug', 'tracking-wide', 'text-[13px]/']) {
      expect(isArbitraryTypography(ok), ok).toBe(false);
    }

    for (const bad of [
      'border-[1.5px]',
      'border-t-[2px]',
      'border-r-[1px]',
      'border-b-[3px]',
      'border-l-[4px]',
      'border-x-[2px]',
      'border-y-[1px]',
      'border-s-[2px]',
      'border-e-[2px]',
      'border-bs-[2px]',
      'border-be-[2px]',
      'hover:!border-b-[2px]',
      'md:border-[0.5px]!',
    ]) {
      expect(isArbitraryBorderWidth(bad), bad).toBe(true);
    }
    for (const ok of ['border', 'border-2', 'border-l-4', 'border-spacing-[4px]', 'border-border']) {
      expect(isArbitraryBorderWidth(ok), ok).toBe(false);
    }

    for (const bad of [
      'shadow-[inset_0_-2px_0_currentColor]',
      'shadow-[0_1px_2px_black]/50',
      'shadow-[0_1px_2px_black]/[0.4]',
      'inset-shadow-[0_1px_2px_black]',
      'inset-shadow-[0_1px_2px_black]/25',
      'drop-shadow-[0_4px_8px_black]',
      'drop-shadow-[0_4px_8px_black]/60',
      'dark:shadow-[0_2px_6px_black]',
      '!shadow-[none]',
    ]) {
      expect(isArbitraryShadow(bad), bad).toBe(true);
    }
    for (const ok of ['shadow-sm', 'shadow-md', 'shadow-none', 'drop-shadow-sm', 'shadow-[0_1px_2px_black]/']) {
      expect(isArbitraryShadow(ok), ok).toBe(false);
    }

    for (const bad of [
      'backdrop-blur-[12px]',
      'backdrop-brightness-[110%]',
      'backdrop-contrast-[125%]',
      'backdrop-grayscale-[50%]',
      'backdrop-hue-rotate-[90deg]',
      'backdrop-invert-[20%]',
      'backdrop-opacity-[80%]',
      'backdrop-saturate-[180%]',
      'backdrop-sepia-[30%]',
      'md:!backdrop-blur-[16px]',
      'data-[state=open]:backdrop-saturate-[150%]',
    ]) {
      expect(isArbitraryBackdrop(bad), bad).toBe(true);
    }
    for (const ok of ['backdrop-blur-md', 'backdrop-blur-sm', 'backdrop-saturate-150']) {
      expect(isArbitraryBackdrop(ok), ok).toBe(false);
    }

    for (const bad of [
      'bg-glass-card',
      'bg-glass-inset',
      'bg-glass-hairline',
      'border-glass-hairline',
      'border-t-glass-hairline',
      'border-b-glass-card',
      'ring-glass-hairline',
      'outline-glass-inset',
      'divide-glass-hairline',
      'shadow-glass',
      'shadow-glass-sm',
      'ae-glass-specular',
      'hover:bg-glass-card',
      '!border-glass-hairline',
      'dark:shadow-glass-sm!',
    ]) {
      expect(isRawGlassUtility(bad), bad).toBe(true);
    }
    for (const ok of ['bg-surface', 'border-border', 'shadow-sm', 'rounded-xl', 'bg-glass-other']) {
      expect(isRawGlassUtility(ok), ok).toBe(false);
    }

    const src = `
      export const Visuals = () => (
        <div className="text-sm text-xs/5 leading-snug tracking-wide border-l-4 border-spacing-[4px] shadow-sm backdrop-blur-md md:text-[13px] leading-[1.3] !tracking-[0.05em] hover:border-b-[2px] shadow-[inset_0_-2px_0_currentColor] dark:backdrop-blur-[12px] bg-glass-card border-glass-hairline shadow-glass shadow-glass-sm ae-glass-specular" />
      );
    `;
    const appHits = lintTsxSource(session, 'services/console/ui/src/Visuals.tsx', src);
    const byRule = (rule: string) =>
      appHits.filter((v) => v.rule === rule).map((v) => v.message.match(/"([^"]+)"/)?.[1]);
    expect(byRule('tsx-arbitrary-typography')).toEqual([
      'md:text-[13px]',
      'leading-[1.3]',
      '!tracking-[0.05em]',
    ]);
    expect(byRule('tsx-arbitrary-border-width')).toEqual(['hover:border-b-[2px]']);
    expect(byRule('tsx-arbitrary-shadow')).toEqual(['shadow-[inset_0_-2px_0_currentColor]']);
    expect(byRule('tsx-arbitrary-backdrop')).toEqual(['dark:backdrop-blur-[12px]']);
    expect(byRule('tsx-raw-glass-surface')).toEqual([
      'bg-glass-card',
      'border-glass-hairline',
      'shadow-glass',
      'shadow-glass-sm',
      'ae-glass-specular',
    ]);

    const libHits = lintTsxSource(session, 'web/ui/src/components/Demo.tsx', src, {
      isUiLibraryFile: true,
    });
    expect(libHits.map((v) => v.rule)).toEqual([
      'tsx-arbitrary-px-typography',
      'tsx-arbitrary-backdrop',
    ]);
  });

  it('enforces dark variant, raw black/white color, and arbitrary opacity/stroke/outline/filter rules outside @aerial/ui', () => {
    for (const bad of [
      'dark:bg-surface',
      'dark:text-canvas',
      'hover:dark:border-border',
      'dark:hover:text-accent',
      '!dark:bg-surface-elevated',
      'dark:text-ink!',
    ]) {
      expect(isDarkVariant(bad), bad).toBe(true);
    }
    for (const ok of ['hover:bg-surface', 'data-[theme=dark]:bg-surface', 'dark-mode:flex', 'bg-surface']) {
      expect(isDarkVariant(ok), ok).toBe(false);
    }

    for (const bad of [
      'bg-white',
      'bg-black',
      'text-white',
      'text-black',
      'border-white',
      'border-black',
      'border-t-white',
      'border-r-black',
      'border-b-white',
      'border-l-black',
      'border-x-white',
      'border-y-black',
      'border-s-white',
      'border-e-black',
      'border-bs-white',
      'border-be-black',
      'ring-white',
      'ring-offset-black',
      'inset-ring-white',
      'outline-white',
      'outline-black',
      'divide-white',
      'fill-white',
      'stroke-black',
      'from-black',
      'via-white',
      'to-black',
      'decoration-white',
      'accent-black',
      'caret-white',
      'shadow-black',
      'drop-shadow-black',
      'inset-shadow-white',
      'placeholder-white',
      'focus-visible:outline-white',
      '!bg-black',
      'text-white!',
    ]) {
      expect(isRawBwColor(bad), bad).toBe(true);
    }
    for (const ok of [
      'bg-media-stage',
      'text-media-ink',
      'bg-accent-fg',
      'border-border',
      'bg-surface',
      'text-ink',
      'focus-visible:outline-accent',
      'bg-white-custom',
      'text-blackish',
    ]) {
      expect(isRawBwColor(ok), ok).toBe(false);
    }

    for (const bad of ['opacity-[0.92]', 'hover:opacity-[0.78]', '!opacity-[0.5]', 'opacity-[0.999]!']) {
      expect(isArbitraryOpacity(bad), bad).toBe(true);
    }
    for (const ok of ['opacity-0', 'opacity-80', 'opacity-90', 'opacity-100', 'backdrop-opacity-80']) {
      expect(isArbitraryOpacity(ok), ok).toBe(false);
    }

    for (const bad of ['stroke-[1.85px]', 'md:stroke-[2]', '!stroke-[1.5px]', 'hover:stroke-[2.5px]!']) {
      expect(isArbitraryStroke(bad), bad).toBe(true);
    }
    for (const ok of ['stroke-1', 'stroke-2', 'stroke-accent', 'stroke-current']) {
      expect(isArbitraryStroke(ok), ok).toBe(false);
    }

    for (const bad of [
      'outline-[2px]',
      'outline-offset-[3px]',
      '-outline-offset-[3px]',
      'focus-visible:!outline-[1.5px]',
      'hover:outline-offset-[4px]!',
    ]) {
      expect(isArbitraryOutline(bad), bad).toBe(true);
    }
    for (const ok of ['outline', 'outline-2', 'outline-offset-2', '-outline-offset-2', 'outline-accent', 'outline-none']) {
      expect(isArbitraryOutline(ok), ok).toBe(false);
    }

    for (const bad of [
      'blur-[32px]',
      'brightness-[0.82]',
      'contrast-[1.15]',
      'grayscale-[50%]',
      'hue-rotate-[90deg]',
      '-hue-rotate-[90deg]',
      'invert-[20%]',
      'saturate-[1.2]',
      'sepia-[30%]',
      'hover:!blur-[8px]',
      'md:saturate-[150%]!',
    ]) {
      expect(isArbitraryFilter(bad), bad).toBe(true);
    }
    for (const ok of [
      'blur-2xl',
      'brightness-75',
      'contrast-100',
      'grayscale',
      'saturate-125',
      '-hue-rotate-90',
      'backdrop-blur-md',
      'drop-shadow-[0_2px_4px_black]',
    ]) {
      expect(isArbitraryFilter(ok), ok).toBe(false);
    }

    const src = `
      export const Locked = () => (
        <div className="bg-media-stage text-media-ink bg-warn text-accent-fg focus-visible:outline-accent hover:opacity-90 opacity-80 stroke-2 outline-2 outline-offset-2 -outline-offset-2 blur-2xl saturate-125 brightness-75 -hue-rotate-90 dark:border-border dark:text-canvas bg-black text-white focus-visible:outline-white hover:opacity-[0.92] stroke-[1.85px] outline-[2px] outline-offset-[3px] -outline-offset-[3px] blur-[32px] saturate-[1.2] brightness-[0.82] -hue-rotate-[90deg] drop-shadow-[0_2px_4px_currentColor]" />
      );
    `;
    const appHits = lintTsxSource(session, 'services/console/ui/src/Locked.tsx', src);
    const byRule = (rule: string) =>
      appHits.filter((v) => v.rule === rule).map((v) => v.message.match(/"([^"]+)"/)?.[1]);
    expect(byRule('tsx-dark-variant')).toEqual(['dark:border-border', 'dark:text-canvas']);
    expect(byRule('tsx-raw-bw-color')).toEqual(['bg-black', 'text-white', 'focus-visible:outline-white']);
    expect(
      appHits
        .filter((v) => v.rule === 'tsx-raw-bw-color')
        .every((v) => v.message.includes('bg-media-stage') && v.message.includes('text-media-ink')),
    ).toBe(true);
    expect(byRule('tsx-arbitrary-opacity')).toEqual(['hover:opacity-[0.92]']);
    expect(byRule('tsx-arbitrary-stroke')).toEqual(['stroke-[1.85px]']);
    expect(byRule('tsx-arbitrary-outline')).toEqual([
      'outline-[2px]',
      'outline-offset-[3px]',
      '-outline-offset-[3px]',
    ]);
    expect(byRule('tsx-arbitrary-filter')).toEqual([
      'blur-[32px]',
      'saturate-[1.2]',
      'brightness-[0.82]',
      '-hue-rotate-[90deg]',
    ]);
    expect(byRule('tsx-arbitrary-shadow')).toEqual(['drop-shadow-[0_2px_4px_currentColor]']);

    const libHits = lintTsxSource(session, 'web/ui/src/components/Demo.tsx', src, {
      isUiLibraryFile: true,
    });
    expect(libHits).toEqual([]);
  });

  it('catches tsx-ui-component-override on relative component and barrel imports when isAerialUiPackageRepo is true', () => {
    const src = `
      import { IconBadge } from '../../src/components/IconBadge/IconBadge';
      import { Badge } from '../../src';
      import { Card } from '../../src/index';
      import { Banner } from '../../src/index.ts';
      import { LocalCard } from './LocalCard';
      export const OAuth = () => (
        <div>
          <IconBadge className="mb-1 size-14 rounded-2xl" />
          <Badge className="p-2" />
          <Card className="bg-canvas" />
          <Banner className="rounded-lg" />
          <LocalCard className="bg-surface p-4 rounded-xl" />
        </div>
      );
    `;
    const repoHits = lintTsxSource(session, 'web/ui/oauth/src/OAuthApp.tsx', src, {
      isAerialUiPackageRepo: true,
    });
    expect(
      repoHits.filter((v) => v.rule === 'tsx-ui-component-override').map((v) => v.message.match(/"([^"]+)"/)?.[1]),
    ).toEqual(['size-14', 'rounded-2xl', 'p-2', 'bg-canvas', 'rounded-lg']);

    // Ignored when not an @aerial/ui package repo or when inside web/ui/src/
    expect(
      lintTsxSource(session, 'web/ui/oauth/src/OAuthApp.tsx', src).filter(
        (v) => v.rule === 'tsx-ui-component-override',
      ),
    ).toEqual([]);
    expect(
      lintTsxSource(session, 'web/ui/src/components/Demo.tsx', src, {
        isAerialUiPackageRepo: true,
        isUiLibraryFile: true,
      }).map((v) => v.rule),
    ).toEqual(['tsx-disallowed-radius', 'tsx-disallowed-radius']);
  });

  it('enforces strictPrimitives rules with zero inline ignore comments or unapproved exemptions', () => {
    const allowed = `
      import { Banner, Card } from '@aerial/ui';
      const SPLIT_VARIANTS = { a: 'bg-surface p-3', b: 'border rounded-lg' };
      export const Clean = ({ onClick, tone }: { onClick: () => void; tone: string }) => (
        <div className="flex flex-col gap-2">
          <input type="hidden" name="csrf" value="abc" />
          <input type={'HIDDEN'} name="mode" value="x" />
          <Card interactive padding="sm" render={<button type="button" onClick={onClick} />}>
            <span>Row</span>
          </Card>
          <Card interactive render={<button type="button"><span>Open</span></button>} />
          <Banner tone="danger" role="alert">Oops</Banner>
          <svg onClick={onClick}><g onClick={onClick} /></svg>
          <canvas onClick={onClick} />
          <video onClick={onClick} />
          <div className="border-t border-border bg-surface p-3 hover:bg-surface-elevated" />
          <div className="flex items-center gap-2 rounded-lg p-3" />
          <span className="rounded-full w-10 h-10 bg-surface" />
          <span className="rounded-full size-2" />
          <span className="px-2 py-0.5 bg-surface-muted" />
          <span className="break-words [&_mark]:rounded-md [&_mark]:bg-accent-soft [&_mark]:px-1">Prose</span>
          <div className="rounded-lg border border-dashed border-border px-6 py-10" />
          <div className={onClick ? 'bg-surface p-3' : 'border rounded-lg'} />
          <div className={SPLIT_VARIANTS[tone]} />
          <div role="region" />
        </div>
      );
    `;
    expect(
      lintTsxSource(session, 'app/src/Clean.tsx', allowed, { strictPrimitives: true }),
    ).toEqual([]);

    const branchSrc = `
      import * as UI from '@aerial/ui';
      import { cn } from '@aerial/ui';
      const cardCls = 'rounded-lg border bg-surface p-3';
      const sharedBg = 'bg-surface p-3';
      const dynCardKey = 'rounded-lg border p-3';
      const styles = { card: 'rounded-lg border bg-surface p-3', plain: 'text-sm' };
      const VARIANTS: Record<string, string> = {
        plain: 'text-sm',
        card: 'rounded-lg border bg-surface p-3',
      };
      const cardHelper = () => 'rounded-lg border bg-surface p-3';
      const selfLoop: string = selfLoop ? selfLoop : 'p-1';
      export const Branches = ({ a, b, c, d, e, f, g, tone }: Record<string, any>) => {
        const memoCls = useMemo(() => (a ? 'bg-surface p-3' : 'bg-transparent'), [a]);
        return (
          <div>
            <div className={cn('rounded-lg border', a && 'bg-surface p-3')} />
            <div className={cn('bg-surface', { 'rounded-lg border p-3': a })} />
            <div className={\`rounded-lg border \${a ? 'bg-surface p-3' : 'bg-transparent'}\`} />
            <div className={[cardCls, a ? 'gap-2' : 'gap-1']} />
            <div className={a || 'rounded-lg border bg-surface p-3'} />
            <div className={\`rounded-lg border \${memoCls}\`} />
            <div className={cn(a && 'x1', b && 'x2', c && 'x3', d && 'x4', e && 'x5', f && 'x6', g && 'rounded-lg border bg-surface p-3')} />
            <div className={a ? 'rounded-lg border' + ' bg-surface p-3' : 'p-1'} />
            <div className={styles.card} />
            <div className={VARIANTS[tone]} />
            <div className={cardHelper()} />
            <div className={['rounded-lg border', 'bg-surface p-3'].filter(Boolean).join(' ')} />
            <div className={UI.cn('rounded-lg border', a && 'bg-surface p-3')} />
            <div className={cn('bg-surface', { [dynCardKey]: a })} />
            <div className={a ? cn(sharedBg, 'x') : cn(sharedBg, 'rounded-lg border')} />
            <div className={selfLoop} />
          </div>
        );
      };
    `;
    expect(
      lintTsxSource(session, 'app/src/Branches.tsx', branchSrc, { strictPrimitives: true }).filter(
        (v) => v.rule === 'tsx-raw-surface-primitive',
      ),
    ).toHaveLength(15);

    const bad = `
      import { Card } from '@aerial/ui';
      // aerial-ui-lint-ignore
      export const Bad = ({ onClick, kind }: { onClick: () => void; kind: string }) => (
        <div>
          <button type="button">Raw</button>
          <div render={<button type="button" />} />
          <Card render={<button type="button"><button type="button" /></button>} />
          <Card render={<a href="/ok"><a href="/nested">Nested</a></a>} />
          <a href="/standalone">Standalone</a>
          <input type="text" />
          <input type="file" />
          <input />
          <input type={kind} />
          <select><option>a</option></select>
          <textarea />
          <label>Name</label>
          <details><summary>More</summary></details>
          <table><thead><tr><th>H</th></tr></thead><tbody><tr><td>D</td></tr></tbody></table>
          <pre><code>x</code></pre>
          <figure><figcaption>C</figcaption></figure>
          <header>Top</header>
          <aside>Side</aside>
          <progress value={1} max={2} />
          <meter value={1} />
          <fieldset />
          <dialog open />
          <hr />
          <div onClick={onClick} aria-hidden="true" />
          <div onClick={(e) => e.stopPropagation()} role="presentation" />
          <span onClick={onClick}>Click</span>
          <div role="button" tabIndex={0} />
          <span role="button" onClick={onClick} />
          <div role="tablist" />
          <div role="dialog" />
          <div role="alert" className="sr-only" />
          <div role="progressbar" />
          <div role="switch" />
          <div role="checkbox" />
          <div className="rounded-lg border border-border bg-surface p-3" />
          <nav className="rounded-lg border border-border bg-surface p-3" />
          <ul><li className="rounded-lg border border-border bg-surface-elevated p-2" /></ul>
          <p className="rounded border border-border bg-canvas p-2" />
          <footer className="rounded-lg border border-border bg-surface shadow-sm" />
          <section className="rounded-lg border border-border bg-surface-elevated shadow-sm"><svg /></section>
          <article className="rounded border border-border bg-canvas sm:p-4" />
          <div className="rounded-lg border border-danger-border bg-danger-soft p-3" />
          <p className="rounded-lg border border-info-border bg-info-soft p-3" />
          <span className="inline-flex rounded-full bg-surface-muted px-2 py-0.5 text-xs">Tag</span>
          <span className="inline-flex rounded-full border border-border px-2 py-0.5 text-xs">Outline</span>
          <span className="rounded-md border border-dashed border-border px-2 py-0.5 text-xs">Dashed span</span>
          <div className="rounded-lg border border-dashed border-border bg-accent-soft px-2 py-1">Dashed bg</div>
          <div className="rounded-full border border-dashed border-border px-2 py-1">Dashed pill</div>
          <span className="inline-block size-2 rounded-full bg-ok" />
          <span className="inline-block w-2 h-2 rounded-full bg-danger" />
          <span className="inline-block w-[6px] h-[6px] rounded-full bg-warn" />
        </div>
      );
    `;

    // strictPrimitives rules remain inactive when strictPrimitives is false (always-on a11y rules still fire)
    const nonStrictHits = lintTsxSource(session, 'app/src/Bad.tsx', bad);
    expect(nonStrictHits.filter((v) => v.rule !== 'tsx-a11y-clickable-non-interactive')).toEqual([]);

    const hits = lintTsxSource(session, 'app/src/Bad.tsx', bad, { strictPrimitives: true });
    const count = (rule: string) => hits.filter((v) => v.rule === rule).length;
    expect(count('tsx-raw-html-control')).toBe(33);
    expect(count('tsx-interactive-non-button')).toBe(5);
    expect(count('tsx-raw-aria-primitive')).toBe(6);
    expect(count('tsx-raw-surface-primitive')).toBe(17);
    const messages = hits.map((v) => v.message);
    expect(messages.some((m) => m.includes('<Button iconOnly>'))).toBe(true);
    expect(messages.some((m) => m.includes('<Field.Control render={<textarea />} />'))).toBe(true);
    expect(messages.some((m) => m.includes('<Accordion.Root>'))).toBe(true);
    expect(messages.some((m) => m.includes('<Accordion.Trigger>'))).toBe(true);
    expect(messages.some((m) => /IconButton|Textarea|Collapsible/.test(m))).toBe(false);

    // Library internals remain exempt
    expect(
      lintTsxSource(session, 'web/ui/src/components/Demo.tsx', bad, {
        strictPrimitives: true,
        isUiLibraryFile: true,
      }),
    ).toEqual([]);
  });

  it('enforces tsx-raw-icon-svg, tsx-raw-spinner, tsx-raw-modal-overlay, and tsx-disallowed-radius with zero escape hatches', () => {
    for (const bad of [
      'rounded-xs',
      'rounded-sm',
      'rounded-xl',
      'rounded-2xl',
      'rounded-3xl',
      'rounded-4xl',
      'rounded-t-sm',
      'rounded-t-2xl',
      'sm:rounded-3xl',
      '!rounded-2xl',
      'rounded-tl-2xl!',
    ]) {
      expect(isDisallowedRadius(bad), bad).toBe(true);
    }
    for (const ok of ['rounded-md', 'rounded-lg', 'rounded-t-md', 'rounded-full', 'rounded-none', 'rounded-2xl-custom']) {
      expect(isDisallowedRadius(ok), ok).toBe(false);
    }

    const clean = `
      import { Card } from '@aerial/ui';
      export const CleanNew = () => (
        <div className="rounded-lg">
          <Card render={<a href="/docs">Docs</a>} />
          <video><track kind="captions" src="/captions.vtt" /></video>
          <svg viewBox="0 0 800 600" className="h-full w-full">
            <desc>Graph</desc>
            <filter id="glow"><feGaussianBlur stdDeviation="2" /></filter>
            <symbol id="node"><circle cx="10" cy="10" r="5" /></symbol>
            <foreignObject x="0" y="0" width="100" height="40"><div /></foreignObject>
            <path d="M0 0L100 100" />
          </svg>
          <svg viewBox="0 0 900 44" preserveAspectRatio="none"><path d="M0 0L900 44" /></svg>
          <svg data-icon="test" />
          <svg width={64} height={64} />
          <div className="animate-spin motion-reduce:animate-none" />
          <div className="rounded-full border-2 border-border" />
          <div className="pointer-events-none fixed inset-0" />
          <div className="pointer-events-none absolute inset-0" />
          <div className="relative after:absolute after:inset-0" />
          <span className="inline-flex rounded-md border border-info-border bg-info-soft px-2 py-0.5">Chip</span>
          <span className="rounded-md border border-border bg-surface-elevated px-2 py-0.5">ID</span>
        </div>
      );
    `;
    const cleanExpected = lintTsxSource(session, 'app/src/CleanNew.tsx', clean, { strictPrimitives: true });
    expect(cleanExpected.filter((v) => v.rule !== 'tsx-raw-surface-primitive')).toEqual([]);
    expect(cleanExpected.filter((v) => v.rule === 'tsx-raw-surface-primitive')).toHaveLength(2);

    const badNew = `
      export const BadNew = () => (
        <div className="rounded-sm rounded-xl rounded-2xl sm:rounded-3xl">
          <svg data-slot="icon" viewBox="0 0 24 24"><path d="M0 0" /></svg>
          <svg viewBox="0, 0, 32, 32"><circle cx="16" cy="16" r="10" /></svg>
          <svg width={24} height={24}><circle cx="12" cy="12" r="8" /></svg>
          <svg width="20px" height="20px"><rect width="20" height="20" /></svg>
          <svg width={100} height={24}><rect width="100" height="24" /></svg>
          <div className="size-5 animate-spin rounded-full border-2 border-accent" />
          <span className="inline-block size-4 animate-spin rounded-full border-t border-accent" />
          <div className="fixed inset-0 bg-scrim" />
          <div className="fixed inset-0 z-50" />
          <div className="absolute inset-0 bg-scrim backdrop-blur-sm" />
          <div className="absolute inset-0" role="alertdialog" aria-modal="true" />
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/BadNew.tsx', badNew, { strictPrimitives: true });
    const count = (rule: string) => hits.filter((v) => v.rule === rule).length;
    expect(count('tsx-disallowed-radius')).toBe(4);
    expect(count('tsx-raw-icon-svg')).toBe(5);
    expect(count('tsx-raw-spinner')).toBe(2);
    expect(count('tsx-raw-modal-overlay')).toBe(4);

    // Library internals remain exempt from most strictPrimitives rules, while locked radius scale and tsx-raw-icon-svg still apply inside web/ui/src/components/
    expect(
      lintTsxSource(session, 'web/ui/src/components/Demo.tsx', badNew, {
        strictPrimitives: true,
        isUiLibraryFile: true,
      }).map((v) => v.rule),
    ).toEqual([
      'tsx-disallowed-radius',
      'tsx-disallowed-radius',
      'tsx-disallowed-radius',
      'tsx-disallowed-radius',
      'tsx-raw-icon-svg',
      'tsx-raw-icon-svg',
      'tsx-raw-icon-svg',
      'tsx-raw-icon-svg',
      'tsx-raw-icon-svg',
      'tsx-missing-motion-reduce',
      'tsx-missing-motion-reduce',
    ]);
  });

  it('enforces second-pass override, spread, surface, icon, style, spacing, z-index, motion, and Unicode glyph rules', () => {
    expect(isArbitrarySpacing('gap-[0.4rem]')).toBe(true);
    expect(isArbitrarySpacing('gap-y-[6px]')).toBe(true);
    expect(isArbitrarySpacing('px-[10px]')).toBe(true);
    expect(isArbitrarySpacing('-mt-[3px]')).toBe(true);
    expect(isArbitrarySpacing('mb-[0.65rem]')).toBe(true);
    expect(isArbitrarySpacing('gap-2')).toBe(false);
    expect(isArbitrarySpacing('px-4')).toBe(false);
    for (const bad of [
      'top-[12px]',
      '-top-[12px]',
      'bottom-[0.5rem]',
      'left-[1.25em]',
      'right-[-4px]',
      'inset-[8px]',
      'inset-[8px_12px]',
      'inset-x-[10px]',
      '-inset-y-[10px]',
      'start-[6px]',
      'end-[1rem]',
      'after:-inset-y-[10px]',
      'sm:top-[4px]',
      '!left-[.5rem]',
      'right-[2px]!',
    ]) {
      expect(isArbitraryInset(bad), bad).toBe(true);
    }
    for (const ok of [
      'top-0',
      'top-2',
      '-inset-y-2.5',
      'inset-0',
      'inset-x-3',
      'start-0',
      'end-1/2',
      'top-[calc(100%+8px)]',
      'bottom-[env(safe-area-inset-bottom)]',
      'top-[max(1rem,env(safe-area-inset-top))]',
      'top-[50%]',
      'left-[33.3%]',
      'top-[0]',
      'top-auto',
    ]) {
      expect(isArbitraryInset(ok), ok).toBe(false);
    }
    expect(isArbitraryZIndex('z-[1]')).toBe(true);
    expect(isArbitraryZIndex('-z-[5]')).toBe(true);
    expect(isArbitraryZIndex('z-10')).toBe(false);
    expect(isArbitraryZIndex('z-[var(--ae-z-header)]')).toBe(false);
    expect(isArbitraryZIndex('z-[var(--ae-z-tooltip)]')).toBe(false);
    expect(isArbitraryZIndex('focus-within:z-[var(--ae-z-tooltip)]')).toBe(false);
    expect(isDisallowedZIndex('z-2')).toBe(true);
    expect(isDisallowedZIndex('z-10')).toBe(true);
    expect(isDisallowedZIndex('z-20')).toBe(true);
    expect(isDisallowedZIndex('z-30')).toBe(true);
    expect(isDisallowedZIndex('z-40')).toBe(true);
    expect(isDisallowedZIndex('z-50')).toBe(true);
    expect(isDisallowedZIndex('focus-within:z-50')).toBe(true);
    expect(isDisallowedZIndex('-z-40')).toBe(true);
    expect(isDisallowedZIndex('-z-5')).toBe(true);
    expect(isDisallowedZIndex('z-0')).toBe(false);
    expect(isDisallowedZIndex('z-1')).toBe(false);
    expect(isDisallowedZIndex('z-auto')).toBe(false);
    expect(isDisallowedZIndex('z-[var(--ae-z-header)]')).toBe(false);
    expect(isArbitraryMotion('duration-[160ms]')).toBe(true);
    expect(isArbitraryMotion('animate-[step-enter_200ms_both]')).toBe(true);
    expect(isArbitraryMotion('ease-[cubic-bezier(0.22,1,0.36,1)]')).toBe(true);
    expect(isArbitraryMotion('duration-150')).toBe(false);

    for (const tok of [
      'hover:-translate-y-0.5',
      'translate-x-0',
      '-translate-x-1/2',
      'scale-95',
      'rotate-180',
      'animate-pulse',
      'transition',
      'transition-colors',
      'blur',
      'blur-sm',
      'brightness-110',
      'contrast-125',
      'grayscale',
      'grayscale-0',
      'mix-blend-multiply',
      'w-10',
      'w-[200px]',
      'max-h-96',
      'max-h-[65vh]',
      '*:mt-2',
      '**:gap-2',
      'has-[svg]:mt-2',
      'in-[.card]:mt-2',
      'not-[.active]:mt-2',
      'group-has-[svg]:mt-2',
    ]) {
      expect(classifyDisallowedUiOverride(tok, false), tok).not.toBeNull();
    }

    const src = `
      import { Banner, Button, Card, Link, cn } from '@aerial/ui';
      import * as UI from '@aerial/ui';
      const spreadCls = { className: 'rounded-xl' };
      const sharedSpacing = { padding: 8, marginTop: 4 };
      export const SecondPass = ({ open, flag }: { open: boolean; flag: boolean }) => (
        <div style={sharedSpacing}>
          <div style={{ display: open ? '' : 'none' }} />
          <div style={{ display: open ? 'none' : 'flex' }} />
          <div style={{ display: open ? undefined : 'none' }} />
          <Card style={sharedSpacing} />
          <Card {...{ className: 'bg-surface' }} />
          <Card {...spreadCls} />
          <Card {...(flag ? { className: 'p-4' } : {})} />
          <Card {...(flag && { className: 'border' })} />
          <Card role="alert">Fake banner</Card>
          <UI.Card role="status">Fake status</UI.Card>
          <span className="rounded-md border border-border bg-surface-elevated px-2 py-0.5">Tag</span>
          <div className="rounded-lg bg-accent-soft px-2 py-1">Chip</div>
          <span className="before:rounded-full before:bg-ok before:size-2" />
          <span className="after:rounded-full after:bg-danger after:size-2" />
          <svg viewBox="0 0 48 48" className="size-4"><path d="M0 0" /></svg>
          <svg viewBox="0 0 48 48" className="w-5 h-5"><path d="M0 0" /></svg>
          <svg viewBox="0 0 48 48" className="size-12"><path d="M0 0" /></svg>
          <div className="gap-[0.4rem] px-[10px] -mt-[3px] z-[200] duration-[160ms] animate-[foo_1s] ease-[linear]" />
          <div className="top-[12px] -inset-y-[10px] after:left-[0.5rem] top-[calc(100%+8px)] bottom-[env(safe-area-inset-bottom)] left-[50%] top-0" />
          <div className="transition-colors" />
          <div className="animate-pulse" />
          <div className="transition-colors motion-reduce:transition-none" />
          <div className="motion-ready:transition-colors" />
          <div className={cn('transition-opacity', 'motion-reduce:transition-none')} />
          <Button>Next →</Button>
          <Link href="/a"><span>Docs ↗</span></Link>
          <Banner>{\`⚠ Warn\`}</Banner>
          <UI.Button>{'✓'}</UI.Button>
          <Button>Mute 🔊</Button>
          <Button>Low 🔉</Button>
          <Button>Launch 🚀</Button>
          <Link href="/b">Hi 😀</Link>
          <span>Allowed outside controls → ✓ ⚠</span>
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/SecondPass.tsx', src, { strictPrimitives: true });
    const count = (rule: string) => hits.filter((v) => v.rule === rule).length;
    expect(count('tsx-ui-component-override')).toBe(4);
    expect(count('tsx-raw-surface-primitive')).toBe(6);
    expect(count('tsx-raw-icon-svg')).toBe(2);
    expect(count('tsx-inline-style-prop')).toBe(5);
    expect(count('tsx-arbitrary-spacing')).toBe(3);
    expect(count('tsx-arbitrary-inset')).toBe(3);
    expect(count('tsx-arbitrary-z-index')).toBe(1);
    expect(count('tsx-arbitrary-motion')).toBe(3);
    expect(count('tsx-missing-motion-reduce')).toBe(2);
    expect(count('tsx-unicode-ui-icon')).toBe(6);
    expect(hits.filter((v) => v.rule === 'tsx-unicode-ui-icon').map((v) => v.message.match(/"([^"]+)"/)?.[1])).toEqual([
      '→',
      '↗',
      '⚠',
      '✓',
      '🔊',
      '🔉',
    ]);
    // Same source inside web/ui/src/ stays exempt for app-only rules; locked scales, tsx-raw-icon-svg, and tsx-missing-motion-reduce still fire
    expect(
      lintTsxSource(session, 'web/ui/src/components/Demo.tsx', src, {
        strictPrimitives: true,
        isUiLibraryFile: true,
      })
        .filter((v) => v.rule !== 'tsx-inline-style-prop')
        .map((v) => v.rule),
    ).toEqual([
      'tsx-disallowed-radius',
      'tsx-raw-icon-svg',
      'tsx-raw-icon-svg',
      'tsx-arbitrary-spacing',
      'tsx-arbitrary-spacing',
      'tsx-arbitrary-spacing',
      'tsx-arbitrary-z-index',
      'tsx-disallowed-duration',
      'tsx-missing-motion-reduce',
      'tsx-missing-motion-reduce',
    ]);
  });

  it('enforces locked shadow, blur, ease, duration, px/rem typography, disabled opacity, ring offset, and raw media rgb rules', () => {
    for (const bad of ['shadow-2xs', 'shadow-xs', 'shadow-xl', 'shadow-2xl', 'hover:shadow-xl', '!shadow-2xl']) {
      expect(isDisallowedShadow(bad), bad).toBe(true);
    }
    for (const ok of ['shadow-sm', 'shadow-md', 'shadow-lg', 'shadow-none', 'shadow-accent']) {
      expect(isDisallowedShadow(ok), ok).toBe(false);
    }

    for (const bad of [
      'backdrop-blur-xs',
      'backdrop-blur-lg',
      'backdrop-blur-xl',
      'backdrop-blur-2xl',
      'backdrop-blur-3xl',
      'blur-xs',
      'blur-lg',
      'blur-xl',
      'blur-3xl',
      'md:backdrop-blur-lg',
    ]) {
      expect(isDisallowedBlur(bad), bad).toBe(true);
    }
    for (const ok of [
      'backdrop-blur-sm',
      'backdrop-blur-md',
      'backdrop-blur-none',
      'blur-sm',
      'blur-md',
      'blur-2xl',
      'blur-none',
    ]) {
      expect(isDisallowedBlur(ok), ok).toBe(false);
    }

    for (const bad of ['ease-linear', 'ease-in', 'ease-[var(--ae-ease-spring)]', 'hover:ease-in']) {
      expect(isDisallowedEase(bad), bad).toBe(true);
    }
    for (const ok of ['ease-out', 'ease-in-out', 'ease-spring']) {
      expect(isDisallowedEase(ok), ok).toBe(false);
    }

    for (const bad of ['duration-0', 'duration-75', 'duration-100', 'duration-200', 'duration-300', 'duration-700', 'duration-[180ms]', 'duration-initial']) {
      expect(isDisallowedDuration(bad), bad).toBe(true);
    }
    for (const ok of ['duration-150', 'duration-250', 'duration-picker']) {
      expect(isDisallowedDuration(ok), ok).toBe(false);
    }
    for (const appBad of ['duration-150', 'duration-250', 'duration-700', 'duration-[180ms]', 'hover:duration-150']) {
      expect(isAnyDuration(appBad), appBad).toBe(true);
    }
    expect(isAnyDuration('duration-picker')).toBe(false);

    for (const bad of ['text-[10px]', 'text-[13px]/5', 'text-[0.85rem]', 'sm:text-[1.25rem]/tight', '!text-[11px]', 'text-[calc(1rem+2px)]']) {
      expect(isArbitraryPxTypography(bad), bad).toBe(true);
    }
    for (const ok of ['text-[0.875em]', 'text-xs', 'text-sm', 'text-base', 'text-ink']) {
      expect(isArbitraryPxTypography(ok), ok).toBe(false);
    }

    for (const bad of [
      'disabled:opacity-0',
      'disabled:opacity-40',
      'disabled:opacity-75',
      'data-[disabled]:opacity-40',
      'data-[disabled]:opacity-60',
      'hover:disabled:opacity-80',
      'data-[disabled]:opacity-[0.4]',
    ]) {
      expect(isDisallowedDisabledOpacity(bad), bad).toBe(true);
    }
    for (const ok of ['disabled:opacity-50', 'data-[disabled]:opacity-50', 'opacity-40', 'hover:opacity-90']) {
      expect(isDisallowedDisabledOpacity(ok), ok).toBe(false);
    }

    for (const bad of ['focus-visible:ring-offset-1', 'hover:focus-visible:ring-offset-1', '!focus-visible:ring-offset-1']) {
      expect(isDisallowedRingOffset(bad), bad).toBe(true);
    }
    for (const ok of ['focus-visible:ring-offset-2', 'focus-visible:ring-inset', 'ring-offset-1']) {
      expect(isDisallowedRingOffset(ok), ok).toBe(false);
    }

    const appSrc = `
      export const App = () => (
        <div className="rounded-sm shadow-xl backdrop-blur-lg blur-xl ease-in ease-linear ease-[var(--ae-ease-spring)] duration-700 disabled:opacity-40 data-[disabled]:opacity-60 focus-visible:ring-offset-1 focus-visible:ring-offset-2 duration-150 duration-250 ease-spring ease-out ease-in-out shadow-sm shadow-md shadow-lg shadow-none backdrop-blur-sm backdrop-blur-md blur-2xl disabled:opacity-50 data-[disabled]:opacity-50" />
      );
    `;
    const appHits = lintTsxSource(session, 'services/console/ui/src/App.tsx', appSrc);
    const appCount = (rule: string) => appHits.filter((v) => v.rule === rule).length;
    expect(appCount('tsx-disallowed-radius')).toBe(1);
    expect(appCount('tsx-disallowed-shadow')).toBe(1);
    expect(appCount('tsx-disallowed-blur')).toBe(2);
    expect(appCount('tsx-disallowed-ease')).toBe(3);
    expect(appCount('tsx-disallowed-duration')).toBe(3);
    expect(appCount('tsx-disallowed-disabled-opacity')).toBe(2);
    expect(appCount('tsx-disallowed-ring-offset')).toBe(1);

    const libSrc = `
      export const Lib = () => (
        <div className="rounded-xl shadow-2xl backdrop-blur-2xl blur-lg backdrop-blur-[8px] ease-in ease-[var(--ae-ease-spring)] duration-300 duration-700 duration-150 duration-250 text-[10px] text-[0.85rem] text-[0.875em] disabled:opacity-40 data-[disabled]:opacity-50 focus-visible:ring-offset-1 bg-[rgb(var(--ae-media-scrim-rgb)/0.75)]" />
      );
    `;
    const libHits = lintTsxSource(session, 'web/ui/src/components/Demo.tsx', libSrc, {
      isUiLibraryFile: true,
    });
    const libCount = (rule: string) => libHits.filter((v) => v.rule === rule).length;
    expect(libCount('tsx-disallowed-radius')).toBe(1);
    expect(libCount('tsx-disallowed-shadow')).toBe(1);
    expect(libCount('tsx-disallowed-blur')).toBe(2);
    expect(libCount('tsx-arbitrary-backdrop')).toBe(1);
    expect(libCount('tsx-disallowed-ease')).toBe(2);
    expect(libCount('tsx-disallowed-duration')).toBe(2);
    expect(libCount('tsx-arbitrary-px-typography')).toBe(2);
    expect(libCount('tsx-disallowed-disabled-opacity')).toBe(1);
    expect(libCount('tsx-disallowed-ring-offset')).toBe(1);
    expect(libCount('tsx-raw-media-rgb-var')).toBe(1);

    const lockedAppSrc = `
      export const Locked = () => (
        <div>
          <div className="z-30" />
          <div className="z-40" />
          <div className="focus-within:z-50" />
          <div className="z-[var(--ae-z-header)]" />
          <div className="focus-within:z-[var(--ae-z-tooltip)]" />
          <div className="z-[var(--ae-z-sticky)]" />
          <div className="bg-[var(--ae-surface)]" />
          <div className="size-8 rounded-lg bg-accent-soft flex items-center justify-center" />
          <span className="inline-flex size-9 rounded-md bg-ok-soft items-center justify-center" />
          <div className="size-6 rounded-full bg-ok-soft flex items-center justify-center" />
          <div className="size-8 rounded-lg bg-surface-elevated flex items-center justify-center" />
          <div className="transition-colors ease-out motion-reduce:transition-none" />
        </div>
      );
    `;
    const lockedHits = lintTsxSource(session, 'services/console/ui/src/Locked.tsx', lockedAppSrc, {
      strictPrimitives: true,
    });
    const lockedCount = (rule: string) => lockedHits.filter((v) => v.rule === rule).length;
    expect(lockedCount('tsx-disallowed-z-index')).toBe(3);
    expect(lockedCount('tsx-arbitrary-z-index')).toBe(0);
    expect(lockedCount('tsx-css-var')).toBe(1);
    expect(lockedCount('tsx-raw-surface-primitive')).toBe(2);
    expect(lockedHits.filter((v) => v.rule === 'tsx-raw-surface-primitive').every((v) => v.message.includes('<IconBadge>'))).toBe(true);

    // Broadened tsx-raw-media-rgb-var rejects all color utilities using rgb(var(--ae-*-rgb)/...)
    // while keeping shadow-[...] progress/slider glows allowed and recommending semantic tokens.
    const libRgbSrc = `
      export const RgbCheck = () => (
        <div
          className={[
            'bg-[rgb(var(--ae-surface-rgb)/0.88)]',
            'border-[rgb(var(--ae-media-border-rgb)/0.25)]',
            'border-t-[rgb(var(--ae-media-border-rgb)/0.25)]',
            'divide-[rgb(var(--ae-media-border-rgb)/0.25)]',
            'bg-[linear-gradient(to_top,rgb(var(--ae-media-scrim-rgb)/0.8),transparent)]',
            '[background:rgb(var(--ae-surface-rgb)/0.5)]',
            'text-[rgb(var(--ae-ink-rgb)/0.7)]',
            'ring-[rgb(var(--ae-accent-rgb)/0.4)]',
            'fill-[rgb(var(--ae-ok-rgb)/0.5)]',
            'stroke-[rgb(var(--ae-warn-rgb)/0.5)]',
            'outline-[rgb(var(--ae-danger-rgb)/0.5)]',
            'from-[rgb(var(--ae-media-scrim-rgb)/0.9)]',
            'via-[rgb(var(--ae-media-scrim-rgb)/0.5)]',
            'to-[rgb(var(--ae-canvas-rgb)/0)]',
            'hover:bg-[rgb(var(--ae-surface-rgb)/0.95)]',
            'shadow-[0_0_12px_-1px_rgb(var(--ae-accent-rgb)/var(--ae-control-fill-glow-alpha))]',
            'shadow-[0_0_18px_2px_rgb(var(--ae-ok-rgb)/var(--ae-progress-pulse-glow-alpha))]',
            'bg-[var(--ae-glass-card)] bg-[var(--ae-media-scrim-soft)] border-[var(--ae-media-border)]',
          ].join(' ')}
        />
      );
    `;
    const rgbHits = lintTsxSource(session, 'web/ui/src/components/RgbCheck.tsx', libRgbSrc, {
      isUiLibraryFile: true,
    }).filter((v) => v.rule === 'tsx-raw-media-rgb-var');
    expect(rgbHits).toHaveLength(15);
    expect(rgbHits[0]?.message).toContain('bg-[var(--ae-glass-card)]');
    expect(rgbHits[0]?.message).toContain('bg-[var(--ae-media-scrim-soft)]');
    expect(rgbHits[0]?.message).toContain('border-[var(--ae-media-border)]');
  });

  it('enforces hardened override, icon strokeWidth, component SVG, ARIA roles, raw heading/text, z-index, and symbol shadow rules', () => {
    // 1. State/hover/dark/motion/filter/transform overrides rejected on @aerial/ui components
    for (const tok of [
      'hover:mt-2',
      'active:scale-95',
      'focus:outline-none',
      'focus-visible:mt-1',
      'focus-within:z-10',
      'group-hover:opacity-100',
      'dark:mt-2',
      'duration-150',
      'ease-out',
      'delay-100',
      'hue-rotate-90',
      'invert',
      'invert-0',
      'saturate-150',
      'sepia',
      'sepia-0',
      'skew-x-3',
      'origin-center',
      'transform',
      'decoration-accent',
      'accent-accent',
      'caret-accent',
      'appearance-none',
    ]) {
      expect(classifyDisallowedUiOverride(tok, false), tok).not.toBeNull();
    }
    expect(classifyDisallowedUiOverride('data-[state=open]:mt-2', false)).toBeNull();
    expect(classifyDisallowedUiOverride('sm:flex', false)).toBeNull();

    // 2. tsx-icon-strokewidth
    const iconSrc = `
      import { Icon, Icon as AerialIcon } from '@aerial/ui';
      import * as UI from '@aerial/ui';
      export const Icons = () => (
        <div>
          <Icon name="check" />
          <Icon name="check" strokeWidth={2} />
          <AerialIcon name="x" strokeWidth="1.5" />
          <UI.Icon name="plus" strokeWidth={1.25} />
          <svg viewBox="0 0 100 100"><path d="M0 0" strokeWidth={2} /></svg>
        </div>
      );
    `;
    const iconHits = lintTsxSource(session, 'app/src/Icons.tsx', iconSrc, {
      strictPrimitives: true,
    });
    expect(iconHits.filter((v) => v.rule === 'tsx-icon-strokewidth')).toHaveLength(3);

    const internalIconSrc = 'export const X = () => <Icon name="check" strokeWidth={2} />;\n';
    expect(
      lintTsxSource(session, 'web/ui/src/components/Foo/Foo.tsx', internalIconSrc, {
        isUiLibraryFile: true,
      }).map((v) => v.rule),
    ).toEqual(['tsx-icon-strokewidth']);

    // 3. tsx-raw-icon-svg inside web/ui/src/components/ (exempting Icon, BrandMark, Spinner, Popover, NumberField)
    const smallSvg = 'export const S = () => <svg viewBox="0 0 24 24"><path d="M0 0" /></svg>;\n';
    expect(
      lintTsxSource(session, 'web/ui/src/components/NewWidget/NewWidget.tsx', smallSvg, {
        isUiLibraryFile: true,
        strictPrimitives: true,
      }).map((v) => v.rule),
    ).toEqual(['tsx-raw-icon-svg']);
    for (const exemptFile of [
      'web/ui/src/components/Icon/Icon.tsx',
      'web/ui/src/components/BrandMark/BrandMark.tsx',
      'web/ui/src/components/Spinner/Spinner.tsx',
      'web/ui/src/components/Popover/Popover.tsx',
      'web/ui/src/components/NumberField/NumberField.tsx',
    ]) {
      expect(
        lintTsxSource(session, exemptFile, smallSvg, {
          isUiLibraryFile: true,
          strictPrimitives: true,
        }),
        exemptFile,
      ).toEqual([]);
    }

    // 4. Expanded tsx-raw-aria-primitive roles (toolbar, slider, tablist)
    const ariaSrc = `
      export const Aria = () => (
        <div>
          <div role="toolbar" />
          <div role="slider" />
          <div role="tablist" />
        </div>
      );
    `;
    const ariaHits = lintTsxSource(session, 'app/src/Aria.tsx', ariaSrc, {
      strictPrimitives: true,
    }).filter((v) => v.rule === 'tsx-raw-aria-primitive');
    expect(ariaHits.map((v) => v.message.match(/role="([^"]+)"/)?.[1])).toEqual([
      'toolbar',
      'slider',
      'tablist',
    ]);

    // 5. tsx-raw-heading for raw h1-h6 and typography-styled p/span outside prose/markdown/rich-text renderers
    const headingSrc = `
      import { Icon } from '@aerial/ui';
      export const H = () => (
        <div>
          <h1>Title</h1>
          <h2>Sub</h2>
          <h3>Section</h3>
          <h4>Item</h4>
          <h5>Tiny</h5>
          <h6>Micro</h6>
          <p className="text-sm font-semibold">Bad p</p>
          <span className="uppercase">Bad span</span>
          <span className="mt-2 inline-flex text-ok"><Icon name="check" /></span>
          <p className="mt-2">Plain layout p</p>
        </div>
      );
    `;
    const headingHits = lintTsxSource(session, 'app/src/View.tsx', headingSrc, {
      strictPrimitives: true,
    }).filter((v) => v.rule === 'tsx-raw-heading');
    expect(headingHits).toHaveLength(8);
    expect(
      lintTsxSource(session, 'app/src/lib/markdown.tsx', headingSrc, {
        strictPrimitives: true,
      }).filter((v) => v.rule === 'tsx-raw-heading'),
    ).toEqual([]);
    expect(
      lintTsxSource(session, 'app/src/components/HandbookRichText.tsx', headingSrc, {
        strictPrimitives: true,
      }).filter((v) => v.rule === 'tsx-raw-heading'),
    ).toEqual([]);

    // 6. tsx-ui-symbol-shadow (only when the conflicting @azylman/aerial-ui export or namespace is imported)
    const shadowSrc = `
      import { forwardRef, memo } from 'react';
      import {
        Button as UiButton,
        Dialog as UiDialog,
        Drawer as UiDrawer,
        StatusDot as UiStatusDot,
        Tabs as UiTabs,
      } from '@aerial/ui';
      type Badge = string;
      interface Card { id: string }
      function Tabs() { return <UiTabs.Root />; }
      const Drawer = () => <UiDrawer.Root />;
      const StatusDot = memo(() => <UiStatusDot tone="ok" />);
      const Button = forwardRef(() => <UiButton />);
      const Dialog = { Root: () => <UiDialog.Root /> };
      const LocalHelper = () => <div />;
      export { Tabs, Drawer, StatusDot, Button, Dialog, LocalHelper };
      export type { Badge, Card };
    `;
    const shadowHits = lintTsxSource(session, 'app/src/Shadow.tsx', shadowSrc).filter(
      (v) => v.rule === 'tsx-ui-symbol-shadow',
    );
    expect(shadowHits.map((v) => v.message.match(/component "([^"]+)"/)?.[1])).toEqual([
      'Tabs',
      'Drawer',
      'StatusDot',
      'Button',
      'Dialog',
    ]);
    // Unrelated local components without importing the conflicting @aerial/ui export must NOT be flagged
    expect(
      lintTsxSource(session, 'app/src/Unrelated.tsx', 'function Tabs() { return <div />; }\nexport { Tabs };').filter(
        (v) => v.rule === 'tsx-ui-symbol-shadow',
      ),
    ).toEqual([]);
    expect(
      lintTsxSource(
        session,
        'app/src/OtherImport.tsx',
        "import { Button } from '@aerial/ui';\nfunction Tabs() { return <Button />; }\nexport { Tabs };",
      ).filter((v) => v.rule === 'tsx-ui-symbol-shadow'),
    ).toEqual([]);
    // Namespace import from @aerial/ui flags shadowing component declarations
    expect(
      lintTsxSource(
        session,
        'app/src/NsShadow.tsx',
        "import * as UI from '@aerial/ui';\nfunction Tabs() { return <UI.Tabs.Root />; }\nexport { Tabs };",
      ).filter((v) => v.rule === 'tsx-ui-symbol-shadow'),
    ).toHaveLength(1);
    expect(
      lintTsxSource(session, 'app/src/test/icon.tsx', "import { Icon as UiIcon } from '@aerial/ui';\nexport function Icon() { return <UiIcon name='check' />; }").filter(
        (v) => v.rule === 'tsx-ui-symbol-shadow',
      ),
    ).toEqual([]);
    expect(
      lintTsxSource(session, 'web/ui/src/components/Tabs/Tabs.tsx', shadowSrc, {
        isUiLibraryFile: true,
      }).filter((v) => v.rule === 'tsx-ui-symbol-shadow'),
    ).toEqual([]);
  });

  it('enforces tsx-missing-motion-reduce inside web/ui/src/, tsx-card-interactive-semantics, and tsx-opaque-backdrop-blur', () => {
    const uiMotionSrc = `
      export const Widget = () => (
        <div>
          <div className="transition-colors" />
          <span className="animate-pulse" />
          <div className="transition-opacity motion-reduce:transition-none" />
        </div>
      );
    `;
    expect(
      lintTsxSource(session, 'web/ui/src/components/Widget/Widget.tsx', uiMotionSrc, {
        isUiLibraryFile: true,
      }).filter((v) => v.rule === 'tsx-missing-motion-reduce'),
    ).toHaveLength(2);

    const cardSrc = `
      import { Card } from '@azylman/aerial-ui';
      import * as UI from '@azylman/aerial-ui';
      export const Cards = ({ go }: { go: () => void }) => (
        <div>
          <Card interactive>Static interactive</Card>
          <Card interactive={true}>Explicit true</Card>
          <Card interactive={false}>Disabled</Card>
          <Card onClick={go}>Clickable div</Card>
          <Card interactive onClick={go}>Interactive clickable div</Card>
          <UI.Card interactive>Namespaced</UI.Card>
          <Card interactive render={<button type="button" onClick={go} />}>Semantic button</Card>
          <Card interactive render={<a href="/docs" />}>Semantic link</Card>
          <Card onClick={go} render={<button type="button" />}>Click with render</Card>
          <Card>Plain static</Card>
        </div>
      );
    `;
    const cardHits = lintTsxSource(session, 'app/src/Cards.tsx', cardSrc).filter(
      (v) => v.rule === 'tsx-card-interactive-semantics',
    );
    expect(cardHits).toHaveLength(5);

    const backdropSrc = `
      export const Panels = () => (
        <div>
          <div className="bg-surface backdrop-blur-md" />
          <footer className="bg-canvas backdrop-saturate-150" />
          <div className="bg-surface backdrop-blur-none" />
          <div className="bg-surface-muted backdrop-blur-sm" />
          <div className="bg-surface" />
        </div>
      );
    `;
    expect(
      lintTsxSource(session, 'app/src/Panels.tsx', backdropSrc).filter(
        (v) => v.rule === 'tsx-opaque-backdrop-blur',
      ),
    ).toHaveLength(2);
    expect(
      lintTsxSource(session, 'web/ui/src/components/Panel/Panel.tsx', backdropSrc, {
        isUiLibraryFile: true,
      }).filter((v) => v.rule === 'tsx-opaque-backdrop-blur'),
    ).toEqual([]);
  });

  it('enforces tsx-arbitrary-spacing and tsx-arbitrary-z-index inside web/ui/src/', () => {
    const src = `
      export const Box = () => (
        <div className="p-[3px] gap-[5px] z-[99] z-[var(--ae-z-sticky)] p-1" />
      );
    `;
    const hits = lintTsxSource(session, 'web/ui/src/components/Box/Box.tsx', src, {
      isUiLibraryFile: true,
    });
    expect(hits.filter((v) => v.rule === 'tsx-arbitrary-spacing')).toHaveLength(2);
    expect(hits.filter((v) => v.rule === 'tsx-arbitrary-z-index')).toHaveLength(1);
  });

  it('enforces tsx-theme-color-scheme-sync outside canonicalThemeHexFiles', () => {
    const missingSync = `
      export function setTheme(next: string) {
        const dataset = document.documentElement.dataset;
        dataset.theme = next;
        document.documentElement.dataset.theme = next;
        document.documentElement.dataset['theme'] = next;
        document.documentElement.setAttribute('data-theme', next);
      }
    `;
    expect(
      lintTsxSource(session, 'app/src/theme.ts', missingSync).filter(
        (v) => v.rule === 'tsx-theme-color-scheme-sync',
      ),
    ).toHaveLength(4);

    const syncedProp = `
      export function setTheme(next: string) {
        document.documentElement.dataset.theme = next;
        document.documentElement.style.colorScheme = next;
      }
    `;
    expect(
      lintTsxSource(session, 'app/src/theme.ts', syncedProp).filter(
        (v) => v.rule === 'tsx-theme-color-scheme-sync',
      ),
    ).toEqual([]);

    const syncedBracket = `
      export function setTheme(next: string) {
        document.documentElement.setAttribute('data-theme', next);
        document.documentElement.style['colorScheme'] = next;
      }
    `;
    expect(
      lintTsxSource(session, 'app/src/theme.ts', syncedBracket).filter(
        (v) => v.rule === 'tsx-theme-color-scheme-sync',
      ),
    ).toEqual([]);

    const syncedSetProp = `
      export function setTheme(next: string) {
        document.documentElement.dataset.theme = next;
        document.documentElement.style.setProperty('color-scheme', next);
      }
    `;
    expect(
      lintTsxSource(session, 'app/src/theme.ts', syncedSetProp).filter(
        (v) => v.rule === 'tsx-theme-color-scheme-sync',
      ),
    ).toEqual([]);

    expect(
      lintTsxSource(session, 'web/ui/src/lib/useAerialTheme.ts', missingSync).filter(
        (v) => v.rule === 'tsx-theme-color-scheme-sync',
      ),
    ).toEqual([]);
  });

  it('enforces tsx-button-child-spinner outside web/ui/src/', () => {
    const src = `
      import { Button, Spinner } from '@azylman/aerial-ui';
      export const Actions = () => (
        <div>
          <Button><Spinner size="sm" /> Saving</Button>
          <Button><span><Spinner /></span> Saving</Button>
          <Button loading>Saving</Button>
          <Spinner />
        </div>
      );
    `;
    expect(
      lintTsxSource(session, 'app/src/Actions.tsx', src).filter(
        (v) => v.rule === 'tsx-button-child-spinner',
      ),
    ).toHaveLength(2);
    expect(
      lintTsxSource(session, 'web/ui/src/components/Button/Button.tsx', src, {
        isUiLibraryFile: true,
      }).filter((v) => v.rule === 'tsx-button-child-spinner'),
    ).toEqual([]);
  });

  it('enforces tsx-unfocusable-tooltip-trigger on Tooltip.Trigger and Popover.Trigger', () => {
    const src = `
      import { Button, Popover, StatusDot, Tooltip } from '@azylman/aerial-ui';
      import * as UI from '@azylman/aerial-ui';
      export const Hints = () => (
        <div>
          <Tooltip.Trigger render={<StatusDot tone="ok" />} />
          <Popover.Trigger render={<span aria-hidden="true">?</span>} />
          <UI.Tooltip.Trigger render={<div aria-hidden>info</div>} />
          <Tooltip.Trigger render={<div aria-hidden={true}>info</div>} />
          <Tooltip.Trigger render={<span aria-hidden="false">ok</span>} />
          <Tooltip.Trigger render={<span aria-hidden={false}>ok</span>} />
          <Tooltip.Trigger render={<Button variant="ghost">ok</Button>} />
          <Popover.Trigger render={<button type="button" aria-hidden="true">ok</button>} />
          <Popover.Trigger render={<span className="inline">visible</span>} />
          <Tooltip.Trigger render={<span aria-hidden={undefined}>ok</span>} />
          <UI.Popover.Trigger render={<span aria-hidden="true">?</span>} />
          <Tooltip.Trigger render={(() => <span />)()}>fn</Tooltip.Trigger>
          <Tooltip.Trigger><span>plain</span></Tooltip.Trigger>
        </div>
      );
    `;
    expect(
      lintTsxSource(session, 'app/src/Hints.tsx', src).filter(
        (v) => v.rule === 'tsx-unfocusable-tooltip-trigger',
      ),
    ).toHaveLength(6);
  });

  it('extends tsx-raw-surface-primitive to catch border/bg/radius <article> and <section> without padding/shadow', () => {
    const src = `
      export const Layout = () => (
        <div>
          <article className="border border-border bg-surface rounded-lg">body</article>
          <section className="border border-border bg-surface-elevated rounded-md">body</section>
          <div className="border border-border bg-surface rounded-lg">plain div without padding</div>
          <section className="flex flex-col gap-2">plain section</section>
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/Layout.tsx', src, {
      strictPrimitives: true,
    }).filter((v) => v.rule === 'tsx-raw-surface-primitive');
    expect(hits).toHaveLength(2);
    expect(hits[0]?.message).toContain('<article>');
    expect(hits[1]?.message).toContain('<section>');
  });

  it('enforces tsx-duplicate-icon-svg on imports, MaskIcon, and local SVG assets', () => {
    expect(normalizeIconName('./assets/volume-off.svg')).toBe('volume-x');
    expect(normalizeIconName('./assets/volumeOffIcon.svg?url')).toBe('volume-x');
    expect(normalizeIconName('search_icon.svg')).toBe('search');

    const builtIns = new Set(['search', 'volume-x', 'x', 'check-circle']);
    expect(matchDuplicateBuiltInIconName('./assets/x.svg', builtIns)).toBeNull();
    expect(matchDuplicateBuiltInIconName('./assets/x-icon.svg', builtIns)).toBe('x');
    expect(matchDuplicateBuiltInIconName('./assets/volume-off.svg', builtIns)).toBe('volume-x');

    const src = `
      import { MaskIcon } from '@azylman/aerial-ui';
      import volOff from './assets/volume-off.svg';
      import xBrand from './assets/x.svg';
      import otherLogo from './assets/other-logo.svg';
      export const Icons = ({ dyn }: { dyn: string }) => (
        <div>
          <MaskIcon src={volOff} />
          <MaskIcon src="/icons/search.svg" />
          <MaskIcon src="/icons/custom-brand.svg" />
          <MaskIcon src={xBrand} />
          <MaskIcon src={otherLogo} />
          <MaskIcon src={dyn} />
          <MaskIcon />
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/Icons.tsx', src, {
      builtInIconNames: builtIns,
    }).filter((v) => v.rule === 'tsx-duplicate-icon-svg');
    expect(hits).toHaveLength(3);

    expect(
      checkLocalSvgIcon(
        'app/src/assets/volume-off.svg',
        '<svg viewBox="0 0 24 24"><path d="M0 0" /></svg>',
        builtIns,
      ).map((v) => v.rule),
    ).toEqual(['tsx-duplicate-icon-svg']);
    expect(
      checkLocalSvgIcon(
        'app/src/assets/custom-glyph.svg',
        '<svg viewBox="0 0 24 24">\n  <path stroke-width="2" d="M0 0" />\n</svg>',
        builtIns,
      ).map((v) => `${v.line}:${v.rule}`),
    ).toEqual(['2:tsx-duplicate-icon-svg']);
    expect(
      checkLocalSvgIcon(
        'app/src/assets/icons/no-viewbox.svg',
        '<svg><path stroke-width="2" d="M0 0" /></svg>',
        builtIns,
      ).map((v) => v.rule),
    ).toEqual(['tsx-duplicate-icon-svg']);
    expect(
      checkLocalSvgIcon(
        'app/src/assets/large-art.svg',
        '<svg viewBox="0 0 128 128"><path stroke-width="2" d="M0 0" /></svg>',
        builtIns,
      ),
    ).toEqual([]);
    expect(
      checkLocalSvgIcon(
        'app/src/assets/favicon.svg',
        '<svg viewBox="0 0 24 24"><path stroke-width="2" d="M0 0" /></svg>',
        builtIns,
      ),
    ).toEqual([]);
    expect(
      checkLocalSvgIcon(
        'web/theme/aerial-tile.svg',
        '<svg viewBox="0 0 128 128"><rect stroke-width="2" /></svg>',
        builtIns,
      ),
    ).toEqual([]);
    expect(
      checkLocalSvgIcon(
        'app/src/assets/icons/x.svg',
        '<svg viewBox="0 0 24 24"><path fill="currentColor" d="M0 0" /></svg>',
        builtIns,
      ),
    ).toEqual([]);
  });

  it('enforces tsx-a11y-icon-button-label on icon-only Button, Toggle, and Link', () => {
    const src = `
      import { Button, Icon, Link, Spinner, Toggle } from '@azylman/aerial-ui';
      import * as UI from '@azylman/aerial-ui';
      export const IconActions = ({ loading, label, props }: { loading: boolean; label: string; props: Record<string, unknown> }) => (
        <div>
          <Button><Icon name="plus" /></Button>
          <Toggle> <Icon name="star" /> </Toggle>
          <Link href="/home"><Spinner size="sm" /></Link>
          <Button>{loading ? <Spinner size="sm" /> : <Icon name="refresh" />}</Button>
          <Button>{loading && <Icon name="check" />}</Button>
          <Button><>{loading ? <Spinner /> : <Icon name="x" />}</></Button>
          <UI.Button aria-label="  "><UI.Icon name="x" /></UI.Button>
          <Button aria-label={undefined}><Icon name="plus" /></Button>
          <Button aria-label><Icon name="plus" /></Button>
          <Button><Icon name="plus"></Icon>{null}{false}{true}{undefined}{''}{/* empty */}</Button>
          <Button>{<><Icon name="plus" /></>}</Button>
          <Button aria-label={label}><Icon name="plus" /></Button>
          <Button aria-label={'Add'}><Icon name="plus" /></Button>
          <Toggle aria-labelledby="fav-label"><Icon name="star" /></Toggle>
          <Link href="/home" aria-label="Home"><Icon name="home" /></Link>
          <Button {...props}><Icon name="plus" /></Button>
          <Button><Icon name="plus" /> Add</Button>
          <Button><Icon name="plus" /><span className="sr-only">Add</span></Button>
          <Button><>{<Icon name="plus" />}<span>Add</span></></Button>
          <Button><></></Button>
          <Button>{loading ? <Spinner /> : 'Save'}</Button>
          <Button>{loading ? 'Save' : <Icon name="plus" />}</Button>
          <Button>{loading ? null : false}</Button>
          <Button>   </Button>
          <Button>{label}</Button>
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/IconActions.tsx', src).filter(
      (v) => v.rule === 'tsx-a11y-icon-button-label',
    );
    expect(hits.map((v) => v.line)).toEqual([6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16]);
  });

  it('enforces tsx-a11y-input-label on Input, SearchInput, Textarea, and Select.Trigger', () => {
    const src = `
      import { Field, Input, SearchInput, Select, Textarea } from '@azylman/aerial-ui';
      import * as UI from '@azylman/aerial-ui';
      const CustomWrap = ({ children }: { children: unknown }) => <div>{children as any}</div>;
      export const Forms = ({ props }: { props: Record<string, unknown> }) => (
        <div>
          <Input />
          <SearchInput placeholder="Search" />
          <Textarea />
          <Select.Trigger />
          <UI.Select.Trigger aria-label="" />
          <CustomWrap><Input /></CustomWrap>
          <Input aria-label="Name" />
          <SearchInput aria-labelledby="search-lbl" />
          <Textarea {...props} />
          <Field.Root>
            <Field.Label>Email</Field.Label>
            <Input />
            <Select.Trigger />
          </Field.Root>
          <Field>
            <Textarea />
          </Field>
          <label>
            Search
            <SearchInput />
          </label>
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/Forms.tsx', src).filter(
      (v) => v.rule === 'tsx-a11y-input-label',
    );
    expect(hits.map((v) => v.line)).toEqual([7, 8, 9, 10, 11, 12]);
  });

  it('enforces tsx-a11y-clickable-non-interactive on div, span, and li with onClick', () => {
    const src = `
      export const Clickable = ({
        onClick,
        onKeyDown,
        itemProps,
      }: { onClick: () => void; onKeyDown: () => void; itemProps: Record<string, unknown> }) => (
        <div>
          <div onClick={onClick}>bare div</div>
          <span onClick={onClick} role="button">missing kb and tabIndex</span>
          <li onClick={onClick} onKeyDown={onKeyDown}>missing role and tabIndex</li>
          <div onClick={onClick} onKeyDown={onKeyDown} role="region" tabIndex={0}>non-interactive role</div>
          <div onClick={onClick} onKeyDown={onKeyDown} role="button">missing tabIndex</div>
          <div onClick={onClick} onKeyDown={onKeyDown} role="button" tabIndex={0}>ok button</div>
          <li onClick={onClick} onKeyUp={onKeyDown} role="option" tabIndex={-1}>ok option</li>
          <div onClick={onClick} {...itemProps}>spread props</div>
          <button type="button" onClick={onClick}>native button</button>
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/Clickable.tsx', src).filter(
      (v) => v.rule === 'tsx-a11y-clickable-non-interactive',
    );
    expect(hits.map((v) => v.line)).toEqual([8, 9, 10, 11, 12]);
  });

  it('enforces tsx-a11y-toolbar-direct-button inside Toolbar.Group while allowing Toolbar.Button and render props', () => {
    const src = `
      import { AlertDialog, Button, Popover, Toolbar } from '@azylman/aerial-ui';
      import * as UI from '@azylman/aerial-ui';
      export const Actions = ({ cond }: { cond: boolean }) => (
        <Toolbar.Root aria-label="Tools">
          <Toolbar.Group aria-label="Main">
            <Button>Bad</Button>
            {cond && <UI.Button>Bad nested</UI.Button>}
            <Toolbar.Button>Good</Toolbar.Button>
            <Toolbar.Button render={<Button>Good render</Button>} />
            <Popover.Root>
              <Popover.Popup>
                <Button>Allowed in popup</Button>
              </Popover.Popup>
            </Popover.Root>
            <AlertDialog.Root>
              <AlertDialog.Popup>
                <Button>Allowed in alert dialog</Button>
              </AlertDialog.Popup>
            </AlertDialog.Root>
          </Toolbar.Group>
          <Button>Outside group</Button>
        </Toolbar.Root>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/Actions.tsx', src).filter(
      (v) => v.rule === 'tsx-a11y-toolbar-direct-button',
    );
    expect(hits.map((v) => v.line)).toEqual([7, 8]);
  });

  it('enforces tsx-a11y-modal-disabled on Drawer.Root and Dialog.Root in consumer TSX', () => {
    const src = `
      import { Dialog, Drawer } from '@azylman/aerial-ui';
      import * as UI from '@azylman/aerial-ui';
      export const Modals = ({ flag }: { flag: boolean }) => (
        <div>
          <Drawer.Root modal={false} />
          <Dialog.Root modal={false} />
          <Drawer.Root disablePointerDismissal />
          <UI.Dialog.Root disablePointerDismissal={true} />
          <Drawer.Root disablePointerDismissal={flag} />
          <Dialog.Root modal={true} disablePointerDismissal={false} />
          <Drawer.Root modal />
          <Drawer.Root />
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/Modals.tsx', src).filter(
      (v) => v.rule === 'tsx-a11y-modal-disabled',
    );
    expect(hits.map((v) => v.line)).toEqual([6, 7, 8, 9, 10]);
    expect(
      lintTsxSource(session, 'web/ui/src/components/Dialog/Dialog.tsx', src, {
        isUiLibraryFile: true,
      }).filter((v) => v.rule === 'tsx-a11y-modal-disabled'),
    ).toEqual([]);
  });

  it('enforces tsx-layout-viewport-vh for h-screen, min-h-screen, and raw 100vh', () => {
    const src = `
      export const Shell = () => (
        <div className="h-screen md:min-h-screen">
          <div className="h-[100vh]" />
          <div style={{ minHeight: 'calc(100vh - 4rem)' }} />
          <div className="h-dvh min-h-dvh max-h-[100dvh]" />
          <div style={{ height: '100dvh' }} />
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/Shell.tsx', src).filter(
      (v) => v.rule === 'tsx-layout-viewport-vh',
    );
    expect(hits.map((v) => v.line)).toEqual([3, 3, 4, 5]);
  });

  it('enforces tsx-tracked-uppercase-eyebrow on <Text uppercase> and uppercase + tracking-* className combinations', () => {
    const src = `
      import { Text } from '@azylman/aerial-ui';
      import * as UI from '@azylman/aerial-ui';
      import { cn } from './cn';
      export const Eyebrows = ({ active, flag }: { active: boolean; flag: boolean }) => (
        <div>
          <Text uppercase>Eyebrow</Text>
          <UI.Text uppercase={true}>Namespace eyebrow</UI.Text>
          <Text uppercase={flag}>Dynamic eyebrow</Text>
          <Text uppercase className="uppercase tracking-wider">Deduplicated once</Text>
          <span className="text-xs uppercase tracking-wide">Wide eyebrow</span>
          <div className="uppercase tracking-wider">Wider eyebrow</div>
          <p className="uppercase tracking-widest">Widest eyebrow</p>
          <span className="uppercase tracking-[0.08em]">Arbitrary tracking</span>
          <span className={cn('text-xs uppercase', active && 'tracking-wide')}>Branch eyebrow</span>
          <span className="sm:uppercase sm:tracking-wider">Responsive eyebrow</span>
          <Text uppercase={false}>Explicit false</Text>
          <Text uppercase={undefined}>Explicit undefined</Text>
          <Text uppercase={null}>Explicit null</Text>
          <Text>Sentence case</Text>
          <span className="uppercase">Uppercase without tracking</span>
          <span className="tracking-wide">Tracking without uppercase</span>
          <span className="hover:uppercase tracking-wide">Interactive variant ignored</span>
          <span className="uppercase group-hover:tracking-wider">Group hover ignored</span>
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/Eyebrows.tsx', src).filter(
      (v) => v.rule === 'tsx-tracked-uppercase-eyebrow',
    );
    expect(hits.map((v) => v.line)).toEqual([7, 8, 9, 10, 11, 12, 13, 14, 15, 16]);
    expect(
      lintTsxSource(session, 'web/ui/src/components/Text/Text.tsx', src, {
        isUiLibraryFile: true,
      }).filter((v) => v.rule === 'tsx-tracked-uppercase-eyebrow'),
    ).toEqual([]);
  });

  it('enforces tsx-ascii-ellipsis on JsxText and UI copy attributes while ignoring spread syntax, code containers, and test files', () => {
    const src = `
      import { CodeBlock, InlineCode } from '@azylman/aerial-ui';
      import * as UI from '@azylman/aerial-ui';
      export const Copy = ({
        busy,
        name,
        fallback,
        props,
        items,
      }: {
        busy: boolean;
        name: string;
        fallback: string;
        props: Record<string, unknown>;
        items: string[];
      }) => {
        const merged = { ...props };
        const copy = [...items];
        const fn = (...args: string[]) => args.join(' ');
        return (
          <div {...merged} data-count={copy.length} data-fn={fn('a')}>
            <p>Loading...</p>
            <span>Saving ...</span>
            <input placeholder="Search..." />
            <div label={'Working...'} />
            <div title={\`Loading \${name}...\`} />
            <div description={\`Fetching...\`} />
            <button aria-label={busy ? 'Saving...' : 'Save'} />
            <div emptyText={fallback || 'No items yet...'} />
            <div loadingText={busy && 'Loading more...'} />
            <CodeBlock title="Example...">
              const a = ...;
              <span>Still inside code...</span>
            </CodeBlock>
            <InlineCode>npm run ...</InlineCode>
            <UI.CodeBlock>git log ...</UI.CodeBlock>
            <UI.InlineCode>...args</UI.InlineCode>
            <code>const x = ...</code>
            <pre>output...</pre>
            <div data-raw="allowed..." title="Proper ellipsis…" />
            <p>Loading…</p>
            <input placeholder="Search…" />
          </div>
        );
      };
    `;
    const hits = lintTsxSource(session, 'app/src/Copy.tsx', src).filter(
      (v) => v.rule === 'tsx-ascii-ellipsis',
    );
    expect(hits.map((v) => v.line)).toEqual([22, 23, 24, 25, 26, 27, 28, 29, 30, 31]);

    for (const testPath of [
      'app/src/Copy.test.tsx',
      'app/src/Copy.stories.tsx',
      'app/src/__tests__/Copy.tsx',
      'app/src/test/Copy.tsx',
      'app/e2e/copy.tsx',
    ]) {
      expect(
        lintTsxSource(session, testPath, src).filter((v) => v.rule === 'tsx-ascii-ellipsis'),
        testPath,
      ).toEqual([]);
    }
  });

  it('enforces tsx-nested-card for direct and deeply nested Card descendants while allowing siblings and subcomponents', () => {
    const src = `
      import { Card, Card as PanelCard } from '@azylman/aerial-ui';
      import * as UI from '@aerial/ui';
      export const Cards = ({ show, items }: { show: boolean; items: string[] }) => (
        <div>
          <Card>
            <Card.Header>
              <Card.Title>Outer</Card.Title>
            </Card.Header>
            <Card.Body>
              <Card>Direct child</Card>
              <div>
                <section>
                  <UI.Card>Deeply nested namespace</UI.Card>
                </section>
              </div>
              <PanelCard />
              {show && (
                <Card>
                  <Card>Double nested</Card>
                </Card>
              )}
              {items.map((item) => (
                <Card key={item}>{item}</Card>
              ))}
            </Card.Body>
            <Card.Footer>Done</Card.Footer>
          </Card>
          <Card>Sibling 1</Card>
          <UI.Card>Sibling 2</UI.Card>
          <PanelCard>Sibling 3</PanelCard>
        </div>
      );
    `;
    const hits = lintTsxSource(session, 'app/src/Cards.tsx', src).filter(
      (v) => v.rule === 'tsx-nested-card',
    );
    expect(hits.map((v) => v.line)).toEqual([11, 14, 17, 19, 20, 24]);

    // Unimported local Card component is ignored.
    const localCardSrc = `
      const Card = ({ children }: { children: unknown }) => <div>{children as any}</div>;
      export const Local = () => (
        <Card>
          <Card>Local nested</Card>
        </Card>
      );
    `;
    expect(
      lintTsxSource(session, 'app/src/Local.tsx', localCardSrc).filter(
        (v) => v.rule === 'tsx-nested-card',
      ),
    ).toEqual([]);

    // Library-internal and test/story/e2e paths are skipped.
    expect(
      lintTsxSource(session, 'web/ui/src/components/Card/Card.tsx', src, {
        isUiLibraryFile: true,
      }).filter((v) => v.rule === 'tsx-nested-card'),
    ).toEqual([]);

    expect(
      lintTsxSource(session, 'app/src/Cards.test.tsx', src).filter(
        (v) => v.rule === 'tsx-nested-card',
      ),
    ).toEqual([]);
  });
});
