/* Pure Clean-screen arithmetic shared with the Clean screen. Plain script (no
   modules); works in the browser (window.CleanModel) and in Node tests. */
(function (root) {
  // summary works out the headline, disabled button label and the number of
  // ticked places. fmtSize is passed in so the screen's formatter stays the
  // single source of size text.
  function summary(items, off, headlineBytes, fmtSize) {
    const list = Array.isArray(items) ? items : [];
    const offSet = off instanceof Set ? off : new Set(Array.isArray(off) ? off : []);
    const on = list.filter((_, i) => !offSet.has(i));
    const allOn = on.length === list.length;
    const places = on.length;
    const total = headlineBytes;

    if (allOn) {
      // Everything ticked: keep Mole's Potential space headline.
      return {
        allOn: true,
        places,
        headline: total == null ? 'Cleanup size Unknown' : `${fmtSize(total)} can go`,
        button: 'Clean' + (total == null ? '' : ' ' + fmtSize(total))
      };
    }
    if (!on.length) {
      return { allOn: false, places, headline: 'Nothing selected', button: 'Clean' };
    }
    // Some unticked: sum only the ticked sections ("About", or "At least" when
    // any ticked section has an unknown size or is a lower bound).
    const known = on.reduce((n, c) => n + (c.bytes != null ? c.bytes : 0), 0);
    const hasUnknown = on.some(c => c.bytes == null);
    const hasAtLeast = on.some(c => c.atLeast);
    const lowerBound = hasUnknown || hasAtLeast;
    const headline = known > 0
      ? (lowerBound ? `At least ${fmtSize(known)} selected` : `About ${fmtSize(known)} selected`)
      : 'Unknown selected';
    const button = known > 0 ? (lowerBound ? `Clean at least ${fmtSize(known)}` : `Clean ${fmtSize(known)}`) : 'Clean';
    return { allOn: false, places, headline, button };
  }

  root.CleanModel = { summary };
  if (typeof module !== 'undefined' && module.exports) module.exports = { summary };
})(typeof window !== 'undefined' ? window : globalThis);
