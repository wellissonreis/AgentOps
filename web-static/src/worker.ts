// Runs the Go core over the selected files. One worker per analysis; it starts
// from the saved state when the page remembers one, else from an empty store.
// Loaded from a blob: URL, it inherits the page CSP.
import "./generated/wasm_exec.js";
import { createFs } from "./vfs";
import { overall, type CoreProgress, type Progress } from "./progress";
import type { ReadRequest, ReadResponse, Request, Response } from "./types";

/** Reads the text of some sessions again; nothing is stored. */
export interface ReadJob {
  wasm: ArrayBuffer;
  files: [string, File][];
  read: ReadRequest;
}

export interface Job {
  wasm: ArrayBuffer;
  files: [string, File][];
  runs: Request[];
  remember: boolean;
  /** State of an earlier analysis, so that only what changed is read. */
  state?: Uint8Array<ArrayBuffer>;
}

export type Message =
  | { type: "progress"; progress: Progress }
  /** state is null when there is nothing new to store. */
  | { type: "done"; responses: Response[]; state: Uint8Array<ArrayBuffer> | null }
  | { type: "read"; response: ReadResponse }
  | { type: "error"; error: string };

const scope = globalThis as unknown as {
  fs: unknown;
  Go: new () => { env: Record<string, string>; importObject: WebAssembly.Imports; run(i: WebAssembly.Instance): Promise<void> };
  agentopsRun(request: string, done: (error: string | null, response: string) => void, progress?: (json: string) => void): void;
  agentopsLoadState(state: Uint8Array, done: (error: string | null) => void): void;
  agentopsSaveState(done: (error: string | null, state: Uint8Array<ArrayBuffer> | null) => void): void;
  agentopsReadSession(request: string, done: (error: string | null, response: string) => void): void;
  FileReaderSync: new () => { readAsArrayBuffer(b: Blob): ArrayBuffer };
  postMessage(m: Message, transfer?: ArrayBuffer[]): void;
  onmessage: (e: MessageEvent<Job | ReadJob>) => void;
};

scope.onmessage = async ({ data }) => {
  try {
    const reader = new scope.FileReaderSync();
    // wasm_exec.js installed a stub; the runtime reads globalThis.fs when it starts.
    scope.fs = createFs(data.files, (b) => reader.readAsArrayBuffer(b));
    const go = new scope.Go();
    go.env = { HOME: "/home/browser" };
    const { instance } = await WebAssembly.instantiate(data.wasm, go.importObject);
    void go.run(instance).then(() => scope.postMessage({ type: "error", error: "o núcleo WASM encerrou (memória insuficiente?)" }));
    if ("read" in data) {
      const response = await new Promise<ReadResponse>((resolve, reject) =>
        scope.agentopsReadSession(JSON.stringify(data.read), (error, json) => (error ? reject(new Error(error)) : resolve(JSON.parse(json)))),
      );
      scope.postMessage({ type: "read", response });
      return;
    }
    // A state the core refuses is not an error: everything is read again.
    if (data.state) await new Promise<void>((resolve) => scope.agentopsLoadState(data.state!, () => resolve()));
    const responses: Response[] = [];
    const total = overall(data.files, data.runs);
    const report = (run: number, p?: CoreProgress) => scope.postMessage({ type: "progress", progress: total(run, p) });
    report(0); // core ready
    for (const [i, request] of data.runs.entries()) {
      responses.push(
        await new Promise<Response>((resolve, reject) =>
          scope.agentopsRun(
            JSON.stringify(request),
            (error, response) => (error ? reject(new Error(error)) : resolve(JSON.parse(response))),
            (json) => report(i, JSON.parse(json)),
          ),
        ),
      );
    }
    const state = data.remember
      ? await new Promise<Uint8Array<ArrayBuffer> | null>((resolve, reject) =>
          scope.agentopsSaveState((error, bytes) => (error ? reject(new Error(error)) : resolve(bytes))),
        )
      : null;
    scope.postMessage({ type: "done", responses, state }, state ? [state.buffer] : []);
  } catch (e) {
    scope.postMessage({ type: "error", error: e instanceof Error ? e.message : String(e) });
  }
};
