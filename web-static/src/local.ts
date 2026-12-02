// What the page keeps in localStorage because the user typed it: ratings, prices
// and the compared days and intervals. Nothing from the logs except session IDs.
const prefix = "agentops.";

export function read<T>(key: string, fallback: T): T {
  try {
    const v = localStorage.getItem(prefix + key);
    return v ? (JSON.parse(v) as T) : fallback;
  } catch {
    return fallback;
  }
}

export function write(key: string, value: unknown) {
  try {
    localStorage.setItem(prefix + key, JSON.stringify(value));
  } catch {
    // Storage blocked or full: the value lasts only while the page is open.
  }
}

export function clearAll() {
  try {
    for (const key of Object.keys(localStorage)) if (key.startsWith(prefix)) localStorage.removeItem(key);
  } catch {
    // Nothing could have been written either.
  }
}

export interface Rating {
  v?: number;
  tag?: string;
  note?: string;
  result?: string;
  rework?: string;
}
export type Ratings = Record<string, Rating>;
