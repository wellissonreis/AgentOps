// Only the expected log files are ever opened: everything else in a selected
// folder (credentials, settings, history) is ignored by its path, unread.
import type { Provider } from "./types";

export interface Match {
  provider: Provider;
  /** Folder holding projects/ or sessions/; tells accounts apart. */
  group: string;
  /** Path under projects/ (Claude) or sessions/ (Codex). */
  rel: string;
}

/** path is relative to the selection and starts with the chosen folder name. */
export function classify(path: string): Match | null {
  const parts = path.split("/").filter(Boolean);
  const name = parts.at(-1) ?? "";
  if (!name.endsWith(".jsonl") || parts.includes("..")) return null;

  if (name.startsWith("rollout-")) {
    const at = parts.lastIndexOf("sessions");
    // Without "sessions" in the path, only the YYYY/MM/DD folders inside it.
    if (at < 0 && !(parts.length > 1 && parts.slice(0, -1).every((p) => /^\d{2}(\d{2})?$/.test(p)))) return null;
    return { provider: "codex", group: parts.slice(0, Math.max(at, 0)).join("/"), rel: parts.slice(at + 1).join("/") };
  }

  const at = parts.lastIndexOf("projects");
  const tail = parts.slice(at + 1);
  // Without "projects" in the path, only an encoded project folder itself.
  if (at < 0 && !tail[0]?.startsWith("-")) return null;
  const session = tail.length === 2;
  const subagent = tail.length === 4 && tail[2] === "subagents" && name.startsWith("agent-");
  if (!session && !subagent) return null;
  return { provider: "claude", group: parts.slice(0, Math.max(at, 0)).join("/"), rel: tail.join("/") };
}
