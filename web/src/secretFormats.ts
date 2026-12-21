export type SecretKind =
  | 'private-key'
  | 'jwt'
  | 'api-key'
  | 'token'
  | 'password'
  | 'url-password';

export interface SecretRange {
  start: number;
  end: number;
  kind: SecretKind;
}

export type UserTextSegment =
  | { type: 'text'; text: string }
  | ({ type: 'secret'; text: string } & SecretRange);

interface Candidate extends SecretRange {
  priority: number;
}

const PRIVATE_KEY = /-----BEGIN ((?:[A-Z0-9]+ )*PRIVATE KEY)-----[\s\S]*?(?:-----END \1-----|$)/g;
const JWT = /\beyJ[A-Za-z0-9_-]{4,}={0,2}\.[A-Za-z0-9_-]+={0,2}\.[A-Za-z0-9_-]+={0,2}(?![A-Za-z0-9_-])/g;
const KNOWN_API_KEYS = [
  /chd_[a-f0-9]{64}/g,
  /(?<![A-Za-z0-9_-])(?:sk|rk)-(?:proj-|svcacct-|live-|test-)?[A-Za-z0-9_-]{16,}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{12,}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])github_pat_[A-Za-z0-9_]{20,}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])xox[baprs]-[A-Za-z0-9-]{10,}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])AIza[0-9A-Za-z_-]{30,}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])(?:AKIA|ASIA)[0-9A-Z]{16}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])glpat-[A-Za-z0-9_-]{16,}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])npm_[A-Za-z0-9]{20,}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])pypi-[A-Za-z0-9_-]{20,}(?![A-Za-z0-9_-])/g,
  /(?<![A-Za-z0-9_-])hf_[A-Za-z0-9]{20,}(?![A-Za-z0-9_-])/g,
];
const BEARER_TOKEN = /\b(Bearer|Basic)[ \t]+([A-Za-z0-9._~+/=-]{8,})(?![A-Za-z0-9._~+/=-])/gi;
const URL = /\b[a-z][a-z0-9+.-]*:\/\/[^\s<>"'\x60]+/gi;
const ASSIGNMENT = /(^|[^A-Za-z0-9_-])((?:api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|session[_-]?token|id[_-]?token|secret[_-]?key|client[_-]?secret|secret[_-]?access[_-]?key|access[_-]?key|password|passwd|passphrase|pwd|token|secret|authorization|private[_-]?key)["']?\s*(?:=>|:=|[:=])\s*)(?:(["'])(.*?)\3|((?:Bearer|Basic)\s+)?([^\s"'`,;}\]]+))/gi
const PLACEHOLDERS = new Set([
  'redacted', '[redacted]', '<redacted>', 'dummy', 'example', 'placeholder', 'changeme',
  'change-me', 'none', 'null', 'true', 'false', 'undefined', 'your_api_key', 'your-api-key',
  'your_token', 'your-token', 'your_password', 'your-password', 'api_key', 'token',
]);

function addMatch(candidates: Candidate[], match: RegExpMatchArray, group: number, kind: SecretKind, priority: number) {
  const value = match[group];
  const offset = match.index! + match[0].lastIndexOf(value);
  if (value) candidates.push({ start: offset, end: offset + value.length, kind, priority });
}

function urlPasswordRange(value: string, offset: number): SecretRange | undefined {
  const scheme = value.match(/^[a-z][a-z0-9+.-]*:\/\//i)?.[0];
  if (!scheme) return undefined;
  const authorityStart = scheme.length;
  const authorityEnd = value.slice(authorityStart).search(/[/?#]/);
  const authority = authorityEnd < 0 ? value.slice(authorityStart) : value.slice(authorityStart, authorityStart + authorityEnd);
  const at = authority.lastIndexOf('@');
  if (at < 0) return undefined;
  const userinfo = authority.slice(0, at);
  const colon = userinfo.indexOf(':');
  if (colon < 0 || colon === userinfo.length - 1) return undefined;
  return { start: offset + authorityStart + colon + 1, end: offset + authorityStart + at, kind: 'url-password' };
}

/** Find credential values without changing the surrounding message text. */
export function findUserTextSecrets(text: string): SecretRange[] {
  const candidates: Candidate[] = [];
  for (const match of text.matchAll(PRIVATE_KEY)) {
    candidates.push({ start: match.index!, end: match.index! + match[0].length, kind: 'private-key', priority: 100 });
  }
  for (const match of text.matchAll(JWT)) {
    candidates.push({ start: match.index!, end: match.index! + match[0].length, kind: 'jwt', priority: 90 });
  }
  for (const pattern of KNOWN_API_KEYS) {
    for (const match of text.matchAll(pattern)) {
      candidates.push({ start: match.index!, end: match.index! + match[0].length, kind: 'api-key', priority: 80 });
    }
  }
  for (const match of text.matchAll(BEARER_TOKEN)) {
    addMatch(candidates, match, 2, 'token', 70);
  }
  for (const match of text.matchAll(ASSIGNMENT)) {
    const quoted = match[4] !== undefined;
    const value = quoted ? match[4] : match[6];
    if (!value) continue;
    const name = match[2].replace(/["'\s]/g, '').replace(/(?:=>|:=|[:=])$/, '').toLowerCase();
    const password = /(?:password|passwd|passphrase|pwd)$/.test(name);
    if (!quoted && !password && value.length < 8) continue;
    if (!quoted && PLACEHOLDERS.has(value.toLowerCase())) continue;
    const prefixLength = match[1].length + match[2].length + (match[3]?.length ?? 0) + (match[5]?.length ?? 0);
    const start = match.index! + prefixLength;
    const kind: SecretKind = password ? 'password' : name === 'authorization' ? 'token' : /key|secret/.test(name) ? 'api-key' : 'token';
    const embeddedUrlPassword = urlPasswordRange(value, start);
    candidates.push(embeddedUrlPassword
      ? { ...embeddedUrlPassword, priority: 60 }
      : { start, end: start + value.length, kind, priority: 60 });
  }
  for (const match of text.matchAll(URL)) {
    const password = urlPasswordRange(match[0], match.index!);
    if (password) candidates.push({ ...password, priority: 50 });
  }

  // Prefer the most specific credential format, then the widest range. This keeps
  // a JWT or private key intact instead of exposing its recognizable fragments.
  const accepted: SecretRange[] = [];
  candidates.sort((a, b) => b.priority - a.priority || (b.end - b.start) - (a.end - a.start) || a.start - b.start);
  for (const candidate of candidates) {
    if (accepted.some(other => candidate.start < other.end && candidate.end > other.start)) continue;
    accepted.push({ start: candidate.start, end: candidate.end, kind: candidate.kind });
  }
  return accepted.sort((a, b) => a.start - b.start);
}

/** Lossless segmentation: joining every segment always reconstructs text. */
export function getUserTextSegments(text: string): UserTextSegment[] {
  const ranges = findUserTextSecrets(text);
  if (!ranges.length) return text ? [{ type: 'text', text }] : [];
  const segments: UserTextSegment[] = [];
  let cursor = 0;
  for (const range of ranges) {
    if (range.start > cursor) segments.push({ type: 'text', text: text.slice(cursor, range.start) });
    segments.push({ type: 'secret', text: text.slice(range.start, range.end), ...range });
    cursor = range.end;
  }
  if (cursor < text.length) segments.push({ type: 'text', text: text.slice(cursor) });
  return segments;
}

/** Plain-text display form for titles, menus, and attributes that cannot host React nodes. */
export function maskUserText(text: string): string {
  return getUserTextSegments(text).map(segment => segment.type === 'secret' ? '••••••••' : segment.text).join('')
}
