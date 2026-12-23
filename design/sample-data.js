/* SAMPLE DATA. Field names match Mole's real output, so the backend can return the same shapes.
   Sizes are bytes. Delete this file once the backend is connected. */
(function () {
  const GB = 1024 ** 3, MB = 1024 ** 2;
  window.DATA = {
    now: '2026-12-23',
    actions: { clean: false, uninstall: false },            // keep false until deleting has been tested
    update: { available: '1.49.0', installed: '1.48.0', notes: 'Release notes from GitHub appear here as plain text.' },
    // mo status --watch  (history arrays are kept in memory by the app)
    status: { health_score: 92, health_score_msg: 'Sample message', uptime: '2 days, 6 hours',
      cpu: { usage: 14, core_count: 24 }, memory: { used: 11.8 * GB, total: 32 * GB, used_percent: 37 },
      disks: [{ mount: 'C:', used: 612 * GB, total: 953 * GB, used_percent: 64 }], network: [{ rx_rate_mbs: 2.4, tx_rate_mbs: 0.3 }],
      top_processes: [{ name: 'Google Chrome', memory_bytes: 2.1 * GB, cpu: 6.2 }, { name: 'Visual Studio Code', memory_bytes: 1.4 * GB, cpu: 3.8 }, { name: 'Windows Explorer', memory_bytes: 210 * MB, cpu: 1.1 }, { name: 'Spotify', memory_bytes: 320 * MB, cpu: 0.7 }] },
    recent: { cpu: [10, 12, 9, 18, 15, 13, 29, 20, 15, 17, 12, 22, 16, 14], memory: [36, 36, 35, 37, 38, 37, 37], network: [.4, .5, .8, .5, 2.6, 3.1, 1.8, .7, 1.4, 2.4] },
    // built from: mo clean --dry-run + clean-list.txt
    clean: [['App caches', 'Rebuilt the next time each app needs them', 3.4], ['Browser leftovers', 'Cached pages and images, not passwords or history', 2.1], ['Temporary files', 'Left behind by installers and updates', 1.6], ['Logs and crash reports', 'Old diagnostic files', .9], ['Thumbnails', 'Small previews that Windows makes again', .6]].map(([name, note, s]) => ({ name, note, bytes: s * GB })),
    // Windows gives total and free; mo analyze --json C:\ gives entries
    drive: { path: 'C:\\', total: 953 * GB, free: 341 * GB },
    analyze: { 'C:\\': { scan_status: 'complete', entries: [['Users', 248], ['Games', 131], ['Program Files', 83], ['Windows', 62], ['ProgramData', 51], ['Recovery', 22], ['Temp', 15]].map(([name, s]) => ({ name, path: 'C:\\' + name, size: s * GB, is_dir: true })) },
      'C:\\Users': { scan_status: 'complete', entries: [['Downloads', 92], ['AppData', 74], ['Documents', 61], ['Pictures', 21]].map(([name, s]) => ({ name, path: 'C:\\Users\\' + name, size: s * GB, is_dir: true })) } },
    // mo uninstall --list  (version, publisher and size_bytes can be null)
    apps: [['Visual Studio', 'Microsoft', '18.1', 34 * GB], ['Steam', 'Valve', '2.10', 4.2 * GB], ['Docker Desktop', 'Docker', '4.50', 3.1 * GB], ['Google Chrome', 'Google', '143.0', 1.2 * GB], ['OBS Studio', 'OBS Project', '32.0', 640 * MB], ['Visual Studio Code', 'Microsoft', '1.107', 410 * MB], ['Git', 'Git Community', '2.52', 330 * MB], ['Old printer tool', null, null, null]]
      .map(([name, publisher, version, size_bytes], i) => ({ id: 'app' + i, name, publisher, version, size_bytes, path: 'C:\\Program Files\\' + name })),
    // mo history --json  (sessions carry counts, not sizes)
    history: { sessions: [['clean', '2026-12-14', 312, 4], ['purge', '2026-11-30', 9, 0], ['clean', '2026-11-16', 274, 2], ['installer', '2026-11-02', 14, 0], ['clean', '2026-10-19', 198, 7]].map(([command, d, n, skipped]) => ({ command, started_at: d + ' 10:00:00', operation_count: n + skipped, actions: { removed: n, recycled: 0, uninstalled: 0, skipped, failed: 0, other: 0 } })) }
  };
})();
