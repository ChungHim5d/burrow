/* Burrow design reference: draws the five screens from window.DATA.
   URL options for testing: ?section=disk  ?theme=dark  ?state=loading|error|missing|empty */
(function () {
  const D = window.DATA, $ = s => document.querySelector(s), q = new URLSearchParams(location.search);
  const SECTIONS = ['Status', 'Clean', 'Disk', 'Apps', 'History'];
  const ui = { section: q.get('section') || 'status', off: new Set(), folder: null, app: D.apps[0]?.id, search: '' };

  // Names and paths come from the PC, so always escape them.
  const esc = v => String(v ?? '').replace(/[&<>"']/g, c => '&#' + c.charCodeAt(0) + ';');
  const size = b => b == null ? 'Unknown' : b >= 1024 ** 4 ? (b / 1024 ** 4).toFixed(1) + ' TB' : b >= 1024 ** 3 ? +(b / 1024 ** 3).toFixed(b < 10 * 1024 ** 3 ? 1 : 0) + ' GB' : b >= 1024 ** 2 ? Math.round(b / 1024 ** 2) + ' MB' : Math.ceil(b / 1024) + ' KB';
  const sum = (a, f) => a.reduce((n, x) => n + f(x), 0);
  const head = (title, text, right = '') => `<header class="head"><div><h1>${esc(title)}</h1><p>${esc(text)}</p></div>${right}</header>`;
  const btn = (label, action, cls = '', off = false) => `<button class="glass btn ${cls}" data-do="${action}" ${off ? 'disabled' : ''}>${esc(label)}</button>`;
  const bar = pct => `<div class="bar"><i style="width:${Math.max(0, Math.min(100, pct))}%"></i></div>`;
  function spark(values) { const lo = Math.min(...values), hi = Math.max(...values), r = Math.max(hi - lo, 4); return `<svg viewBox="0 0 100 40" preserveAspectRatio="none" aria-hidden="true"><polyline points="${values.map((v, i) => `${i / (values.length - 1) * 100},${36 - (v - lo) / r * 32}`).join(' ')}"/></svg>`; }

  const screens = {
    status() {
      const s = D.status, c = s.disks[0], n = s.network[0];
      const meter = (name, value, unit, visual, note) => `<div class="meter"><span class="mut">${name}</span><span><b class="num">${value}</b> <span class="mut">${unit}</span></span>${visual}<span class="mut small">${note}</span></div>`;
      const ticks = Array.from({ length: 100 }, (_, i) => `<i class="${i < s.health_score ? 'on' : ''}" style="height:${i === s.health_score - 1 ? 72 : i % 10 === 9 ? 48 : 32}px"></i>`).join('');
      const title = s.health_score >= 80 ? 'Your PC is in good shape' : s.health_score >= 60 ? 'Your PC could use some care' : 'Your PC needs attention';
      return head(title, `Up for ${s.uptime}`) +
        `<section><div class="ticks" aria-hidden="true">${ticks}</div><div class="between mut" style="margin-top:14px"><span>Health</span><span><span class="med" style="color:var(--ink)">${s.health_score}</span> of 100</span></div></section>
        <section class="glass panel meters">
          ${meter('Processor', Math.round(s.cpu.usage), '%', spark(D.recent.cpu), s.cpu.core_count + ' cores')}
          ${meter('Memory', (s.memory.used / 1024 ** 3).toFixed(1), 'GB', spark(D.recent.memory), 'of ' + size(s.memory.total))}
          ${meter('Drive ' + esc(c.mount.replace(':', '')), ...size(c.total - c.used).split(' '), `<div style="height:40px;display:grid;align-items:center">${bar(c.used_percent)}</div>`, 'free of ' + size(c.total))}
          ${meter('Network', n.rx_rate_mbs.toFixed(1), 'MB/s', spark(D.recent.network), n.tx_rate_mbs.toFixed(1) + ' MB/s up')}
        </section>
        <table><thead><tr><th>Busiest right now</th><th style="width:18%">Memory</th><th style="width:18%">Processor</th></tr></thead><tbody>${s.top_processes.slice(0, 4).map(p => `<tr><td class="cut">${esc(p.name)}</td><td class="mut num">${size(p.memory_bytes)}</td><td class="num">${p.cpu.toFixed(1)}%</td></tr>`).join('')}</tbody></table>`;
    },
    clean() {
      const on = D.clean.filter((_, i) => !ui.off.has(i)), total = size(sum(on, c => c.bytes)), tone = i => 'tone' + Math.min(i, 4);
      return head(on.length ? `${total} can go` : 'Nothing selected', `From ${on.length} ${on.length === 1 ? 'place' : 'places'}. Nothing is removed until you say so.`) +
        `<div class="bands" aria-hidden="true">${D.clean.map((c, i) => `<i class="${tone(i)} ${ui.off.has(i) ? 'off' : ''}" style="flex:${c.bytes / 1024 ** 2} 1 0"></i>`).join('')}</div>
        <section class="glass panel list">${D.clean.map((c, i) => `<label class="row ${tone(i)}"><input type="checkbox" id="c${i}" data-clean="${i}" ${ui.off.has(i) ? '' : 'checked'}><span class="chip"></span><span class="grow"><span class="med">${esc(c.name)}</span><br><span class="small mut">${esc(c.note)}</span></span><span class="big num">${size(c.bytes)}</span></label>`).join('')}</section>
        <footer class="between" style="align-items:center"><span class="mut">${D.actions.clean ? 'Cleaned files are deleted for good, not sent to the Recycle Bin.' : 'Preview only for now. Cleaning comes later.'}</span>${btn('Clean ' + total, 'clean', 'main', !D.actions.clean || !on.length)}</footer>`;
    },
    disk() {
      const all = [...D.analyze[D.drive.path].entries].sort((a, b) => b.size - a.size), used = sum(all, e => e.size);
      // Folders under 5% are joined into "Everything else" so every layer stays readable and true to scale.
      const main = all.filter(e => e.size / used >= .05).slice(0, 6), rest = all.filter(e => !main.includes(e));
      const layers = [...main, ...(rest.length ? [{ name: 'Everything else', path: null, size: sum(rest, e => e.size), items: rest }] : [])].reverse();
      const pick = layers.find(l => l.name === ui.folder) || layers[layers.length - 1];
      const H = 500, bend = 44; let y = 14, paths = '', labels = '';
      layers.forEach((l, i) => {
        const h = l.size / used * (H - 28), y2 = y + h, n = layers.length, half = Math.floor(n / 2), light = i >= half,
          mix = light ? 78 + 22 * (i - half + 1) / (n - half) : 20 + 28 * i / Math.max(1, half - 1); // skips mid tones, where no text colour is readable
        paths += `<path style="fill:color-mix(in oklab, var(--acc) ${mix}%, var(--ground))" d="M0 ${y} C200 ${y - bend} 400 ${y + bend} 600 ${y} L600 ${y2} C400 ${y2 + bend} 200 ${y2 - bend} 0 ${y2} Z"/>`;
        labels += `<button data-folder="${esc(l.name)}" aria-pressed="${l === pick}" class="${h > 90 ? 'wide' : ''}" style="top:${y / H * 100}%;height:${h / H * 100}%;color:${light ? 'var(--on)' : 'var(--ink)'}"><span>${esc(l.name)}</span><span class="num">${size(l.size)}</span></button>`;
        y = y2;
      });
      const scan = D.analyze[pick.path], inside = pick.items || scan?.entries || [];
      return head(size(D.drive.free) + ' free', `${size(D.drive.total - D.drive.free)} of ${size(D.drive.total)} used on drive ${D.drive.path[0]}`, btn('Scan again', 'scan')) +
        `<div class="cols"><section class="strata" aria-label="What fills the drive"><svg viewBox="0 0 600 ${H}" preserveAspectRatio="none" aria-hidden="true">${paths}</svg>${labels}</section>
        <section class="glass panel detail" aria-live="polite"><div><h2>${esc(pick.name)}</h2><span class="mut">${size(pick.size)}, ${Math.round(pick.size / used * 100)}% of what is used</span></div>
        ${inside.length ? inside.slice(0, 5).map(f => `<div><div class="between" style="margin-bottom:8px"><span class="cut">${esc(f.name)}</span><span class="mut num">${size(f.size)}</span></div>${bar(f.size / pick.size * 100)}</div>`).join('') : '<span class="mut">Open this folder to see what is inside.</span>'}</section></div>`;
    },
    apps() {
      const f = ui.search.trim().toLowerCase(), list = [...D.apps].sort((a, b) => (b.size_bytes ?? -1) - (a.size_bytes ?? -1)), max = list[0]?.size_bytes || 1;
      const shown = list.filter(a => (a.name + ' ' + (a.publisher || '')).toLowerCase().includes(f)), pick = list.find(a => a.id === ui.app) || list[0];
      return head(`${list.length} apps installed`, 'Largest first. Choose one to see the details.', `<label class="glass search"><input id="search" type="search" aria-label="Search apps" placeholder="Search apps" value="${esc(ui.search)}"></label>`) +
        `<div class="cols"><section class="glass panel applist">${shown.map(a => `<button class="app-row" data-app="${esc(a.id)}" aria-pressed="${a === pick}"><span class="med cut">${esc(a.name)}</span>${bar(a.size_bytes ? Math.max(1.5, a.size_bytes / max * 100) : 0)}<span class="num ${a.size_bytes == null ? 'mut' : ''}">${size(a.size_bytes)}</span></button>`).join('') || '<p class="mut" style="padding:16px 20px">No apps match that search.</p>'}</section>
        <section class="detail" style="padding:20px 0 0" aria-live="polite"><h2>${esc(pick.name)}</h2><div class="huge" style="${pick.size_bytes == null ? 'font-size:34px' : ''}">${size(pick.size_bytes)}</div>
        <dl>${[['Publisher', pick.publisher], ['Version', pick.version], ['Folder', pick.path]].map(([k, v]) => `<div class="between"><dt class="mut">${k}</dt><dd class="cut" title="${esc(v)}">${esc(v || 'Unknown')}</dd></div>`).join('')}</dl>
        <div class="btn-line"><div style="display:flex;gap:12px">${btn('Uninstall', 'uninstall', 'main', !D.actions.uninstall)}${btn('Open folder', 'open')}</div>${D.actions.uninstall ? '' : '<p class="small mut" style="margin:14px 0 0">Uninstalling comes later.</p>'}</div></section></div>`;
    },
    history() {
      const NAMES = { clean: 'Clean', purge: 'Project files', installer: 'Old installers', uninstall: 'Uninstall', optimize: 'Optimise' }, DAY = 864e5;
      const items = s => s.actions.removed + s.actions.recycled + s.actions.uninstalled, day = s => Date.parse(s.started_at.slice(0, 10)), S = D.history.sessions;
      const end = Date.parse(D.now), start = Math.max(end - 89 * DAY, Math.min(...S.map(day)) - 6 * DAY), days = Math.round((end - start) / DAY) + 1, max = Math.max(1, ...S.map(items));
      const byDay = {}; S.forEach(s => { const i = Math.round((day(s) - start) / DAY); byDay[i] = (byDay[i] || 0) + items(s); });
      let ticks = '', months = `<span>${new Date(start).toLocaleDateString('en-GB', { month: 'long', timeZone: 'UTC' })}</span>`;
      for (let i = 0; i < days; i++) { const d = new Date(start + i * DAY); ticks += `<i class="${byDay[i] ? 'on' : ''}" ${byDay[i] ? `style="height:${Math.max(18, byDay[i] / max * 150)}px"` : ''}></i>`; if (d.getUTCDate() === 1 && i > 8 && i < days - 6) months += `<span style="left:${i / (days - 1) * 100}%">${d.toLocaleDateString('en-GB', { month: 'long', timeZone: 'UTC' })}</span>`; }
      return head(`${sum(S, items).toLocaleString('en-GB')} items cleared`, `${S.length} cleanups since ${new Date(Math.min(...S.map(day))).toLocaleDateString('en-GB', { month: 'long', timeZone: 'UTC' })}`) +
        `<section><div class="ticks days" aria-hidden="true">${ticks}</div><div class="months mut" aria-hidden="true">${months}</div></section>
        <section class="glass panel table-panel"><table><thead><tr><th style="width:36%">Date</th><th style="width:32%;text-align:left">What ran</th><th>Skipped</th><th>Items cleared</th></tr></thead><tbody>${S.map(s => `<tr><td class="med">${new Date(day(s)).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', timeZone: 'UTC' })}</td><td class="mut" style="text-align:left">${esc(NAMES[s.command] || s.command)}</td><td class="mut num">${s.actions.skipped}</td><td class="big num">${items(s)}</td></tr>`).join('')}</tbody></table></section>`;
    }
  };
  // Every screen needs these. Pass real messages from the backend.
  const states = {
    loading: () => `<div class="state"><h2>Scanning drive C</h2><span class="mut">This can take a few minutes.</span>${btn('Cancel', 'cancel')}</div>`,
    error: () => `<div class="state"><h2>That did not work</h2><span class="mut">Mole returned something Burrow could not read.</span>${btn('Try again', 'retry')}</div>`,
    missing: () => `<div class="state"><h2>Mole is not installed</h2><span class="mut">Open a terminal, run this, then check again.</span><code>scoop install mole</code>${btn('Check again', 'retry', 'main')}</div>`,
    empty: () => `<div class="state"><h2>Nothing here yet</h2><span class="mut">Your cleanups will show up here.</span></div>`
  };

  function draw(animate) {
    const a = document.activeElement, key = a?.id || null, at = a?.selectionStart, data = a?.dataset || {}, scroll = $('.applist')?.scrollTop;
    document.body.dataset.section = ui.section;
    const i = SECTIONS.findIndex(s => s.toLowerCase() === ui.section);
    $('.bubble').style.setProperty('--i', i);
    document.querySelectorAll('.menu button').forEach((b, n) => n === i ? b.setAttribute('aria-current', 'page') : b.removeAttribute('aria-current'));
    const make = states[q.get('state')] || screens[ui.section];
    $('main').innerHTML = `<div class="screen ${animate ? 'enter' : ''}">${make()}</div>`;
    Glass.attach($('main'));
    if (scroll) $('.applist').scrollTop = scroll;
    const back = key ? document.getElementById(key) : data.app ? $(`[data-app="${CSS.escape(data.app)}"]`) : data.folder ? $(`[data-folder="${CSS.escape(data.folder)}"]`) : null; // keep keyboard focus
    if (back) { back.focus({ preventScroll: true }); if (key === 'search') back.setSelectionRange(at, at); }
  }
  document.addEventListener('click', e => {
    const b = e.target.closest('button'); if (!b) return;
    const d = b.dataset;
    if (d.go) { ui.section = d.go; draw(true); } else if (d.folder) { ui.folder = d.folder; draw(); } else if (d.app) { ui.app = d.app; draw(); }
    else if (d.do === 'update') { $('dialog').showModal(); Glass.attach(document.body); } else if (d.do === 'close') $('dialog').close();
    // Other data-do values (scan, open, clean, uninstall, cancel, retry, min, max, quit) are for the backend.
  });
  document.addEventListener('change', e => { const i = e.target.dataset.clean; if (i !== undefined) { ui.off.has(+i) ? ui.off.delete(+i) : ui.off.add(+i); draw(); } });
  document.addEventListener('input', e => { if (e.target.id === 'search') { ui.search = e.target.value; draw(); } });

  const dark = matchMedia('(prefers-color-scheme: dark)'), theme = () => document.body.dataset.theme = q.get('theme') || (dark.matches ? 'dark' : 'light');
  dark.addEventListener('change', theme); theme();
  $('.menu').insertAdjacentHTML('beforeend', SECTIONS.map(s => `<button data-go="${s.toLowerCase()}">${s}</button>`).join(''));
  if (D.update) { $('.update').innerHTML = `<span class="small mut">Mole ${esc(D.update.available)} is ready</span><button data-do="update">Update</button>`; $('#notes').textContent = D.update.notes; $('#ver').textContent = `Mole ${D.update.available} is ready`; $('#from').textContent = `You have ${D.update.installed}.`; }
  draw(); Glass.attach(document.body);
})();
