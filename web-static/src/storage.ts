// Opt-in copy in this browser: the aggregated result and the core's state, which
// holds sanitized records, file paths, roots, session IDs and models (no log
// files and, under the metadata policy, no contents).
import type { Result } from "./types";

export interface Saved {
  savedAt: string;
  result: Result;
}

const name = "agentops";

function withStore<T>(mode: IDBTransactionMode, op: (s: IDBObjectStore) => IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    const open = indexedDB.open(name, 1);
    open.onupgradeneeded = () => open.result.createObjectStore("kv");
    open.onerror = () => reject(open.error);
    open.onsuccess = () => {
      const db = open.result;
      const tx = db.transaction("kv", mode);
      const req = op(tx.objectStore("kv"));
      tx.oncomplete = () => (db.close(), resolve(req.result));
      tx.onabort = tx.onerror = () => (db.close(), reject(tx.error));
    };
  });
}

export const load = () => withStore<Saved | undefined>("readonly", (s) => s.get("last"));

export const loadState = () => withStore<Uint8Array<ArrayBuffer> | undefined>("readonly", (s) => s.get("state"));

/** Both in one transaction. A null state keeps the stored one. Gives the time saved. */
export const save = async (result: Result, state: Uint8Array | null) => {
  const savedAt = new Date().toISOString();
  await withStore("readwrite", (s) => {
    if (state) s.put(state, "state");
    return s.put({ savedAt, result } satisfies Saved, "last");
  });
  return savedAt;
};

export const wipe = () =>
  new Promise<void>((resolve, reject) => {
    const req = indexedDB.deleteDatabase(name);
    req.onsuccess = () => resolve();
    req.onerror = () => reject(req.error);
    req.onblocked = () => reject(new Error("feche as outras abas desta página e tente de novo"));
  });
