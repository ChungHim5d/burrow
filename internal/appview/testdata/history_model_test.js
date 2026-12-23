// Node test for frontend/public/history-model.js (synthetic data + Mole testdata only).
const assert = require('assert');
const fs = require('fs');
const path = require('path');

const modelSrc = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'frontend', 'public', 'history-model.js'), 'utf8');
const sandbox = {};
new Function('window', modelSrc)(sandbox);
const { summarize } = sandbox.HistoryModel;
assert.strictEqual(typeof summarize, 'function', 'HistoryModel.summarize missing');

const NOW = '2026-12-23';

// 1. Empty history (the real state on this PC): Math.min/max must not run on an empty list.
for (const input of [[], null, undefined, [{ started_at: 'not-a-date', actions: null }]]) {
  const r = summarize(input, NOW);
  assert.strictEqual(r.empty, true, 'empty input should set empty: true');
  assert.strictEqual(r.count, 0, 'empty count');
  assert.deepStrictEqual(r.ticks, [], 'no ticks built on empty history');
  assert.deepStrictEqual(r.months, [], 'no months built on empty history');
  assert.deepStrictEqual(r.rows, [], 'no rows on empty history');
  assert.ok(!Number.isFinite(r.start) || r.start === 0, 'start must not be Infinity/NaN from Math.min()');
}

// 2. Synthetic populated history.
const synthetic = [
  { command: 'clean', started_at: '2026-12-14 10:00:00', actions: { removed: 10, recycled: 2, uninstalled: 1, skipped: 3 } },
  { command: 'purge', started_at: '2026-12-01 09:00:00', actions: { removed: 4, recycled: 0, uninstalled: 0, skipped: 0 } }
];
const s = summarize(synthetic, NOW);
assert.strictEqual(s.empty, false);
assert.strictEqual(s.count, 2);
assert.strictEqual(s.total, 17, '13 + 4 items cleared');
assert.strictEqual(s.rows[0].cleared, 13);
assert.strictEqual(s.rows[0].skipped, 3);
assert.ok(s.ticks.every(t => !t.on || (Number.isFinite(t.height) && t.height >= 18 && t.height <= 150)));
assert.ok(s.months.every(m => m.left === null || (Number.isFinite(m.left) && m.left >= 0 && m.left <= 100)));

// 3. Synthetic nulls: counts unknown, no NaN/Infinity in the result.
const unknown = [
  { command: 'clean', started_at: '2026-12-02 00:00:00', actions: null },
  { command: 'clean', started_at: '2026-12-03 00:00:00', actions: { removed: null, recycled: 0, uninstalled: 0, skipped: null } }
];
const u = summarize(unknown, NOW);
assert.strictEqual(u.empty, false);
assert.strictEqual(u.total, null, 'unknown counts make the total Unknown');
assert.strictEqual(u.rows[0].cleared, null);
assert.strictEqual(u.rows[1].skipped, null);
assert.ok(u.ticks.every(t => !t.on && t.height === null));
assert.ok(!JSON.stringify(u).includes('NaN'));
assert.ok(!JSON.stringify(u).includes('Infinity'));

// 4. Generated Mole testdata (synthetic fixtures, not real history).
const historyJson = JSON.parse(fs.readFileSync(path.join(__dirname, '..', '..', 'mole', 'testdata', 'history.json'), 'utf8'));
const populated = summarize(historyJson.sessions, NOW);
assert.strictEqual(populated.empty, false);
assert.strictEqual(populated.count, 1);
assert.strictEqual(populated.rows[0].cleared, 1);
assert.strictEqual(populated.rows[0].skipped, 1);
assert.strictEqual(populated.total, 1);

const historyNull = JSON.parse(fs.readFileSync(path.join(__dirname, '..', '..', 'mole', 'testdata', 'history-null.json'), 'utf8'));
const nulls = summarize(historyNull.sessions, NOW);
assert.strictEqual(nulls.empty, false);
assert.strictEqual(nulls.count, 2);
assert.strictEqual(nulls.total, null);
assert.deepStrictEqual(nulls.rows.map(r => r.cleared), [null, null]);
assert.deepStrictEqual(nulls.rows.map(r => r.skipped), [null, null]);

console.log('history-model tests: PASS (empty guard, synthetic, history.json, history-null.json)');
