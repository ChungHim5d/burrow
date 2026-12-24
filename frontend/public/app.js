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
    pickerOpen: false, resetConfirm: false, settingsMessage: '', settingsError: '',
    cleanTab: 'cleanup', cleanShowResult: false, cleanError: '', cleanKeepMsg: '', lastKept: null, setupSel: new Set(), setupResult: null,
    modal: null, interruptMsg: null, appFlow: null, uninstallAppId: null, leftoverSel: new Set(), leftoverView: null, leftoverResult: null,
    diskTab: 'layers', keptError: '', keptMsg: ''
  };

  // No sample data lives here: everything starts empty until the backend answers.
  const D = {
    now: '', actions: { clean: false, uninstall: false }, update: null,
    disabled: {}, checkMessage: '', checking: false, updateBusy: false, updateProgress: '', updateMessage: '',
    status: null, recent: { cpu: [], memory: [], network: [] }, drives: [],
    settings: { theme: 'system', glass: true, start: 'status', defaultDrive: 'C', dailyCheck: true },
    settingsInfo: null,
    clean: [], cleanHeadline: { bytes: null, items: null }, cleanPlaces: 0,
    cleanState: null, cleanRun: null, cleanPreviewId: '', cleanTotalText: 'Unknown', cleanTotalBytes: null, cleanPreviewAt: '',
    setup: { loading: false, error: '', items: [], notice: '', scannedAt: 0 },
    uninstallState: null, largest: { loading: false, error: '', files: [], loaded: false },
    kept: { loading: false, error: '', data: null },
    cleanInterrupted: null,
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
  const headNowrap = (title, text, right = '') => `<header class="head nowrap"><div><h1>${esc(title)}</h1><p>${esc(text)}</p></div>${right}</header>`;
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
  const WARN = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 1.8l6.6 11.7H1.4z" stroke-linejoin="round"/><path d="M8 6.4v3.4M8 11.6v.1"/></svg>';
  const TICK = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 8.5l3.2 3L13 4.8" stroke-linecap="round" stroke-linejoin="round"/></svg>';
  const plural = (n, one, many) => `${n.toLocaleString('en-GB')} ${n === 1 ? one : many}`;
  const fmtSizeOpt = (bytes, atLeast) => bytes == null ? 'Unknown' : (atLeast ? 'At least ' : '') + size(bytes);
  const resultHead = (title, text, warn) => `<header class="head"><div><div class="result-head"><span class="done-mark ${warn ? 'warn' : ''}">${warn ? WARN : TICK}</span><h1>${esc(title)}</h1></div><p>${esc(text)}</p></div></header>`;
  const askOpen = html => { const d = $('#ask'); if (!d) return; d.innerHTML = html; if (!d.open) d.showModal(); if (window.Glass) Glass.attach(document.body); };
  const askClose = () => { const d = $('#ask'); if (d && d.open) d.close(); ui.modal = null; };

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
      return cleanScreen();
    },
    disk() {
      if (ui.diskTab === 'largest') return diskLargestScreen();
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
        diskTabsHtml() +
        `<div class="cols"><section class="strata" id="strata" aria-label="What fills the drive"></section>
        <section class="glass panel detail" aria-live="polite">${detail}</section></div>`;
    },
    apps() {
      if (ui.appFlow === 'flow') return appFlowScreen();
      return appsListScreen();
    },
    history() {
      const NAMES = { clean: 'Clean', purge: 'Project files', installer: 'Old installers', uninstall: 'Uninstall', optimize: 'Optimise' };
      const H = window.HistoryModel.summarize(D.history.sessions, D.now);
      if (H.empty) return states.empty();
      const ticks = H.ticks.map(t => `<i class="${t.on ? 'on' : ''}" ${t.on ? `style="height:${t.height}px"` : ''}></i>`).join('');
      const months = H.months.map(m => `<span${m.left != null ? ` style="left:${m.left}%"` : ''}>${esc(m.label)}</span>`).join('');
      const rows = H.rows.map(r => `<tr><td class="med">${new Date(r.dayMs).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', timeZone: 'UTC' })}</td><td class="mut" style="text-align:left">${esc(NAMES[r.command] || r.command)}</td><td class="mut num">${r.skipped == null ? 'Unknown' : r.skipped}</td><td class="big num">${r.cleared == null ? 'Unknown' : r.cleared}</td></tr>`).join('');
      return head(H.total == null ? 'Unknown items cleared' : `${plural(H.total, 'item', 'items')} cleared`, `${H.count} ${H.count === 1 ? 'cleanup' : 'cleanups'} since ${H.sinceMonth}`) +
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
        protectedPanel(),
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
      if (sec === 'clean') return screens.clean();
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
    mainEl.innerHTML = closeBlockedScreen(ui, pickScreen(), animate);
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


  // ----- 0.2.0 screens and flows (Clean, Setup files, Uninstall/Leftovers, Largest files, Protected places) -----
  function cleanTabs(active) {
    return `<div class="seg tabs" role="tablist"><button role="tab" aria-pressed="${active === 'cleanup'}" data-do="clean-tab" data-tab="cleanup">Cleanup</button><button role="tab" aria-pressed="${active === 'setup'}" data-do="clean-tab" data-tab="setup">Old setup files</button></div>`;
  }
  function interruptCallout() {
    if (!ui.interruptMsg) return '';
    return `<div class="callout warn">${WARN}<div><b>Interrupted or unknown</b><p>${esc(ui.interruptMsg)}</p><button class="pbtn" data-do="ack-interrupted">OK</button></div></div>`;
  }
  function cleanTone(i) { return 'tone' + Math.min(i, 4); }
  function cleanNothing() {
    return head('Nothing to clean', 'Mole checked its own list of places, not whole drives, and found nothing worth removing right now.') +
      `<div class="diskbar">${cleanTabs('cleanup')}<span class="fresh small mut">Checked just now · <button class="linkbtn" data-do="clean-refresh">Check again</button></span></div>` +
      `<div class="state"><span class="done-mark">${TICK}</span><h2>All tidy</h2><span class="mut">Check again another day, or look at old setup files.</span>${btn('Check again', 'clean-refresh')}</div>`;
  }
  let toastTimer = 0;
  function showToast(msg) {
    let t = document.getElementById('toast');
    if (!t) { t = document.createElement('div'); t.id = 'toast'; t.className = 'toast'; t.setAttribute('role', 'status'); t.setAttribute('aria-live', 'polite'); document.body.appendChild(t); }
    t.textContent = msg; t.hidden = false;
    clearTimeout(toastTimer); toastTimer = setTimeout(() => { t.hidden = true; }, 8000);
  }
  function hideToast() {
    clearTimeout(toastTimer);
    const t = document.getElementById('toast');
    if (t) t.hidden = true;
  }
  // Closing is refused while a clean or a Recycle Bin move runs; the backend
  // emits one of these events with a plain message. The message stays in
  // ui.closeMsg and is drawn at the top of every page until that run finishes.
  // [close-blocked-events:start]
  const CLOSE_BLOCKED_FALLBACK = {
    'clean-close-blocked': 'Clean is still running. Burrow will stay open until it finishes.',
    'recycle-close-blocked': 'Files are still being moved to the Recycle Bin. Wait for that to finish before closing Burrow.'
  };
  function closeBlockedText(msg, fallback) {
    return (typeof msg === 'string' && msg.trim()) ? msg : fallback;
  }
  function closeBlockedHtml(msg) {
    return msg ? `<div class="callout warn close-blocked" role="alert">${WARN}<div>${esc(msg)}</div></div>` : '';
  }
  function closeBlockedScreen(ui, inner, animate) {
    return `<div class="screen ${animate ? 'enter' : ''}">${closeBlockedHtml(ui.closeMsg)}${inner}</div>`;
  }
  function wireCloseBlockedEvents(runtime, ui, hooks) {
    Object.keys(CLOSE_BLOCKED_FALLBACK).forEach(name => {
      runtime.EventsOn(name, msg => {
        ui.closeMsg = closeBlockedText(msg, CLOSE_BLOCKED_FALLBACK[name]);
        ui.closeBlockedEvent = name;
        if (hooks && hooks.showed) hooks.showed(ui.closeMsg);
      });
    });
  }
  function clearCloseBlocked(ui, hooks, eventName) {
    if (!ui.closeMsg) return false;
    if (eventName && ui.closeBlockedEvent !== eventName) return false;
    ui.closeMsg = null;
    ui.closeBlockedEvent = null;
    if (hooks && hooks.cleared) hooks.cleared();
    return true;
  }
  // [close-blocked-events:end]
  function cleanProgress(run) {
    const started = Date.parse(run.startedAt) || Date.now();
    const places = run.places || [];
    const list = places.length
      ? `<div class="places">${places.map(p => `<div><span class="mark">${TICK}</span><span class="grow">${esc(p)}</span></div>`).join('')}</div>`
      : '<p class="small mut" style="margin:0">Places appear here as Mole reports them.</p>';
    return head('Cleaning…', 'Mole is removing the files it listed. You can keep using your PC.') +
      `<section class="glass panel busy"><div class="now"><span class="spin"></span><div><span class="med">Mole is cleaning</span><span class="small mut" style="display:block">This cannot be cancelled and Burrow stays open until Mole finishes.</span></div></div>${list}<div class="bfoot"><span>${elapsed(started)}</span><span class="small mut">No progress percentage is shown, only places Mole reports.</span></div></section>`;
  }
  function cleanResult(run) {
    clearCloseBlocked(ui, { cleared: hideToast }, 'clean-close-blocked');
    const failed = run.status !== 'ok';
    const freedKnown = run.freedBytes != null;
    const title = failed ? 'Cleaning stopped' : freedKnown ? `${size(run.freedBytes)} freed` : 'Clean finished';
    const freedText = run.freedText || 'Unknown';
    const sub = failed ? (run.error || 'Mole did not finish cleanly.') : (run.errorLines > 0 ? `${plural(run.errorLines, 'error line', 'error lines')} reported by Mole.` : freedText);
    const places = run.places || [];
    const list = places.length ? `<section class="glass panel list" style="padding:8px 30px"><div class="places">${places.map(p => `<div><span class="mark">${failed ? `<span style="color:var(--warn)">${WARN}</span>` : TICK}</span><span class="grow">${esc(p)}</span></div>`).join('')}</div></section>` : '';
    const callout = failed ? `<div class="callout warn">${WARN}<div><b>${esc(run.error || 'Mole did not finish cleanly.')}</b>${run.errorLines ? `<p>Mole reported ${plural(run.errorLines, 'error line', 'error lines')}. Some items may not have been removed.</p>` : ''}</div></div>` : '';
    const detail = `<div class="callout">${INFO}<div>${sub === freedText ? '' : esc(freedText)}${run.summaryText && run.summaryText !== freedText && !sub.includes(run.summaryText) ? `<p>${esc(run.summaryText)}</p>` : ''}<p>This run is saved to Mole's history.</p></div></div>`;
    return resultHead(title, sub, failed) + callout + detail + list +
      `<footer class="bottom"><span class="mut">Saved to History.</span><div>${btn('See History', 'history')}${btn('Done', 'clean-done', 'main')}</div></footer>`;
  }
  function cleanTotal() {
    if (D.cleanTotalText && D.cleanTotalText !== 'Unknown') return { text: D.cleanTotalText, bytes: D.cleanTotalBytes };
    if (D.cleanTotalBytes != null) return { text: size(D.cleanTotalBytes), bytes: D.cleanTotalBytes };
    const secs = D.clean || [];
    const known = secs.filter(c => c.bytes != null);
    if (known.length) {
      const sumBytes = sum(known, c => c.bytes);
      const unknown = known.length < secs.length || known.some(c => c.atLeast);
      return { text: (unknown && !(D.cleanTotalText || '').startsWith('At least') ? 'At least ' + size(sumBytes) : size(sumBytes)), bytes: sumBytes };
    }
    return { text: 'Unknown', bytes: null };
  }
  function cleanPreview(p) {
    const sections = D.clean || [];
    const totalText = cleanTotal().text;
    const kept = ui.lastKept;
    const bandsKnown = sections.length > 0 && sections.every(c => c.bytes != null && !c.atLeast);
    const bands = bandsKnown ? sections.map((c, i) => `<i class="${cleanTone(i)}" style="flex:${Math.max(c.bytes / 1024 ** 2, 0.05)} 1 0"></i>`).join('') : '';
    const rows = sections.map((c, i) => {
      const open = ui.cleanOpen.has(c.id);
      const items = c.items || [];
      const countText = c.count != null ? (c.countAtLeast ? `at least ${plural(c.count, 'item', 'items')}` : plural(c.count, 'item', 'items')) : '';
      const sub = open ? `<span class="sub small mut">${items.map(f => `<div><span class="cut">${esc(f.name)}</span><span class="num">${esc(fmtSizeOpt(f.bytes, f.atLeast))}${f.count != null ? ' · ' + f.count + (f.countAtLeast ? '+' : '') : ''}</span>${f.canKeep ? `<button class="linkbtn" data-do="keep-item" data-id="${esc(f.id)}">Keep this</button>` : `<span class="small mut" title="${esc(f.keepReason || '')}">${esc(f.keepReason || "Can't be kept here")}</span>`}</div>`).join('') || '<div>No details listed.</div>'}</span>` : '';
      const keepTitle = c.canKeepSection ? 'Add all paths in this section to Mole\'s protected places' : (c.keepReason || '');
      const keepBtn = c.canKeepSection ? `<button class="pbtn keep" data-do="keep-section" data-id="${esc(c.id)}" title="${esc(keepTitle)}">Keep this</button>` : '';
      const sizeTxt = fmtSizeOpt(c.bytes, c.atLeast);
      return `<div class="row nobox ${cleanTone(i)}${open ? ' open' : ''}"><span class="chip"></span><span class="grow"><span data-clean-open="${esc(c.id)}" role="button" tabindex="0" aria-expanded="${open}" style="display:block;cursor:pointer"><span class="med">${esc(c.name)}</span><span class="small mut" style="display:block">${esc(c.note || '')}${c.note ? ' · ' : ''}${countText ? countText + ' · ' : ''}${open ? 'Hide details' : countText ? `Show details (${countText})` : 'Show details'}</span></span>${sub}</span><span class="big num" style="${c.atLeast ? 'font-size:16px' : ''}">${esc(sizeTxt)}</span>${keepBtn}</div>`;
    }).join('');
    const notice = kept ? `<div class="notice" role="status">${INFO}<span>${esc(kept.label || 'This place')} is now protected. <button class="linkbtn" data-do="undo-kept" data-id="${esc(kept.entryId)}">Undo</button> or manage it later in Settings › Protected places.</span></div>` : '';
    const err = ui.cleanError ? `<div class="callout warn">${WARN}<div>${esc(ui.cleanError)}</div></div>` : '';
    const fresh = D.cleanPreviewAt ? `Fresh preview ${esc(fmtWhen(Date.parse(D.cleanPreviewAt) || Date.now()))}` : 'Checked just now';
    return headNowrap(totalText === 'Unknown' ? 'How much can go is Unknown' : `${totalText} can go`,
      `From ${plural(sections.length, 'place', 'places')}. Mole checks again right before cleaning. Checks Mole's own list of places, not whole drives.`,
      `<div class="act"><div>${btn(`Clean ${totalText}…`, 'clean-ask', 'main', !sections.length)}</div><span class="small mut">Deleted for good, not sent to the Recycle Bin.</span></div>`) +
      `<div class="diskbar">${cleanTabs('cleanup')}<span class="fresh small mut">${fresh} · <button class="linkbtn" data-do="clean-refresh">Check again</button></span></div>` +
      interruptCallout() + notice + err +
      (bands ? `<div class="bands" aria-hidden="true">${bands}</div>` : '') + `<section class="glass panel list">${rows}</section>`;
  }
  function setupView() {
    const S = D.setup || { items: [], loading: false, error: '' };
    const items = S.items || [];
    const picked = items.filter(it => ui.setupSel.has(it.id));
    if (ui.setupResult) {
      const r = ui.setupResult, moved = r.moved || [], left = r.left || [], failed = r.failed || [], unc = r.unconfirmed || [];
      const title = moved.length ? `${plural(moved.length, 'file', 'files')} moved to the Recycle Bin` : 'No files were moved to the Recycle Bin';
      const list = [].concat(moved.map(i => ({ ...i, st: 'Moved' })), left.map(i => ({ ...i, st: i.reason || 'Left' })), failed.map(i => ({ ...i, st: i.reason || 'Failed' })), unc.map(i => ({ ...i, st: i.reason || 'Not confirmed' })));
      return resultHead(title, 'Items moved to the Recycle Bin can be restored from there until it is emptied.', !moved.length) +
        (list.length ? `<section class="glass panel pick"><div class="listhead"><span>Result</span></div>${list.map(i => `<label style="cursor:default"><span class="ftile">msi</span><span class="grow"><span class="med cut">${esc(i.name || i.path || '')}</span><span class="small mut cut">${esc(i.st)}</span></span><span class="num">${i.sizeBytes != null ? size(i.sizeBytes) : ''}</span></label>`).join('')}</section>` : '') +
        `<footer class="bottom"><span class="mut">Saved to History.</span><div>${btn('Done', 'setup-done', 'main')}</div></footer>`;
    }
    const tabs = `<div class="diskbar">${cleanTabs('setup')}<span class="fresh small mut">${S.scannedAt ? 'Scanned ' + esc(fmtWhen(S.scannedAt)) : 'Checked just now'} · <button class="linkbtn" data-do="setup-refresh">Check again</button></span></div>`;
    if (S.loading && !items.length) return head('Old setup files', 'Looking for old downloaded installers in Downloads.') + tabs + `<div class="state"><h2>Checking Downloads</h2><span class="mut">Only .msi files directly in Downloads that are at least 14 days old are listed.</span></div>`;
    if (S.error) return head('Old setup files', 'Burrow could not read your Downloads folder.') + tabs + states.error(S.error);
    if (!items.length) return head('No old setup files', 'Mole found no downloaded installers to tidy.') + tabs +
      `<div class="state"><span class="done-mark">${TICK}</span><h2>Nothing to tidy here</h2><span class="mut">${esc(S.notice || 'Setup files you download later will show up here.')}</span>${btn('Check again', 'setup-refresh')}</div>`;
    const knownTotal = items.every(it => it.size_bytes != null) ? sum(items, it => it.size_bytes) : null;
    const pickedTotal = picked.every(it => it.size_bytes != null) ? sum(picked, it => it.size_bytes) : null;
    const list = items.map(it => `<label><input type="checkbox" data-setup-id="${esc(it.id)}" ${ui.setupSel.has(it.id) ? 'checked' : ''} aria-label="${esc(it.name)}"><span class="ftile">msi</span><span class="grow"><span class="med cut">${esc(it.name)}</span><span class="small mut cut" title="${esc(it.path)}">${esc(it.path)} · ${it.modified_at ? esc(new Date(it.modified_at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })) : 'Date Unknown'}</span></span><span class="big num">${it.size_bytes != null ? size(it.size_bytes) : 'Unknown'}</span></label>`).join('');
    return headNowrap(knownTotal == null ? `${plural(items.length, 'old setup file', 'old setup files')}` : `${size(knownTotal)} of setup files`,
      `${plural(items.length, 'downloaded installer', 'downloaded installers')}. Nothing is chosen until you tick it.`,
      `<div class="act"><div>${btn(picked.length ? `Move ${plural(picked.length, 'file', 'files')} to Recycle Bin…` : 'Move to Recycle Bin…', 'setup-ask', 'main', !picked.length)}</div><span class="small mut">Chosen files go to the Recycle Bin.</span></div>`) + tabs +
      (S.notice ? `<div class="callout">${INFO}<div>${esc(S.notice)}</div></div>` : '') +
      `<section class="glass panel pick"><div class="listhead"><span>${picked.length ? `${picked.length} of ${items.length} chosen${pickedTotal != null ? ' · ' + size(pickedTotal) : ''}` : 'None chosen'}</span><button class="linkbtn" data-do="setup-all">Choose all</button></div>${list}</section>`;
  }
  function cleanScreen() {
    const st = D.cleanState || {};
    if (ui.cleanTab === 'setup') return setupView();
    const run = D.cleanRun || (st.run || null);
    if (run && run.status === 'running') return cleanProgress(run);
    const L = D.load.clean || {};
    if (L.state === 'missing') return states.missing();
    if (L.state === 'error') return states.error(L.error || 'Mole returned something Burrow could not read.');
    if (ui.cleanShowResult && run && run.status !== 'running' && st.phase === 'done') return cleanResult(run);
    if (L.state === 'idle' || (L.state === 'loading' && !D.cleanState)) return states.loading('Checking what can be cleaned', 'Mole is doing a dry run. Nothing is removed.');
    if (!D.clean || !D.clean.length) return interruptCallout() + cleanNothing();
    return interruptCalloutIfNeeded() + cleanPreview(st.preview);
  }
  function interruptCalloutIfNeeded() { return ''; }
  function protectedPanel() {
    const K = D.kept || {};
    const data = K.data;
    if (K.error) return `<section class="glass panel set" id="protected"><h3>Protected places</h3><p class="small mut">${esc(K.error)}</p>${row('', '', `<button class="pbtn" data-do="open-protected">Open the list file</button>`)}</section>`;
    if (!data) return `<section class="glass panel set" id="protected"><h3>Protected places</h3><p class="small mut">Loading protected places…</p></section>`;
    const entries = data.entries || [];
    const rows = entries.map(e => {
      if (e.source === 'Added by Burrow') {
        return `<li><span class="grow"><span class="med cut path" title="${esc(e.line)}"><bdi>${esc(e.line)}</bdi></span><span class="small mut cut">Kept from Clean${e.label ? ' · ' + esc(e.label) : ''}${e.addedAt ? ' · ' + esc(fmtWhen(Date.parse(e.addedAt) || Date.now())) : ''}${e.note ? ' · ' + esc(e.note) : ''}</span></span>${e.canUndo ? `<button class="pbtn" data-do="undo-kept" data-id="${esc(e.id)}">Undo</button>` : ''}</li>`;
      }
      return `<li><span class="grow"><span class="med cut path" title="${esc(e.line)}"><bdi>${esc(e.line)}</bdi></span><span class="small mut">Added in the list file</span></span><span class="tag">In the file</span></li>`;
    }).join('');
    return `<section class="glass panel set" id="protected"><h3>Protected places</h3>
      <p class="small mut" style="margin:0 0 4px">Mole never cleans these. Places you keep from the Clean page appear here; Undo lets Mole clean them again.</p>
      <ul class="prot">${rows || '<li class="empty" style="border:0">Nothing kept yet. Use Keep this on the Clean page to protect a place.</li>'}</ul>
      <p class="note" style="margin:14px 0 6px">${INFO}<span>${esc(data.note || 'Mole also protects places built into Mole itself.')}</span></p>
      ${data.warning ? `<p class="small mut" style="color:var(--warn)">${esc(data.warning)}</p>` : ''}
      <div class="set-row"><div><span class="med">${plural(entries.length, 'place', 'places')}</span><span class="small mut">Edit the file for anything else.</span></div><button class="pbtn" data-do="open-protected" ${data.exists ? '' : 'disabled'}>Open the list file</button></div>
      ${ui.keptMsg ? `<p class="small mut" role="status">${esc(ui.keptMsg)}</p>` : ''}${ui.keptError ? `<p class="small mut" role="status" style="color:var(--warn)">${esc(ui.keptError)}</p>` : ''}</section>`;
  }
  function diskTabsHtml() {
    return `<div class="diskbar"><div class="seg tabs" role="tablist"><button role="tab" aria-pressed="${ui.diskTab === 'layers'}" data-do="disk-tab" data-tab="layers">Layers</button><button role="tab" aria-pressed="${ui.diskTab === 'largest'}" data-do="disk-tab" data-tab="largest">Largest files</button></div><span></span></div>`;
  }
  function diskLargestScreen() {
    const k = D.disk || {}, dv = D.drive || {}, L = D.largest || { files: [], loading: false, error: '' };
    const meta = k.scanning ? 'Scanning…' : k.hasScan ? (k.scannedAt ? 'Scanned ' + fmtWhen(k.scannedAt) + (k.partial ? ' · Partial scan' : '') : 'Scanned') : 'Not scanned yet';
    const tools = `<div class="tools">${k.scanning ? elapsed(k.startedAt) + btn('Cancel', 'cancel') : btn(k.hasScan ? 'Scan again' : 'Scan', 'scan')}</div>`;
    let body;
    const hasList = !(L.loading && !L.files.length) && !L.error && L.files.length > 0;
    if (L.loading && !L.files.length) body = `<div class="state"><h2>Reading largest files…</h2><span class="mut">From the current Disk scan.</span></div>`;
    else if (L.error) body = `<div class="state"><h2>Could not read largest files</h2><span class="mut">${esc(L.error)}</span></div>`;
    else if (!L.files.length) body = `<div class="state"><h2>No largest files listed</h2><span class="mut">Scan Disk first to list the largest files.</span>${btn('Scan', 'scan', 'main')}</div>`;
    else body = `<div style="padding:0 30px"><div class="listhead" style="flex-wrap:wrap;row-gap:4px"><span>The ${L.files.length} largest files from this scan</span><span class="note" style="font-size:13px">${INFO}<span>Big doesn't mean safe to delete.</span></span></div></div>` +
      `<div class="big-list">${L.files.map((f, i) => `<div class="frow"><span class="rank num">${i + 1}</span><span class="ftile">${esc((f.name.match(/\.([a-z0-9]+)$/i) || [, 'file'])[1].slice(0, 4))}</span><span class="grow"><span class="med cut">${esc(f.name)}</span><span class="small mut cut path" title="${esc(f.parent || '')}"><bdi>${esc(f.parent || '')}</bdi></span>${f.note ? `<span class="small mut">${esc(f.note)}</span>` : ''}</span><span class="num">${f.size != null ? size(f.size) : 'Unknown'}</span><button class="pbtn" data-do="show-in-folder" data-id="${esc(f.id)}">Show in folder</button></div>`).join('')}</div>`;
    return head(dv.free == null ? 'Free space Unknown' : size(dv.free) + ' free', dv.total != null && dv.free != null ? `${size(dv.total - dv.free)} of ${size(dv.total)} used` : 'Space used is Unknown', tools) +
      diskTabsHtml() + `<p class="small mut" style="margin:-14px 0 0">${esc(meta)}</p><div class="cols" style="grid-template-columns:minmax(0,1fr)"><section class="glass panel list-frame" style="grid-template-rows:${hasList ? 'auto minmax(0,1fr)' : 'minmax(0,1fr)'}">${body}</section></div>`;
  }
  function appsListScreen() {
    const sc = D.appsScan || {};
    const list = sortedApps(), pick = list.find(a => a.id === ui.app) || list[0] || null;
    const detail = !pick ? '<section class="detail" style="padding:20px 0 0" aria-live="polite"><span class="mut">No app selected.</span></section>' : (() => {
      const rows = [['Publisher', pick.publisher], ['Version', pick.version], ['Folder', pick.path]].map(([k, v]) => `<div class="between"><dt class="mut">${k}</dt><dd class="cut" title="${esc(v || '')}">${esc(v || 'Unknown')}</dd></div>`).join('');
      const err = ui.appError ? `<p class="small mut" style="margin:14px 0 0">${esc(ui.appError)}</p>` : '';
      return `<section class="detail" style="padding:20px 0 0" aria-live="polite"><div class="detail-head">${icoSlot('app', pick.id, 112, 56, pick.name)}<h2>${esc(pick.name)}</h2></div><div class="huge" style="${pick.size_bytes == null ? 'font-size:34px' : ''}">${size(pick.size_bytes)}</div><dl>${rows}</dl><div class="btn-line"><div style="display:flex;gap:12px">${btn('Uninstall…', 'uninstall-ask', 'main', !D.actions.uninstall)}${btn('Open folder', 'open', '', !pick.hasFolder)}</div><p class="small mut" style="margin:14px 0 0">Opens the app's own uninstaller.</p>${err}</div></section>`;
    })();
    const notes = [];
    if (!sc.scanning && sc.cancelled) notes.push('Listing cancelled.');
    if (sc.hasList && sc.scannedAt) notes.push(sc.scanning || sc.fromCache ? `Showing the last saved list from ${fmtWhen(sc.scannedAt)}.` : `Scanned ${fmtWhen(sc.scannedAt)}.`);
    const sub = 'Largest first. Choose one to see the details.' + (notes.length ? ' ' + notes.join(' ') : '');
    const controls = sc.scanning ? elapsed(sc.startedAt) + btn('Cancel', 'cancel-apps', '', false, 'cancel-apps') : (sc.cancelled ? btn('Scan again', 'retry') : '');
    const right = `<div style="display:flex;align-items:center;gap:12px">${controls}<label class="glass search"><input id="search" type="search" aria-label="Search apps" placeholder="Search apps" value="${esc(ui.search)}"></label></div>`;
    return head(`${plural(list.length, 'app', 'apps')} installed`, sub, right) + `<div class="cols"><section class="glass panel list-frame"><div class="applist" id="applist">${appListHtml(ui.appListScroll)}</div></section>${detail}</div>`;
  }
  function appFlowScreen() {
    const st = D.uninstallState;
    const app = (D.apps || []).find(a => a.id === (ui.uninstallAppId || (st && st.appId))) || null;
    const N = (st && st.name) || (app && app.name) || 'the app';
    const box = (title, text, inner) => `<header class="head"><div><div class="flowhead"><h1>${esc(title)}</h1></div><p>${esc(text)}</p></div></header>${inner || ''}`;
    const foot = (...b) => `<footer class="bottom"><span></span><div>${b.join('')}</div></footer>`;
    if (!st) { ui.appFlow = null; return appsListScreen(); }
    if (st.status === 'waiting' || st.status === 'checking' || (st.active && !st.registryGone)) {
      const started = st.startedAt || Date.now();
      return box(st.status === 'checking' ? `Checking ${N} has gone` : `Uninstalling ${N}`, st.message || `Burrow opened ${N}'s own uninstaller.`) +
        `<section class="glass panel busy"><div class="now"><span class="spin"></span><div><span class="med">${st.status === 'checking' ? 'Checking the registry and leftovers' : `Finish in ${N}'s window`}</span><span class="small mut" style="display:block">${esc(st.message || 'It may be behind this window. Follow its steps there; Burrow carries on when it closes.')}</span></div></div><p class="note" style="margin:0">${INFO}<span>If Windows asks for permission, that is ${esc(N)}'s uninstaller asking, not Burrow. Burrow never asks for administrator rights.</span></p><div class="bfoot"><span>${elapsed(started)}</span><span></span></div></section>` + foot(btn('Back to apps', 'app-back'));
    }
    if (st.status === 'needs-admin-declined') {
      return resultHead(`${N} wasn't uninstalled`, 'Its uninstaller needs administrator rights, and they weren\'t given.', true) +
        `<div class="callout warn">${WARN}<div><b>Nothing was removed.</b><p>${esc(st.message || `${N}'s uninstaller asked Windows for administrator rights. That request was declined or timed out.`)}</p><ul><li>Try again, and choose Yes when Windows asks.</li><li>Or uninstall it from Windows Settings › Apps.</li></ul></div></div>` + foot(btn('Back to apps', 'app-back'), btn('Try again', 'uninstall-ask', 'main'));
    }
    if (st.status === 'cancelled') return resultHead('Uninstall cancelled', st.message || `${N}'s uninstaller closed before it finished. The app is still installed and nothing was removed.`, true) + foot(btn('Back to apps', 'app-back'), btn('Try again', 'uninstall-ask', 'main'));
    if (st.status === 'failed') return resultHead("The uninstaller didn't finish", st.message || `${N}'s uninstaller stopped with an error${st.exitCode != null ? ' (code ' + st.exitCode + ')' : ''}.`, true) + foot(btn('Back to apps', 'app-back'), btn('Try again', 'uninstall-ask', 'main'));
    if (st.status === 'restart-needed') return resultHead('Restart to finish', st.message || `${N}'s uninstaller says Windows needs a restart to finish removing it.`, true) + `<div class="callout">${INFO}<div><b>Burrow won't restart your PC.</b><p>Restart when it suits you. Next time you open Apps, Burrow checks that ${esc(N)} has gone and shows any leftovers then.</p></div></div>` + foot(btn('Back to apps', 'app-back', 'main'));
    if (st.status === 'interrupted') return resultHead('Uninstall was interrupted', st.message || 'Burrow closed before the uninstaller finished.', true) + foot(btn('Back to apps', 'app-back'), btn('Check again', 'check-uninstall', 'main'));
    if (st.status === 'still-present') return resultHead(`${N} is still installed`, "Its uninstaller closed, but the app is still in Windows' list of installed apps.", true) +
      `<div class="callout warn">${WARN}<div><b>This can happen when</b><ul><li>the uninstaller was closed before it finished,</li><li>it needs a restart to finish, or</li><li>it removed only part of the app.</li></ul><p>Burrow did not remove anything.</p></div></div>` +
      foot(btn('Back to apps', 'app-back'), btn('Check again', 'check-uninstall'), btn('Try again', 'uninstall-ask', 'main'));
    if (st.status === 'opened-store') return resultHead(st.message || 'Opened Windows Settings', 'Windows Settings › Apps is where Windows Store apps are uninstalled.', false) + foot(btn('Back to apps', 'app-back', 'main'));
    if (st.status === 'gone') {
      const L = D.leftoverView;
      if (!L && st.canScanLeftovers && !D.leftoverScanning) { D.leftoverScanning = true; scanLeftovers(st.appId); }
      if (D.leftoverScanning || !L) return box(`Checking ${N} has gone`, 'Its uninstaller has closed.') + `<section class="glass panel busy"><div class="now"><span class="spin"></span><div><span class="med">Looking for files the app left behind</span><span class="small mut" style="display:block">Nothing is removed.</span></div></div><div class="bfoot"><span></span><span></span></div></section>` + foot(btn('Back to apps', 'app-back'));
      if (D.leftoverResult) {
        const r = D.leftoverResult, moved = r.moved || [], left = r.left || [], failed = r.failed || [], unc = r.unconfirmed || [];
        const title = moved.length ? `${plural(moved.length, 'leftover', 'leftovers')} moved to the Recycle Bin` : `${N} is uninstalled`;
        const text = moved.length ? 'You can restore anything from the Recycle Bin until it is emptied.' : `Mole found no selected leftovers to move for ${N}.`;
        const list = [].concat(moved.map(i => ({ ...i, st: 'Moved' })), left.map(i => ({ ...i, st: i.reason || 'Left' })), failed.map(i => ({ ...i, st: i.reason || 'Failed' })), unc.map(i => ({ ...i, st: i.reason || 'Not confirmed' })));
        return resultHead(title, text, moved.length === 0 && (left.length + failed.length + unc.length) > 0) +
          (list.length ? `<section class="glass panel pick"><div class="listhead"><span>Result</span></div>${list.map(i => `<label style="cursor:default"><span class="ftile">dir</span><span class="grow"><span class="med cut path" title="${esc(i.path || '')}"><bdi>${esc(i.path || i.name || '')}</bdi></span><span class="small mut cut">${esc(i.st)}</span></span><span class="num">${i.sizeBytes != null ? size(i.sizeBytes) : ''}</span></label>`).join('')}</section>` : '') +
          foot(btn('Back to apps', 'app-back', 'main'));
      }
      if (L.error) return resultHead(`${N} is uninstalled`, L.error, true) + foot(btn('Back to apps', 'app-back', 'main'));
      const items = L.items || [], skipped = L.skipped || [];
      const picked = items.filter(it => ui.leftoverSel.has(it.id));
      if (!items.length) return resultHead(`${N} is uninstalled`, skipped.length ? 'Mole found no leftover files to offer. One folder was not offered — see below.' : 'Mole found no leftover files, so there is nothing else to do.') +
        (skipped.length ? `<div class="callout warn">${WARN}<div><b>Not offered</b><ul>${skipped.map(s => `<li>${esc(s.path)} — ${esc(s.reason)}</li>`).join('')}</ul></div></div>` : '') + foot(btn('Back to apps', 'app-back', 'main'));
      const totalKnown = items.every(it => it.size_bytes != null) ? sum(items, it => it.size_bytes) : null;
      const rows = items.map(it => `<label><input type="checkbox" data-leftover-id="${esc(it.id)}" ${ui.leftoverSel.has(it.id) ? 'checked' : ''} aria-label="${esc(it.path)}"><span class="ftile">dir</span><span class="grow"><span class="med cut path" title="${esc(it.path)}"><bdi>${esc(it.path)}</bdi></span><span class="small mut cut">${esc(it.source || 'Burrow found')} · ${esc(it.kind || '')}${/Check first/i.test(it.note || '') ? ' · <span class="tag" title="' + esc(it.note) + '">Check first</span>' : ''}${it.note && !/Check first/i.test(it.note) ? ' · ' + esc(it.note) : ''}${it.has_links ? ' · contains a link' : ''}</span></span><span class="big num">${it.size_bytes != null ? size(it.size_bytes) : 'Unknown'}</span></label>`).join('');
      return `<header class="head"><div><h1>${esc(N)} is gone</h1><p>Mole found ${plural(items.length, 'leftover', 'leftovers')}${totalKnown != null ? ' (' + size(totalKnown) + ')' : ''}. Choose any to move to the Recycle Bin, or leave them all.</p></div><div class="act"><div>${btn('Leave them all', 'app-back')}${btn(picked.length ? `Move ${picked.length} to Recycle Bin…` : 'Move to Recycle Bin…', 'leftover-ask', 'main', !picked.length)}</div><span class="small mut">Chosen items go to the Recycle Bin.</span></div></header>` +
        `<section class="glass panel pick"><div class="listhead"><span>${picked.length ? `${picked.length} of ${items.length} chosen` : 'None chosen'}</span><span class="small">Settings and documents can hold your own work. If unsure, leave them.</span></div>${rows}</section>` +
        (skipped.length ? `<div class="callout warn">${WARN}<div><b>Not offered</b><ul>${skipped.map(s => `<li>${esc(s.path)} — ${esc(s.reason)}</li>`).join('')}</ul></div></div>` : '');
    }
    return appsListScreen();
  }
  function askDialogHtml() {
    const acts = (label, action) => `<div class="actions"><button class="glass btn" data-do="ask-close">Cancel</button><button class="glass btn main" data-do="${action}">${esc(label)}</button></div>`;
    if (ui.modal === 'clean') {
      const secs = D.clean || [], t = cleanTotal().text;
      return `<h2 id="ask-title">Clean ${esc(t)} now?</h2><p class="lead">Mole checked ${secs.length === 1 ? 'this place' : 'these ' + secs.length + ' places'} again just now.</p><ul class="what">${secs.map(c => `<li><span class="cut">${esc(c.name)}</span><span class="num">${esc(fmtSizeOpt(c.bytes, c.atLeast))}</span></li>`).join('')}</ul><p class="fact">${WARN}<span>Deleted for good, not sent to the Recycle Bin.</span></p>` + acts(`Clean ${t}`, 'confirm-clean');
    }
    if (ui.modal === 'setup') {
      const picked = (D.setup.items || []).filter(it => ui.setupSel.has(it.id));
      return `<h2 id="ask-title">Move ${plural(picked.length, 'file', 'files')} to the Recycle Bin?</h2><p class="lead">${picked.every(it => it.size_bytes != null) ? size(sum(picked, it => it.size_bytes)) + ' in total.' : 'Size Unknown.'}</p><ul class="what">${picked.map(it => `<li><span class="cut">${esc(it.name)}</span><span class="num">${it.size_bytes != null ? size(it.size_bytes) : 'Unknown'}</span></li>`).join('')}</ul><p class="fact">${INFO}<span>They go to the Recycle Bin. You can restore them from there until it is emptied.</span></p>` + acts('Move to Recycle Bin', 'confirm-setup');
    }
    if (ui.modal === 'uninstall') {
      const a = (D.apps || []).find(x => x.id === ui.app) || {};
      return `<h2 id="ask-title">Uninstall ${esc(a.name || 'this app')}?</h2><p class="lead">Burrow opens ${esc(a.name || 'the app')}'s own uninstaller. Follow its steps in its window. When it closes, Burrow checks the app has gone and lists any leftovers for you to choose from.</p><p class="fact">${INFO}<span>Burrow never asks for administrator rights. The app's own uninstaller might; Windows will show that request.</span></p>` + acts('Open its uninstaller', 'confirm-uninstall');
    }
    if (ui.modal === 'leftovers') {
      const items = (D.leftoverView && D.leftoverView.items) || [];
      const picked = items.filter(it => ui.leftoverSel.has(it.id));
      const known = picked.every(it => it.size_bytes != null);
      return `<h2 id="ask-title">Move ${plural(picked.length, 'leftover', 'leftovers')} to the Recycle Bin?</h2><p class="lead">${known ? size(sum(picked, it => it.size_bytes)) + ' in total.' : 'Size Unknown.'}</p><ul class="what">${picked.map(it => `<li><span class="cut path"><bdi>${esc(it.path)}</bdi></span><span class="num">${it.size_bytes != null ? size(it.size_bytes) : 'Unknown'}</span></li>`).join('')}</ul><p class="fact">${INFO}<span>They go to the Recycle Bin. You can restore them from there until it is emptied.</span></p>` + acts('Move to Recycle Bin', 'confirm-leftovers');
    }
    return '';
  }
  function openModal(m) { ui.modal = m; askOpen(askDialogHtml()); }

  // ----- 0.2.0 data loading and actions -----
  function applyCleanState(st) {
    if (!st) return;
    D.cleanState = st;
    if (st.interrupted && st.interrupted.message) ui.interruptMsg = st.interrupted.message;
    if (st.preview) {
      const p = st.preview;
      D.cleanPreviewId = p.id || '';
      D.cleanPreviewAt = p.createdAt || '';
      D.cleanTotalBytes = p.totalBytes ?? null;
      D.cleanTotalText = p.totalText || '';
      D.clean = (p.sections || []).map(sec => ({ ...sec, files: sec.items || [] }));
      D.cleanPlaces = D.clean.length;
    }
    if (st.run) D.cleanRun = st.run;
  }
  async function loadClean() {
    D.load.clean = { state: 'loading', error: '' };
    ui.cleanShowResult = false; D.cleanRun = null;
    if (ui.section === 'clean') draw(true);
    try {
      const st = await call('PrepareClean');
      applyCleanState(st);
      D.load.clean = { state: D.clean && D.clean.length ? 'ready' : 'empty', error: '' };
    } catch (e) {
      const msg = errText(e);
      if (/not installed/i.test(msg)) D.load.clean = { state: 'missing', error: '' };
      else D.load.clean = { state: 'error', error: msg };
      D.clean = []; D.cleanState = null;
    }
    if (ui.section === 'clean') draw();
  }
  let cleanPoll = null;
  function stopCleanPoll() { if (cleanPoll) { clearInterval(cleanPoll); cleanPoll = null; } }
  async function pollClean() {
    stopCleanPoll();
    const tick = async () => {
      try {
        const st = await call('GetCleanState');
        applyCleanState(st);
        if (st.run) D.cleanRun = st.run;
        if (st.phase === 'done' && st.run && st.run.status !== 'running') {
          stopCleanPoll();
          ui.cleanShowResult = true;
          if (clearCloseBlocked(ui, { cleared: hideToast }, 'clean-close-blocked')) draw(false);
          if (D.load.history) D.load.history = { state: 'idle', error: '' };
        }
        if (ui.section === 'clean') draw(false);
      } catch (e) { jsLog('console.error', 'pollClean ' + (e && (e.stack || e.message) || String(e))); }
    };
    cleanPoll = setInterval(tick, 500);
    tick();
  }
  async function confirmClean() {
    if (!D.cleanPreviewId) { askClose(); ui.cleanError = 'Please preview again before running Clean.'; draw(); return; }
    askClose();
    try {
      const st = await call('ConfirmClean', D.cleanPreviewId);
      applyCleanState(st);
      D.cleanRun = st.run || D.cleanRun;
      D.load.clean = { state: 'ready', error: '' };
      if (ui.section === 'clean') draw();
      pollClean();
    } catch (e) {
      ui.cleanError = errText(e);
      if (ui.section === 'clean') draw();
      loadClean();
    }
  }
  async function cleanKeep(kind, id) {
    if (!D.cleanPreviewId) return;
    ui.cleanError = ''; ui.cleanKeepMsg = '';
    try {
      const out = kind === 'section' ? await call('KeepSection', D.cleanPreviewId, id) : await call('KeepItem', D.cleanPreviewId, id);
      const added = (out.added || []);
      const keptEntries = (out.kept && out.kept.entries) || [];
      let entryId = '';
      for (const e of keptEntries) { if (e.source === 'Added by Burrow' && e.canUndo) { entryId = e.id; if (added.includes(e.line)) break; } }
      ui.lastKept = added.length ? { label: (out.message || 'This place'), entryId } : null;
      ui.cleanKeepMsg = out.message || '';
      await loadClean();
    } catch (e) {
      ui.cleanError = errText(e);
      if (ui.section === 'clean') draw();
    }
  }
  async function undoKept(id) {
    if (!id) return;
    ui.cleanError = ''; ui.keptError = ''; ui.keptMsg = '';
    try {
      const out = await call('UndoKeep', id);
      ui.keptMsg = out.message || 'Removed from Mole\'s protected list.';
      ui.lastKept = null;
      if (ui.section === 'settings') { await loadKept(); draw(false); }
      if (ui.section === 'clean') await loadClean();
    } catch (e) {
      if (ui.section === 'settings') { ui.keptError = errText(e); draw(false); }
      else { ui.cleanError = errText(e); draw(); }
    }
  }
  async function loadSetup() {
    D.setup = { ...(D.setup || { items: [] }), loading: true, error: '' };
    ui.setupResult = null;
    if (ui.section === 'clean') draw(false);
    try {
      const v = await call('ScanSetupFiles');
      D.setup = { loading: false, error: '', items: v.items || [], notice: v.notice || '', scannedAt: v.scanned_at || Date.now() };
      ui.setupSel = new Set();
    } catch (e) {
      D.setup = { loading: false, error: errText(e), items: [], notice: '', scannedAt: 0 };
    }
    if (ui.section === 'clean') draw(false);
  }
  async function moveSetup() {
    const ids = [...ui.setupSel];
    askClose();
    if (!ids.length) return;
    try {
      const r = await call('MoveSetupFilesToRecycleBin', ids);
      ui.setupResult = r;
      ui.setupSel = new Set();
      if (ui.section === 'clean') { draw(false); loadSetup(); }
    } catch (e) {
      ui.cleanError = errText(e);
      if (ui.section === 'clean') draw(false);
    } finally {
      if (clearCloseBlocked(ui, { cleared: hideToast }, 'recycle-close-blocked')) draw(false);
    }
  }
  async function loadKept() {
    D.kept = { loading: true, error: '', data: null };
    try {
      const data = await call('ListKept');
      D.kept = { loading: false, error: '', data };
    } catch (e) {
      D.kept = { loading: false, error: errText(e), data: null };
    }
    if (ui.section === 'settings') draw(false);
  }
  async function loadLargest() {
    D.largest = { loading: true, error: '', files: (D.largest && D.largest.files) || [], loaded: true };
    if (ui.section === 'disk') draw(false);
    try {
      const p = await call('LargestFiles');
      D.largest = { loading: false, error: '', files: (p && p.files) || [], loaded: true };
    } catch (e) {
      D.largest = { loading: false, error: errText(e), files: [], loaded: true };
    }
    if (ui.section === 'disk') draw(false);
  }
  let uninstallPoll = null;
  function stopUninstallPoll() { if (uninstallPoll) { clearInterval(uninstallPoll); uninstallPoll = null; } }
  async function startUninstall() {
    const app = (D.apps || []).find(a => a.id === ui.app);
    askClose();
    if (!app) return;
    ui.uninstallAppId = app.id;
    D.leftoverView = null; D.leftoverResult = null; D.leftoverScanning = false; ui.leftoverSel = new Set();
    ui.appFlow = 'flow';
    try {
      const st = await call('StartUninstall', app.id);
      D.uninstallState = st;
      if (ui.section === 'apps') draw();
      pollUninstall();
    } catch (e) {
      ui.appFlow = null;
      ui.appError = errText(e);
      if (ui.section === 'apps') draw();
    }
  }
  async function pollUninstall() {
    stopUninstallPoll();
    const tick = async () => {
      try {
        const st = await call('GetUninstallState');
        D.uninstallState = st;
        if (ui.section === 'apps') draw(false);
        if (!st.active && st.status !== 'waiting' && st.status !== 'checking') {
          stopUninstallPoll();
          if (st.status === 'gone' && st.canScanLeftovers && !D.leftoverView && !D.leftoverScanning) scanLeftovers(st.appId);
        }
      } catch (e) { /* keep polling */ }
    };
    tick();
    uninstallPoll = setInterval(tick, 600);
  }
  async function checkUninstallAgain() {
    const id = ui.uninstallAppId || (D.uninstallState && D.uninstallState.appId);
    if (!id) return;
    try {
      const st = await call('CheckUninstallAgain', id);
      D.uninstallState = st;
      if (st.status === 'gone' && st.canScanLeftovers && !D.leftoverView) scanLeftovers(id);
      if (ui.section === 'apps') draw(false);
    } catch (e) { ui.appError = errText(e); if (ui.section === 'apps') draw(false); }
  }
  async function scanLeftovers(appId) {
    D.leftoverScanning = true;
    if (ui.section === 'apps') draw(false);
    try {
      const v = await call('ScanLeftovers', appId);
      D.leftoverView = v; ui.leftoverSel = new Set();
    } catch (e) {
      D.leftoverView = { appId, items: [], skipped: [], error: errText(e) };
    }
    D.leftoverScanning = false;
    if (ui.section === 'apps') draw(false);
  }
  async function moveLeftovers() {
    const appId = ui.uninstallAppId || (D.uninstallState && D.uninstallState.appId);
    const ids = [...ui.leftoverSel];
    askClose();
    if (!appId || !ids.length) return;
    try {
      const r = await call('MoveLeftoversToRecycleBin', appId, ids);
      D.leftoverResult = r;
      ui.leftoverSel = new Set();
      if (ui.section === 'apps') draw(false);
    } catch (e) { ui.appError = errText(e); if (ui.section === 'apps') draw(false); }
    finally { if (clearCloseBlocked(ui, { cleared: hideToast }, 'recycle-close-blocked')) draw(false); }
  }
  function leaveAppFlow() {
    ui.appFlow = null; ui.uninstallState = null; ui.uninstallAppId = null;
    D.leftoverView = null; D.leftoverResult = null; D.leftoverScanning = false; ui.leftoverSel = new Set();
    stopUninstallPoll();
    if (ui.section === 'apps') draw();
    loadApps();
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
    if (ui.section === 'disk' && ui.diskTab === 'largest') loadLargest();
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
    if (section === 'settings') { ui.resetConfirm = false; ui.settingsError = ''; draw(true); loadSettings(); loadKept(); return; }
    if (D.disabled[section]) { draw(true); return; }
    if (section === 'status') { draw(true); nudgeStatus(); return; }
    if (section === 'clean' && D.load.clean.state === 'idle') { loadClean(); return; }
    if (section === 'clean' && ui.cleanTab === 'setup' && !(D.setup.items || []).length && !D.setup.loading) { draw(true); loadSetup(); return; }
    if (section === 'disk' && D.load.disk.state === 'idle') { openDisk(); return; }
    if (section === 'disk' && ui.diskTab === 'largest' && !(D.largest && D.largest.loaded)) { draw(true); loadLargest(); return; }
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
      if (ui.section === 'settings') { loadKept(); draw(false); }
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
    if (openEl && !e.target.closest('button')) { const id = openEl.dataset.cleanOpen; ui.cleanOpen.has(id) ? ui.cleanOpen.delete(id) : ui.cleanOpen.add(id); draw(); return; }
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
      else if (d.do === 'clean-tab') { ui.cleanTab = d.tab === 'setup' ? 'setup' : 'cleanup'; ui.cleanError = ''; if (ui.cleanTab === 'setup' && !(D.setup.items || []).length && !D.setup.loading) loadSetup(); else draw(); }
      else if (d.do === 'clean-refresh') { ui.cleanError = ''; ui.lastKept = null; loadClean(); }
      else if (d.do === 'clean-ask') { if (D.cleanPreviewId && D.clean && D.clean.length) openModal('clean'); }
      else if (d.do === 'clean-done') { ui.cleanShowResult = false; D.cleanRun = null; ui.lastKept = null; ui.cleanError = ''; loadClean(); }
      else if (d.do === 'keep-item') cleanKeep('item', d.id);
      else if (d.do === 'keep-section') cleanKeep('section', d.id);
      else if (d.do === 'undo-kept') undoKept(d.id);
      else if (d.do === 'ack-interrupted') { ui.interruptMsg = null; D.cleanInterrupted = null; call('AckCleanInterrupted').catch(() => {}); draw(); }
      else if (d.do === 'setup-refresh') loadSetup();
      else if (d.do === 'setup-all') { const items = D.setup.items || []; const all = items.every(it => ui.setupSel.has(it.id)); ui.setupSel = new Set(all ? [] : items.map(it => it.id)); draw(); }
      else if (d.do === 'setup-ask') { if (ui.setupSel.size) openModal('setup'); }
      else if (d.do === 'setup-done') { ui.setupResult = null; loadSetup(); }
      else if (d.do === 'ask-close') { askClose(); }
      else if (d.do === 'confirm-clean') confirmClean();
      else if (d.do === 'confirm-setup') moveSetup();
      else if (d.do === 'confirm-uninstall') startUninstall();
      else if (d.do === 'confirm-leftovers') moveLeftovers();
      else if (d.do === 'uninstall-ask') { if (ui.app) openModal('uninstall'); }
      else if (d.do === 'app-back') leaveAppFlow();
      else if (d.do === 'check-uninstall') checkUninstallAgain();
      else if (d.do === 'leftover-ask') { if (ui.leftoverSel.size) openModal('leftovers'); }
      else if (d.do === 'disk-tab') { ui.diskTab = d.tab === 'largest' ? 'largest' : 'layers'; if (ui.diskTab === 'largest') loadLargest(); else draw(); }
      else if (d.do === 'show-in-folder') { ui.notice = ''; call('ShowInFolder', d.id).catch(e => { ui.notice = errText(e); if (ui.section === 'disk') draw(false); }); }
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
    if (e.target.dataset && e.target.dataset.setupId !== undefined) { const id = e.target.dataset.setupId; e.target.checked ? ui.setupSel.add(id) : ui.setupSel.delete(id); draw(); return; }
    if (e.target.dataset && e.target.dataset.leftoverId !== undefined) { const id = e.target.dataset.leftoverId; e.target.checked ? ui.leftoverSel.add(id) : ui.leftoverSel.delete(id); draw(); return; }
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
  { const askEl = $('#ask'); if (askEl) askEl.addEventListener('close', () => { ui.modal = null; }); }
  $('.menu').insertAdjacentHTML('beforeend', SECTIONS.map(s => `<button data-go="${s.toLowerCase()}">${s}</button>`).join(''));

  async function boot() {
    D.load.status = { state: 'loading', error: '' };
    draw();
    Glass.attach(document.body);
    // Closing is refused while a clean or a Recycle Bin move runs; say why.
    if (window.runtime && window.runtime.EventsOn) {
      wireCloseBlockedEvents(window.runtime, ui, {
        showed: m => { showToast(m); draw(false); }
      });
    }
    if (!BACKEND) return;
    try {
      const init = await call('Init');
      D.now = init.now || D.now;
      D.actions = init.actions || D.actions;
      D.update = init.update ?? null;
      D.disabled = init.disabled || {};
      D.cleanInterrupted = init.cleanInterrupted ?? null;
      if (init.cleanInterrupted && init.cleanInterrupted.message) ui.interruptMsg = init.cleanInterrupted.message;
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
