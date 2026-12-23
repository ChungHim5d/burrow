/* Liquid glass: bends the background near the edges of every .glass element.
   Usage: Glass.attach(rootElement) after rendering. Chromium / WebView2 only;
   without it the CSS falls back to frosted glass. Filters are cached by size. */
(function () {
  const NS = 'http://www.w3.org/2000/svg';
  const defs = document.createElementNS(NS, 'svg');
  defs.setAttribute('width', 0); defs.setAttribute('height', 0); defs.setAttribute('aria-hidden', 'true');
  defs.style.position = 'absolute';
  const cache = new Map();

  // Red = sideways shift, green = up/down shift, 128 = no shift.
  function map(w, h, r, bezel) {
    const k = Math.min(1, 420 / Math.max(w, h)), W = Math.max(2, Math.round(w * k)), H = Math.max(2, Math.round(h * k));
    const c = document.createElement('canvas'); c.width = W; c.height = H;
    const g = c.getContext('2d'), img = g.createImageData(W, H), d = img.data;
    for (let y = 0; y < H; y++) for (let x = 0; x < W; x++) {
      const px = (x + .5) / k - w / 2, py = (y + .5) / k - h / 2;
      const qx = Math.abs(px) - (w / 2 - r), qy = Math.abs(py) - (h / 2 - r);
      const ox = Math.max(qx, 0), oy = Math.max(qy, 0), len = Math.hypot(ox, oy);
      const depth = r - len - Math.min(Math.max(qx, qy), 0);          // distance in from the edge
      let nx, ny;                                                      // outward direction
      if (len > 0) { nx = ox / len; ny = oy / len; } else if (qx > qy) { nx = 1; ny = 0; } else { nx = 0; ny = 1; }
      const t = Math.min(1, Math.max(0, depth / bezel)), s = 1 - Math.sqrt(1 - (1 - t) * (1 - t)); // round lens edge
      const i = (y * W + x) * 4;
      d[i] = 128 - Math.sign(px) * nx * s * 127; d[i + 1] = 128 - Math.sign(py) * ny * s * 127; d[i + 2] = 128; d[i + 3] = 255;
    }
    g.putImageData(img, 0, 0);
    return c.toDataURL();
  }
  function el(name, attrs) { const e = document.createElementNS(NS, name); for (const a in attrs) e.setAttribute(a, attrs[a]); return e; }
  function lens(w, h, r) {
    const key = w + 'x' + h + 'r' + r;
    if (cache.has(key)) return cache.get(key);
    if (cache.size > 40) { cache.clear(); defs.replaceChildren(); }
    const id = 'lens-' + key, bezel = Math.min(r, 30, h / 2), box = { x: 0, y: 0, width: w, height: h };
    const f = el('filter', { id, filterUnits: 'userSpaceOnUse', 'color-interpolation-filters': 'sRGB', ...box });
    f.append(el('feImage', { href: map(w, h, r, bezel), preserveAspectRatio: 'none', result: 'map', ...box }),
      el('feDisplacementMap', { in: 'SourceGraphic', in2: 'map', scale: Math.round(bezel * 2.4), xChannelSelector: 'R', yChannelSelector: 'G' }));
    defs.append(f); cache.set(key, id);
    return id;
  }
  function apply(e) {
    const w = e.offsetWidth, h = e.offsetHeight; if (w < 8 || h < 8) return;
    const r = Math.min(parseFloat(getComputedStyle(e).borderTopLeftRadius) || 0, w / 2, h / 2);
    e.style.setProperty('--lens', `url(#${lens(w, h, Math.max(4, Math.round(r)))})`);
  }
  const seen = new ResizeObserver(list => list.forEach(x => apply(x.target)));
  window.Glass = { attach(root) { if (!defs.isConnected) document.body.prepend(defs); root.querySelectorAll('.glass').forEach(e => seen.observe(e)); } };
})();
