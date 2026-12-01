// Paths in Windows logs use Windows comparison rules even in a Linux browser.
export const isWindowsPath = (raw: string): boolean =>
  /^[a-z]:[\\/]/i.test(raw) || /^[\\/]{2}[^\\/]+[\\/][^\\/]+/.test(raw);

export function rootKey(raw: string): string {
  if (isWindowsPath(raw)) {
    const slash = raw.replace(/\\/g, "/").toLowerCase();
    const prefix = slash.startsWith("//") ? "//" : "";
    return prefix + slash.slice(prefix.length).split("/").filter((part) => part && part !== ".").join("/");
  }
  return raw.replace(/(?<=.)\/+$/, "");
}

export function rootContains(root: string, dir: string): boolean {
  const r = rootKey(root);
  const d = isWindowsPath(root) ? rootKey(dir) : dir;
  return d === r || d.startsWith(`${r}/`);
}
