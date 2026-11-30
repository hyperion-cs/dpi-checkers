const minFlexibleShare = 0.35;
const minFlexibleColumnWidth = 100;
const maxSingleColumnShare = 0.4;

/**
 * Decides which candidate compact columns and individual cells can stay single-line
 * without starving flexible columns or overflowing narrow tables.
 */
export function planCompactColumns({ tableWidth, flexibleCount = 0, columns = [] }) {
  if (!(tableWidth > 0) || columns.length === 0) return columns.map(unfit);

  const minFlex = flexibleCount > 0
    ? Math.max(tableWidth * minFlexibleShare, flexibleCount * minFlexibleColumnWidth)
    : 0;
  const totalBudget = Math.max(0, tableWidth - minFlex);
  const maxSingle = flexibleCount > 0 ? Math.min(totalBudget, tableWidth * maxSingleColumnShare) : tableWidth;

  const candidates = columns.map(({ index, headerWidth = 0, cellWidths = [] }) => {
    const cellCompact = cellWidths.map(w => w <= maxSingle);
    const hasCompactBody = cellWidths.length === 0 || cellCompact.some(Boolean);
    const headerCompact = hasCompactBody && headerWidth <= maxSingle;
    if (!hasCompactBody) return { ...unfit({ index, cellWidths }), demand: 0 };

    let demand = headerCompact ? headerWidth : 0;
    for (let i = 0; i < cellWidths.length; i++) {
      if (cellCompact[i] && cellWidths[i] > demand) demand = cellWidths[i];
    }
    return { index, demand, headerCompact, cellCompact };
  });

  const accepted = new Set();
  let used = 0;
  for (const item of candidates
    .map((candidate, pos) => ({ ...candidate, pos }))
    .filter(({ demand }) => demand > 0)
    .sort((a, b) => a.demand - b.demand || a.pos - b.pos)) {
    if (used + item.demand <= totalBudget) {
      used += item.demand;
      accepted.add(item.pos);
    }
  }

  return candidates.map(({ index, demand, headerCompact, cellCompact }, pos) =>
    demand > 0 && accepted.has(pos)
      ? { index, headerCompact, cellCompact }
      : unfit({ index, cellWidths: cellCompact }));
}

const unfit = ({ index, cellWidths = [] }) => ({
  index,
  headerCompact: false,
  cellCompact: cellWidths.map(() => false),
});
