import { Fragment, type ReactNode } from 'react';
import { InlineCode, Link } from '@aerial/ui';

const ALLOWED_HREF_PREFIXES = ['#/', '#', 'https://', 'http://'] as const;
const INLINE_TOKEN_RE = /`([^`]+)`|\*\*([^*]+)\*\*|\[([^\]]+)\]\(([^)]+)\)/g;

function isAllowedHref(href: string): boolean {
  return ALLOWED_HREF_PREFIXES.some((prefix) => href.startsWith(prefix));
}

function isExternalHref(href: string): boolean {
  return href.startsWith('https://') || href.startsWith('http://');
}

function parseInlineNodes(text: string, keyPrefix: string): ReactNode[] {
  const nodes: ReactNode[] = [];
  let lastIndex = 0;
  let tokenIdx = 0;

  for (const match of text.matchAll(INLINE_TOKEN_RE)) {
    const matchIndex = match.index ?? 0;
    if (matchIndex > lastIndex) {
      nodes.push(text.slice(lastIndex, matchIndex));
    }

    const [fullMatch, codeText, boldText, linkLabel, linkHref] = match;
    const key = `${keyPrefix}-${tokenIdx++}`;

    if (codeText !== undefined) {
      nodes.push(
        <InlineCode key={key} className="handbook-inline-code">
          {codeText}
        </InlineCode>
      );
    } else if (boldText !== undefined) {
      nodes.push(<strong key={key}>{boldText}</strong>);
    } else if (linkLabel !== undefined && linkHref !== undefined) {
      if (isAllowedHref(linkHref)) {
        const external = isExternalHref(linkHref);
        nodes.push(
          <Link
            key={key}
            className="handbook-inline-link"
            href={linkHref}
            external={external}
          >
            {linkLabel}
          </Link>
        );
      } else {
        nodes.push(fullMatch);
      }
    }

    lastIndex = matchIndex + fullMatch.length;
  }

  if (lastIndex < text.length) {
    nodes.push(text.slice(lastIndex));
  }

  return nodes;
}

export interface RichInlineTextProps {
  readonly text: string;
  readonly boldLeadIn?: boolean | undefined;
}

export function RichInlineText({ text, boldLeadIn = false }: RichInlineTextProps) {
  if (boldLeadIn) {
    const colonIdx = text.indexOf(': ');
    if (colonIdx > 0 && colonIdx <= 48) {
      const leadLabel = text.slice(0, colonIdx);
      const hasDisallowed =
        leadLabel.includes('`') ||
        leadLabel.includes('http://') ||
        leadLabel.includes('https://');
      if (!hasDisallowed) {
        const remainder = text.slice(colonIdx + 2);
        return (
          <>
            <strong className="handbook-lead-label font-bold text-ink">{leadLabel}:</strong>{' '}
            {parseInlineNodes(remainder, 'lead')}
          </>
        );
      }
    }
  }

  return <>{parseInlineNodes(text, 'inline')}</>;
}

type TokenClass =
  | 'tok-comment'
  | 'tok-key'
  | 'tok-string'
  | 'tok-keyword'
  | 'tok-number'
  | 'tok-flag'
  | 'tok-var';

const TOKEN_STYLE_CLASSES: Record<TokenClass, string> = {
  'tok-comment': 'tok-comment italic text-ink-muted',
  'tok-key': 'tok-key font-semibold text-info',
  'tok-string': 'tok-string text-ok',
  'tok-keyword': 'tok-keyword font-semibold text-accent',
  'tok-number': 'tok-number text-warn',
  'tok-flag': 'tok-flag text-warn',
  'tok-var': 'tok-var text-danger',
};

interface TokenRule {
  readonly pattern: RegExp;
  readonly resolve: (match: RegExpExecArray) => { readonly cls: TokenClass; readonly text: string }[];
}

function tokenizeLine(line: string, rule: TokenRule, lineIdx: number): ReactNode[] {
  const nodes: ReactNode[] = [];
  let lastIndex = 0;
  let partIdx = 0;
  const re = new RegExp(rule.pattern.source, 'g');

  let match: RegExpExecArray | null;
  while ((match = re.exec(line)) !== null) {
    if (match.index > lastIndex) {
      nodes.push(line.slice(lastIndex, match.index));
    }
    const resolved = rule.resolve(match);
    for (const seg of resolved) {
      nodes.push(
        <span key={`${lineIdx}-${partIdx++}`} className={TOKEN_STYLE_CLASSES[seg.cls]}>
          {seg.text}
        </span>
      );
    }
    lastIndex = match.index + match[0].length;
  }

  if (lastIndex < line.length) {
    nodes.push(line.slice(lastIndex));
  }

  return nodes;
}

