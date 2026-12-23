/* Burrow frontend: draws the five screens from D, which is filled by the Go backend.
   URL options for testing: ?section=disk  ?theme=dark  ?state=loading|error|missing|empty */
(function () {
  const $ = s => document.querySelector(s), q = new URLSearchParams(location.search);
  const SECTIONS = ['Status', 'Clean', 'Disk', 'Apps', 'History'];
  const BACKEND = window.go && window.go.main && window.go.main.App;
  const call = (name, ...args) => {
    if (!BACKEND || !BACKEND[name]) return Promise.reject(new Error('The backend is not connected.'));
    return BACKEND[name](...args);
  };
  const secParam = (q.get('section') || '').toLowerCase();
  const ALL_SECTIONS = [...SECTIONS.map(s => s.toLowerCase()), 'settings'];
  const ui = {
    section: ALL_SECTIONS.includes(secParam) ? secParam : 'status',
    off: new Set(), cleanOpen: new Set(), folder: null, app: null, search: '', appListScroll: 0, appError: '', notice: '',
    pickerOpen: false, resetConfirm: false, settingsMessage: '', settingsError: ''
  };

  // No sample data lives here: everything starts empty until the backend answers.
  const D = {
    now: '', actions: { clean: false, uninstall: false }, update: null,
    disabled: {}, checkMessage: '', checking: false, updateBusy: false, updateProgress: '', updateMessage: '',
    status: null, recent: { cpu: [], memory: [], network: [] }, drives: [],
    settings: { theme: 'system', glass: true, start: 'status', defaultDrive: 'C', dailyCheck: true },
    settingsInfo: null,
    clean: [], cleanHeadline: { bytes: null, items: null }, cleanPlaces: 0,
    drive: { path: 'C:\\', total: null, free: null },
    disk: {
      scanning: false, kind: '', targetName: '', startedAt: 0, error: '', cancelled: false, missing: false,
      hasScan: false, scannedAt: 0, path: 'C:\\', name: 'C:', scanStatus: '', partial: false, unscanned: null,
      totalSize: null, entries: [], breadcrumb: [], canBack: false,
      drives: [], target: null, notice: '', canAutoScan: false
    },
    analyze: {}, biggestFiles: {}, apps: [], history: { sessions: [] }, debug: false,
    appsScan: { scanning: false, startedAt: 0, error: '', missing: false, cancelled: false, hasList: false, scannedAt: 0, fromCache: false },
    load: {
      status: { state: 'idle', error: '' }, clean: { state: 'idle', error: '' }, disk: { state: 'idle', error: '' },
      apps: { state: 'idle', error: '' }, history: { state: 'idle', error: '' }
    }
  };

  // Names and paths come from the PC, so always escape them.
  const esc = v => String(v ?? '').replace(/[&<>"']/g, c => '&#' + c.charCodeAt(0) + ';');
  const size = b => b == null ? 'Unknown' : b >= 1024 ** 4 ? (b / 1024 ** 4).toFixed(1) + ' TB' : b >= 1024 ** 3 ? +(b / 1024 ** 3).toFixed(b < 10 * 1024 ** 3 ? 1 : 0) + ' GB' : b >= 1024 ** 2 ? Math.round(b / 1024 ** 2) + ' MB' : Math.ceil(b / 1024) + ' KB';
  const sum = (a, f) => a.reduce((n, x) => n + f(x), 0);
  const sleep = ms => new Promise(r => setTimeout(r, ms));
  const errText = e => {
    if (!e) return 'Something went wrong.';
    let s = typeof e === 'string' ? e : (e.message || String(e));
    s = s.replace(/^Error:\s*/, '');
    return s || 'Something went wrong.';
  };
  // Console errors go to the backend log file when BURROW_LOG_FILE is set.
  const jsLog = (tag, msg) => {
    try {
      const raw = window.go && window.go.main && window.go.main.App;
      if (raw && raw.LogFrontend) Promise.resolve(raw.LogFrontend(tag + ': ' + msg)).catch(() => {});
    } catch (e) { /* logging must never break the screen */ }
  };
  window.addEventListener('error', e => jsLog('error', `${e.message} @ ${e.filename || '?'}:${e.lineno || 0}:${e.colno || 0}`));
  window.addEventListener('unhandledrejection', e => jsLog('unhandledrejection', String((e.reason && (e.reason.stack || e.reason.message)) || e.reason)));
  const origConsoleError = console.error;
  console.error = function (...args) {
    try { jsLog('console.error', args.map(x => x && x.stack ? x.stack : String(x)).join(' ')); } catch (e) {}
    return origConsoleError.apply(console, args);
  };
  // ----- Icons: real icons come from Go by app id or status process, never by path.
  // A letter tile (deterministic colour from the id) shows until the PNG arrives.
  const IC = { res: {}, pending: {}, meta: {}, queue: [], active: 0 };
  const fnv1a = str => {
    let h = 2166136261;
    const bytes = new TextEncoder().encode(String(str ?? ''));
    for (const b of bytes) { h ^= b; h = Math.imul(h, 16777619) >>> 0; }
    return h >>> 0;
  };
  const tileColor = seed => `hsl(${fnv1a(seed) % 360} 42% 42%)`;
  const firstLetter = name => {
    const m = String(name || '').trim().match(/[\p{L}\p{N}]/u);
    return m ? m[0].toUpperCase() : '?';
  };
  const icoResultHtml = (r, px, name, seed) => {
    if (r && r.kind === 'png' && r.dataUrl) return `<img class="ico-img" src="${esc(r.dataUrl)}" alt="" draggable="false">`;
    const letter = (r && r.letter) || firstLetter(name);
    const color = (r && r.color) || tileColor(seed);
    return `<span class="ico-tile" style="background:${esc(color)}">${esc(letter)}</span>`;
  };
  const icoSlot = (kind, key, px, css, name, extra = '') => {
    const k = `${kind}:${key}@${px}`;
    const seed = kind === 'app' ? key : name;
    return `<span class="ico-slot s${css} ico-${kind}" data-ico-slot="${esc(k)}" data-ico-kind="${kind}" data-ico-key="${esc(key)}" data-ico-size="${px}" data-ico-name="${esc(name)}"${extra}>${icoResultHtml(IC.res[k], px, name, seed)}</span>`;
  };
  const iconVisible = el => {
    const r = el.getBoundingClientRect();
    if (!r.width && !r.height) return false;
    const host = el.closest('.applist');
    if (host) {
      const b = host.getBoundingClientRect();
      return r.bottom > b.top && r.top < b.bottom && r.right > b.left && r.left < b.right;
    }
    return r.bottom > 0 && r.top < window.innerHeight && r.right > 0 && r.left < window.innerWidth;
  };
  function applyIcon(k) {
    const r = IC.res[k];
    if (!r) return;
    document.querySelectorAll(`[data-ico-slot="${CSS.escape(k)}"]`).forEach(el => {
      const kind = el.dataset.icoKind, key = el.dataset.icoKey, name = el.dataset.icoName;
      el.innerHTML = icoResultHtml(r, +el.dataset.icoSize, name, kind === 'app' ? key : name);
    });
  }
  function pumpIcons() {
    while (IC.active < 4 && IC.queue.length) {
      const k = IC.queue.shift();
      if (IC.res[k]) { IC.pending[k] = false; applyIcon(k); continue; }
      const m = IC.meta[k];
      if (!m) { IC.pending[k] = false; continue; }
      IC.active++;
      const req = m.kind === 'app'
        ? call('GetAppIcon', m.key, m.px)
        : call('GetProcessIcon', m.pid, m.key);
      Promise.resolve(req).then(r => { IC.res[k] = (r && r.kind) ? r : { kind: 'none' }; })
        .catch(() => { IC.res[k] = { kind: 'none' }; })
        .finally(() => { IC.pending[k] = false; IC.active--; applyIcon(k); pumpIcons(); });
    }
  }
  // Only asks for icons of slots that are on screen right now. The request is
  // tied to the slot key (not the DOM node), so a redraw while loading is fine.
  function hydrateIcons() {
    if (!BACKEND || !BACKEND.GetAppIcon) return;
    document.querySelectorAll('[data-ico-slot]').forEach(el => {
      const k = el.dataset.icoSlot;
      if (IC.res[k] || IC.pending[k]) return;
      if (!iconVisible(el)) return;
      IC.pending[k] = true;
      IC.meta[k] = {
        kind: el.dataset.icoKind, key: el.dataset.icoKey, px: +el.dataset.icoSize,
        name: el.dataset.icoName, pid: +(el.dataset.icoPid || 0)
      };
      IC.queue.push(k);
    });
    pumpIcons();
  }
  document.addEventListener('error', e => {
    const img = e.target;
    if (!img || !img.classList || !img.classList.contains('ico-img')) return;
    const slot = img.closest('[data-ico-slot]');
    if (!slot) return;
    const k = slot.dataset.icoSlot, kind = slot.dataset.icoKind, key = slot.dataset.icoKey, name = slot.dataset.icoName;
    IC.res[k] = { kind: 'letter', letter: firstLetter(name), color: tileColor(kind === 'app' ? key : name) };
    applyIcon(k);
  }, true);
  const head = (title, text, right = '') => `<header class="head"><div><h1>${esc(title)}</h1><p>${esc(text)}</p></div>${right}</header>`;
  const btn = (label, action, cls = '', off = false, id = '') => `<button class="glass btn ${cls}" ${id ? `id="${id}"` : ''} data-do="${action}" ${off ? 'disabled' : ''}>${esc(label)}</button>`;
  const bar = pct => `<div class="bar"><i style="width:${Math.max(0, Math.min(100, pct))}%"></i></div>`;
  const elapsed = start => `<span class="mut small num" data-elapsed="${start || 0}">Elapsed 0:00</span>`;
  const elapsedShort = start => `<span class="num" data-elapsed-short="${start || 0}">0:00</span>`;

  function spark(values) {
    const v = (values || []).slice();
    if (!v.length) return `<svg viewBox="0 0 100 40" preserveAspectRatio="none" aria-hidden="true"></svg>`;
    if (v.length === 1) v.push(v[0]);
    const lo = Math.min(...v), hi = Math.max(...v), r = Math.max(hi - lo, 4);
    return `<svg viewBox="0 0 100 40" preserveAspectRatio="none" aria-hidden="true"><polyline points="${v.map((x, i) => `${i / (v.length - 1) * 100},${36 - (x - lo) / r * 32}`).join(' ')}"/></svg>`;
  }

  const fmtWhen = ms => {
    const d = new Date(ms), now = new Date();
    const t = d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });
    return d.toDateString() === now.toDateString() ? t : d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' }) + ', ' + t;
  };
  const fmtWhenLong = ms => {
    const d = new Date(ms), now = new Date();
    const t = d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });
    return d.toDateString() === now.toDateString() ? 'today at ' + t : d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' }) + ' at ' + t;
  };
  const TYPES = { windows: 'Windows drive', fixed: 'Fixed drive', usb: 'USB drive', network: 'Network drive' };
  const TAGS = { windows: 'Windows', fixed: 'Fixed', usb: 'USB', network: 'Network' };
  const INFO = '<svg viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="6.5"/><path d="M8 7.2v4M8 4.8v.1"/></svg>';
  const usedPct = d => d.total != null && d.free != null && d.total > 0 ? (d.total - d.free) / d.total * 100 : 0;

  function diskParts() {
    const k = D.disk, entries = k.entries || [];
    const sized = entries.filter(e => e.size != null).sort((a, b) => b.size - a.size);
    const used = sum(sized, e => e.size);
    // Folders under 5% are joined into "Everything else" so every layer stays readable and true to scale.
    const main = used > 0 ? sized.filter(e => e.size / used >= .05).slice(0, 6) : [], rest = sized.filter(e => !main.includes(e));
    const layers = [...main, ...(rest.length ? [{ name: 'Everything else', path: null, size: sum(rest, e => e.size), items: rest }] : [])].reverse();
    const pick = layers.find(l => l.name === ui.folder) || layers[layers.length - 1] || null;
    return { k, entries, sized, used, layers, pick };
  }

  // Draws the wavy strata after the DOM exists so the vertical scale is known.
  // Labels follow the wave: 9 drawing units of shift (up on the left, down on
  // the right) scaled to the chart height, and thin layers keep a minimum
  // height so the text clears both wavy borders.
  function renderStrata() {
    const el = document.getElementById('strata');
    if (!el) return;
    const { used, layers, pick } = diskParts();
    const H = 500, inner = H - 28, bend = 44;
    const chartH = el.clientHeight || H;
    const delta = 9 * chartH / H;
    const minUnits = Math.ceil((27 + 0.72 * delta) * H / chartH);
    const raw = layers.map(l => used > 0 ? l.size / used * inner : 0);
    let heights = raw.slice();
    const small = raw.filter(h => h < minUnits).length;
    if (layers.length > 1 && small > 0) {
      const bigSum = raw.filter(h => h >= minUnits).reduce((n, h) => n + h, 0);
      const scale = bigSum > 0 ? Math.max(0, inner - small * minUnits) / bigSum : 0;
      heights = raw.map(h => h < minUnits ? minUnits : h * scale);
    }
    let y = 14, paths = '', labels = '';
    if (used > 0) layers.forEach((l, i) => {
      const h = heights[i], y2 = y + h, n = layers.length, half = Math.floor(n / 2), light = i >= half,
        mix = light ? 78 + 22 * (i - half + 1) / (n - half) : 20 + 28 * i / Math.max(1, half - 1); // skips mid tones, where no text colour is readable
      paths += `<path style="fill:color-mix(in oklab, var(--acc) ${mix}%, var(--ground))" d="M0 ${y} C200 ${y - bend} 400 ${y + bend} 600 ${y} L600 ${y2} C400 ${y2 + bend} 200 ${y2 - bend} 0 ${y2} Z"/>`;
      labels += `<button data-folder="${esc(l.name)}" data-id="${esc(l.id || '')}" data-dir="${l.is_dir ? '1' : ''}" aria-pressed="${l === pick}" class="${h > 90 ? 'wide' : ''}" style="top:${y / H * 100}%;height:${h / H * 100}%;color:${light ? 'var(--on)' : 'var(--ink)'}"><span style="top:${-delta}px">${esc(l.name)}</span><span class="num" style="top:${delta}px">${size(l.size)}</span></button>`;
      y = y2;
    });
    el.innerHTML = `<svg viewBox="0 0 600 ${H}" preserveAspectRatio="none" aria-hidden="true">${paths}</svg>${labels}`;
  }

  function pickerHtml() {
    const k = D.disk, drives = k.drives || [];
    const row = d => {
      const outside = d.type === 'usb' || d.type === 'network';
      const when = d.scanning
        ? `<span><span class="spin"></span>Scanning, ${elapsedShort(k.startedAt)} · <button class="linkbtn" data-do="cancel">Cancel</button></span>`
        : `<span>${d.scannedAt ? 'Scanned ' + esc(fmtWhenLong(d.scannedAt)) : 'Never scanned'}</span>`;
      return `<div class="drv" role="option" tabindex="0" data-drive="${esc(d.letter)}" aria-selected="${!!d.current}"><span class="letter">${esc(d.letter)}</span><div class="grow">
        <div class="top"><span><span class="med cut">${esc(d.label)}</span><span class="tag">${esc(TYPES[d.type] || 'Drive')}</span>${d.default ? '<span class="tag acc">Default</span>' : ''}</span></div>
        ${bar(usedPct(d))}<div class="meta"><span class="num">${d.free == null || d.total == null ? 'Space Unknown' : size(d.free) + ' free of ' + size(d.total)}</span>${when}</div>${outside ? `<div class="note">${INFO}<span>Won't scan until you click</span></div>` : ''}</div></div>`;
    };
    return `<section class="glass picker" role="dialog" aria-label="Choose a drive"><header><h2 style="font-size:20px">Choose a drive</h2>${k.notice ? `<div class="notice">${INFO}<span>${esc(k.notice)}</span></div>` : ''}</header>
      <div class="opts" role="listbox">${drives.map(row).join('') || '<p class="mut small" style="padding:8px 14px">No drives found.</p>'}</div>
      <footer><span class="small mut">Or look at one folder only.</span><button class="pbtn" data-do="choose-folder">Choose a folder…</button></footer></section>`;
  }

  const screens = {
    status() {
      const s = D.status;
      if (!s) return states.loading('Checking your PC', 'Reading a first sample from Mole.');
      const c = (s.disks && s.disks[0]) || null, n = (s.network && s.network[0]) || null;
      const health = s.health_score, h = health == null ? 0 : health;
      const cpu = s.cpu || {}, mem = s.memory || {};
      const meter = (name, value, unit, visual, note) => `<div class="meter"><span class="mut">${name}</span><span><b class="num">${value}</b> <span class="mut">${unit}</span></span>${visual}<span class="mut small">${note}</span></div>`;
      const ticks = Array.from({ length: 100 }, (_, i) => `<i class="${i < h ? 'on' : ''}" style="height:${i === h - 1 ? 72 : i % 10 === 9 ? 48 : 32}px"></i>`).join('');
      const title = health == null ? 'Your PC status is unknown' : health >= 80 ? 'Your PC is in good shape' : health >= 60 ? 'Your PC could use some care' : 'Your PC needs attention';
      const cpuVal = cpu.usage == null ? 'Unknown' : Math.round(cpu.usage), cpuUnit = cpu.usage == null ? '' : '%';
      const coreNote = cpu.core_count == null ? 'Core count Unknown' : cpu.core_count + ' cores';
      const memVal = mem.used == null ? 'Unknown' : (mem.used / 1024 ** 3).toFixed(1), memUnit = mem.used == null ? '' : 'GB';
      const driveName = 'Drive ' + esc(String(c ? c.mount : 'C').replace(/[:\\]+$/g, ''));
      const freeBytes = c && c.total != null && c.used != null ? c.total - c.used : null;
      const freeStr = size(freeBytes), freeParts = freeStr.indexOf(' ') > 0 ? freeStr.split(' ') : [freeStr, ''];
      const driveVisual = `<div style="height:40px;display:grid;align-items:center">${bar(c && c.used_percent != null ? c.used_percent : 0)}</div>`;
      const netVal = n && n.rx_rate_mbs != null ? n.rx_rate_mbs.toFixed(1) : 'Unknown';
      const netUnit = n && n.rx_rate_mbs != null ? 'MB/s' : '';
      const netNote = n && n.tx_rate_mbs != null ? n.tx_rate_mbs.toFixed(1) + ' MB/s up' : 'Upload Unknown';
      // Other drives come from Windows (letter, label, type, total, free).
      const drives = (D.drives && D.drives.length) ? D.drives
        : ((s.disks || []).map(d => ({ letter: d.mount, label: 'Drive ' + d.mount, type: d.mount === 'C' ? 'windows' : 'fixed', total: d.total, free: d.total != null && d.used != null ? d.total - d.used : null })));
      const others = drives.slice(1);
      const driveStrip = others.length ? `<section><div class="status-sub"><span>Other drives</span><span>${drives.length} drives in this PC</span></div><div class="glass panel drives" style="--n:${others.length}">${others.map(d => `<div class="tile"><span class="letter">${esc(d.letter)}</span><div class="grow"><div class="between"><span class="med cut">${esc(d.label)}</span><span class="tag">${TAGS[d.type] || 'Fixed'}</span></div>${bar(usedPct(d))}<span class="small mut num cut">${d.free == null || d.total == null ? 'Space Unknown' : size(d.free) + ' free of ' + size(d.total)}</span></div></div>`).join('')}</div></section>` : '';
      const procs = s.top_processes;
      const procRows = procs == null
        ? '<tr><td colspan="3" class="mut">Reading what is busy right now…</td></tr>'
        : procs.length
          ? procs.slice(0, others.length ? 3 : 4).map(p => `<tr><td class="cut"><span class="proc">${icoSlot('proc', p.name, 40, 20, p.name, ` data-ico-pid="${p.pid ?? 0}"`)}<span class="cut">${esc(p.name)}</span></span></td><td class="mut num">${size(p.memory_bytes)}</td><td class="num">${p.cpu == null ? 'Unknown' : p.cpu.toFixed(1) + '%'}</td></tr>`).join('')
          : '<tr><td colspan="3" class="mut">No busy apps reported.</td></tr>';
      return head(title, `Up for ${s.uptime || 'Unknown'}`) +
        `<section><div class="ticks" aria-hidden="true">${ticks}</div><div class="between mut" style="margin-top:14px"><span>Health</span><span><span class="med" style="color:var(--ink)">${health == null ? 'Unknown' : health}</span> of 100</span></div></section>
        <section class="glass panel meters">
          ${meter('Processor', cpuVal, cpuUnit, spark(D.recent.cpu), coreNote)}
          ${meter('Memory', memVal, memUnit, spark(D.recent.memory), 'of ' + size(mem.total))}
          ${meter(driveName, freeParts[0], freeParts[1], driveVisual, 'free of ' + size(c ? c.total : null))}
          ${meter('Network', netVal, netUnit, spark(D.recent.network), netNote)}
        </section>
        ${driveStrip}
        <table><thead><tr><th>Busiest right now</th><th style="width:18%">Memory</th><th style="width:18%">Processor</th></tr></thead><tbody>${procRows}</tbody></table>`;
    },
    clean() {
      const H = D.cleanHeadline || {};
      const total = H.bytes;
      const tone = i => 'tone' + Math.min(i, 4);
      const pick = window.CleanModel.summary(D.clean, ui.off, total, size);
      const { headline, button: btnLabel, places } = pick;
      const sub = `From ${places} ${places === 1 ? 'place' : 'places'}. Nothing is removed until you say so.`;
      const bands = D.clean.map((c, i) => `<i class="${tone(i)} ${ui.off.has(i) ? 'off' : ''}" style="flex:${c.bytes != null ? c.bytes / 1024 ** 2 : 0.001} 1 0"></i>`).join('');
      const items = n => `${n.toLocaleString('en-GB')} ${n === 1 ? 'item' : 'items'}`;
      const fileLabel = f => {
        const amt = f.bytes == null ? 'Unknown' : f.atLeast ? `At least ${size(f.bytes)}` : size(f.bytes);
        const count = f.count != null ? (f.countAtLeast ? `at least ${items(f.count)}` : items(f.count)) : null;
        return `${esc(f.name)} — ${amt}${count ? ` (${count})` : ''}`;
      };
      const rows = D.clean.map((c, i) => {
        const open = ui.cleanOpen.has(i), details = c.files || [];
        const amt = c.bytes == null ? 'Unknown' : c.atLeast ? `At least ${size(c.bytes)}` : size(c.bytes);
        const countText = c.count != null ? (c.countAtLeast ? `at least ${items(c.count)}` : items(c.count)) : null;
        const toggle = countText ? `Show details (${countText})` : 'Show details';
        const detailsHtml = open ? `<span class="small mut" style="display:block;margin:12px 0 4px;line-height:1.65">${details.map(fileLabel).join('<br>') || 'No details listed.'}</span>` : '';
        return `<div class="row ${tone(i)}${open ? ' open' : ''}"><input type="checkbox" id="c${i}" aria-label="${esc(c.name)}" data-clean="${i}" ${ui.off.has(i) ? '' : 'checked'}><span class="chip"></span><span class="grow" data-clean-open="${i}" role="button" tabindex="0" style="cursor:pointer"><span class="med">${esc(c.name)}</span><span class="small mut" style="display:block">${esc(c.note)} · ${open ? 'Hide details' : toggle}</span>${detailsHtml}</span><span class="big num" style="${c.atLeast ? 'font-size:16px' : ''}">${esc(amt)}</span></div>`;
      }).join('');
      return head(headline, sub, `<span class="source">Checks Mole's own list of places, not whole drives.</span>`) +
        `<div class="bands" aria-hidden="true">${bands}</div>
        <section class="glass panel list">${rows}</section>
        <footer class="between" style="align-items:center"><span class="mut">${D.actions.clean ? 'Cleaned files are deleted for good, not sent to the Recycle Bin.' : 'Preview only for now. Cleaning comes later.'}</span>${btn(btnLabel, 'clean', 'main', true)}</footer>`;
    },
    disk() {
      const { k, entries, used, layers, pick } = diskParts();
      const dv = D.drive || {};
      const total = dv.total, free = dv.free;
      const target = k.target || null;
      const driveLetter = (target && target.letter) || String(dv.path || 'C:\\').replace(/[:\\]+$/g, '').charAt(0) || 'C';
      const usedDrive = total != null && free != null ? total - free : null;
      const sub = usedDrive == null ? `Space used on drive ${driveLetter} is Unknown` : `${size(usedDrive)} of ${size(total)} used on drive ${driveLetter}`;
      const meta = [];
      if (k.scanStatus) meta.push(k.path);
      if (k.scannedAt) meta.push('Scanned ' + fmtWhen(k.scannedAt));
      if (k.partial) meta.push(k.unscanned != null && k.unscanned > 0 ? `Partial scan: ${size(k.unscanned)} of used space could not be scanned.` : 'Partial scan: some files or folders could not be scanned.');
      if (!k.scanning && k.cancelled) meta.push(k.hasScan ? 'Scan cancelled; showing the last result.' : 'Scan cancelled.');
      if (!k.scanning && k.error) meta.push('Last scan failed: ' + k.error);
      if (ui.notice) meta.push(ui.notice);
      const drives = k.drives || [];
      const curDrive = drives.find(d => target && d.letter === target.letter) || drives.find(d => d.current) || null;
      const driveLabel = target && target.kind === 'folder'
        ? `Folder · ${target.name}`
        : `Drive ${driveLetter} · ${(target && target.label) || (curDrive && curDrive.label) || 'Drive'}`;
      const tools = `<div class="tools"><button class="glass btn drive" data-do="picker" aria-haspopup="listbox" aria-expanded="${ui.pickerOpen}">${esc(driveLabel)}<svg viewBox="0 0 10 6"><path d="M1 1l4 4 4-4"/></svg></button>${k.scanning ? elapsed(k.startedAt) + btn('Cancel', 'cancel') : `${k.canBack ? btn('Back', 'back') : ''}${btn(k.hasScan ? 'Scan again' : 'Scan', 'scan')}`}${ui.pickerOpen ? pickerHtml() : ''}</div>`;
      let detail;
      if (!k.hasScan) {
        const what = target && target.kind === 'folder' ? 'folder' : 'drive';
        detail = `<div><h2>${esc(k.name || driveLetter)}</h2><span class="mut">${k.scanning ? 'Scanning…' : `Not scanned yet. Choose Scan to size up this ${what}.`}</span></div>`;
      } else if (!pick) {
        detail = `<div><h2>${esc(k.name || driveLetter)}</h2><span class="mut">${entries.length ? 'Sizes are Unknown for the items in this folder.' : 'Nothing found inside this folder.'}</span></div>`;
      } else {
        const inside = pick.items || [], pct = used > 0 ? Math.round(pick.size / used * 100) : null;
        const scope = k.canBack ? 'of this folder' : 'of what is used';
        let body;
        if (pick.items) {
          body = inside.slice(0, 5).map(f => `<div><div class="between" style="margin-bottom:8px"><span class="cut">${esc(f.name)}</span><span class="mut num" style="flex:none;white-space:nowrap">${size(f.size)}</span></div>${bar(f.size != null && pick.size > 0 ? f.size / pick.size * 100 : 0)}</div>`).join('') || '<span class="mut">Nothing found inside this folder.</span>';
        } else if (pick.is_dir) {
          const big = (D.biggestFiles && pick.id && D.biggestFiles[pick.id]) || [];
          const bigRows = big.slice(0, 5).map(f => `<div><div class="between" style="margin-bottom:8px"><span class="cut">${esc(f.name)}</span><span class="mut num" style="flex:none;white-space:nowrap">${size(f.size)}</span></div>${bar(f.size != null && pick.size > 0 ? Math.min(100, f.size / pick.size * 100) : 0)}</div>`).join('');
          body = '<span class="mut">Click this layer to see what is inside.</span>' +
            `<div><div class="med" style="margin-bottom:14px">Biggest files</div><div style="display:flex;flex-direction:column;gap:18px">${bigRows || '<span class="mut small">No large files listed inside this folder.</span>'}</div></div>`;
        } else {
          body = '<span class="mut">This is a file.</span>';
        }
        detail = `<div><h2>${esc(pick.name)}</h2><span class="mut">${size(pick.size)}, ${pct == null ? 'Unknown' : pct + '% ' + scope}</span></div>${body}`;
      }
      return head(free == null ? 'Free space Unknown' : size(free) + ' free', sub, tools) +
        (k.notice ? `<div class="notice" role="status">${INFO}<span>${esc(k.notice)}</span></div>` : '') +
        (meta.length ? `<p class="small mut" style="margin:-20px 0 0">${esc(meta.join(' · '))}</p>` : '') +
        `<div class="cols"><section class="strata" id="strata" aria-label="What fills the drive"></section>
        <section class="glass panel detail" aria-live="polite">${detail}</section></div>`;
    },
    apps() {
      const sc = D.appsScan || {};
      const list = sortedApps(), max = (list[0] && list[0].size_bytes) || 1, pick = list.find(a => a.id === ui.app) || list[0] || null;
      const detail = !pick ? '<section class="detail" style="padding:20px 0 0" aria-live="polite"><span class="mut">No app selected.</span></section>' : (() => {
        const rows = [['Publisher', pick.publisher], ['Version', pick.version], ['Folder', pick.path]].map(([k, v]) => `<div class="between"><dt class="mut">${k}</dt><dd class="cut" title="${esc(v || '')}">${esc(v || 'Unknown')}</dd></div>`).join('');
        const err = ui.appError ? `<p class="small mut" style="margin:14px 0 0">${esc(ui.appError)}</p>` : '';
        return `<section class="detail" style="padding:20px 0 0" aria-live="polite"><div class="detail-head">${icoSlot('app', pick.id, 112, 56, pick.name)}<h2>${esc(pick.name)}</h2></div><div class="huge" style="${pick.size_bytes == null ? 'font-size:34px' : ''}">${size(pick.size_bytes)}</div><dl>${rows}</dl><div class="btn-line"><div style="display:flex;gap:12px">${btn('Uninstall', 'uninstall', 'main', !D.actions.uninstall)}${btn('Open folder', 'open', '', !pick.hasFolder)}</div>${D.actions.uninstall ? '' : '<p class="small mut" style="margin:14px 0 0">Uninstalling comes later.</p>'}${err}</div></section>`;
      })();
      const notes = [];
      if (!sc.scanning && sc.cancelled) notes.push('Listing cancelled.');
      if (sc.hasList && sc.scannedAt) {
        notes.push(sc.scanning || sc.fromCache ? `Showing the last saved list from ${fmtWhen(sc.scannedAt)}.` : `Scanned ${fmtWhen(sc.scannedAt)}.`);
      }
      const sub = 'Largest first. Choose one to see the details.' + (notes.length ? ' ' + notes.join(' ') : '');
      const controls = sc.scanning ? elapsed(sc.startedAt) + btn('Cancel', 'cancel-apps', '', false, 'cancel-apps') : (sc.cancelled ? btn('Scan again', 'retry') : '');
      const right = `<div style="display:flex;align-items:center;gap:12px">${controls}<label class="glass search"><input id="search" type="search" aria-label="Search apps" placeholder="Search apps" value="${esc(ui.search)}"></label></div>`;
      return head(`${list.length} apps installed`, sub, right) +
        `<div class="cols"><section class="glass panel list-frame"><div class="applist" id="applist">${appListHtml(ui.appListScroll)}</div></section>${detail}</div>`;
    },
    history() {
      const NAMES = { clean: 'Clean', purge: 'Project files', installer: 'Old installers', uninstall: 'Uninstall', optimize: 'Optimise' };
      const H = window.HistoryModel.summarize(D.history.sessions, D.now);
      if (H.empty) return states.empty();
      const ticks = H.ticks.map(t => `<i class="${t.on ? 'on' : ''}" ${t.on ? `style="height:${t.height}px"` : ''}></i>`).join('');
      const months = H.months.map(m => `<span${m.left != null ? ` style="left:${m.left}%"` : ''}>${esc(m.label)}</span>`).join('');
      const rows = H.rows.map(r => `<tr><td class="med">${new Date(r.dayMs).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', timeZone: 'UTC' })}</td><td class="mut" style="text-align:left">${esc(NAMES[r.command] || r.command)}</td><td class="mut num">${r.skipped == null ? 'Unknown' : r.skipped}</td><td class="big num">${r.cleared == null ? 'Unknown' : r.cleared}</td></tr>`).join('');
      return head(H.total == null ? 'Unknown items cleared' : `${H.total.toLocaleString('en-GB')} items cleared`, `${H.count} ${H.count === 1 ? 'cleanup' : 'cleanups'} since ${H.sinceMonth}`) +
        `<section><div class="ticks days" aria-hidden="true">${ticks}</div><div class="months mut" aria-hidden="true">${months}</div></section>
        <section class="glass panel table-panel"><table><thead><tr><th style="width:36%">Date</th><th style="width:32%;text-align:left">What ran</th><th>Skipped</th><th>Items cleared</th></tr></thead><tbody>${rows}</tbody></table></section>`;
    },
    settings() {
      const si = D.settingsInfo;
      if (!si) return states.loading('Loading settings', 'Reading your saved settings.');
      const S = si.settings || D.settings, mole = si.mole || {}, prot = si.protected || { items: [], file: '', exists: false };
      const segBtn = (opts, val) => `<div class="seg" role="group">${opts.map(([v, l]) => `<button aria-pressed="${v === val}" data-set-theme="${v}">${l}</button>`).join('')}</div>`;
      const tog = (id, on, label, setting) => `<input type="checkbox" class="switch" id="${id}" role="switch" aria-label="${label}" data-setting="${setting}" ${on ? 'checked' : ''}>`;
      const row = (title, sub, ctl, cls = '') => `<div class="set-row ${cls}"><div><span class="med">${title}</span>${sub ? `<span class="small mut">${sub}</span>` : ''}</div>${ctl}</div>`;
      const panel = (title, body) => `<section class="glass panel set"><h3>${title}</h3>${body}</section>`;
      const driveOpts = (si.drives || []).map(d => [d.letter, `${d.letter}:  ${d.label}`]);
      if (S.defaultDrive && !driveOpts.some(o => o[0] === S.defaultDrive)) driveOpts.push([S.defaultDrive, `${S.defaultDrive}:  (not connected)`]);
      const lastChecked = si.lastCheck ? `Last checked ${esc(fmtWhenLong(si.lastCheck))}.` : 'Not checked yet.';
      const noticeTag = D.update && D.update.available ? ` <span class="tag acc">${esc(D.update.available)} ready</span>` : '';
      const left = [
        panel('Appearance', row('Theme', S.theme === 'system' ? 'System follows Windows.' : '', segBtn([['system', 'System'], ['light', 'Light'], ['dark', 'Dark']], S.theme)) +
          row('Glass effect', 'Turn off for plain panels. Uses less power.', tog('glass', S.glass, 'Glass effect', 'glass'))),
        panel('Start page', row('Open Burrow on', 'The page you see first.', `<select class="select" id="start-page" data-setting="start" aria-label="Start page">${[['status', 'Status'], ['clean', 'Clean'], ['disk', 'Disk'], ['apps', 'Apps'], ['history', 'History'], ['last', 'Last page used']].map(([v, l]) => `<option value="${v}" ${v === S.start ? 'selected' : ''}>${l}</option>`).join('')}</select>`)),
        panel('Drives', row('Disk opens on', 'Usually the Windows drive.', `<select class="select" id="default-drive" data-setting="defaultDrive" aria-label="Default drive">${driveOpts.map(([v, l]) => `<option value="${esc(v)}" ${v === S.defaultDrive ? 'selected' : ''}>${esc(l)}</option>`).join('')}</select>`) +
          `<p class="note" style="margin:14px 0 14px">${INFO}<span>USB and network drives are never scanned on their own.</span></p>`),
        panel('Updates', row('Check for updates daily', lastChecked, tog('daily', S.dailyCheck, 'Check for updates daily', 'dailyCheck')) +
          `<dl class="kv"><dt>Burrow</dt><dd class="num">${esc(si.burrowVersion || 'Unknown')}</dd><dt>Mole</dt><dd class="num">${esc(mole.version || 'Unknown')}${noticeTag}</dd></dl>` +
          `<div class="set-row"><p class="note" style="margin:0">${INFO}<span>Burrow only checks. Nothing installs until you click Update.</span></p><button class="pbtn" data-do="settings-check">Check now</button></div>`)
      ];
      const right = [
        panel('Mole', `<dl class="kv" style="padding-top:10px"><dt>Location</dt><dd class="cut path" title="${esc(mole.path || '')}">${esc(mole.path || 'Not found')}</dd><dt>Installed with</dt><dd>${esc(mole.install || 'Unknown')}</dd><dt>How</dt><dd>${esc(mole.found || 'Unknown')}</dd></dl>` +
          `<div class="set-row"><span class="small mut">Burrow looks for Mole on its own.</span><button class="pbtn" data-do="choose-mole">Choose another location…</button></div>`),
        panel('Protected places', `<p class="small mut" style="margin:0 0 8px">Mole never cleans these. The list belongs to Mole, so it is shown here read-only. Mole also has built-in protected places that aren't listed here.</p><p class="small mut cut path" style="margin:0 0 12px" title="${esc(prot.file || '')}">${esc(prot.file || 'File location unknown')}</p><ul class="well">${(prot.items || []).length ? prot.items.map(p => `<li class="cut">${esc(p)}</li>`).join('') : `<li class="mut" style="list-style:none">No extra places yet</li>`}</ul>` +
          row(`${(prot.items || []).length} places`, prot.exists ? 'Edit the file, then come back.' : 'No extra places yet', `<button class="pbtn" data-do="open-protected" ${prot.exists ? '' : 'disabled'}>Open the list file</button>`)),
        panel('Data', row("Burrow's logs", 'Useful when something goes wrong.', `<button class="pbtn" data-do="open-logs">Open log folder</button>`) +
          (ui.resetConfirm ? `<div class="confirm" role="alertdialog" aria-label="Reset settings"><div><span class="med">Reset all settings?</span><span class="small mut" style="display:block;margin-top:3px">Theme, start page and drives go back to default.</span></div><div><button class="pbtn" data-do="reset-cancel">Cancel</button><button class="pbtn danger" data-do="reset">Reset</button></div></div>`
            : row('Reset settings', 'Back to how Burrow first started. Logs are kept.', `<button class="pbtn" data-do="reset-ask">Reset settings…</button>`))),
        panel('About', `<div class="about"><img class="mark" src="/icon.svg" alt="" width="48" height="48"><div><span class="med big">Burrow</span> <span class="mut num">${esc(si.burrowVersion || 'Unknown')}</span><span class="small mut" style="display:block;margin-top:2px">A calm window for Mole on Windows.</span></div></div>`)
      ];
      const msg = ui.settingsError ? `<p class="small mut" role="status">${esc(ui.settingsError)}</p>` : (ui.settingsMessage ? `<p class="small mut" role="status">${esc(ui.settingsMessage)}</p>` : '');
      return head('Settings', 'Changes are saved as you make them.') + msg + `<div class="sets"><div>${left.join('')}</div><div>${right.join('')}</div></div>`;
    }
  };

  // Every screen needs these. Pass real messages from the backend.
  const states = {
    loading: (title = 'Loading', text = '', cancel = false, startedAt = 0) => `<div class="state"><h2>${esc(title)}</h2><span class="mut">${esc(text)}</span>${cancel ? elapsed(startedAt) + btn('Cancel', 'cancel', '', false, 'cancel-scan') : ''}</div>`,
    error: (msg = 'Mole returned something Burrow could not read.') => `<div class="state"><h2>That did not work</h2><span class="mut">${esc(msg)}</span>${btn('Try again', 'retry')}</div>`,
    missing: () => `<div class="state"><h2>Mole is not installed</h2><span class="mut">Open a terminal, run this, then check again.</span><code>scoop install mole</code>${btn('Check again', 'retry', 'main')}</div>`,
    empty: (title = 'Nothing here yet', text = 'Your cleanups will show up here.') => `<div class="state"><h2>${esc(title)}</h2><span class="mut">${esc(text)}</span></div>`,
    cancelled: () => `<div class="state"><h2>Scan cancelled</h2><span class="mut">Nothing was scanned yet.</span>${btn('Scan again', 'scan', 'main')}</div>`,
    disabled: msg => `<div class="state"><h2>This screen is disabled</h2><span class="mut">${esc(msg || 'Mole changed how this command works, so Burrow turned this screen off.')}</span></div>`
  };

  function loadingFor(section) {
    if (section === 'status') return states.loading('Checking your PC', 'Reading a first sample from Mole.');
    if (section === 'clean') return states.loading('Checking what can be cleaned', 'Mole is doing a dry run. Nothing is removed.');
    if (section === 'disk') return states.loading('Checking drive C', 'Reading free space from Windows.');
    if (section === 'apps') {
      const sc = D.appsScan || {};
      return `<div class="state"><h2>Reading installed apps</h2><span class="mut">Mole is listing apps and their sizes. This can take a few minutes.</span>${sc.scanning ? elapsed(sc.startedAt) + btn('Cancel', 'cancel-apps', '', false, 'cancel-apps') : ''}</div>`;
    }
    return states.loading('Loading history', 'Reading past Mole runs.');
  }

  function pickScreen() {
    const forced = q.get('state');
    if (forced === 'loading') return states.loading('Scanning drive C', 'This can take a few minutes.', true, 0);
    if (forced === 'error') return states.error();
    if (forced === 'missing') return states.missing();
    if (forced === 'empty') return states.empty();
    const sec = ui.section, L = D.load[sec];
    if (D.disabled[sec] && !forced) return states.disabled(D.disabled[sec]);
    if (sec === 'settings') return screens.settings();
    if (sec === 'disk') return diskScreen();
    if (L.state === 'missing') return states.missing();
    if (L.state === 'error') return states.error(L.error || 'Mole returned something Burrow could not read.');
    if (L.state === 'cancelled') {
      if (sec === 'apps') return `<div class="state"><h2>Listing cancelled</h2><span class="mut">No app list was saved yet.</span>${btn('Try again', 'retry', 'main')}</div>`;
    }
    if (L.state === 'loading' || L.state === 'idle') return loadingFor(sec);
    if (L.state === 'empty') {
      if (sec === 'clean') return states.empty('Nothing to tidy', 'Mole found nothing in its dry run.');
      if (sec === 'apps') return states.empty('No apps found', 'Mole did not list any installed apps.');
      return states.empty();
    }
    return screens[sec]();
  }

  function diskScreen() {
    if (D.disabled.disk && !q.get('state')) return states.disabled(D.disabled.disk);
    const L = D.load.disk;
    if (L.state === 'missing') return states.missing();
    if (L.state === 'error') return states.error(L.error || 'Mole returned something Burrow could not read.');
    if (L.state !== 'ready') return loadingFor('disk');
    const k = D.disk;
    if (k.missing) return states.missing();
    if (k.scanning && k.kind === 'drill' && k.hasScan === false) {
      const title = k.targetName ? `Scanning ${k.targetName}` : 'Scanning folder';
      return `<div class="state"><h2>${esc(title)}</h2><span class="mut">This can take a few minutes.</span>${elapsed(k.startedAt)}${btn('Cancel', 'cancel', '', false, 'cancel-scan')}</div>`;
    }
    if (!k.hasScan && k.error) return states.error(k.error);
    // No result yet (cancelled, or a drive/folder picked from the list): show
    // the Disk screen with the drive button and Scan button, never auto-scan.
    return screens.disk();
  }

  // Apps list: only the visible rows are in the DOM, with spacers keeping the scroll height.
  const ROW_H = 56, LIST_PAD = 12;
  function sortedApps() { return [...D.apps].sort((a, b) => (b.size_bytes ?? -1) - (a.size_bytes ?? -1)); }
  function filteredApps() {
    const f = ui.search.trim().toLowerCase(), s = sortedApps();
    return f ? s.filter(a => ((a.name || '') + ' ' + (a.publisher || '')).toLowerCase().includes(f)) : s;
  }
  function appListHtml(scrollTop) {
    const list = filteredApps();
    if (!list.length) return '<p class="mut" style="padding:16px 20px">No apps match that search.</p>';
    const el = document.getElementById('applist');
    const height = el && el.clientHeight > 100 ? el.clientHeight : 700;
    const start = Math.max(0, Math.floor((Math.max(0, scrollTop || 0) - LIST_PAD) / ROW_H) - 4);
    const count = Math.max(1, Math.ceil((height - LIST_PAD) / ROW_H)) + 8;
    const end = Math.min(list.length, start + count);
    const all = sortedApps(), max = (all[0] && all[0].size_bytes) || 1;
    const pickId = ((all.find(a => a.id === ui.app) || all[0]) || {}).id;
    const rows = list.slice(start, end).map(a => {
      // If the version is unknown, the list row shows only the size.
      const subline = a.version ? `${esc(a.version)} · ${size(a.size_bytes)}` : size(a.size_bytes);
      return `<button class="app-row" data-app="${esc(a.id)}" aria-pressed="${a.id === pickId}">${icoSlot('app', a.id, 72, 36, a.name)}<span class="app-text"><span class="med cut">${esc(a.name)}</span><span class="small mut cut">${subline}</span></span>${bar(a.size_bytes ? Math.max(1.5, a.size_bytes / max * 100) : 0)}</button>`;
    }).join('');
    const top = start * ROW_H, bottom = (list.length - end) * ROW_H;
    return (top ? `<div style="height:${top}px"></div>` : '') + rows + (bottom ? `<div style="height:${bottom}px"></div>` : '');
  }

  let drawnSection = null, appScrollTop = -1;
  function draw(animate) {
    const mainEl = $('main'), a = document.activeElement, key = a?.id || null, at = a?.selectionStart, data = a?.dataset || {};
    const listScroll = $('.applist')?.scrollTop;
    if (listScroll != null) ui.appListScroll = listScroll;
    const sameSection = drawnSection === ui.section;
    const mainScroll = sameSection ? (mainEl?.scrollTop || 0) : 0;
    drawnSection = ui.section;
    document.body.dataset.section = ui.section;
    const i = SECTIONS.findIndex(s => s.toLowerCase() === ui.section);
    if (i >= 0) $('.bubble').style.setProperty('--i', i);
    const gear = $('.gear');
    if (gear) {
      if (ui.section === 'settings') { gear.setAttribute('aria-current', 'page'); gear.classList.add('glass'); }
      else { gear.removeAttribute('aria-current'); gear.classList.remove('glass'); }
    }
    document.querySelectorAll('.menu button').forEach((b, n) => n === i ? b.setAttribute('aria-current', 'page') : b.removeAttribute('aria-current'));
    mainEl.innerHTML = `<div class="screen ${animate ? 'enter' : ''}">${pickScreen()}</div>`;
    if (ui.section === 'disk') renderStrata();
    Glass.attach(mainEl);
    if (ui.section === 'apps') { const al = $('.applist'); if (al && ui.appListScroll) al.scrollTop = ui.appListScroll; appScrollTop = ui.appListScroll || 0; }
    if (mainScroll) mainEl.scrollTop = mainScroll;
    if (ui.section === 'apps' || ui.section === 'status') hydrateIcons();
    const back = key ? document.getElementById(key) : data.app ? $(`[data-app="${CSS.escape(data.app)}"]`) : data.folder ? $(`[data-folder="${CSS.escape(data.folder)}"]`) : null; // keep keyboard focus
    if (back) { back.focus({ preventScroll: true }); if (key === 'search' && typeof at === 'number') back.setSelectionRange(at, at); }
    if (D.debug) {
      try {
        const m = document.querySelector('main'), al = document.getElementById('applist'), se = document.getElementById('search');
        jsLog('screen', ui.section + ' ' + JSON.stringify({
          state: (D.load[ui.section] || {}).state, busy: D.disk.scanning, kind: D.disk.kind,
          appsScan: D.appsScan,
          diskTarget: D.disk.target, diskDrives: D.disk.drives,
          settings: D.settingsInfo ? D.settingsInfo.settings : D.settings,
          theme: document.body.dataset.theme, noglass: document.body.classList.contains('noglass'),
          buttons: [...document.querySelectorAll('main button[data-do]')].map(b => { const r = b.getBoundingClientRect(); return `${b.dataset.do}:${b.disabled ? 'off' : 'on'}:${b.textContent}@${Math.round(r.left + r.width / 2)},${Math.round(r.top + r.height / 2)}`; }),
          controls: [...document.querySelectorAll('main [data-set-theme], main [data-setting], main [data-drive]')].map(el => { const r = el.getBoundingClientRect(); const k = el.dataset.setTheme || el.dataset.setting || el.dataset.drive || ''; return `${el.tagName.toLowerCase()}:${k}:${el.getAttribute('aria-pressed') || el.value || el.getAttribute('aria-selected') || ''}@${Math.round(r.left + r.width / 2)},${Math.round(r.top + r.height / 2)}`; }),
          layers: [...document.querySelectorAll('.strata button')].map(b => { const r = b.getBoundingClientRect(); return `${b.textContent}|${b.dataset.id || ''}|${b.dataset.dir || ''}|${b.getAttribute('aria-pressed')}@${Math.round(r.left + r.width / 2)},${Math.round(r.top + r.height / 2)}|${Math.round(r.height)}`; }),
          active: document.activeElement && (document.activeElement.id || document.activeElement.tagName),
          search: se ? se.value : null,
          checks: [...document.querySelectorAll('input[data-clean]')].map(i => { const r = i.getBoundingClientRect(); return `${i.dataset.clean}:${Math.round(r.left + r.width / 2)},${Math.round(r.top + r.height / 2)}`; }),
          list: al ? (() => { const rows = al.querySelectorAll('.app-row'), r = rows[0] && rows[0].getBoundingClientRect(); return { top: al.scrollTop, rows: rows.length, height: al.scrollHeight, client: al.clientHeight, first: r ? [Math.round(r.left + r.width / 2), Math.round(r.top + r.height / 2)] : null }; })() : null,
          mainScroll: m ? m.scrollTop : 0,
          mainTop: m ? Math.round(m.getBoundingClientRect().top) : 0,
          picker: (() => { const p = document.querySelector('.picker'); if (!p) return null; const o = p.querySelector('.opts'), f = p.querySelector('footer'); const pr = p.getBoundingClientRect(), fr = f && f.getBoundingClientRect(), or = o && o.getBoundingClientRect(); return { optsScroll: o ? o.scrollHeight : 0, optsClient: o ? o.clientHeight : 0, optsTop: or ? Math.round(or.top) : 0, footerTop: fr ? Math.round(fr.top) : 0, footerBottom: fr ? Math.round(fr.bottom) : 0, pickerBottom: Math.round(pr.bottom), viewport: window.innerHeight, rows: p.querySelectorAll('.drv').length }; })(),
          text: m ? m.innerText : ''
        }));
      } catch (e) {}
    }
  }

  // ----- Backend calls -----
  function applyStatus(p) {
    if (!p) return;
    if (p.missing) { D.load.status = { state: 'missing', error: '' }; return; }
    if (p.error) { D.load.status = { state: 'error', error: p.error }; return; }
    if (p.status) {
      D.status = p.status; D.recent = p.recent || D.recent;
      if (p.drives) D.drives = p.drives;
      D.load.status = { state: 'ready', error: '' };
    }
  }

  function applyDisk(p) {
    if (!p) return;
    if (p.drive) D.drive = p.drive;
    const sc = p.scan || {}, v = p.view || {};
    D.disk = {
      scanning: !!sc.scanning, kind: sc.kind || '', targetName: sc.targetName || '', startedAt: sc.startedAt || 0,
      error: sc.error || '', cancelled: !!sc.cancelled, missing: !!sc.missing,
      hasScan: !!v.hasScan, scannedAt: v.scannedAt || 0, path: v.path || 'C:\\', name: v.name || '',
      scanStatus: v.scanStatus || '', partial: !!v.partial, unscanned: v.unscanned ?? null,
      totalSize: v.totalSize ?? null, entries: v.entries || [], breadcrumb: v.breadcrumb || [], canBack: !!v.canBack,
      drives: p.drives || D.disk.drives || [], target: p.target || D.disk.target || null,
      notice: p.notice || '', canAutoScan: !!p.canAutoScan
    };
    D.analyze = p.analyze || {};
    D.biggestFiles = p.biggestFiles || {};
  }

  let statusTimer = null, statusInFlight = false;
  async function pollStatusNow() {
    if (!BACKEND || statusInFlight) return;
    statusInFlight = true;
    try {
      const p = await call('GetStatus');
      applyStatus(p);
      if (ui.section === 'status') draw(false);
    } catch (e) { /* keep the last screen; the next tick retries */ }
    finally { statusInFlight = false; }
  }
  async function statusTick() {
    statusTimer = null;
    if (BACKEND && ui.section === 'status') {
      let min = false;
      try {
        if (window.runtime && window.runtime.WindowIsMinimised) min = await window.runtime.WindowIsMinimised();
      } catch (e) { min = false; }
      if (!min) await pollStatusNow(); // while minimised: no status polling
    }
    statusTimer = setTimeout(statusTick, D.load.status.state === 'ready' ? 2000 : 300); // fast first sample, then live every 2s
  }
  function nudgeStatus() {
    if (statusTimer) { clearTimeout(statusTimer); statusTimer = null; }
    if (!statusInFlight) statusTimer = setTimeout(statusTick, 30);
  }

  async function loadClean() {
    D.load.clean = { state: 'loading', error: '' };
    draw(true);
    try {
      const r = await call('LoadClean');
      if (r.state === 'missing') D.load.clean = { state: 'missing', error: '' };
      else if (r.state === 'error') D.load.clean = { state: 'error', error: r.error || 'Mole returned something Burrow could not read.' };
      else {
        D.clean = r.items || [];
        D.cleanHeadline = { bytes: r.headlineBytes ?? null, items: r.itemCount ?? null };
        D.cleanPlaces = r.places != null ? r.places : D.clean.length;
        ui.off = new Set(); ui.cleanOpen = new Set();
        D.load.clean = { state: D.clean.length ? 'ready' : 'empty', error: '' };
      }
    } catch (e) { D.load.clean = { state: 'error', error: errText(e) }; }
    if (ui.section === 'clean') draw();
  }

  function applyApps(p) {
    if (!p) return;
    D.appsScan = {
      scanning: !!p.scanning, startedAt: p.startedAt || 0, error: p.error || '', missing: !!p.missing,
      cancelled: !!p.cancelled, hasList: !!p.hasList, scannedAt: p.scannedAt || 0, fromCache: !!p.fromCache
    };
    D.apps = p.apps || [];
    if (p.missing) D.load.apps = { state: 'missing', error: '' };
    else if (p.error && !p.scanning) D.load.apps = { state: 'error', error: p.error };
    else if (p.scanning) D.load.apps = { state: p.hasList ? 'ready' : 'loading', error: '' };
    else if (p.cancelled) D.load.apps = { state: p.hasList ? 'ready' : 'cancelled', error: '' };
    else if (p.hasList) D.load.apps = { state: D.apps.length ? 'ready' : 'empty', error: '' };
    else D.load.apps = { state: 'empty', error: '' };
    if (D.load.apps.state === 'ready' && !D.apps.some(a => a.id === ui.app)) {
      ui.app = D.apps.length ? D.apps[0].id : null;
    }
  }

  let appsPollActive = false;
  async function pollAppsUntilDone() {
    if (appsPollActive) return;
    appsPollActive = true;
    try {
      while (D.appsScan.scanning) {
        await sleep(400);
        let p;
        try { p = await call('GetApps'); } catch (e) { break; }
        applyApps(p);
        if (ui.section === 'apps') draw(false);
      }
    } finally { appsPollActive = false; }
    if (ui.section === 'apps') draw();
  }

  async function loadApps() {
    D.load.apps = { state: 'loading', error: '' };
    ui.appError = ''; ui.appListScroll = 0; appScrollTop = 0;
    draw(true);
    try {
      const p = await call('LoadApps');
      applyApps(p);
    } catch (e) { D.load.apps = { state: 'error', error: errText(e) }; }
    if (ui.section === 'apps') draw();
    if (D.appsScan.scanning) pollAppsUntilDone();
  }

  async function cancelApps() {
    try {
      const p = await call('CancelApps');
      applyApps(p);
      if (ui.section === 'apps') draw();
    } catch (e) { /* next poll picks up the cancelled state */ }
  }

  async function loadHistory() {
    D.load.history = { state: 'loading', error: '' };
    draw(true);
    try {
      const r = await call('LoadHistory');
      if (r.state === 'missing') D.load.history = { state: 'missing', error: '' };
      else if (r.state === 'error') D.load.history = { state: 'error', error: r.error || 'Mole returned something Burrow could not read.' };
      else {
        D.history = { sessions: r.sessions || [] };
        D.load.history = { state: D.history.sessions.length ? 'ready' : 'empty', error: '' };
      }
    } catch (e) { D.load.history = { state: 'error', error: errText(e) }; }
    if (ui.section === 'history') draw();
  }

  async function startScan() {
    ui.notice = '';
    try {
      const p = await call('StartScan');
      applyDisk(p);
      D.load.disk = { state: 'ready', error: '' };
      if (ui.section === 'disk') draw(false);
      if (D.disk.scanning) pollDiskUntilDone();
    } catch (e) {
      D.disk.error = errText(e);
      if (ui.section === 'disk') draw();
    }
  }

  async function cancelScan() {
    try {
      const p = await call('CancelScan');
      applyDisk(p);
      if (ui.section === 'disk') draw();
    } catch (e) { /* next poll picks up the state */ }
  }

  async function drill(id) {
    ui.folder = null; ui.notice = '';
    try {
      const p = await call('Drill', id); // the frontend sends only the entry id, never a path
      applyDisk(p);
      if (ui.section === 'disk') draw(false);
      if (D.disk.scanning) pollDiskUntilDone();
    } catch (e) {
      ui.notice = errText(e);
      if (ui.section === 'disk') draw();
    }
  }

  async function diskBack() {
    ui.notice = '';
    try {
      const p = await call('Back');
      applyDisk(p);
      ui.folder = null;
      if (ui.section === 'disk') draw();
    } catch (e) { ui.notice = errText(e); if (ui.section === 'disk') draw(); }
  }

  let diskPollActive = false;
  async function pollDiskUntilDone() {
    if (diskPollActive) return;
    diskPollActive = true;
    try {
      while (D.disk.scanning) {
        await sleep(400);
        let p;
        try { p = await call('GetDisk'); } catch (e) { break; }
        applyDisk(p);
      }
    } finally { diskPollActive = false; }
    if (ui.section === 'disk') draw(false);
  }

  async function openDisk() {
    D.load.disk = { state: 'loading', error: '' };
    draw(true);
    try {
      const p = await call('GetDisk');
      applyDisk(p);
      D.load.disk = { state: 'ready', error: '' };
      if (D.disk.missing) { draw(); return; }
      if (ui.section === 'disk') draw();
      if (D.disk.canAutoScan && !D.disk.hasScan && !D.disk.scanning && !D.disk.error && !D.disk.cancelled) { await startScan(); return; }
      if (D.disk.scanning) pollDiskUntilDone();
    } catch (e) {
      D.load.disk = { state: 'error', error: errText(e) };
      if (ui.section === 'disk') draw();
    }
  }

  async function selectDrive(letter) {
    ui.notice = ''; ui.pickerOpen = false;
    try {
      const p = await call('SelectDrive', letter); // Go validates the letter against its own drive list
      applyDisk(p); ui.folder = null;
      if (ui.section === 'disk') draw();
    } catch (e) {
      ui.notice = errText(e);
      try { const p = await call('GetDisk'); applyDisk(p); } catch (e2) {}
      if (ui.section === 'disk') draw();
    }
  }

  async function chooseFolder() {
    ui.notice = '';
    try {
      const p = await call('ChooseFolder'); // Go opens the folder dialog and re-validates the path
      applyDisk(p); ui.folder = null; ui.pickerOpen = false;
      if (ui.section === 'disk') draw();
    } catch (e) { ui.notice = errText(e); if (ui.section === 'disk') draw(); }
  }

  async function openFolder() {
    const list = sortedApps(), pick = list.find(a => a.id === ui.app) || list[0];
    if (!pick || !pick.hasFolder) return;
    ui.appError = '';
    try { await call('OpenAppFolder', pick.id); } // only the app id is sent
    catch (e) { ui.appError = errText(e); }
    if (ui.section === 'apps') draw();
  }

  function rememberPage(section) {
    if (!BACKEND || !BACKEND.SetLastPage) return;
    if (section === 'settings' || !ALL_SECTIONS.includes(section)) return;
    Promise.resolve(call('SetLastPage', section)).catch(() => {});
  }

  function go(section) {
    if (!ALL_SECTIONS.includes(section)) return;
    ui.section = section; ui.notice = ''; ui.appError = ''; ui.pickerOpen = false;
    if (section !== 'settings') rememberPage(section);
    if (section === 'settings') { ui.resetConfirm = false; ui.settingsError = ''; draw(true); loadSettings(); return; }
    if (D.disabled[section]) { draw(true); return; }
    if (section === 'status') { draw(true); nudgeStatus(); return; }
    if (section === 'clean' && D.load.clean.state === 'idle') { loadClean(); return; }
    if (section === 'disk' && D.load.disk.state === 'idle') { openDisk(); return; }
    if (section === 'apps' && D.load.apps.state === 'idle') { loadApps(); return; }
    if (section === 'history' && D.load.history.state === 'idle') { loadHistory(); return; }
    draw(true);
    if (section === 'disk' && D.disk.scanning) pollDiskUntilDone();
    if (section === 'apps' && D.appsScan.scanning) pollAppsUntilDone();
  }

  function retrySection() {
    const sec = ui.section;
    if (sec === 'status') { D.load.status = { state: 'loading', error: '' }; draw(); pollStatusNow(); }
    else if (sec === 'clean') loadClean();
    else if (sec === 'disk') openDisk();
    else if (sec === 'apps') loadApps();
    else if (sec === 'history') loadHistory();
  }

  function applyUpdate() {
    const u = D.update, has = !!(u && u.available);
    const el = $('.update');
    if (el) {
      let html = '';
      if (has) html += `<span class="small mut notice">Mole ${esc(u.available)} is ready</span><button data-do="update">Update</button>`;
      html += `<button class="check" data-do="check-update" ${D.checking || D.updateBusy ? 'disabled' : ''}>${D.checking ? 'Checking…' : 'Check now'}</button>`;
      if (!has && D.checkMessage) html += `<span class="small mut notice">${esc(D.checkMessage)}</span>`;
      el.innerHTML = html;
    }
    if (has) {
      $('#notes').textContent = u.notes || '';
      $('#ver').textContent = `Mole ${u.available} is ready`;
      $('#from').textContent = `You have ${u.installed || 'Unknown'}.`;
    }
    const runBtn = document.querySelector('dialog button[data-do="run-update"]');
    if (runBtn) runBtn.disabled = D.updateBusy || !has;
    const prog = $('#update-progress');
    if (prog) prog.textContent = D.updateBusy ? (D.updateProgress || 'Working…') : (D.updateMessage || '');
  }

  function applyUpdateState(s) {
    if (!s) return;
    if (Object.prototype.hasOwnProperty.call(s, 'notice')) D.update = s.notice;
    if (s.disabled) D.disabled = s.disabled;
    if (typeof s.checkMessage === 'string') D.checkMessage = s.checkMessage;
    D.updateBusy = !!s.busy;
    D.updateProgress = s.progress || '';
    if (s.message) D.updateMessage = s.message;
    applyUpdate();
  }

  async function checkUpdate(force) {
    if (!BACKEND || !BACKEND.CheckUpdate) return;
    D.checking = true; D.checkMessage = ''; applyUpdate();
    try {
      const s = await call('CheckUpdate', !!force);
      D.checking = false;
      applyUpdateState(s);
    } catch (e) {
      D.checking = false; D.checkMessage = 'Could not check for updates.'; applyUpdate();
    }
  }

  let updatePoll = null;
  function stopUpdatePoll() { if (updatePoll) { clearInterval(updatePoll); updatePoll = null; } }

  // Only the dialog's Update button calls this; nothing updates on its own.
  async function runUpdate() {
    if (D.updateBusy) return;
    D.updateBusy = true; D.updateMessage = ''; D.updateProgress = 'Preparing to update Mole…';
    applyUpdate();
    try { await call('RunUpdate'); }
    catch (e) { D.updateBusy = false; D.updateMessage = errText(e); applyUpdate(); return; }
    stopUpdatePoll();
    const tick = async () => {
      try {
        const s = await call('GetUpdateState');
        D.updateMessage = s.message || D.updateMessage;
        applyUpdateState(s);
        if (!s.busy) {
          stopUpdatePoll();
          D.updateBusy = false; applyUpdate();
          draw();
          if (ui.section === 'status' && !D.disabled.status) nudgeStatus();
        }
      } catch (e) { /* keep polling */ }
    };
    updatePoll = setInterval(tick, 450);
    tick();
  }

  // ----- Settings -----
  const glassQuery = matchMedia('(prefers-color-scheme: dark)');
  function applySettingsLook() {
    const s = D.settings || {};
    const pref = q.get('theme');
    document.body.dataset.theme = pref || (s.theme === 'dark' ? 'dark' : s.theme === 'light' ? 'light' : (glassQuery.matches ? 'dark' : 'light'));
    document.body.classList.toggle('noglass', q.get('glass') === 'off' || s.glass === false);
  }
  glassQuery.addEventListener('change', applySettingsLook);

  async function loadSettings() {
    try {
      const si = await call('GetSettings');
      jsLog('settingsLoaded', JSON.stringify(si ? Object.keys(si) : null));
      D.settingsInfo = si;
      if (si && si.settings) D.settings = si.settings;
      applySettingsLook();
      if (ui.section === 'settings') draw(false);
    } catch (e) {
      jsLog('settingsError', errText(e));
      ui.settingsError = errText(e);
      if (ui.section === 'settings') draw(false);
    }
  }

  async function saveSettings(patch) {
    D.settings = Object.assign({}, D.settings, patch);
    applySettingsLook();
    ui.settingsError = '';
    try {
      const si = await call('SaveSettings', D.settings);
      D.settingsInfo = si;
      if (si && si.settings) D.settings = si.settings;
      applySettingsLook();
    } catch (e) { ui.settingsError = errText(e); }
    if (ui.section === 'settings') draw(false);
  }

  async function chooseMole() {
    ui.settingsError = ''; ui.settingsMessage = '';
    try {
      const si = await call('ChooseMoleLocation');
      D.settingsInfo = si;
      if (si && si.settings) D.settings = si.settings;
      ui.settingsMessage = 'Mole location saved.';
    } catch (e) { ui.settingsError = errText(e); }
    if (ui.section === 'settings') draw(false);
  }

  async function openProtectedFile() {
    ui.settingsError = ''; ui.settingsMessage = '';
    try { await call('OpenProtectedFile'); }
    catch (e) { ui.settingsError = errText(e); }
    if (ui.section === 'settings') draw(false);
  }

  async function openLogFolder() {
    ui.settingsError = ''; ui.settingsMessage = '';
    try { await call('OpenLogFolder'); }
    catch (e) { ui.settingsError = errText(e); }
    if (ui.section === 'settings') draw(false);
  }

  async function resetSettings() {
    ui.settingsError = ''; ui.settingsMessage = '';
    try {
      const si = await call('ResetSettings');
      D.settingsInfo = si;
      if (si && si.settings) D.settings = si.settings;
      ui.resetConfirm = false;
      applySettingsLook();
    } catch (e) { ui.settingsError = errText(e); }
    if (ui.section === 'settings') draw(false);
  }

  async function settingsCheckNow() {
    ui.settingsError = ''; ui.settingsMessage = '';
    await checkUpdate(true);
    try {
      const si = await call('GetSettings');
      D.settingsInfo = si;
      if (si && si.settings) D.settings = si.settings;
    } catch (e) { /* sidebar already shows any check message */ }
    if (ui.section === 'settings') draw(false);
  }

  // ----- Events -----
  document.addEventListener('click', e => {
    const openEl = e.target.closest('[data-clean-open]');
    if (openEl) { const i = +openEl.dataset.cleanOpen; ui.cleanOpen.has(i) ? ui.cleanOpen.delete(i) : ui.cleanOpen.add(i); draw(); return; }
    const setBtn = e.target.closest('[data-set-theme]');
    if (setBtn) { saveSettings({ theme: setBtn.dataset.setTheme }); return; }
    const b = e.target.closest('button');
    if (b) {
      const d = b.dataset;
      if (d.go) go(d.go);
      else if (d.folder !== undefined) {
        if (d.id && d.dir === '1') drill(d.id); // folders can be drilled; files and groups only select
        else { ui.folder = d.folder; draw(); }
      }
      else if (d.app) { ui.app = d.app; ui.appError = ''; draw(); }
      else if (d.do === 'update') { if (D.update && D.update.available) { $('dialog').showModal(); Glass.attach(document.body); } }
      else if (d.do === 'close') $('dialog').close();
      else if (d.do === 'check-update') checkUpdate(true);
      else if (d.do === 'run-update') runUpdate();
      else if (d.do === 'scan') startScan();
      else if (d.do === 'cancel') cancelScan();
      else if (d.do === 'cancel-apps') cancelApps();
      else if (d.do === 'back') diskBack();
      else if (d.do === 'open') openFolder();
      else if (d.do === 'retry') retrySection();
      else if (d.do === 'picker') { ui.pickerOpen = !ui.pickerOpen; draw(); }
      else if (d.do === 'choose-folder') chooseFolder();
      else if (d.do === 'choose-mole') chooseMole();
      else if (d.do === 'open-protected') openProtectedFile();
      else if (d.do === 'open-logs') openLogFolder();
      else if (d.do === 'reset-ask') { ui.resetConfirm = true; draw(); }
      else if (d.do === 'reset-cancel') { ui.resetConfirm = false; draw(); }
      else if (d.do === 'reset') resetSettings();
      else if (d.do === 'settings-check') settingsCheckNow();
      // clean and uninstall are not wired: version 1 never deletes.
      return;
    }
    const drv = e.target.closest('[data-drive]');
    if (drv && ui.section === 'disk') selectDrive(drv.dataset.drive);
  });
  document.addEventListener('keydown', e => {
    if ((e.key === 'Enter' || e.key === ' ') && e.target.matches && e.target.matches('[data-clean-open]')) { e.preventDefault(); e.target.click(); }
    if ((e.key === 'Enter' || e.key === ' ') && e.target.matches && e.target.matches('[data-drive]')) { e.preventDefault(); selectDrive(e.target.dataset.drive); }
  });
  document.addEventListener('change', e => {
    const i = e.target.dataset.clean;
    if (i !== undefined) { ui.off.has(+i) ? ui.off.delete(+i) : ui.off.add(+i); draw(); return; }
    const setting = e.target.dataset.setting;
    if (setting === 'glass') saveSettings({ glass: e.target.checked });
    else if (setting === 'dailyCheck') saveSettings({ dailyCheck: e.target.checked });
    else if (setting === 'start') saveSettings({ start: e.target.value });
    else if (setting === 'defaultDrive') saveSettings({ defaultDrive: e.target.value });
  });
  document.addEventListener('input', e => {
    if (e.target.id === 'search') {
      ui.search = e.target.value; ui.appListScroll = 0;
      const al = $('.applist'); if (al) al.scrollTop = 0;
      draw();
    }
  });
  document.addEventListener('scroll', e => {
    const el = e.target;
    if (el && el.id === 'applist' && ui.section === 'apps') {
      const top = el.scrollTop;
      // Ignore the echo of our own scrollTop assignment below; otherwise each
      // DOM replacement fires another scroll event and the list runs away.
      if (Math.abs(top - appScrollTop) < 0.5) return;
      appScrollTop = top;
      ui.appListScroll = top;
      el.innerHTML = appListHtml(top);
      el.scrollTop = top; // replacing the rows must not jump back to the top
      hydrateIcons(); // ask only for the icons of rows now on screen
      if (D.debug) jsLog('scroll', JSON.stringify({ top: el.scrollTop, rows: el.querySelectorAll('.app-row').length, height: el.scrollHeight, client: el.clientHeight, text: [...el.querySelectorAll('.app-row')].slice(0, 3).map(r => r.innerText.replace(/\n/g, ' ')) }));
    }
  }, true);

  window.addEventListener('resize', () => {
    if (ui.section === 'disk' && D.load.disk.state === 'ready' && D.disk.hasScan) renderStrata();
  });

  setInterval(() => {
    document.querySelectorAll('[data-elapsed]').forEach(el => {
      const start = +el.dataset.elapsed;
      if (!start) { el.textContent = 'Elapsed 0:00'; return; }
      const s = Math.max(0, Math.floor((Date.now() - start) / 1000));
      el.textContent = `Elapsed ${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
      if (D.debug && el._last !== s) { el._last = s; jsLog('elapsed', `${ui.section} ${el.textContent}`); }
    });
    document.querySelectorAll('[data-elapsed-short]').forEach(el => {
      const start = +el.dataset.elapsedShort;
      if (!start) { el.textContent = '0:00'; return; }
      const s = Math.max(0, Math.floor((Date.now() - start) / 1000));
      el.textContent = `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
    });
  }, 250);

  applySettingsLook();
  $('.menu').insertAdjacentHTML('beforeend', SECTIONS.map(s => `<button data-go="${s.toLowerCase()}">${s}</button>`).join(''));

  async function boot() {
    D.load.status = { state: 'loading', error: '' };
    draw();
    Glass.attach(document.body);
    if (!BACKEND) return;
    try {
      const init = await call('Init');
      D.now = init.now || D.now;
      D.actions = init.actions || D.actions;
      D.update = init.update ?? null;
      D.disabled = init.disabled || {};
      if (init.settings) D.settings = init.settings;
      if (init.burrowVersion) { const bv = $('#burrow-version'); if (bv) bv.textContent = 'v' + init.burrowVersion; }
      D.debug = !!init.debug;
      if (init.drive) D.drive = init.drive;
      applySettingsLook();
      if (!q.get('section') && D.settings.start && (D.settings.start === 'last' || ALL_SECTIONS.includes(D.settings.start))) {
        if (D.settings.start === 'last') {
          const lp = D.settings.lastPage;
          ui.section = (lp && lp !== 'settings' && lp !== 'last' && ALL_SECTIONS.includes(lp)) ? lp : 'status';
        } else if (D.settings.start !== 'settings') {
          ui.section = D.settings.start;
        }
      }
    } catch (e) { /* the screens show their own errors when they load */ }
    applyUpdate();
    if (ui.section === 'status') { draw(); statusTick(); }
    else go(ui.section);
    if (BACKEND && BACKEND.CheckUpdate) checkUpdate(false);
  }
  boot();
})();
