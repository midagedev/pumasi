// A host as the Overview says it: its state, and what holds its memory and
// cores (runners by class, the machine's other use, its reserve, free).
import type { Host, Runner } from "./types.ts";

export type HostState = "ok" | "unreachable" | "closed" | "full";

export function hostState(h: Host): HostState {
  if (!h.reachable) return "unreachable";
  if (h.closed) return "closed";
  if ((h.freeMem ?? 1) <= 0 || (h.freeCpus ?? 1) <= 0.05) return "full";
  return "ok";
}

export interface Part { key: string; v: number; cls?: string }

/** memParts: the host's lendable memory, split; sums to total. */
export function memParts(h: Host, runners: Runner[]): { parts: Part[]; total: number } {
  const total = h.budgetMem || h.memBytes || 0;
  const byClass = new Map<string, number>();
  for (const r of runners) if (r.host === h.name) byClass.set(r.class, (byClass.get(r.class) || 0) + (r.heldMem || r.estMem || 0));
  const parts: Part[] = [...byClass.entries()].map(([cls, v]) => ({ key: "class", cls, v }));
  const held = parts.reduce((a, p) => a + p.v, 0);
  const other = Math.max(0, h.otherMem || 0);
  const reserve = Math.max(0, h.keepMem || 0);
  const free = Math.max(0, total - held - other - reserve);
  parts.push({ key: "other", v: other }, { key: "reserve", v: reserve }, { key: "free", v: free });
  return { parts, total: Math.max(total, held + other + reserve) };
}

/** cpuParts: the host's cores (shared ×cpuShare when so), split the same way. */
export function cpuParts(h: Host, runners: Runner[]): { parts: Part[]; total: number } {
  const total = (h.budgetCpus || h.cpus || 0) * (h.cpuShare || 1);
  const byClass = new Map<string, number>();
  for (const r of runners) if (r.host === h.name) byClass.set(r.class, (byClass.get(r.class) || 0) + (r.heldCpus || r.estCpus || 0));
  const parts: Part[] = [...byClass.entries()].map(([cls, v]) => ({ key: "class", cls, v }));
  const held = parts.reduce((a, p) => a + p.v, 0);
  const other = Math.max(0, h.otherCpus || 0);
  const free = Math.max(0, total - held - other);
  parts.push({ key: "other", v: other }, { key: "free", v: free });
  return { parts, total: Math.max(total, held + other) };
}
