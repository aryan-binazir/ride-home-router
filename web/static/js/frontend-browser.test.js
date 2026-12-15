'use strict';
const test = process.argv[2] === '--browser-cdp' ? () => {} : require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {execFileSync, spawn} = require('node:child_process');
const {once} = require('node:events');
const {pathToFileURL} = require('node:url');
const browser = process.env.BROWSER_TEST_BINARY;

async function runBrowserCDP([executable, target, width, height, selector]) {
    const url = /^https?:\/\//i.test(target) ? target : pathToFileURL(target).href;
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'rhr-cdp-'));
    const child = spawn(executable, [
        '--headless', '--no-sandbox', '--disable-gpu', '--no-first-run', '--no-proxy-server',
        '--password-store=basic',
        '--remote-allow-origins=*', '--remote-debugging-port=0',
        `--user-data-dir=${directory}`, 'about:blank',
    ], {stdio: 'ignore'});
    const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
    const deadline = AbortSignal.timeout(35000);
    let socket;
    try {
        const portFile = path.join(directory, 'DevToolsActivePort');
        let port;
        for (let i = 0; i < 200 && !port; i++) {
            if (fs.existsSync(portFile)) port = fs.readFileSync(portFile, 'utf8').split('\n')[0];
            if (!port) await pause(25);
        }
        if (!port) throw new Error('Chromium did not start its debugging endpoint');
        const pages = await (await fetch(`http://127.0.0.1:${port}/json`, {signal: deadline})).json();
        const page = pages.find(entry => entry.type === 'page');
        if (!page) throw new Error('Chromium did not open a page');
        deadline.throwIfAborted();
        socket = new WebSocket(page.webSocketDebuggerUrl);
        const disconnected = new Promise((_, reject) => {
            socket.addEventListener('error', () => reject(new Error('Chromium DevTools socket error')), {once: true});
            socket.addEventListener('close', () => reject(new Error('Chromium closed its DevTools socket')), {once: true});
            deadline.addEventListener('abort', () => reject(deadline.reason), {once: true});
        });
        await Promise.race([once(socket, 'open'), disconnected]);

        let nextID = 0;
        const pending = new Map();
        socket.addEventListener('message', ({data}) => {
            const message = JSON.parse(data);
            if (!pending.has(message.id)) return;
            const [resolve, reject] = pending.get(message.id);
            pending.delete(message.id);
            if (message.error) reject(new Error(message.error.message));
            else resolve(message.result);
        });
        const send = (method, params = {}) => Promise.race([disconnected, new Promise((resolve, reject) => {
            const id = ++nextID;
            pending.set(id, [resolve, reject]);
            socket.send(JSON.stringify({id, method, params}));
        })]);
        if (width && height) {
            await send('Emulation.setDeviceMetricsOverride', {
                width: Number(width), height: Number(height), deviceScaleFactor: 1, mobile: false,
            });
        }
        const navigation = await send('Page.navigate', {url});
        if (navigation.errorText) throw new Error(`Browser navigation failed: ${navigation.errorText}`);
        const expression = `document.querySelector(${JSON.stringify(selector)})?.textContent`;
        while (true) {
            const response = await send('Runtime.evaluate', {expression, returnByValue: true});
            if (response.exceptionDetails) throw new Error(response.exceptionDetails.text);
            const evidence = response.result.value;
            if (evidence && evidence !== 'pending') {
                process.stdout.write(evidence);
                return;
            }
            await pause(20);
        }
    } finally {
        socket?.close();
        if (child.exitCode === null && child.signalCode === null) {
            const exited = once(child, 'exit');
            child.kill();
            await exited;
        }
        fs.rmSync(directory, {recursive: true, force: true, maxRetries: 3});
    }
}

if (process.argv[2] === '--browser-cdp') {
    runBrowserCDP(process.argv.slice(3)).catch(error => {
        console.error(error);
        process.exitCode = 1;
    });
}

