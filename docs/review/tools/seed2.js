const { chromium, BASE, ctxFor } = require('./lib');
const I = __dirname + '/../imgs/';
const E = [
 { u:'ulli', cat:3, title:'Kompakte Weizenfarm 4×4', desc:'A compact **4×4 wheat farm** for early survival.\n\nPlace it near water, harvest with a single piston line.', f:{f1:'26.3',f2:'Medium',f3:['Farm']}, tags:'farm, survival, wheat', vis:'public', img:'weizenfarm', files:['weizenfarm.schem'] },
 { u:'ulli', cat:3, title:'Medieval Watchtower', desc:'Stone and spruce watchtower with a spiral staircase.', f:{f1:'26.1',f2:'Large',f3:['House','Decoration']}, tags:'medieval, decoration', vis:'public', img:'watchtower', files:['weizenfarm.schem'] },
 { u:'ulli', cat:3, title:'Wool Farm All Colors', desc:'Sheep farm for all 16 wool colors.', f:{f1:'1.21',f2:'Large',f3:['Farm','Redstone']}, tags:'farm, redstone', vis:'unlisted', img:'woolfarm', files:['weizenfarm.schem'] },
 { u:'ulli', cat:3, title:'Iron Farm v4 (work in progress)', desc:'Draft, not tested yet.', f:{f1:'26.3'}, tags:'farm', vis:'private', img:'ironfarm', files:[], draft:true },
 { u:'olga', cat:5, title:'Main Bus 40/s Green Circuits', desc:'A 4-lane main bus feeding 40 green circuits per second from raw ore. Iron and copper come in from the left, circuits leave on the right lane.\n\nPlace it at the bus split, then connect the two input belts.', f:{f4:'2.0.28',f5:'40',f6:'No'}, tags:'main-bus, green-circuits, early-game', vis:'public', img:'mainbus', files:['mainbus.txt','mainbus-blueprint.bin'], version:'v2.3' },
 { u:'olga', cat:5, title:'Smelter Array 48/s', desc:'Iron smelter column with beacons.', f:{f4:'2.0.28',f5:'48',f6:'Yes'}, tags:'smelting, beacons', vis:'public', img:'smelter', files:['mainbus.txt'] },
 { u:'olga', cat:5, title:'Modular Train Station', desc:'Private test station layout.', f:{f4:'2.0.20'}, tags:'trains', vis:'private', img:'trainstation', files:['mainbus.txt'] },
 { u:'root', cat:6, title:'Gehäuse für Arduino Uno', desc:'Snap-fit case for the Arduino Uno R3, no screws.', f:{f7:'PLA',f8_w:'75',f8_h:'60',f8_d:'25'}, tags:'arduino, electronics, case', vis:'public', img:'arduino', files:['mainbus.txt'] },
 { u:'root', cat:6, title:'Headphone Wall Mount', desc:'Minimal hook for headphones.', f:{f7:'PETG'}, tags:'mount, desk', vis:'public', img:'headphone', files:['mainbus.txt'] },
 { u:'root', cat:6, title:'Self-watering Planter', desc:'Two-part planter with a water reservoir.', f:{f7:'PETG',f8_w:'120',f8_h:'110',f8_d:'120'}, tags:'garden, planter', vis:'public', img:'planter', files:['mainbus.txt'] },
 { u:'ulli', cat:8, title:'Lofi Study Mix Vol. 3', desc:'Calm beats for studying.', f:{f9:'62'}, tags:'lofi, study', vis:'public', img:'lofi', files:['mainbus.txt'], video:'https://www.youtube.com/watch?v=dQw4w9WgXcQ' },
 { u:'ulli', cat:8, title:'Ambient Night Drive', desc:'Synthwave ambient, private draft mix.', f:{f9:'44'}, tags:'ambient', vis:'private', img:'ambient', files:['mainbus.txt'] },
];
(async () => {
  const browser = await chromium.launch();
  const ctxs = {};
  const log = [];
  for (const e of E) {
    ctxs[e.u] ||= await ctxFor(browser, e.u);
    const p = await ctxs[e.u].newPage();
    p.on('pageerror', x => log.push('pageerror ' + x.message));
    await p.goto(`${BASE}/entries/new?category=${e.cat}`);
    await p.fill('#f-title', e.title);
    await p.fill('#f-description', e.desc);
    for (const [k, v] of Object.entries(e.f)) {
      if (Array.isArray(v)) { for (const o of v) await p.locator(`input[name=${k}]`).locator('xpath=..').filter({ hasText: o }).locator('input').check(); continue; }
      const el = p.locator(`[name=${k}]`);
      if (await el.evaluate(n => n.tagName) === 'SELECT') await el.selectOption({ label: v }); else await el.fill(v);
    }
    await p.fill('#f-tags', e.tags);
    if (e.version) await p.fill('#f-version', e.version);
    if (e.video) await p.fill('#f-videos', e.video);
    if (e.files.length) await p.setInputFiles('#f-files', e.files.map(f => I + f));
    await p.setInputFiles('#f-images', [I + e.img + '-1.jpg', I + e.img + '-2.jpg']);
    // wait for all uploads to finish (hidden fields added)
    await p.waitForFunction(n => document.querySelectorAll('input[type=hidden][name=image]').length >= 2 && document.querySelectorAll('input[type=hidden][name=upload],input[type=hidden][name=file]').length >= n, e.files.length, { timeout: 60000 })
      .catch(async err => { log.push(e.title + ': upload wait failed ' + (await p.locator('form').evaluate(f => [...f.querySelectorAll('input[type=hidden]')].map(i => i.name).join(',')))); });
    await p.locator(`.visibility-field label:has(input[value=${e.vis}])`).click();
    await Promise.all([p.waitForURL(/\/e\/\d+$/, { timeout: 30000 }), p.click(e.draft ? 'button[value=draft]' : 'button[value=publish]')])
      .catch(async err => { log.push(e.title + ': save failed ' + p.url() + ' ' + (await p.locator('.field-error, .alert, .form-error').allInnerTexts()).join(' | ')); });
    log.push(`${e.title} -> ${p.url()}`);
    await p.close();
  }
  console.log(log.join('\n'));
  await browser.close();
})();
