const { chromium } = require('playwright');
const BASE = 'http://127.0.0.1:18080';
const UA = 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36';
const PW = { root: 'rootpassword1', mona: 'monapassword1', ulli: 'ullipassword1', olga: 'olgapassword1', vera: 'verapassword1' };
async function ctxFor(browser, user, opts = {}) {
  const ctx = await browser.newContext({ userAgent: UA, viewport: opts.viewport || { width: 1280, height: 900 }, colorScheme: opts.colorScheme || 'light', deviceScaleFactor: 1 });
  if (user) {
    const p = await ctx.newPage();
    await p.goto(BASE + '/login');
    await p.fill('#f-username', user); await p.fill('#f-password', PW[user]);
    await Promise.all([p.waitForURL(u => !u.pathname.startsWith('/login')), p.click('main button[type=submit]')]);
    await p.close();
  }
  return ctx;
}
module.exports = { chromium, BASE, UA, PW, ctxFor };