function run(body, assets, scenario, rendered = false) {
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'rhr-feedback-'));
    try {
        const file = path.join(directory, 'fixture.html');
        fs.writeFileSync(file, `<!doctype html><html><body>${body}<pre id="evidence">pending</pre>
<script>const errors=[];window.addEventListener('error',e=>errors.push(e.message));</script>
${assets.map(name => `<script>${fs.readFileSync(path.join(__dirname, name), 'utf8')}</script>`).join('')}
<script>document.addEventListener('DOMContentLoaded', async()=>{try {${scenario}} catch(e) {document.getElementById('evidence').textContent=JSON.stringify({error:String(e)});}});</script></body></html>`);
        const output = rendered
            ? execFileSync(process.execPath, [__filename, '--browser-cdp', browser, file, '800', '600', '#evidence'], {encoding: 'utf8', timeout: 60000})
            : execFileSync(browser, ['--headless', '--no-sandbox', '--disable-gpu', '--no-first-run', `--user-data-dir=${directory}/profile`, '--dump-dom', '--virtual-time-budget=2000', pathToFileURL(file).href], {encoding: 'utf8', timeout: 60000, stdio: ['ignore', 'pipe', 'pipe']});
        const result = JSON.parse(rendered ? output : output.match(/<pre id="evidence">(.*?)<\/pre>/s)?.[1] || 'null');
        assert.ok(result);
        assert.equal(result.error, undefined);
        assert.deepEqual(result.errors, []);
        return result;
    } finally { fs.rmSync(directory, {recursive: true, force: true}); }
}

test('import polling preserves changed choices and persists them after replacement', {skip: !browser}, () => {
    const result = run(`<div id="import-steps"><form id="import-selection-form" hx-put="/selection"><input name="selected" type="checkbox" value="1"><input name="selected" type="checkbox" value="2" checked></form></div>`, ['ui.js'], `
let persisted=0;window.htmx={trigger(form,name){if(name==='change'&&form.isConnected)persisted++;}};
const detail={target:document.getElementById('import-steps'),shouldSwap:true,serverResponse:'<form id="import-selection-form" hx-put="/selection"><input type="checkbox" name="selected" value="1" checked><input type="checkbox" name="selected" value="2"><input type="checkbox" name="selected" value="3" checked></form>'};
document.dispatchEvent(new CustomEvent('htmx:beforeSwap',{detail}));detail.target.innerHTML=detail.serverResponse;document.dispatchEvent(new CustomEvent('htmx:afterSettle'));
const selected=Array.from(document.querySelectorAll('input:checked'),input=>input.value);document.getElementById('evidence').textContent=JSON.stringify({selected,persisted,errors});`);
    assert.deepEqual(result.selected, ['2', '3']);
    assert.equal(result.persisted, 1);
});

for (const template of ['activity_locations.html', 'vans.html']) {
    test(`${template} keeps entered values after failed saves`, {skip: !browser}, () => {
        const source = fs.readFileSync(path.join(__dirname, '../../templates', template), 'utf8');
        const handler = source.match(/hx-on::after-request="([^"]+)"/)[1];
        const result = run('<form><input value="Unsent place"><input value="123 Main St"></form>', [], `
const form=document.querySelector('form');let resets=0;form.reset=()=>resets++;
const handler=new Function('event',${JSON.stringify(handler)});
for(const detail of [{successful:false,elt:form,requestConfig:{verb:'post'}},{successful:true,elt:form.querySelector('input'),requestConfig:{verb:'post'}}])handler.call(form,{detail});
const before=resets;handler.call(form,{detail:{successful:true,elt:form,requestConfig:{verb:'post'}}});
document.getElementById('evidence').textContent=JSON.stringify({before,resets,errors});`);
        assert.equal(result.before, 0);
        assert.equal(result.resets, 1);
    });
}

test('completed import refreshes roster content while preserving restore bindings', {skip: !browser}, () => {
    const resultTemplate = fs.readFileSync(path.join(__dirname, '../../templates/partials/import_result.html'), 'utf8');
    const oob = resultTemplate.match(/hx-swap-oob="([^"]+)"/)[1];
    const result = run('<div id="participants-list" hx-get="/api/v1/participants" hx-trigger="rosterRestored from:body" hx-swap="innerHTML">Old roster</div><div id="import-steps"></div>', ['htmx.min.js'], `
const original=document.getElementById('participants-list');htmx.swap(document.getElementById('import-steps'),'<div id="participants-list" hx-swap-oob="${oob}">Imported roster</div>',{swapStyle:'innerHTML'});
const roster=document.getElementById('participants-list');document.getElementById('evidence').textContent=JSON.stringify({same:original===roster,content:roster.textContent,trigger:roster.getAttribute('hx-trigger'),errors});`);
    assert.equal(result.same, true);
    assert.equal(result.content, 'Imported roster');
    assert.equal(result.trigger, 'rosterRestored from:body');
});

