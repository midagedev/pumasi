// Writes go to the controller's priority API (expedite, mode, rules). A
// controller without it answers 404/405 with no JSON: then the panel shows
// the same as a command to type. Without a dashboardToken the controller
// takes a write from its own machine only; with one, every write must send
// it, this machine's too (a tunnel or a proxy arrives from loopback). A
// refusal is {"ok":false,"error":…}. In a host page's frame (?embed=1) the
// host's proxy sets who writes and the token and drops what the browser
// sends: no fields there, and a refusal shows the controller's own words.
import { API, atParam, data } from "./data.svelte.ts";

export const loopback = ["127.0.0.1", "localhost", "::1", "[::1]"].includes(location.hostname);
export const embedded = () => document.documentElement.classList.contains("embed");

/** auth: a write was refused for want of the token (show the field everywhere), and what is kept. */
export const auth = $state({ asked: false, token: read(sessionStorage, "pumasi.token"), writer: read(localStorage, "pumasi.user") });
function read(st: Storage, k: string) {
  try { return st.getItem(k) || ""; } catch { return ""; }
}
export function keepToken(v: string) {
  auth.token = v;
  try { sessionStorage.setItem("pumasi.token", v); } catch { /* this page only */ }
}
export function keepWriter(v: string) {
  auth.writer = v.trim();
  try { localStorage.setItem("pumasi.user", auth.writer); } catch { /* not kept */ }
}

export type Answer = { ok: boolean; status: number; missing?: boolean; error?: string; data?: any }; // eslint-disable-line @typescript-eslint/no-explicit-any

export async function write(method: string, path: string, body?: unknown): Promise<Answer> {
  const r = await send(method, path, body);
  if (r.status === 401) auth.asked = true;
  return r;
}

async function send(method: string, path: string, body?: unknown): Promise<Answer> {
  // a controller that does not list the priority API has none: say so without asking
  if (!(data.state?.api || []).includes("priority")) return { ok: false, status: 404, missing: true, error: "no such API" };
  // the change is recorded as made by "web [name@]address"
  const headers: Record<string, string> = { "Content-Type": "application/json", "X-Pumasi-Client": "web" };
  if (auth.token && !embedded()) headers.Authorization = "Bearer " + auth.token;
  if (auth.writer && !embedded()) headers["X-Pumasi-User"] = auth.writer;
  let r: Response;
  try {
    // a demo pinned with ?at= is asked about that same moment
    r = await fetch(API + path + atParam(path.includes("?") ? "&" : "?"), { method, headers, body: body ? JSON.stringify(body) : undefined });
  } catch {
    return { ok: false, status: 0, error: "the controller did not answer" };
  }
  let d: any = null; // eslint-disable-line @typescript-eslint/no-explicit-any
  try { d = await r.json(); } catch { /* not JSON: a server without this API */ }
  if (r.ok) return { ok: true, status: r.status, data: d };
  const missing = (r.status === 404 || r.status === 405 || r.status === 501) && !(d && d.error);
  return { ok: false, status: r.status, missing, error: (d && (d.error || d.note)) || r.statusText || "refused" };
}
