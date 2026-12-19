export const DEFAULT_BROWSER_MUTATION_TIMEOUT_MS = 35_000;

/**
 * Parses a positive millisecond timeout override from env/config, falling back when missing or invalid.
 */
export function parsePositiveTimeoutMs(raw: string | undefined, fallback: number): number {
  const trimmed = raw?.trim();
  if (!trimmed) {
    return fallback;
  }
  const parsed = Number(trimmed);
  if (!Number.isFinite(parsed) || parsed <= 0) {
    return fallback;
  }
  return Math.floor(parsed);
}
