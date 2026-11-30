// Where a run's stations stand: a column per depth, in the order the
// server gives (needs first, then as written), after the entrance when jobs
// wait. Edges run from the right of a need to the left of what needs it.
import type { Line, Station } from "./types.ts";

export interface Geometry { w: number; h: number; gx: number; gy: number; entrance: number }
export interface Box { x: number; y: number; w: number; h: number; s: Station }
export interface Edge { from: string; to: string; x1: number; y1: number; x2: number; y2: number }
export interface Layout { boxes: Map<string, Box>; edges: Edge[]; width: number; height: number; entrance: { x: number; y: number; w: number; h: number } | null }

export const FOLDED: Geometry = { w: 120, h: 22, gx: 24, gy: 5, entrance: 34 };
export const OPEN: Geometry = { w: 176, h: 46, gx: 36, gy: 8, entrance: 76 };

export function lineLayout(line: Pick<Line, "stations" | "waiting">, g: Geometry): Layout {
  const stations = line.stations || [];
  const depths = [...new Set(stations.map((s) => s.depth || 0))].sort((a, b) => a - b);
  const col = new Map(depths.map((d, i) => [d, i]));
  const x0 = line.waiting > 0 ? g.entrance + g.gx : 0;
  const rows = new Map<number, number>();
  const boxes = new Map<string, Box>();
  for (const s of stations) {
    const c = col.get(s.depth || 0) || 0;
    const r = rows.get(c) || 0;
    rows.set(c, r + 1);
    boxes.set(s.id, { x: x0 + c * (g.w + g.gx), y: r * (g.h + g.gy), w: g.w, h: g.h, s });
  }
  const tall = Math.max(1, ...rows.values());
  const height = tall * (g.h + g.gy) - g.gy;
  const edges: Edge[] = [];
  for (const s of stations) {
    const to = boxes.get(s.id)!;
    for (const n of s.needs || []) {
      const from = boxes.get(n);
      if (!from) continue;
      edges.push({ from: n, to: s.id, x1: from.x + from.w, y1: from.y + from.h / 2, x2: to.x, y2: to.y + to.h / 2 });
    }
  }
  const width = x0 + Math.max(1, depths.length) * (g.w + g.gx) - g.gx;
  return { boxes, edges, width, height, entrance: x0 > 0 ? { x: 0, y: 0, w: g.entrance, h: g.h } : null };
}

/** offPumasi: every job of the station that had a runner had one pumasi did not start. */
export function offPumasi(s: Station): boolean {
  const ran = (s.jobs || []).filter((j) => j.runner);
  return ran.length > 0 && ran.every((j) => !j.pumasi);
}

export const DONE = new Set(["success", "failure", "cancelled", "skipped", "notrun"]);
