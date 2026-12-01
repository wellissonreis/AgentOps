/// <reference types="node" />
import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { zip } from "./zip";

describe("zip", () => {
  it("is read by unzip, with UTF-8 names and contents", () => {
    const files = [{ name: "resumo.md", text: "# ação\n" }, { name: "conversas/2026-01-01-demo-ção-abcd.md", text: "x".repeat(100_000) }, { name: "vazio.md", text: "" }];
    const dir = mkdtempSync(path.join(tmpdir(), "agentops-zip-"));
    try {
      const out = path.join(dir, "a.zip");
      writeFileSync(out, zip(files, new Date(2026, 0, 2, 3, 4, 5)));
      execFileSync("unzip", ["-tqq", out]);
      execFileSync("unzip", ["-qq", out, "-d", path.join(dir, "x")], { env: { ...process.env, LANG: "C.UTF-8" } });
      const listed = execFileSync("python3", ["-I", "-c", "import sys,zipfile,json; z=zipfile.ZipFile(sys.argv[1]); print(json.dumps([[n, z.read(n).decode()] for n in z.namelist()]))", out], { maxBuffer: 1 << 24 });
      expect(JSON.parse(listed.toString())).toEqual(files.map((f) => [f.name, f.text]));
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});
