import { formatTime } from "#lib/format/time.js";

/**
 * A retry shows on its button once it has lasted this long, so a quick one
 * doesn't flash. The import box waits as long before it announces a step.
 */
export const SETTLE_MS = 400;

function now(): string {
  return formatTime(new Date().toISOString());
}

/**
 * Shared retry/settle state for FailedLoad and the error page: tracks when the
 * load last failed, counts failed retries so screen readers re-announce them,
 * and shows the slow label only after SETTLE_MS.
 */
export class RetryState {
  triedAt = $state(now());
  tries = $state(0);
  slow = $state(false);
  #busy = false;

  /** Whether an attempt is in flight. */
  get busy(): boolean {
    return this.#busy;
  }

  reset(): void {
    this.triedAt = now();
    this.tries = 0;
  }

  /**
   * Runs `run` unless another attempt is in flight. If `stillFailed()` is true
   * afterward, refreshes `triedAt` and increments `tries`.
   */
  async attempt(
    run: () => Promise<unknown>,
    stillFailed: () => boolean,
  ): Promise<"busy" | "failed" | "recovered"> {
    if (this.#busy) return "busy";
    this.#busy = true;
    const timer = setTimeout(() => {
      this.slow = true;
    }, SETTLE_MS);
    try {
      await run();
    } finally {
      clearTimeout(timer);
      this.#busy = false;
      this.slow = false;
    }
    if (stillFailed()) {
      this.triedAt = now();
      this.tries += 1;
      return "failed";
    }
    return "recovered";
  }
}
