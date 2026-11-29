import { useState } from 'react';

export type MCPContextKind = 'resources' | 'prompts';
export type MCPInput = { server: string; kind: MCPContextKind; id: string; text: string };
export function mcpTrigger(draft: string): MCPContextKind | null {
  if (/(?:^|\s)@mcp ?$/.test(draft)) return 'resources';
  if (/(?:^|\s)\/mcp $/.test(draft)) return 'prompts';
  return null;
}

export function dismissMCPTrigger(draft: string) {
  return draft.replace(/(?:@mcp ?|\/mcp )$/, '');
}

export function useMCPDraft(key: string) {
  const [bySession, set] = useState<Record<string, MCPInput[]>>({});
  const items = bySession[key] ?? [];
  function restore(target: string, inputs: MCPInput[]) {
    if (inputs.length) set(prev => ({ ...prev, [target]: [...inputs, ...(prev[target] ?? [])] }));
  }
  function take() {
    if (items.length) set(prev => ({ ...prev, [key]: [] }));
    return items;
  }
  return { items, take, restore, change: (inputs: MCPInput[]) => set(prev => ({ ...prev, [key]: inputs })) };
}