test('Calculate validation blocks the actual htmx trigger and duplicate requests', {skip: !browser}, () => {
    const index = fs.readFileSync(path.join(__dirname, '../../templates/index.html'), 'utf8');
    const button = index.match(/<button\b[^>]*id="calculate-btn"[^>]*>[\s\S]*?<\/button>/)[0];
    const result = run(`<form id="event-form"></form><div id="results-section"></div>${button}`, ['htmx.min.js'], `
let requests=0;window.validateBeforeCalculate=()=>false;window.XMLHttpRequest=class {constructor(){this.upload={addEventListener(){}};}open(){}setRequestHeader(){}overrideMimeType(){}addEventListener(){}send(){requests++;}};
htmx.config.selfRequestsOnly=false;const button=document.getElementById('calculate-btn');button.click();const rejected=requests;window.validateBeforeCalculate=()=>true;button.click();button.click();document.getElementById('evidence').textContent=JSON.stringify({rejected,requests,disabled:button.disabled,errors});`);
    assert.deepEqual(result, {rejected:0, requests:1, disabled:true, errors:[]});
});

test('repeated upload submissions are dropped instead of queued', {skip: !browser}, () => {
    const template = fs.readFileSync(path.join(__dirname, '../../templates/partials/import_panel.html'), 'utf8');
    const form = template.match(/<form[\s\S]*?>/)[0];
    const result = run(`${form}<button type="submit">Upload</button></form><div id="import-steps"></div>`, ['htmx.min.js'], `
let requests=0;window.XMLHttpRequest=class {constructor(){this.upload={addEventListener(){}};this.status=200;this.readyState=4;this.responseURL='file:///api/v1/imports';}open(){}setRequestHeader(){}overrideMimeType(){}addEventListener(){}getAllResponseHeaders(){return 'Content-Type: text/html';}getResponseHeader(){return null;}send(){requests++;setTimeout(()=>{this.response=this.responseText='<p>Uploaded</p>';this.onload();},20);}};
htmx.config.selfRequestsOnly=false;const form=document.querySelector('form');form.requestSubmit();form.requestSubmit();await new Promise(resolve=>setTimeout(resolve,100));document.getElementById('evidence').textContent=JSON.stringify({requests,errors});`);
    assert.equal(result.requests,1);
});

test('import polls preserve choices without retrying a failed selection write', {skip: !browser}, () => {
    const result = run('<div id="import-steps"><form id="import-selection-form" hx-put="/selection"><input name="selected" type="checkbox" value="1"></form></div>', ['ui.js'], `
let writes=0;window.htmx={trigger(){writes++;}};const target=document.getElementById('import-steps');
document.dispatchEvent(new CustomEvent('htmx:afterRequest',{detail:{elt:document.querySelector('form'),successful:false,xhr:{status:503}}}));
for(let i=0;i<2;i++){const detail={target,shouldSwap:true,serverResponse:'<form id="import-selection-form" hx-put="/selection"><input name="selected" type="checkbox" value="1" checked></form>'};document.dispatchEvent(new CustomEvent('htmx:beforeSwap',{detail}));target.innerHTML=detail.serverResponse;document.dispatchEvent(new CustomEvent('htmx:afterSettle'));}
document.getElementById('evidence').textContent=JSON.stringify({writes,checked:document.querySelector('input').checked,errors});`);
    assert.equal(result.writes,0);
    assert.equal(result.checked,false);
});

