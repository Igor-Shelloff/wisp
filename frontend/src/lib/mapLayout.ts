export const MAP_LIMIT = 6;
export const CX = 50;
export const CY = 48;

export function layoutNodes(count: number, people: number) {
  const upper = Math.min(3, Math.max(count - 3, people || Math.floor(count / 2)));
  return Array.from({ length: count }, (_, i) => {
    const top = i < upper;
    const n = top ? upper : count - upper;
    const index = top ? i : i - upper;
    const x = n === 1 ? 50 : n === 2 ? 22 + index * 56 : 17 + index * 33;
    const y = top ? (n === 3 && index === 1 ? 13 : 20) : (n === 3 && index !== 1 ? 71 : 77);
    return { x, y, width: n === 1 ? 78 : n === 2 ? 42 : 32, solo: n === 1 };
  });
}
