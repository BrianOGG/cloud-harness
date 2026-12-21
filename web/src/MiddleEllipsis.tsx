// Keep the identifying suffix visible while CSS clips the prefix to the available space.
export function MiddleEllipsis({ text, keep = 4 }: { text: string; keep?: number }) {
  const characters = Array.from(text);
  return <span className="middle-ellipsis">
    <span>{characters.slice(0, -keep).join('')}</span>
    <span>{characters.slice(-keep).join('')}</span>
  </span>;
}
