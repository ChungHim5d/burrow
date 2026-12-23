/* Window controls for the frameless Wails window: min, max, quit. */
(function () {
  document.addEventListener('click', e => {
    const b = e.target.closest('.winbtns button[data-do]'); if (!b) return;
    const r = window.runtime; if (!r) return;
    const d = b.dataset.do;
    if (d === 'min') r.WindowMinimise();
    else if (d === 'max') r.WindowToggleMaximise();
    else if (d === 'quit') r.Quit();
  });
})();