const BASH_RULE: TokenRule = {
  pattern:
    /(#.*$)|("(?:\\.|[^"\\])*"|'(?:[^']*)')|(\$\{?[A-Za-z_][A-Za-z0-9_]*\}?)|((?:^|\s)--?[A-Za-z0-9][A-Za-z0-9_-]*)|\b(if|then|else|fi|for|do|done|export|local|return|exit|sudo|set|true|false)\b|\b(\d+)\b/,
  resolve: (m) => {
    if (m[1]) return [{ cls: 'tok-comment', text: m[1] }];
    if (m[2]) return [{ cls: 'tok-string', text: m[2] }];
    if (m[3]) return [{ cls: 'tok-var', text: m[3] }];
    if (m[4]) return [{ cls: 'tok-flag', text: m[4] }];
    if (m[5]) return [{ cls: 'tok-keyword', text: m[5] }];
    return [{ cls: 'tok-number', text: m[6]! }];
  },
};

const YAML_RULE: TokenRule = {
  pattern:
    /(#.*$)|^(\s*(?:-\s+)?)([A-Za-z0-9_.-]+)(?=:)|("(?:\\.|[^"\\])*"|'(?:[^']*)')|\b(true|false|null)\b|\b(\d+(?:\.\d+)?)\b/,
  resolve: (m) => {
    if (m[1]) return [{ cls: 'tok-comment', text: m[1] }];
    if (m[3]) {
      const out: { readonly cls: TokenClass; readonly text: string }[] = [];
      if (m[2]) out.push({ cls: 'tok-keyword', text: m[2] });
      out.push({ cls: 'tok-key', text: m[3] });
      return out;
    }
    if (m[4]) return [{ cls: 'tok-string', text: m[4] }];
    if (m[5]) return [{ cls: 'tok-keyword', text: m[5] }];
    return [{ cls: 'tok-number', text: m[6]! }];
  },
};

const JSON_RULE: TokenRule = {
  pattern: /("(?:\\.|[^"\\])*")(\s*:)|("(?:\\.|[^"\\])*")|\b(true|false|null)\b|\b(-?\d+(?:\.\d+)?)\b/,
  resolve: (m) => {
    if (m[1] && m[2]) {
      return [
        { cls: 'tok-key', text: m[1] },
        { cls: 'tok-keyword', text: m[2] },
      ];
    }
    if (m[3]) return [{ cls: 'tok-string', text: m[3] }];
    if (m[4]) return [{ cls: 'tok-keyword', text: m[4] }];
    return [{ cls: 'tok-number', text: m[5]! }];
  },
};

const SQL_RULE: TokenRule = {
  pattern:
    /(--.*$|#.*$)|('(?:\\.|[^'\\])*'|"(?:\\.|[^"\\])*")|\b(SELECT|FROM|WHERE|AND|OR|NOT|INSERT|INTO|UPDATE|DELETE|CREATE|TABLE|INDEX|ORDER|BY|GROUP|LIMIT|AS|JOIN|ON|NULL|TRUE|FALSE|stats|count|sort|desc|asc|fields|filter)\b|\b(\d+(?:\.\d+)?)\b/,
  resolve: (m) => {
    if (m[1]) return [{ cls: 'tok-comment', text: m[1] }];
    if (m[2]) return [{ cls: 'tok-string', text: m[2] }];
    if (m[3]) return [{ cls: 'tok-keyword', text: m[3] }];
    return [{ cls: 'tok-number', text: m[4]! }];
  },
};

const GO_RULE: TokenRule = {
  pattern:
    /(\/\/.*$)|("(?:\\.|[^"\\])*"|`[^`]*`)|\b(package|import|func|return|type|struct|interface|if|else|for|range|var|const|defer|go|select|case|default|switch|map|chan|nil|true|false)\b|\b(\d+(?:\.\d+)?)\b/,
  resolve: (m) => {
    if (m[1]) return [{ cls: 'tok-comment', text: m[1] }];
    if (m[2]) return [{ cls: 'tok-string', text: m[2] }];
    if (m[3]) return [{ cls: 'tok-keyword', text: m[3] }];
    return [{ cls: 'tok-number', text: m[4]! }];
  },
};

function selectRule(language?: string): TokenRule | null {
  const normalized = (language ?? '').trim().toLowerCase();
  if (normalized === 'bash' || normalized === 'sh') return BASH_RULE;
  if (normalized === 'yaml' || normalized === 'yml') return YAML_RULE;
  if (normalized === 'json') return JSON_RULE;
  if (normalized === 'sql' || normalized === 'logsql') return SQL_RULE;
  if (normalized === 'go') return GO_RULE;
  return null;
}

export interface HighlightedCodeProps {
  readonly code: string;
  readonly language?: string | undefined;
}

export function HighlightedTokens({ code, language }: HighlightedCodeProps) {
  const rule = selectRule(language);
  if (!rule) {
    return <>{code}</>;
  }

  const lines = code.split('\n');
  return (
    <>
      {lines.map((line, idx) => (
        <Fragment key={idx}>
          {tokenizeLine(line, rule, idx)}
          {idx < lines.length - 1 ? '\n' : null}
        </Fragment>
      ))}
    </>
  );
}

export function HighlightedCode({ code, language }: HighlightedCodeProps) {
  const rule = selectRule(language);
  if (!rule) {
    return <InlineCode variant="plain">{code}</InlineCode>;
  }

  return (
    <InlineCode variant="plain" data-language={(language ?? '').trim().toLowerCase()}>
      <HighlightedTokens code={code} language={language} />
    </InlineCode>
  );
}