test('import polls preserve choices without retrying a legacy HTTP 200 selection error', {skip: !browser}, () => {
    const result = run('<div id="import-steps"><form id="import-selection-form" hx-put="/selection"><input name="selected" type="checkbox" value="1"></form></div>', ['ui.js'], `
let writes=0;window.htmx={trigger(){writes++;}};const target=document.getElementById('import-steps');
document.dispatchEvent(new CustomEvent('htmx:afterRequest',{detail:{elt:document.querySelector('form'),successful:true,xhr:{status:200,getResponseHeader:()=>JSON.stringify({showToast:{type:"error"}})}}}));
for(let i=0;i<2;i++){const detail={target,shouldSwap:true,serverResponse:'<form id="import-selection-form" hx-put="/selection"><input name="selected" type="checkbox" value="1" checked></form>'};document.dispatchEvent(new CustomEvent('htmx:beforeSwap',{detail}));target.innerHTML=detail.serverResponse;document.dispatchEvent(new CustomEvent('htmx:afterSettle'));}
document.getElementById('evidence').textContent=JSON.stringify({writes,checked:document.querySelector('input').checked,errors});`);
    assert.equal(result.writes,0);
    assert.equal(result.checked,false);
});


test('a new import checkbox edit permits persistence after an earlier failed write', {skip: !browser}, () => {
    const result = run('<div id="import-steps"><form id="import-selection-form" hx-put="/selection"><input name="selected" type="checkbox" value="1"></form></div>', ['ui.js'], `
let writes=0;window.htmx={trigger(){writes++;}};const target=document.getElementById('import-steps');
document.dispatchEvent(new CustomEvent('htmx:afterRequest',{detail:{elt:document.querySelector('form'),successful:false}}));
document.querySelector('input').click();
const detail={target,shouldSwap:true,serverResponse:'<form id="import-selection-form" hx-put="/selection"><input name="selected" type="checkbox" value="1"></form>'};document.dispatchEvent(new CustomEvent('htmx:beforeSwap',{detail}));target.innerHTML=detail.serverResponse;document.dispatchEvent(new CustomEvent('htmx:afterSettle'));
document.getElementById('evidence').textContent=JSON.stringify({writes,checked:document.querySelector('input').checked,errors});`);
    assert.equal(result.writes,1);
    assert.equal(result.checked,true);
});

test('mobile roster keeps page position and lets another tab navigate on the first tap', {skip: !browser}, () => {
    const css = fs.readFileSync(path.join(__dirname, '../css/style.css'), 'utf8');
    const result = run(`<style>${css}</style>
<header class="appbar"><nav class="nav">
  <a href="#planner">Planner</a>
  <details class="roster-menu"><summary>Roster</summary><div><a class="active" href="/drivers">Drivers</a></div></details>
  <a href="#history">History</a><a href="#settings">Settings</a>
</nav></header>
<main><h1>Drivers</h1></main>`, ['navigation.js'], `
const roster=document.querySelector('.roster-menu'),tab=roster.querySelector('summary');
const top=document.querySelector('h1').getBoundingClientRect().top;
const active=getComputedStyle(tab).backgroundColor!=='rgba(0, 0, 0, 0)';
tab.click();
const opened=roster.open;
const shift=document.querySelector('h1').getBoundingClientRect().top-top;
roster.querySelector('a').focus();
document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}));
const restored=!roster.open && document.activeElement===tab;
tab.click();
const box=document.querySelector('[href="#history"]').getBoundingClientRect();
document.elementFromPoint(box.x+box.width/2,box.y+box.height/2).click();
document.getElementById('evidence').textContent=JSON.stringify({active,opened,restored,shift,closed:!roster.open,hash:location.hash,errors});`, true);
    assert.deepEqual(result, {active:true, opened:true, restored:true, shift:0, closed:true, hash:'#history', errors:[]});
});

test('mobile results sheet accepts replaced menu buttons', {skip: !browser}, () => {
    const result = run(`<details class="roster-menu"><summary>Roster</summary></details>
<button class="results-menu" aria-controls="nav-sheet">Menu</button>
<dialog id="nav-sheet"><button autofocus>Close</button></dialog>`, ['navigation.js'], `
const sheet=document.getElementById('nav-sheet');
const menu=document.querySelector('.results-menu'),replacement=menu.cloneNode(true);
menu.replaceWith(replacement);
replacement.click();
const opened=sheet.matches(':modal') && document.activeElement===sheet.querySelector('button');
sheet.click();
const closed=!sheet.open && document.activeElement===replacement;
document.getElementById('evidence').textContent=JSON.stringify({opened,closed,errors});`, true);
    assert.deepEqual(result, {opened:true, closed:true, errors:[]});
});

