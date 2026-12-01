// Built by scripts/wasm.mjs; the hash in the asset name keeps a browser from
// running a core older than the page.
import wasmUrl from "./generated/agentops.wasm?url";
import Worker from "./worker?worker&inline";
import { readRequest, type Reader } from "./conversation";
import type { Progress } from "./progress";
import { buildRequests, toResult } from "./requests";
import type { Source } from "./select";
import type { Result } from "./types";
import type { Job, Message, ReadJob } from "./worker";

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

async function loadCore(signal: AbortSignal) {
  const res = await fetch(wasmUrl, { signal }); // static asset
  if (!res.ok) throw new Error(`agentops.wasm: HTTP ${res.status}`);
  return res.arrayBuffer();
}

/** One worker per job, terminated at the end, which frees its memory. */
async function run<T>(
  job: Job | ReadJob,
  transfer: ArrayBuffer[],
  signal: AbortSignal,
  receive: (m: Message, done: (value: T) => void) => void,
): Promise<T> {
  signal.throwIfAborted();
  const worker = new Worker();
  try {
    return await new Promise<T>((resolve, reject) => {
      signal.addEventListener("abort", () => reject(signal.reason), { once: true });
      worker.onerror = (e) => reject(new Error(e.message || "falha no Web Worker"));
      worker.onmessage = ({ data }: MessageEvent<Message>) => {
        if (data.type === "error") return reject(new Error(data.error));
        try {
          receive(data, resolve);
        } catch (e) {
          reject(e);
        }
      };
      worker.onmessageerror = () => reject(new Error("resposta ilegível do Web Worker"));
      worker.postMessage(job, transfer);
    });
  } finally {
    worker.terminate();
  }
}

export const analyze: Analyze = async (sources, roots, memory, progress, signal) => {
  const wasm = await loadCore(signal);
  const { files, runs } = buildRequests(sources, roots);
  return run<Analysis>({ wasm, files, runs, ...memory }, memory.state ? [wasm, memory.state.buffer] : [wasm], signal, (data, done) => {
    if (data.type === "progress") progress(data.progress);
    else if (data.type === "done") done({ result: toResult(runs, data.responses, roots), state: data.state });
  });
};

export const readSessions: Reader = async (selection, sessions, limits, signal) => {
  const found = await readRequest(selection, sessions, limits);
  if (!found) return { sessions: sessions.map((s) => ({ ...s, found: false, messages: [] })) };
  const wasm = await loadCore(signal);
  return run({ wasm, files: found.files, read: found.request }, [wasm], signal, (data, done) => {
    if (data.type === "read") done(data.response);
  });
};
