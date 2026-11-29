import { createContext } from 'react';

export type EventRead = { phase: 'loading' | 'live' | 'complete' } | { phase: 'failed'; error: string };
export const EventReads = createContext<Record<string, EventRead>>({});
