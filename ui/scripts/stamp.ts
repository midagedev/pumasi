// The stamp: a hash of the dashboard's sources, written beside the bundle
// as source.txt. A Go test (internal/controller/next_test.go) hashes the
// sources the same way and fails when they changed but the bundle was not
// built again: people build pumasi with Go alone, from the committed bundle.
//
// Every file under ui/ except node_modules and names starting with "."; in
// order of their path; each as "path\n" + sha256(content, CRLF as LF) + "\n".
import { createHash } from "node:crypto";
import { readdirSync, readFileSync } from "node:fs";
import { join, relative, sep } from "node:path";

export function sourceFiles(root: string): string[] {
  const out: string[] = [];
  const walk = (dir: string) => {
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      if (e.name.startsWith(".") || e.name === "node_modules") continue;
      const p = join(dir, e.name);
      if (e.isDirectory()) walk(p);
      else if (e.isFile()) out.push(relative(root, p).split(sep).join("/"));
    }
  };
  walk(root);
  return out.sort();
}

export function stamp(root: string): string {
  const all = createHash("sha256");
  for (const f of sourceFiles(root)) {
    const body = readFileSync(join(root, f)).toString("latin1").replace(/\r\n/g, "\n");
    all.update(f + "\n" + createHash("sha256").update(Buffer.from(body, "latin1")).digest("hex") + "\n");
  }
  return all.digest("hex");
}
