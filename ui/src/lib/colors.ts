// A color per class, kept by the order the controller lists its classes:
// muted hues that read on both themes and stay apart from the result colors.
export const CLASS_COLORS = ["#4f7cac", "#c98a3c", "#6a9c5b", "#9b6fa6", "#4b9e9a", "#b8a03a", "#b45f5f", "#7d7a73", "#5d6fd0", "#a3775a", "#3f8f6e", "#c27497"];

export function classColors(names: string[]): Record<string, string> {
  const out: Record<string, string> = {};
  names.forEach((n, i) => (out[n] = CLASS_COLORS[i % CLASS_COLORS.length]));
  return out;
}

export const colorOf = (cs: Record<string, string>, name: string): string => cs[name] || "#8a8a8a";
