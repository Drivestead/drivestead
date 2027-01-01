import { ApiError } from "./api";

/**
 * The error to show instead of a query's content, or null to keep showing it.
 * A reload that gets no answer must not take the page away, because that
 * throws out whatever is being typed on it. A "no" from the server (gone, or
 * not yours to see) still does.
 */
export function loadError(q: { error: Error | null; data?: unknown }): Error | null {
  if (!q.error) return null;
  if (q.data === undefined) return q.error;
  return q.error instanceof ApiError && (q.error.status === 403 || q.error.status === 404) ? q.error : null;
}