test('late authentication failure does not shift shared page content', {skip: !browser}, () => {
    const css = fs.readFileSync(path.join(__dirname, '../css/style.css'), 'utf8');
    const result = run(`<style>${css}</style><h1>Participants</h1><script>window.fetch=()=>new Promise((_,reject)=>setTimeout(()=>reject(Error('offline')),100));</script>`, ['auth.js'], `
const top=document.querySelector('h1').getBoundingClientRect().top;
await new Promise(resolve=>setTimeout(resolve,200));
document.getElementById('evidence').textContent=JSON.stringify({shift:document.querySelector('h1').getBoundingClientRect().top-top,message:document.querySelector('[role=alert]').textContent,errors});`);
    assert.equal(result.shift, 0);
    assert.match(result.message, /Could not reach the sign-in service/);
});

test('navigation items keep their positions when the active page changes', {skip: !browser}, () => {
    const css = fs.readFileSync(path.join(__dirname, '../css/style.css'), 'utf8');
    const result = run(`<style>${css}</style><header class="appbar"><a class="brand-link">Ride Home Router</a><nav class="nav"><a class="active">Event Planning</a><a>Participants</a><a>Drivers</a><a>Labels</a></nav></header>`, [], `
const links=[...document.querySelectorAll('.nav a')];
const positions=()=>links.map(e=>({x:e.getBoundingClientRect().x,width:e.getBoundingClientRect().width}));
const initial=positions();
let stable=true;
for(const active of links){for(const link of links)link.classList.toggle('active',link===active);stable=stable&&JSON.stringify(positions())===JSON.stringify(initial);}
document.getElementById('evidence').textContent=JSON.stringify({stable,errors});`);
    assert.equal(result.stable, true);
});

test('planner loading indicator does not change page geometry', {skip: !browser}, () => {
    const css = fs.readFileSync(path.join(__dirname, '../css/style.css'), 'utf8');
    const result = run(`<style>${css}</style><header class="appbar">Ride Home Router</header><main class="app-main"><div class="planner-loading" role="status"><span class="planner-spinner"></span></div><div class="main"><h1>Plan Event</h1></div></main>`, [], `
const geometry=()=>[document.querySelector('.appbar').getBoundingClientRect().toJSON(),document.querySelector('.main').getBoundingClientRect().toJSON()];
const initial=geometry();
document.documentElement.classList.add('planner-restoring');
const stable=JSON.stringify(initial)===JSON.stringify(geometry());
const hidden=getComputedStyle(document.querySelector('.main')).visibility==='hidden';
document.getElementById('evidence').textContent=JSON.stringify({stable,hidden,errors});`);
    assert.equal(result.stable, true);
    assert.equal(result.hidden, true);
});

test('settings reveal all four cards together after every section finishes loading', {skip: !browser}, () => {
    const result = run(`<script>document.documentElement.classList.add('settings-restoring');const responses={};window.authFetch=url=>new Promise(resolve=>responses[url]=resolve);window.htmx={process(){}};</script><main><section>Preferences</section><div id="google-key-slot"></div><div id="access-slot"></div><div id="admins-slot"></div></main>`, ['settings.js'], `
const pending=document.documentElement.classList.contains('settings-restoring');
responses['/api/v1/settings/google-maps-key']({ok:true,text:async()=>'<section>Google key</section>'});
for(let i=0;i<10;i++)await Promise.resolve();
const partialHidden=document.documentElement.classList.contains('settings-restoring')&&document.getElementById('google-key-slot').textContent==='';
responses['/api/v1/access']({ok:true,text:async()=>'<section>Approved emails</section>'});
responses['/api/v1/access/admins']({ok:true,text:async()=>'<section>Admins</section>'});
for(let i=0;i<15;i++)await Promise.resolve();
document.getElementById('evidence').textContent=JSON.stringify({pending,partialHidden,ready:!document.documentElement.classList.contains('settings-restoring'),cards:document.querySelectorAll('main section').length,errors});`);
    assert.deepEqual(result, {pending:true,partialHidden:true,ready:true,cards:4,errors:[]});
});

