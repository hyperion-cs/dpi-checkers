import assert from 'node:assert/strict';
import test from 'node:test';
import { planCompactColumns } from '../src/win98/tables/compact-columns.js';

test('keeps short header and provider names compact in a 2-column table', () => {
  const result = planCompactColumns({
    tableWidth: 350,
    flexibleCount: 1,
    columns: [
      { index: 0, headerWidth: 54, cellWidths: [72, 92, 60] },
    ],
  });
  assert.deepEqual(result, [
    { index: 0, headerCompact: true, cellCompact: [true, true, true] },
  ]);
});

test('wraps only oversized custom cells while keeping normal rows compact', () => {
  const result = planCompactColumns({
    tableWidth: 350,
    flexibleCount: 1,
    columns: [
      { index: 0, headerWidth: 54, cellWidths: [72, 320, 92] },
    ],
  });
  assert.deepEqual(result, [
    { index: 0, headerCompact: true, cellCompact: [true, false, true] },
  ]);
});

test('drops header compactness when every body cell is oversized', () => {
  const result = planCompactColumns({
    tableWidth: 350,
    flexibleCount: 1,
    columns: [
      { index: 0, headerWidth: 54, cellWidths: [300, 260] },
    ],
  });
  assert.deepEqual(result, [
    { index: 0, headerCompact: false, cellCompact: [false, false] },
  ]);
});

test('drops oversized cells while keeping short cells compact on narrow tables', () => {
  const result = planCompactColumns({
    tableWidth: 180,
    flexibleCount: 1,
    columns: [
      { index: 0, headerWidth: 50, cellWidths: [60, 75] },
    ],
  });
  // maxSingle = min(180 - 100, 180 * 0.4) = 72
  assert.deepEqual(result, [
    { index: 0, headerCompact: true, cellCompact: [true, false] },
  ]);
});

test('keeps all IPv4 compact columns at 680px and drops widest first for IPv6', () => {
  const ipv4 = planCompactColumns({
    tableWidth: 680,
    flexibleCount: 1,
    columns: [
      { index: 0, headerWidth: 24, cellWidths: [90, 95] },
      { index: 1, headerWidth: 46, cellWidths: [110, 108] },
      { index: 2, headerWidth: 26, cellWidths: [55, 62] },
      { index: 4, headerWidth: 28, cellWidths: [28, 30] },
    ],
  });
  assert.deepEqual(ipv4, [
    { index: 0, headerCompact: true, cellCompact: [true, true] },
    { index: 1, headerCompact: true, cellCompact: [true, true] },
    { index: 2, headerCompact: true, cellCompact: [true, true] },
    { index: 4, headerCompact: true, cellCompact: [true, true] },
  ]);

  // totalBudget = 680 - 238 = 442, maxSingle = 272
  // Demands: Loc=30, AS=62, Subnet=240, IP=250 -> 30+62+240=332 fits; +250=582 exceeds budget -> IP drops first.
  const ipv6 = planCompactColumns({
    tableWidth: 680,
    flexibleCount: 1,
    columns: [
      { index: 0, headerWidth: 24, cellWidths: [250, 220] },
      { index: 1, headerWidth: 46, cellWidths: [240, 210] },
      { index: 2, headerWidth: 26, cellWidths: [55, 62] },
      { index: 4, headerWidth: 28, cellWidths: [28, 30] },
    ],
  });
  assert.deepEqual(ipv6, [
    { index: 0, headerCompact: false, cellCompact: [false, false] },
    { index: 1, headerCompact: true, cellCompact: [true, true] },
    { index: 2, headerCompact: true, cellCompact: [true, true] },
    { index: 4, headerCompact: true, cellCompact: [true, true] },
  ]);
});

test('handles edge cases: zero width, empty cells, zero flexible columns, long header', () => {
  assert.deepEqual(planCompactColumns({
    tableWidth: 0,
    flexibleCount: 1,
    columns: [{ index: 0, headerWidth: 40, cellWidths: [50] }],
  }), [{ index: 0, headerCompact: false, cellCompact: [false] }]);

  assert.deepEqual(planCompactColumns({
    tableWidth: 300,
    flexibleCount: 1,
    columns: [{ index: 0, headerWidth: 50, cellWidths: [] }],
  }), [{ index: 0, headerCompact: true, cellCompact: [] }]);

  assert.deepEqual(planCompactColumns({
    tableWidth: 300,
    flexibleCount: 0,
    columns: [{ index: 0, headerWidth: 50, cellWidths: [250] }],
  }), [{ index: 0, headerCompact: true, cellCompact: [true] }]);

  // maxSingle = min(300 - 105, 120) = 120: headerWidth 140 exceeds maxSingle while body cell 60 stays compact
  assert.deepEqual(planCompactColumns({
    tableWidth: 300,
    flexibleCount: 1,
    columns: [{ index: 0, headerWidth: 140, cellWidths: [60] }],
  }), [{ index: 0, headerCompact: true, cellCompact: [true] }].map(item => ({ ...item, headerCompact: false })));
});
