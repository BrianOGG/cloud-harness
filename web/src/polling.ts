export interface VisiblePollingOptions {
  /** Run once immediately when the page is visible. */
  immediate?: boolean;
  /** Keep a periodic timer after the first run. Defaults to true. */
  repeat?: boolean;
  /** Optional delay before the first immediate run. */
  initialDelayMs?: number;
}

/**
 * Run a poller only while the document is visible. Hidden pages have no timer
 * at all; becoming visible triggers one catch-up run and restarts the cadence.
 * Async callbacks are serialized so a slow request cannot overlap the next tick.
 */
export function startVisiblePolling(
  callback: () => void | Promise<void>,
  intervalMs: number,
  { immediate = false, repeat = true, initialDelayMs }: VisiblePollingOptions = {},
): () => void {
  let timer: ReturnType<typeof setInterval> | undefined;
  let initialTimer: ReturnType<typeof setTimeout> | undefined;
  let running = false;
  let stopped = false;

  const tick = async () => {
    if (stopped || running || document.visibilityState !== 'visible') return;
    running = true;
    try {
      await callback();
    } catch {
      // Pollers own their user-facing error reporting. Keep the cadence alive
      // after an unexpected rejection instead of creating an unhandled promise.
    } finally {
      running = false;
    }
  };

  const stopTimer = () => {
    if (timer !== undefined) {
      globalThis.clearInterval(timer);
      timer = undefined;
    }
    if (initialTimer !== undefined) {
      globalThis.clearTimeout(initialTimer);
      initialTimer = undefined;
    }
  };

  const startTimer = () => {
    if (stopped || !repeat || timer !== undefined || document.visibilityState !== 'visible') return;
    timer = globalThis.setInterval(() => { void tick(); }, intervalMs);
  };

  const runInitial = () => {
    if (!immediate) {
      startTimer();
      return;
    }
    if (initialDelayMs === undefined) {
      void tick();
      startTimer();
      return;
    }
    initialTimer = globalThis.setTimeout(() => {
      initialTimer = undefined;
      void tick().then(startTimer);
    }, initialDelayMs);
  };

  const onVisibilityChange = () => {
    if (document.visibilityState === 'visible') {
      if (initialTimer !== undefined) {
        globalThis.clearTimeout(initialTimer);
        initialTimer = undefined;
        void tick().then(startTimer);
      } else {
        void tick();
        startTimer();
      }
    } else {
      stopTimer();
    }
  };

  document.addEventListener('visibilitychange', onVisibilityChange);
  runInitial();

  return () => {
    stopped = true;
    stopTimer();
    document.removeEventListener('visibilitychange', onVisibilityChange);
  };
}
