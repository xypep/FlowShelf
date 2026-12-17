// usage: node shots.js <outdir> <pagesfile.json> <base>
const { chromium, UA, PW } = require('./lib');
const fs = require('fs');
const [out, pagesFile, BASE] = process.argv.slice(2);
const pages = JSON.parse(fs.readFileSync(pagesFile));
const SIZES = [{ tag: '1280-light', viewport: { width: 1280, height: 900 }, colorScheme: 'light' }, { tag: '390-dark', viewport: { width: 390, height: 844 }, colorScheme: 'dark' }];
async function login(ctx, user) {
  const p = await ctx.newPage(); await p.goto(BASE + '/login');
  await p.fill('#f-username', user); await p.fill('#f-password', PW[user]);
  await Promise.all([p.waitForURL(u => !u.pathname.startsWith('/login')), p.click('main button[type=submit]')]); await p.close();
}
const CHECK = () => {
  const vis = el => { const r = el.getBoundingClientRect(); const s = getComputedStyle(el); return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; };
  const small = [];
  const main = document.querySelector('main') || document.body;
  const els = [...main.querySelectorAll('a[href], button, summary, input:not([type=hidden]), select, textarea')];
  for (let el of els) {
    if (el.matches('input[type=checkbox], input[type=radio]') || el.classList.contains('visually-hidden')) { const l = el.closest('label'); if (!l) continue; el = l; }
    if (!vis(el)) continue;
    const r = el.getBoundingClientRect(); let w = r.width, h = r.height;
    const a = getComputedStyle(el, '::after');
    if (a.content && a.content !== 'none' && a.position === 'absolute') {
      const px = v => (v.endsWith('px') ? parseFloat(v) : 0);
      w = Math.max(w, r.width - px(a.left) - px(a.right)); h = Math.max(h, r.height - px(a.top) - px(a.bottom));
      if (a.width.endsWith('px')) w = Math.max(w, parseFloat(a.width)); if (a.height.endsWith('px')) h = Math.max(h, parseFloat(a.height));
    }
    if (w < 43.5 || h < 43.5) {
      const inline = getComputedStyle(el).display === 'inline' && el.closest('p, li, td, dd, .hint, span') && el.parentElement.textContent.trim().length > el.textContent.trim().length + 3;
      const label = (el.getAttribute('aria-label') || el.textContent || el.name || el.tagName).trim().replace(/\s+/g, ' ').slice(0, 40);
      small.push({ label, tag: el.tagName.toLowerCase(), cls: (el.className || '').toString().split(' ')[0], w: Math.round(w), h: Math.round(h), inline: !!inline });
    }
  }
  const ov = document.documentElement.scrollWidth - window.innerWidth;
  const h1 = document.querySelector('h1')?.textContent.trim().replace(/\s+/g, ' ');
  return { small, overflow: ov > 0 ? ov : 0, h1, theme: document.documentElement.getAttribute('data-theme') };
};
(async () => {
  const b = await chromium.launch();
  const results = [];
  for (const size of SIZES) {
    const ctxs = {};
    for (const pg of pages) {
      const key = pg.user || 'anon';
      if (!ctxs[key]) { ctxs[key] = await b.newContext({ userAgent: UA, viewport: size.viewport, colorScheme: size.colorScheme, deviceScaleFactor: 1 }); if (pg.user) await login(ctxs[key], pg.user); }
      const p = await ctxs[key].newPage();
      const problems = [];
      p.on('console', m => { if (m.type() === 'error' && !(pg.expectStatus && /status of (403|404|422)/.test(m.text()))) problems.push('console: ' + m.text().slice(0, 160)); });
      p.on('pageerror', e => problems.push('pageerror: ' + e.message.slice(0, 160)));
      p.on('request', r => { if (!r.url().startsWith(BASE) && !r.url().startsWith('data:')) problems.push('external: ' + r.url()); });
      let status = 0;
      try {
        const resp = await p.goto(BASE + pg.path, { waitUntil: 'networkidle' }); status = resp ? resp.status() : 0;
        if (pg.action) { await eval(pg.action); await p.waitForLoadState('networkidle').catch(() => {}); await p.waitForTimeout(250); }
        await p.evaluate(() => document.fonts && document.fonts.ready);
        const c = await p.evaluate(CHECK);
        const file = `${pg.name}-${size.tag}.png`;
        await p.screenshot({ path: `${out}/${file}`, fullPage: !pg.noFull });
        results.push({ name: pg.name, path: pg.path, user: key, size: size.tag, status, file, ...c, problems });
      } catch (e) { results.push({ name: pg.name, size: size.tag, error: e.message.split('\n')[0], problems }); }
      await p.close();
    }
    for (const c of Object.values(ctxs)) await c.close();
  }
  fs.writeFileSync(`${out}/../checks-${pagesFile.split('/').pop()}`, JSON.stringify(results, null, 1));
  for (const r of results) console.log(r.size, r.name, r.status, r.error || '', 'small:', (r.small || []).filter(s => !s.inline).length, 'ov:', r.overflow, r.problems.join(' ; '));
  await b.close();
})();
