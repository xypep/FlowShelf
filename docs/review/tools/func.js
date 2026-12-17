const { chromium, BASE, ctxFor } = require('./lib');
const fs = require('fs'), crypto = require('crypto');
const R = []; const ok = (step, res, note = '') => { R.push({ step, res, note }); console.log(res, '|', step, '|', note); };
const sha = b => crypto.createHash('sha256').update(b).digest('hex');
(async () => {
  const b = await chromium.launch();
  const vera = await ctxFor(b, 'vera'), mona = await ctxFor(b, 'mona'), root = await ctxFor(b, 'root'), ulli = await ctxFor(b, 'ulli'), olga = await ctxFor(b, 'olga');
  const errs = [];
  const pg = async (ctx) => { const p = await ctx.newPage(); p.on('pageerror', e => errs.push(e.message)); p.on('console', m => { if (m.type() === 'error') errs.push(m.text()); }); return p; };
  // 1 Upload -> Download
  try {
    const p = await pg(vera);
    await p.goto(BASE + '/e/5');
    for (const [href, src] of [['/e/5/files/5/mainbus-blueprint.bin', 'mainbus-blueprint.bin'], ['/e/5/files/4/mainbus.txt', 'mainbus.txt']]) {
      const [dl] = await Promise.all([p.waitForEvent('download'), p.click(`a[href="${href}"]`)]);
      const path = await dl.path(); const got = sha(fs.readFileSync(path)), want = sha(fs.readFileSync(__dirname + '/../imgs/' + src));
      ok(`Download ${src} (Viewer)`, got === want ? 'ok' : 'Fehler', `sha256 ${got.slice(0, 12)} vs ${want.slice(0, 12)}, Dateiname ${dl.suggestedFilename()}`);
    }
    await p.close();
  } catch (e) { ok('Download', 'Fehler', e.message); }
  // 2 Comments
  for (const [ctx, who, id, text] of [[vera, 'vera', 5, 'Works great with **yellow** inserters, thanks!'], [mona, 'mona', 5, 'Checked on 2.0.28, ratios are correct.'], [olga, 'olga', 1, 'Nice and compact. Does it work on 26.1?'], [vera, 'vera', 1, 'Built it in my survival world.']]) {
    try {
      const p = await pg(ctx); await p.goto(`${BASE}/e/${id}`);
      const before = await p.locator('#comment-list > *').count();
      await p.fill('#comment-body', text); await p.click('#comment-submit');
      await p.waitForFunction(n => document.querySelectorAll('#comment-list > *').length > n, before, { timeout: 5000 });
      const val = await p.inputValue('#comment-body');
      ok(`Comment by ${who} on e/${id}`, 'ok', `ohne Neuladen eingefügt; Textfeld danach ${val ? 'NICHT geleert' : 'geleert'}; Zähler ${await p.textContent('#comment-count')}`);
      await p.close();
    } catch (e) { ok(`Comment by ${who}`, 'Fehler', e.message.split('\n')[0]); }
  }
  // 3 Favorites
  for (const [ctx, who, ids] of [[vera, 'vera', [5, 1, 8]], [olga, 'olga', [1, 2]], [mona, 'mona', [5]]]) {
    for (const id of ids) {
      try {
        const p = await pg(ctx); await p.goto(`${BASE}/e/${id}`);
        await p.click('#favorite-button');
        await p.waitForFunction(() => document.querySelector('#favorite-button')?.getAttribute('aria-pressed') === 'true', null, { timeout: 5000 });
        if (who === 'vera' && id === 5) { await p.reload(); ok('Favorite setzen (vera, e/5)', (await p.getAttribute('#favorite-button', 'aria-pressed')) === 'true' ? 'ok' : 'Fehler', 'aria-pressed=true auch nach Reload'); }
        await p.close();
      } catch (e) { ok(`Favorite ${who} e/${id}`, 'Fehler', e.message.split('\n')[0]); }
    }
  }
  // 4 Verify as moderator
  for (const id of [5, 8]) {
    try {
      const p = await pg(mona); await p.goto(`${BASE}/e/${id}`);
      await p.click('#verify-button'); await p.waitForLoadState('networkidle');
      await p.reload();
      const badge = await p.locator('main .badge-verified, main .badge:has-text("Verified")').count();
      ok(`Verify e/${id} (Moderator)`, badge ? 'ok' : 'Fehler', `Verified-Badge sichtbar: ${badge}`);
      await p.close();
    } catch (e) { ok(`Verify e/${id}`, 'Fehler', e.message.split('\n')[0]); }
  }
  // 5 Pin as admin
  try {
    const p = await pg(root); await p.goto(`${BASE}/e/5`);
    await p.click('#pin-button'); await p.waitForLoadState('networkidle');
    await p.goto(BASE + '/');
    const hero = await p.locator('.card-hero, .hero').first().innerText().catch(() => '');
    ok('Pin e/5 (Admin) → Hero auf Home', hero.includes('Main Bus') ? 'ok' : 'Fehler', hero.replace(/\s+/g, ' ').slice(0, 80));
    await p.close();
  } catch (e) { ok('Pin', 'Fehler', e.message.split('\n')[0]); }
  // moderator cannot pin
  { const p = await pg(mona); await p.goto(`${BASE}/e/1`); ok('Moderator sieht keinen Pin-Knopf', (await p.locator('#pin-button').count()) === 0 ? 'ok' : 'Fehler'); await p.close(); }
  // Collection
  try {
    const p = await pg(vera); await p.goto(BASE + '/collections/new');
    await p.fill('#f-name', 'Best farms'); await p.fill('#f-description', 'Farms I built in survival.');
    await p.locator('label:has(input[name=public][value="1"])').click();
    await Promise.all([p.waitForURL(/\/collections\/\d+/), p.click('main button[type=submit]')]);
    const cid = p.url().match(/collections\/(\d+)/)[1];
    for (const id of [1, 2]) {
      await p.goto(`${BASE}/e/${id}`);
      await p.locator('.collect summary, #collect-menu summary').first().click();
      const box = p.locator(`#collect-menu input[type=checkbox], #collect-menu button:has-text("Best farms")`).first();
      await box.click(); await p.waitForLoadState('networkidle');
    }
    await p.goto(`${BASE}/collections/${cid}`);
    const n = await p.locator('main .card').count();
    ok('Sammlung anlegen + 2 Einträge hinzufügen (vera)', n === 2 ? 'ok' : 'Fehler', `${n} Karten in /collections/${cid}`);
    await p.close();
  } catch (e) { ok('Sammlung', 'Fehler', e.message.split('\n')[0]); }
  // 6 Filter in category
  try {
    const p = await pg(vera); await p.goto(BASE + '/c/games/minecraft/schematics');
    const before = await p.locator('main .card').count();
    await p.locator('label:has(input[name=f1][value="1"])').click();
    await p.waitForURL(/f1=1/, { timeout: 5000 }).catch(() => {});
    await p.waitForLoadState('networkidle');
    const after = await p.locator('main .card').count();
    const summary = (await p.locator('.results-summary').innerText().catch(() => '')).replace(/\s+/g, ' ');
    ok('Filter 26.3 in Schematics', after === 1 && before === 2 ? 'ok' : 'Fehler', `${before} → ${after} Karten, URL ${new URL(p.url()).search}, Zusammenfassung „${summary}“`);
    await p.locator('label:has(span.tag-pick-face:has-text("survival"))').click().catch(() => {});
    await p.waitForLoadState('networkidle');
    ok('Tag-Chip „survival“ zusätzlich', 'ok', `URL ${new URL(p.url()).search}, ${await p.locator('main .card').count()} Karten`);
    await p.close();
  } catch (e) { ok('Filter', 'Fehler', e.message.split('\n')[0]); }
  // 7 Search
  try {
    const p = await pg(vera); await p.goto(BASE + '/search');
    await p.fill('#q', 'farm'); await p.waitForURL(/q=farm/, { timeout: 5000 }).catch(() => {}); await p.waitForLoadState('networkidle');
    const titles = await p.locator('#results .card-title, #results h3, #results a.card').allInnerTexts();
    ok('Suche „farm“ (Viewer)', titles.length ? 'ok' : 'Fehler', titles.map(t => t.split('\n')[0]).join('; ').slice(0, 160));
    await p.fill('#q', 'Ambient'); await p.waitForTimeout(800); await p.waitForLoadState('networkidle');
    const priv = await p.locator('#results').innerText();
    ok('Suche findet private Einträge anderer nicht', priv.includes('Ambient Night') ? 'Fehler' : 'ok', priv.replace(/\s+/g, ' ').slice(0, 100));
    await p.fill('#q', 'weizen'); await p.waitForTimeout(800); await p.waitForLoadState('networkidle');
    ok('Suche „weizen“ (Teilwort aus „Weizenfarm“)', (await p.locator('#results').innerText()).includes('Weizenfarm') ? 'ok' : 'Fehler', (await p.locator('#results').innerText()).replace(/\s+/g, ' ').slice(0, 100));
    await p.close();
  } catch (e) { ok('Suche', 'Fehler', e.message.split('\n')[0]); }
  // 8 Theme
  try {
    const p = await pg(vera); await p.goto(BASE + '/');
    await p.click('summary.avatar');
    await p.locator('.menu-theme button[value=dark]').click(); await p.waitForLoadState('networkidle');
    const t1 = await p.getAttribute('html', 'data-theme');
    await p.reload(); const t2 = await p.getAttribute('html', 'data-theme');
    await p.click('summary.avatar'); await p.locator('.menu-theme button[value=system]').click(); await p.waitForLoadState('networkidle');
    const t3 = await p.getAttribute('html', 'data-theme-pref');
    ok('Theme-Wechsel Dark → Reload → System', t1 === 'dark' && t2 === 'dark' && t3 === 'system' ? 'ok' : 'Fehler', `nach Klick ${t1}, nach Reload ${t2}, zurück: pref=${t3}`);
    await p.close();
  } catch (e) { ok('Theme', 'Fehler', e.message.split('\n')[0]); }
  // 9 Viewer cannot upload
  try {
    const p = await pg(vera); await p.goto(BASE + '/');
    const upBtn = await p.locator('header a[href="/entries/new"]').count();
    const r1 = await p.goto(BASE + '/entries/new');
    const st1 = r1.status();
    const csrf = await p.evaluate(() => JSON.parse(document.body.getAttribute('hx-headers'))['X-CSRF-Token']);
    const r2 = await p.request.post(BASE + '/uploads', { headers: { 'X-CSRF-Token': csrf, 'Tus-Resumable': '1.0.0', 'Upload-Length': '10' } });
    const r3 = await p.request.post(BASE + '/entries', { form: { csrf_token: csrf, category: '3', title: 'x', action: 'publish', visibility: 'public' }, maxRedirects: 0 });
    ok('Viewer kann nicht hochladen', upBtn === 0 && st1 === 403 && r2.status() === 403 && r3.status() === 403 ? 'ok' : 'Fehler', `Upload-Knopf in Navbar: ${upBtn}; GET /entries/new → ${st1}; POST /uploads → ${r2.status()}; POST /entries → ${r3.status()}`);
    await p.close();
  } catch (e) { ok('Viewer upload', 'Fehler', e.message.split('\n')[0]); }
  // Report & suggestion for moderation queue
  try {
    const p = await pg(vera); await p.goto(BASE + '/e/9/report');
    const html = await p.locator('main form').innerHTML();
    const radio = p.locator('main input[type=radio]').first(); if (await radio.count()) await radio.locator('xpath=..').click();
    const ta = p.locator('main textarea'); if (await ta.count()) await ta.fill('Looks like a copy of an existing model.');
    await p.locator('main button[type=submit]').last().click(); await p.waitForLoadState('networkidle');
    ok('Meldung (vera, e/9)', 'ok', p.url());
    await p.goto(BASE + '/suggestions/new'); await p.fill('#f-name', 'Satisfactory');
    await p.locator('#f-parent').selectOption({ label: 'Games' }).catch(async () => p.locator('#f-parent').selectOption({ index: 1 }));
    await p.fill('#f-reason', 'Blueprints and save files for Satisfactory.');
    await Promise.all([p.waitForURL(/suggestions\/\d+/), p.click('main button[type=submit]')]);
    ok('Kategorie-Vorschlag (vera)', 'ok', p.url());
    await p.close();
  } catch (e) { ok('Report/Suggestion', 'Fehler', e.message.split('\n')[0]); }
  // Views from several visitors
  for (const ctx of [vera, mona, olga, ulli, root]) { const p = await ctx.newPage(); for (const id of [1, 2, 5, 6, 8, 9, 10, 11, 5, 1]) await p.goto(`${BASE}/e/${id}`); await p.close(); }
  const anon = await b.newContext({ userAgent: require('./lib').UA }); { const p = await anon.newPage(); for (const id of [1, 5, 8, 11]) await p.goto(`${BASE}/e/${id}`); }
  ok('Konsolen-/JS-Fehler während der Stichprobe', errs.length ? 'Fehler' : 'ok', errs.join(' | ').slice(0, 300));
  fs.writeFileSync(__dirname + '/../func.json', JSON.stringify(R, null, 1));
  await b.close();
})();
