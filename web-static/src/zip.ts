// A zip archive without compression: enough for a few Markdown files and with
// nothing to download or bundle.
const table = Uint32Array.from({ length: 256 }, (_, n) => {
  for (let k = 0; k < 8; k++) n = n & 1 ? 0xedb88320 ^ (n >>> 1) : n >>> 1;
  return n >>> 0;
});

function crc32(data: Uint8Array) {
  let crc = 0xffffffff;
  for (let i = 0; i < data.length; i++) crc = table[(crc ^ data[i]) & 0xff] ^ (crc >>> 8);
  return (crc ^ 0xffffffff) >>> 0;
}

/** Little-endian fields: [bytes, value]. */
function record(...fields: [2 | 4, number][]) {
  const out = new Uint8Array(fields.reduce((n, [size]) => n + size, 0));
  const view = new DataView(out.buffer);
  let at = 0;
  for (const [size, v] of fields) {
    if (size === 2) view.setUint16(at, v, true);
    else view.setUint32(at, v, true);
    at += size;
  }
  return out;
}

export function zip(files: { name: string; text: string }[], now = new Date()): Uint8Array<ArrayBuffer> {
  const encoder = new TextEncoder();
  const date = ((now.getFullYear() - 1980) << 9) | ((now.getMonth() + 1) << 5) | now.getDate();
  const clock = (now.getHours() << 11) | (now.getMinutes() << 5) | (now.getSeconds() >> 1);
  const body: Uint8Array[] = [];
  const directory: Uint8Array[] = [];
  let offset = 0;
  for (const file of files) {
    const name = encoder.encode(file.name);
    const data = encoder.encode(file.text);
    // From "version needed" to "extra length"; 0x800: the name is UTF-8.
    const common: [2 | 4, number][] = [[2, 20], [2, 0x800], [2, 0], [2, clock], [2, date], [4, crc32(data)], [4, data.length], [4, data.length], [2, name.length], [2, 0]];
    body.push(record([4, 0x04034b50], ...common), name, data);
    directory.push(record([4, 0x02014b50], [2, 20], ...common, [2, 0], [2, 0], [2, 0], [4, 0], [4, offset]), name);
    offset += 30 + name.length + data.length;
  }
  const size = directory.reduce((n, part) => n + part.length, 0);
  // Without zip64: at most 65,535 files and 4 GB, far above the limits of the export.
  const end = record([4, 0x06054b50], [2, 0], [2, 0], [2, files.length], [2, files.length], [4, size], [4, offset], [2, 0]);
  const parts = [...body, ...directory, end];
  const out = new Uint8Array(offset + size + end.length);
  parts.reduce((at, part) => (out.set(part, at), at + part.length), 0);
  return out;
}
