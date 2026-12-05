import { memo, useMemo, useState, type ReactNode } from 'react';
import { Icon } from './Icon';
import { getUserTextSegments, type SecretKind, type UserTextSegment } from './secretFormats';

const secretLabels: Record<SecretKind, string> = {
  'private-key': '私钥',
  jwt: 'JWT',
  'api-key': 'API 密钥',
  token: '令牌',
  password: '密码',
  'url-password': 'URL 密码',
};

function SecretValue({ segment, index }: { segment: Extract<UserTextSegment, { type: 'secret' }>; index: number }) {
  const [revealed, setRevealed] = useState(false);
  const label = secretLabels[segment.kind];
  const action = revealed ? '隐藏' : '显示';
  const accessibleLabel = action + '第 ' + (index + 1) + ' 个凭据（' + label + '）';
  return <>
    <button
      type="button"
      className="mx-0.5 inline-flex items-center gap-1 rounded-md border border-border bg-surface-2 px-1.5 py-0.5 align-baseline font-sans text-xs font-normal leading-4 text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      aria-label={accessibleLabel}
      aria-pressed={revealed}
      title={accessibleLabel}
      data-secret-kind={segment.kind}
      onClick={() => setRevealed(value => !value)}
    >
      <Icon name="eye" size={12} />
      <span aria-hidden="true">{revealed ? label + '已显示' : '••••••••'}</span>
    </button>
    {revealed && <code className="whitespace-pre-wrap break-all rounded-md bg-surface-2 px-1 py-0.5 font-mono text-xs">{segment.text}</code>}
  </>;
}

function MaskedSecretText({ text }: { text: string }) {
  const segments = useMemo(() => getUserTextSegments(text), [text]);
  const secretIndexes = segments.flatMap((segment, index) => segment.type === 'secret' ? [index] : []);
  const ordinalBySegmentIndex = new Map(secretIndexes.map((segmentIndex, secretIndex) => [segmentIndex, secretIndex]));
  return <>{segments.map((segment, index) => {
    if (segment.type === 'text') return segment.text;
    const currentIndex = ordinalBySegmentIndex.get(index)!;
    return <SecretValue key={currentIndex} segment={segment} index={currentIndex} />;
  })}</>;
}

/** Display-only masking. The original text is never mutated or rewritten. */
export const SecretText = memo(function SecretText({ text }: { text: string }) {
  // A changed message starts with every credential hidden, even at the same index.
  return <MaskedSecretText key={text} text={text} />;
});

export const UserText = memo(function UserText({ text, children, emptyText = '（空消息）' }: {
  text: string;
  children?: ReactNode;
  emptyText?: string;
}) {
  const [copyFeedback, setCopyFeedback] = useState('');
  const hasSecrets = useMemo(() => getUserTextSegments(text).some(segment => segment.type === 'secret'), [text]);
  const copyOriginal = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setCopyFeedback('已复制原文');
    } catch {
      setCopyFeedback('复制失败，请显示后手动复制');
    }
  };
  return <div className="user-bubble">
    <SecretText text={text || emptyText} />
    {children}
    {hasSecrets && <div className="mt-2 flex items-center gap-2 whitespace-normal">
      <button
        type="button"
        className="inline-flex items-center gap-1 rounded-md px-1.5 py-1 text-xs text-muted-foreground transition-colors hover:bg-hover hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        aria-label="复制原始消息（含凭据）"
        title="复制原始消息（含凭据）"
        onClick={() => void copyOriginal()}
      >
        <Icon name={copyFeedback === '已复制原文' ? 'check' : 'copy'} size={12} />
        {copyFeedback || '复制原文'}
      </button>
      <span className="sr-only" role="status">{copyFeedback}</span>
    </div>}
  </div>;
});
