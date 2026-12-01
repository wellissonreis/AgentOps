// Built by scripts/wasm.mjs; the hash in the asset name keeps a browser from
// running a core older than the page.
import wasmUrl from "./generated/agentops.wasm?url";
import Worker from "./worker?worker&inline";
import type { Progress } from "./progress";
import { buildRequests, toResult } from "./requests";
import type { Source } from "./select";
import type { Result } from "./types";
import type { Job, Message } from "./worker";

export interface Memory {
  remember: boolean;
  state?: Uint8Array<ArrayBuffer>;
}

export interface Analysis {
  result: Result;
  /** New state to store; null keeps what is already stored. */
  state: Uint8Array<ArrayBuffer> | null;
}

export type Analyze = (
  sources: Source[],
  roots: string[],
  memory: Memory,
  progress: (p: Progress) => void,
  signal: AbortSignal,
) => Promise<Analysis>;

export const analyze: Analyze = async (sources, roots, memory, progress, signal) => {
  const res = await fetch(wasmUrl, { signal }); // static asset
  if (!res.ok) throw new Error(`agentops.wasm: HTTP ${res.status}`);
  const wasm = await res.arrayBuffer();
  const { files, runs } = buildRequests(sources, roots);
  signal.throwIfAborted();
  const worker = new Worker();
  try {
    return await new Promise<Analysis>((resolve, reject) => {
      signal.addEventListener("abort", () => reject(signal.reason), { once: true });
      worker.onerror = (e) => reject(new Error(e.message || "falha no Web Worker"));
      worker.onmessage = ({ data }: MessageEvent<Message>) => {
        if (data.type === "progress") progress(data.progress);
        else if (data.type === "error") reject(new Error(data.error));
        else {
          try {
            resolve({ result: toResult(runs, data.responses, roots), state: data.state });
          } catch (e) {
            reject(e);
          }
        }
      };
      worker.onmessageerror = () => reject(new Error("resposta ilegível do Web Worker"));
      worker.postMessage({ wasm, files, runs, ...memory } satisfies Job, memory.state ? [wasm, memory.state.buffer] : [wasm]);
    });
  } finally {
    worker.terminate();
  }
};
