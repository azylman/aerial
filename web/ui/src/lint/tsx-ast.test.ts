// @vitest-environment node
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import {
  createClassicTsSession,
  createTsParserSession,
  isAllowedStyleProp,
  lintTsxSource,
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
            className="font-sans bg-surface text-ink border-ok/45 rounded-xl rounded-[inherit] min-h-[44px]"
            style={{ ...okStyle, ...computed(), left: 0, gridTemplateColumns: '1fr', transform: 'scale(1)' }}
          >
            <a href="#abc">PR #412 Order #4819</a>
            <svg><path fill="none" stroke="currentColor" /><rect fill="url(#abc)" stroke="var(--ae-accent)" /></svg>
          </div>
        );
      };
    `;
    expect(lintTsxSource(session, 'app/src/Good.tsx', src)).toEqual([]);
  });

  it('allows canonical #171324 and #ebe5da only inside useAerialTheme.ts', () => {
    const ok = 'export const AERIAL_THEME_COLORS = { dark: "#171324", light: "#ebe5da" } as const;\n';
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
        <div className="bg-[#171324] shadow-[0_0_0_1px_#abc] text-[rgb(10_20_30)] border-[oklch(0.6_0.2_290)] font-['Inter'] rounded-[26px] rounded-t-[var(--ae-radius-xl)] bg-emerald-400 text-pink-700/80 border-[var(--color-sky-500)]">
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
            <svg><path fill="" stroke="var(--ae-ok)" /><circle fill="url(#g1)" stopColor="rgb(1, 2, 3)" /></svg>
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
});