test('loading indicators keep settings and record buttons in place', {skip: !browser}, () => {
    const css = ['style', 'pages'].map(name => fs.readFileSync(path.join(__dirname, '../css', name + '.css'), 'utf8')).join('\n');
    const result = run(`<style>${css}</style>
<div class="settings-layout"><form id="settings-form"><div class="d-flex align-center gap-2"><button class="btn btn-primary">Save preferences</button><span class="loading htmx-indicator" id="settings-loading"></span></div></form></div>
<dialog class="record-dialog" open><div class="d-flex align-center gap-2"><button class="btn btn-primary">Add driver</button><span class="loading htmx-indicator"></span></div>
<div class="form-group form-group-actions"><button class="btn btn-primary">Update location</button><span class="loading htmx-indicator"></span></div></dialog>`, [], `
const controls=[...document.querySelectorAll('button')];
const measure=()=>controls.map(button=>button.getBoundingClientRect().toJSON());
const before=measure();
const indicators=[...document.querySelectorAll('.htmx-indicator')];
for(const indicator of indicators)indicator.classList.add('htmx-request');
document.getElementById('evidence').textContent=JSON.stringify({before,during:measure(),visible:indicators.every(el=>el.offsetWidth>0),errors});`);
    assert.ok(result.visible);
    assert.deepEqual(result.during, result.before);
});

test('Activity keeps Sign out still for empty history and a first calculation', {skip: !browser}, () => {
    const settings = fs.readFileSync(path.join(__dirname, '../../templates/settings.html'), 'utf8');
    const activity = settings.match(/<section id="activity"[\s\S]*?<\/section>/)[0].replace(' hidden', '').replace(/{{template "icon" "\w+"}}/, '<svg></svg>');
    const signOut = settings.match(/<button [^>]*data-sign-out[^>]*>.*?<\/button>/)[0];
    const empty = fs.readFileSync(path.join(__dirname, '../../templates/partials/route_activity.html'), 'utf8').match(/<p class="text-muted">.*?<\/p>/)[0];
    const css = ['style', 'pages'].map(name => fs.readFileSync(path.join(__dirname, '../css', name + '.css'), 'utf8')).join('\n');
    const result = run('<iframe></iframe>', [], `
const frame=document.querySelector('iframe'), doc=frame.contentDocument;
doc.body.className='standard-page';
doc.body.innerHTML=${JSON.stringify('<style>'+css+'</style><div class="settings-layout"><div class="settings-nav"></div>'+activity+signOut+'</div>')};
const spinner=doc.querySelector('#activity-loading'), days=doc.querySelector('#activity-days');
const measure=()=>[doc.querySelector('#activity').getBoundingClientRect().height,doc.querySelector('.settings-sign-out').getBoundingClientRect().top];
const layouts=[320,390,820,821,1440].map(width=>{
    frame.width=width;
    days.replaceChildren();
    spinner.classList.add('htmx-request');
    const pending=measure(), visible=spinner.checkVisibility({visibilityProperty:true});
    days.innerHTML=${JSON.stringify(empty)};
    spinner.classList.remove('htmx-request');
    const loaded=measure();
    spinner.classList.add('htmx-request');
    const refresh=measure();
    spinner.classList.remove('htmx-request');
    days.innerHTML='<details class="calculation-day" open><summary><span class="date-stamp">Dec<strong>14</strong></span><span class="calculation-date"><strong>Today</strong>December 14, 2026</span><span class="calculation-count">1 calculation</span></summary><div class="calculation-times"><time>3:00 PM</time></div></details>';
    return {width,visible,pending,loaded,refresh,withActivity:measure()};
});
document.getElementById('evidence').textContent=JSON.stringify({layouts,errors});`);
    for (const layout of result.layouts) {
        assert.ok(layout.visible, JSON.stringify(layout));
        assert.deepEqual(layout.pending, layout.loaded, JSON.stringify(layout));
        assert.deepEqual(layout.refresh, layout.loaded, JSON.stringify(layout));
        if (layout.width <= 820) assert.deepEqual(layout.withActivity, layout.loaded, JSON.stringify(layout));
    }
});

test('settings load failure keeps partial cards hidden and offers recovery', {skip: !browser}, () => {
    const result = run(`<script>document.documentElement.classList.add('settings-restoring');window.authFetch=async()=>({ok:false,status:503});</script><div id="google-key-slot"></div><div id="access-slot"></div>`, ['settings.js'], `
for(let i=0;i<15;i++)await Promise.resolve();
document.getElementById('evidence').textContent=JSON.stringify({hidden:document.documentElement.classList.contains('settings-restoring'),failed:document.documentElement.classList.contains('settings-load-failed'),errors});`);
    assert.deepEqual(result, {hidden:true,failed:true,errors:[]});
});

