/* Pure history arithmetic shared with the History screen. Plain script (no
   modules); works in the browser (window.HistoryModel) and in Node tests. */
(function (root) {
  const DAY = 864e5;

  function validSession(s) {
    return s && typeof s.started_at === 'string' && /^\d{4}-\d{2}-\d{2}/.test(s.started_at) &&
      isFinite(Date.parse(s.started_at.slice(0, 10)));
  }

  function clearedItems(s) {
    const a = s.actions;
    if (!a) return null;
    const vals = [a.removed, a.recycled, a.uninstalled];
    if (vals.some(v => v == null)) return null;
    return vals.reduce((n, v) => n + v, 0);
  }

  function monthName(ms) {
    return new Date(ms).toLocaleDateString('en-GB', { month: 'long', timeZone: 'UTC' });
  }

  function emptyResult(now) {
    return {
      empty: true, sessions: [], total: null, count: 0, sinceMonth: '', start: 0, end: 0,
      days: 0, ticks: [], months: [], rows: []
    };
  }

  // summarize never calls Math.min/max on an empty list: with no usable
  // sessions (including the empty history on this PC) it returns empty: true.
  function summarize(sessions, now) {
    const S = (Array.isArray(sessions) ? sessions : []).filter(validSession);
    if (!S.length) return emptyResult(now);

    const day = s => Date.parse(s.started_at.slice(0, 10));
    const end = Date.parse(now);
    const endMs = isFinite(end) ? end : Date.now();
    const minDay = Math.min(...S.map(day));
    const start = Math.max(endMs - 89 * DAY, minDay - 6 * DAY);
    const days = Math.max(1, Math.round((endMs - start) / DAY) + 1);

    const counts = S.map(clearedItems);
    const known = counts.filter(v => v != null);
    const max = Math.max(1, ...known);
    const total = known.length === S.length ? known.reduce((n, v) => n + v, 0) : null;

    const byDay = {};
    S.forEach(s => {
      const v = clearedItems(s);
      if (v == null) return;
      const i = Math.round((day(s) - start) / DAY);
      byDay[i] = (byDay[i] || 0) + v;
    });

    const ticks = [];
    const months = [{ left: null, label: monthName(start) }];
    for (let i = 0; i < days; i++) {
      const d = new Date(start + i * DAY);
      const v = byDay[i];
      ticks.push(v ? { on: true, height: Math.max(18, Math.min(150, v / max * 150)) } : { on: false, height: null });
      if (d.getUTCDate() === 1 && i > 8 && i < days - 6) {
        months.push({ left: i / Math.max(1, days - 1) * 100, label: monthName(start + i * DAY) });
      }
    }

    const rows = S.map(s => ({
      dayMs: day(s),
      command: s.command,
      skipped: s.actions && s.actions.skipped != null ? s.actions.skipped : null,
      cleared: clearedItems(s)
    }));

    return {
      empty: false, sessions: S, total, count: S.length, sinceMonth: monthName(minDay),
      start, end: endMs, days, ticks, months, rows
    };
  }

  root.HistoryModel = { summarize };
  if (typeof module !== 'undefined' && module.exports) module.exports = { summarize };
})(typeof window !== 'undefined' ? window : globalThis);
