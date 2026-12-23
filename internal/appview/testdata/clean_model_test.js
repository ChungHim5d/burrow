// Node test for frontend/public/clean-model.js (synthetic data only).
const assert = require('assert');
const fs = require('fs');
const path = require('path');

const modelSrc = fs.readFileSync(path.join(__dirname, '..', '..', '..', 'frontend', 'public', 'clean-model.js'), 'utf8');
const sandbox = {};
new Function('window', modelSrc)(sandbox);
const { summary } = sandbox.CleanModel;
assert.strictEqual(typeof summary, 'function', 'CleanModel.summary missing');

const GB = 1024 ** 3;
const fmt = b => (b / GB).toFixed(1) + ' GB';
const offOf = (...idx) => new Set(idx);

// 1. Five sections, all ticked: Mole's Potential space headline and button.
const items = [
  { name: 'A', bytes: 1.0 * GB },
  { name: 'B', bytes: 0.8 * GB },
  { name: 'C', bytes: 0.5 * GB },
  { name: 'D', bytes: 0.4 * GB },
  { name: 'E', bytes: 0.2 * GB }
];
let r = summary(items, offOf(), 2.9 * GB, fmt);
assert.strictEqual(r.allOn, true);
assert.strictEqual(r.places, 5);
assert.strictEqual(r.headline, '2.9 GB can go');
assert.strictEqual(r.button, 'Clean 2.9 GB');

// 2. One section unticked: places counts only ticked ones; sum excludes it.
r = summary(items, offOf(0), 2.9 * GB, fmt);
assert.strictEqual(r.allOn, false);
assert.strictEqual(r.places, 4, 'unticked section must not count as a place');
assert.strictEqual(r.headline, 'About 1.9 GB selected');
assert.strictEqual(r.button, 'Clean 1.9 GB');
assert.ok(!/selected/i.test(r.button), 'button must not say selected');

// 3. Lower-bound section ticked: "At least" in headline and button, no "selected" in button.
const withAtLeast = items.map(c => Object.assign({}, c));
withAtLeast[1].atLeast = true;
r = summary(withAtLeast, offOf(0), 2.9 * GB, fmt);
assert.strictEqual(r.places, 4);
assert.strictEqual(r.headline, 'At least 1.9 GB selected');
assert.strictEqual(r.button, 'Clean at least 1.9 GB');
assert.ok(!/selected/i.test(r.button));

// 4. Unknown-size section ticked also lowers the bound to "At least".
const withUnknown = items.map(c => Object.assign({}, c));
withUnknown[2].bytes = null;
r = summary(withUnknown, offOf(0), 2.9 * GB, fmt);
assert.strictEqual(r.places, 4);
assert.strictEqual(r.headline, 'At least 1.4 GB selected');
assert.strictEqual(r.button, 'Clean at least 1.4 GB');
assert.ok(!/selected/i.test(r.button));

// 5. Unticking the unknown section gives a plain "About" estimate again.
r = summary(withUnknown, offOf(0, 2), 2.9 * GB, fmt);
assert.strictEqual(r.places, 3);
assert.strictEqual(r.headline, 'About 1.4 GB selected');
assert.strictEqual(r.button, 'Clean 1.4 GB');

// 6. Nothing ticked: zero places, plain Clean button.
r = summary(items, offOf(0, 1, 2, 3, 4), 2.9 * GB, fmt);
assert.strictEqual(r.places, 0);
assert.strictEqual(r.headline, 'Nothing selected');
assert.strictEqual(r.button, 'Clean');

// 7. Only an unknown-size section ticked: Unknown, plain Clean button.
const onlyUnknown = [{ name: 'X', bytes: null }];
r = summary(onlyUnknown, offOf(), null, fmt);
// all ticked with null headline: Unknown total
assert.strictEqual(r.places, 1);
assert.strictEqual(r.headline, 'Cleanup size Unknown');
assert.strictEqual(r.button, 'Clean');
r = summary([{ name: 'X', bytes: null }, { name: 'Y', bytes: 1 * GB }], offOf(1), 1 * GB, fmt);
assert.strictEqual(r.places, 1);
assert.strictEqual(r.headline, 'Unknown selected');
assert.strictEqual(r.button, 'Clean');

// 8. Empty / missing input does not throw.
r = summary([], offOf(), null, fmt);
assert.strictEqual(r.places, 0);
assert.strictEqual(r.button, 'Clean');
r = summary(null, null, null, fmt);
assert.strictEqual(r.places, 0);

console.log('clean-model tests: PASS (places, button labels, about/at-least, none ticked, nulls)');