test('deferred settings loader waits for the authentication helper', {skip: !browser}, () => {
    const script = name => 'data:text/javascript,' + encodeURIComponent(fs.readFileSync(path.join(__dirname, name), 'utf8'));
    const result = run(`<script>document.documentElement.classList.add('settings-restoring');window.fetch=async url=>url==='/auth/config'?new Promise(()=>{}):{ok:true,text:async()=>'<section>Ready</section>'};window.htmx={process(){}};</script><script defer src="${script('settings.js')}"></script><script defer src="${script('auth.js')}"></script><div id="google-key-slot"></div><div id="access-slot"></div><div id="admins-slot"></div>`, [], `
await new Promise(resolve=>setTimeout(resolve,50));
document.getElementById('evidence').textContent=JSON.stringify({ready:!document.documentElement.classList.contains('settings-restoring'),failed:document.documentElement.classList.contains('settings-load-failed'),cards:document.querySelectorAll('section').length,errors});`);
    assert.deepEqual(result, {ready:true,failed:false,cards:3,errors:[]});
});

test('address marker dialog explains a guess, confirms it, and opens the edit form', {skip: !browser}, () => {
    const css = fs.readFileSync(path.join(__dirname, '../css/style.css'), 'utf8');
    const result = run(`<style>${css}</style><div id="participants-list"><table><tbody><tr id="participant-7"><td>
<button type="button" data-address-marker data-kind="participants" data-id="7" data-row="participant-7" data-match="guessed" data-address="12 Oak St Apt 4, Raliegh" data-matched="12 Oak Street, Raleigh, NC 27601">marker</button>
<button type="button" id="edit" hx-get="/api/v1/participants/7/edit">Edit</button></td></tr>
<tr id="participant-8"><td><button type="button" id="verified" data-address-marker data-kind="participants" data-id="8" data-row="participant-8" data-match="verified" data-address="1 Verified Way" data-matched="1 Verified Way, Cary, NC 27511">marker</button></td></tr></tbody></table></div>`, ['roster.js'], `
const calls=[];window.htmx={ajax(verb,url,options){calls.push({verb,url,target:options.target,swap:options.swap});}};
let edits=0;document.getElementById('edit').addEventListener('click',()=>edits++);
const text=selector=>document.querySelector(selector).textContent.trim();
const visible=selector=>getComputedStyle(document.querySelector(selector)).display!=='none';
document.querySelector('[data-address-marker]').click();
const dialog=document.querySelector('dialog.address-match-dialog');
const guessed={open:dialog.open,title:text('#address-match-title'),entered:text('[data-address-entered-value]'),note:text('[data-address-note]'),enteredShown:visible('[data-address-entered]'),fix:visible('[data-address-action="fix"]'),confirm:visible('[data-address-action="confirm"]'),close:visible('[data-address-action="close"]')};
dialog.querySelector('[data-address-action="confirm"]').click();
const afterConfirm={open:dialog.open,calls:calls.slice()};
document.querySelector('[data-address-marker]').click();dialog.querySelector('[data-address-action="fix"]').click();
const afterFix={open:dialog.open,edits};
document.getElementById('verified').click();
const verified={open:dialog.open,title:text('#address-match-title'),note:text('[data-address-note]'),enteredShown:visible('[data-address-entered]'),fix:visible('[data-address-action="fix"]'),confirm:visible('[data-address-action="confirm"]'),close:visible('[data-address-action="close"]')};
dialog.querySelector('[data-address-action="close"]').click();
document.getElementById('evidence').textContent=JSON.stringify({guessed,afterConfirm,afterFix,verified,closed:!dialog.open,errors});`);
    assert.deepEqual(result.guessed, {open: true, title: 'Address needs a look', entered: '12 Oak St Apt 4, Raliegh', note: "Google could not verify this address. Check it before planning.", enteredShown: true, fix: true, confirm: true, close: false});
    assert.deepEqual(result.afterConfirm, {open: false, calls: [{verb: 'POST', url: '/api/v1/participants/7/address/confirm', target: '#participants-list', swap: 'innerHTML'}]});
    assert.deepEqual(result.afterFix, {open: false, edits: 1});
    assert.deepEqual(result.verified, {open: true, title: 'Address verified', note: 'Google matched this address exactly.', enteredShown: true, fix: false, confirm: false, close: true});
    assert.equal(result.closed, true);
});

