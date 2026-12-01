// Local preview of dist/. index.html is always revalidated, so a new build is
// picked up; everything under assets/ has its content hash in the name.
import { readFile } from "node:fs/promises";
import http from "node:http";
import path from "node:path";
import { fileURLToPath } from "node:url";

const dist = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../dist");
const types = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".wasm": "application/wasm" };
const port = Number(process.env.PORT ?? 8080);

http
  .createServer(async (req, res) => {
    const name = req.url.split("?")[0];
    const file = path.join(dist, path.normalize(name === "/" ? "/index.html" : name));
    try {
      if (req.method !== "GET" || !file.startsWith(dist + path.sep)) throw new Error("not served");
      const body = await readFile(file);
      res.writeHead(200, {
        "content-type": types[path.extname(file)] ?? "application/octet-stream",
        "cache-control": file.startsWith(path.join(dist, "assets") + path.sep) ? "public, max-age=31536000, immutable" : "no-store",
      });
      res.end(body);
    } catch {
      res.writeHead(404).end();
    }
  })
  .listen(port, "127.0.0.1", () => console.log(`http://127.0.0.1:${port}`));
