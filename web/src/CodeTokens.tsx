// Render plain React text so copying and line comments preserve the original source.
const token = /(\/\/[^\n]*|"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|\b(?:import|export|from|if|else|return|let|var|const|func|function|class|struct|for|in|def|true|false|null|nil|async|await|throw|try|package|type|interface|switch|case)\b|\b\d+\b)/g;

export function CodeTokens({ source }: { source: string }) {
  if (source.length > 65536) return source;
  return source.split(token).map((part, i) => {
    if (i % 2 === 0) return part;
    const kind = part.startsWith('/') ? 'comment' : /^["']/.test(part) ? 'string' : 'keyword';
    return <span key={i} className={'syntax-' + kind}>{part}</span>;
  });
}