test('cancelling a roster delete sends no request and confirming sends one', {skip: !browser}, () => {
    const result = run('<button id="remove" hx-delete="/api/v1/participants/42" hx-confirm="Delete this rider?">Delete</button>', ['htmx.min.js', 'ui.js'], `
const requests = [];
htmx.config.selfRequestsOnly = false;
window.XMLHttpRequest = class {
    constructor() { this.upload = {addEventListener() {}}; }
    open(method, path) { this.method = method; this.path = path; }
    setRequestHeader() {}
    overrideMimeType() {}
    addEventListener() {}
    send() { requests.push([this.method, this.path]); }
};
const remove = document.getElementById('remove');
const clickDialog = action => document.querySelector('[data-confirm-action="' + action + '"]').click();
remove.click();
const message = document.querySelector('[data-confirm-message]').textContent;
clickDialog('cancel');
await Promise.resolve();
const cancelled = requests.length;
remove.click();
clickDialog('confirm');
await Promise.resolve();
document.getElementById('evidence').textContent = JSON.stringify({message, cancelled, requests, errors});`);
    assert.deepEqual(result, {
        message: 'Delete this rider?', cancelled: 0,
        requests: [['DELETE', '/api/v1/participants/42']], errors: [],
    });
});

test('roster forms open as a dialog, preserve failed edits and close after a save', {skip: !browser}, () => {
    const result = run('<dialog class="record-dialog"><form><input value="Draft"></form></dialog>', ['ui.js','roster.js'], `
const target=document.querySelector('dialog'),elt=target.querySelector('form');
function send(name, detail) {
    elt.dispatchEvent(new CustomEvent('htmx:'+name,{bubbles:true,detail}));
}
send('afterSwap',{target});
const opened=target.open;
send('afterRequest',{elt:elt.querySelector('input'),successful:true});
send('afterRequest',{elt,successful:false});
send('afterRequest',{elt,successful:true,xhr:{getResponseHeader:()=>JSON.stringify({showToast:{type:'error'}})}});
const retained=target.open && elt.querySelector('input').value==='Draft';
send('afterRequest',{elt,successful:true});
document.getElementById('evidence').textContent=JSON.stringify({opened,retained,closed:!target.open,errors});`);
    assert.deepEqual(result, {opened:true,retained:true,closed:true,errors:[]});
});

test('planner direction and time align and the native time value stays centered', {skip: !browser}, () => {
    const index = fs.readFileSync(path.join(__dirname, '../../templates/index.html'), 'utf8');
    const controls = index.slice(index.indexOf('<div class="route-options">'), index.indexOf('<p class="visually-hidden" id="route-time-help"'));
    const css = ['style', 'planner'].map(name => fs.readFileSync(path.join(__dirname, '../css', name + '.css'), 'utf8')).join('\n');
    const result = run('<iframe style="border:0"></iframe>', [], `
const frame=document.querySelector('iframe');
const doc=frame.contentDocument;
doc.body.className='planner-page';
doc.body.innerHTML=${JSON.stringify('<style>'+css+'</style>'+controls)};
const time=doc.querySelector('#route-time');
time.value='20:00';
const layouts=[320,370,390,430,540,541,820,1440,2560].map(width=>{
    frame.width=width;
    const a=doc.querySelector('.radio-group').getBoundingClientRect(), b=time.getBoundingClientRect();
    // WebKit lays out the time value as a flex item inside the input.
    const style=frame.contentWindow.getComputedStyle(time);
    const centered=style.display.endsWith('flex') && style.alignItems==='center';
    return {width,centered,height:a.height,aligned:a.height===b.height && (width<370 ? b.top>=a.bottom : a.top===b.top && a.right<=b.left),fits:b.right<=width};
});
document.getElementById('evidence').textContent=JSON.stringify({layouts,errors});`);
    for (const layout of result.layouts) {
        assert.ok(layout.centered && layout.aligned && layout.fits && layout.height >= 44, JSON.stringify(layout));
    }
});
