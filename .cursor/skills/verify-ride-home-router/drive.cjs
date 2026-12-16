#!/usr/bin/env node
const fs = require('node:fs'),
  assert = require('node:assert/strict');
const { chromium } = require('playwright-core');
const workbook = require('write-excel-file/node');
const [dir, out] = process.argv.slice(2);
const read = (file) => JSON.parse(fs.readFileSync(dir + '/' + file + '.json'));
const { url, login } = read('ready');
assert.equal(url, 'http://127.0.0.1:' + read('state').port);
assert.equal(new URL(login).origin, url);
assert.equal(read('state').root, process.cwd());
const { execFileSync } = require('node:child_process');
const state = read('state');
assert.match(dir, /^\/tmp\/rhr-proof\.[a-zA-Z0-9]+\/state\/ride-home-router\/[a-f0-9]+$/);
assert.ok(['podman', 'docker'].includes(state.runtime));
assert.equal(state.container, 'rhr-dev-' + state.owner);
const info = JSON.parse(execFileSync(state.runtime, ['inspect', state.container]))[0];
assert.equal(info.Config.Labels['rhr.dev.owner'], state.owner);
function sql(statement) {
  return execFileSync(
    state.runtime,
    [
      'exec',
      state.container,
      'psql',
      '-XqAt',
      '-v',
      'ON_ERROR_STOP=1',
      '-U',
      'postgres',
      '-d',
      'ride_home_router',
      '-c',
      statement,
    ],
    { encoding: 'utf8' },
  ).trim();
}
assert.equal(sql('SELECT count(*) FROM local_dev_seed'), '1');
const results = [],
  cases = [];
const shared = ['member', 'admin'];
function test(id, fn, roles = shared) {
  for (const role of roles) cases.push({ id, role, fn });
}
function blocked(reason) {
  throw Object.assign(new Error(reason), { blocked: true });
}
async function drive(browser, { id, role, fn }) {
  const log = { id, role, steps: [], http: [], external: [] };
  results.push(log);
  const note = (s) => log.steps.push(s);
  const context = await browser.newContext({
    permissions: ['clipboard-read', 'clipboard-write'],
    serviceWorkers: 'block',
  });
  const p = await context.newPage();
  p.setDefaultTimeout(10000);
  await context.route('**/*', (route) => {
    const target = new URL(route.request().url());
    if (target.origin === url) return route.continue();
    log.external.push(target.hostname);
    return route.abort();
  });
  context.on('response', (r) => {
    const path = new URL(r.url()).pathname;
    if (path.startsWith('/api/'))
      log.http.push([r.request().method(), path.replace(/\/imports\/[^/]+/, '/imports/:id'), r.status()]);
  });
  const css = (s) => p.locator(s);
  const btn = (name, root = p) => root.getByRole('button', { name, exact: true });
  const click = async (target) => {
    note('click ' + target);
    await target.click();
  };
  const button = (name, root) => click(btn(name, root));
  const fill = async (s, v) => {
    note('fill ' + s + ' ' + (s.includes('key') ? '[synthetic]' : v));
    await css(s).fill(v);
  };
  const visible = async (target) => {
    note('expect visible ' + target);
    await target.waitFor({ state: 'visible' });
  };
  const gone = async (target) => {
    note('expect hidden ' + target);
    await target.waitFor({ state: 'hidden' });
  };
  const see = (text, root = p) => visible(root.getByText(text, { exact: true }).first());
  const go = async (path) => {
    note('open ' + path);
    const r = await p.goto(url + path);
    assert.equal(r.status(), 200);
  };
  const check = (condition, desc) => {
    assert.ok(condition, desc);
    note(desc);
  };
  const confirm = async (yes = true) =>
    click(css('[data-confirm-action=' + (yes ? 'confirm' : 'cancel') + ']'));
  const shot = async (label) => {
    assert.equal(new URL(p.url()).origin, url);
    await p.screenshot({
      path: out + '/' + role + '-' + id + '-' + label + '.png',
      mask: [css('input[type=password]')],
    });
  };
  const signIn = async (identity, denied = identity === 'denied') => {
    note('choose ' + identity);
    await p.goto(login + '&choose=1');
    await click(css('[data-identity=' + identity + ']'));
    await p.waitForURL(url + (denied ? '/sign-in?denied=1' : '/'));
    if (!denied) await visible(css('#calculate-btn'));
  };
  const api = async (method, path, status, data) => {
    note(
      method +
        ' ' +
        path
          .split('?')[0]
          .replace(/\/imports\/[^/]+/, '/imports/:id')
          .replace(/^imports\/[^/]+/, 'imports/:id'),
    );
    const r = await p.request.fetch(url + '/api/v1/' + path, {
      method,
      data,
      headers: { Origin: url, 'Content-Type': 'application/json' },
      maxRedirects: 0,
    });
    note('status ' + r.status());
    assert.equal(r.status(), status, 'expected ' + status + ' got ' + r.status());
    return r;
  };
  try {
    await signIn(role);
    if (role !== 'denied') await visible(p.getByText('Switch identity', { exact: true }));
    await fn({
      p,
      css,
      btn,
      button,
      click,
      fill,
      visible,
      gone,
      see,
      go,
      check,
      confirm,
      shot,
      role,
      signIn,
      api,
      log,
      note,
    });
    if (log.external.length)
      check(
        id === 'handoff' && log.external.every((h) => ['www.google.com', 'maps.google.com'].includes(h)),
        'only requested map navigation blocked',
      );
    await shot('result');
    log.observed = (await css('body').innerText()).slice(0, 1600);
    log.status = 'pass';
  } catch (e) {
    log.status = e.blocked ? 'blocked' : 'fail';
    log.reason = e.message
      .split('\n')[0]
      .replace(/https?:\S+/g, '[url]')
      .slice(0, 200);
    await shot('attempt').catch(() => {});
    if (new URL(p.url()).origin === url)
      log.observed = (
        await css('body')
          .innerText()
          .catch(() => '')
      ).slice(0, 1600);
  } finally {
    await context.close();
    const sanitized = JSON.stringify(results, null, 2).replace(/https?:[^"\\\s]+/g, '[url]');
    fs.writeFileSync(out + '/results.json', sanitized);
    console.log(role, id, log.status, log.reason || '');
  }
}
const pages = [
  '/',
  '/participants',
  '/drivers',
  '/labels',
  '/activity-locations',
  '/vans',
  '/history',
  '/settings',
];
test('navigation', async ({ p, go, click, css, check, shot }) => {
  for (const width of [1280, 390]) {
    await p.setViewportSize({ width, height: 844 });
    for (const path of pages) {
      if (pages.slice(1, 6).includes(path) && !(await css('.roster-menu').evaluate((e) => e.open)))
        await click(css('.roster-menu summary'));
      await click(css('#primary-navigation a[href="' + path + '"]'));
      await p.waitForURL(url + path);
      check(
        await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
        'fits ' + width + ' ' + path,
      );
      await shot(width + '-' + (path.slice(1) || 'planner'));
    }
    if (width === 390) continue;
    await click(css('.brand-link'));
    await p.waitForURL(url + '/');
  }
  for (const [path, i] of Object.entries({
    '/m': 0,
    '/m/': 0,
    '/m/people': 1,
    '/m/people/drivers': 2,
    '/m/people?kind=drivers': 2,
    '/m/places': 4,
    '/m/places/vans': 5,
    '/m/history': 6,
  })) {
    await go(path);
    check(p.url() === url + pages[i], 'redirect ' + pages[i]);
  }
});
test(
  'denied',
  async ({ p, check, api, note }) => {
    await p.getByText(/Denied users can switch/).waitFor();
    const body = await p.locator('body').innerText();
    check(
      /denied|approval|approved|access|forbidden/i.test(body) && !(await p.locator('#event-form').count()),
      'no planner',
    );
    for (const path of pages.slice(1)) {
      note('open ' + path);
      await p.goto(url + path);
      check(p.url() === url + '/sign-in?denied=1', 'approval required');
    }
    await api('GET', 'participants', 403);
  },
  ['denied'],
);
test('identity', async ({ p, go, css, click, visible, api, role }) => {
  await click(p.getByText('Switch identity'));
  await click(css('[data-identity=' + role + ']'));
  await visible(css('#calculate-btn'));
  await go('/settings');
  if (role === 'member')
    for (const path of ['access', 'access/admins', 'settings/route-activity', 'settings/google-maps-key'])
      await api('GET', path, 403);
  for (const selector of ['.nav-sign-out', '.settings-sign-out']) {
    if (selector.includes('settings')) await p.setViewportSize({ width: 390, height: 844 });
    await click(css(selector));
    await visible(css('[data-identity=member]'));
    await click(css('[data-identity=' + role + ']'));
    await visible(css('#calculate-btn'));
    await go('/settings');
  }
});
test('preferences', async ({ go, css, click, button, fill, role, check, p, visible }) => {
  await go('/settings');
  const miles = css('[name=use_miles]'),
    before = await miles.isChecked();
  await click(miles);
  if (role === 'admin') {
    await fill('#sme-email', 'invalid');
    await button('Save preferences');
    await visible(css('#sme-email:invalid'));
    await fill('#sme-email', 'admin@example.test');
    await css('[name=collect_reviewer_notes]').check();
  } else check(!(await css('#sme-email').count()), 'reviewer controls absent');
  await Promise.all([
    p.waitForResponse((r) => r.request().method() === 'PUT' && r.ok()),
    button('Save preferences'),
  ]);
  await go('/settings');
  check(before !== (await miles.isChecked()), 'units persisted');
  if (role === 'admin')
    check(
      (await css('#sme-email').inputValue()) === 'admin@example.test' &&
        (await css('[name=collect_reviewer_notes]').isChecked()),
      'reviewer and notes persisted',
    );
});
test(
  'approvals',
  async ({ go, css, button, fill, see, gone, confirm, shot, visible }) => {
    await go('/settings');
    await button('Access');
    await see('admin@example.test');
    await fill('#approved-email', 'admin@example.test');
    await button('Approve email');
    await visible(css('.toast').first());
    const email = 'proof@example.test';
    await fill('#approved-email', email);
    await button('Approve email');
    await see(email);
    await go('/settings');
    await button('Access');
    const row = css('#access-management li').filter({ hasText: email });
    await button('Remove access', row);
    await confirm(false);
    await shot('approved');
    await button('Remove access', row);
    await confirm();
    await gone(row);
    await go('/settings');
    await button('Access');
    await see('member@example.test');
    await gone(row);
  },
  ['admin'],
);
test(
  'empty-activity',
  async ({ go, button, see }) => {
    await go('/settings');
    await button('Activity');
    await see('No route calculations yet.');
  },
  ['admin'],
);
for (const [kind, noun] of Object.entries({
  participants: 'participant',
  drivers: 'driver',
  labels: 'label',
  'activity-locations': 'location',
  vans: 'van',
})) {
  const person = ['drivers', 'participants'].includes(kind);
  const soft = person || noun === 'location';
  test(kind, async ({ p, go, button, css, click, fill, visible, gone, check, confirm, shot, role }) => {
    const dialog = css('dialog.record-dialog[open]'),
      name = 'AAA ' + role + ' ' + noun;
    const row = (text) => css('tr:visible,.list-card:visible').filter({ hasText: text });
    const submit = () => click(dialog.locator('[type=submit]'));
    await go('/' + kind);
    await button('Add ' + noun);
    await button('Cancel', dialog);
    await gone(dialog);
    await button('Add ' + noun);
    await submit();
    await visible(dialog.locator('input:invalid').first());
    await fill('dialog[open] [name=name]', name);
    if (person || noun === 'location')
      await fill('dialog[open] [name=address]', '400 Example Ave, Durham NC 27701');
    if (person) {
      await fill('#edit-address_name', 'Example stop');
      await click(dialog.locator('[name=label_ids]').first());
    }
    if (noun === 'driver' || noun === 'van') {
      const capacity = noun === 'driver' ? '#edit-vehicle_capacity' : '#create-capacity';
      await fill(capacity, '0');
      await submit();
      await visible(css(capacity + ':invalid'));
      await fill(capacity, '5');
    }
    await submit();
    await gone(dialog);
    await visible(row(name));
    await go('/' + kind);
    await visible(row(name));
    await button('Edit', row(name));
    check((await dialog.locator('[name=name]').inputValue()) === name, 'saved name');
    if (noun === 'driver')
      check((await css('#edit-vehicle_capacity').inputValue()) === '5', 'five seats persisted');
    if (person) check(await dialog.locator('[name=label_ids]').first().isChecked(), 'label persisted');
    const updated = name + ' revised';
    await fill('#edit-name', updated);
    if (person || noun === 'location')
      await fill('dialog[open] [name=address]', '401 Example Ave, Durham NC 27701');
    if (noun === 'van') await fill('#edit-capacity', '7');
    await submit();
    await gone(dialog);
    await visible(row(updated));
    await go('/' + kind);
    await visible(row(updated));
    if (soft) check((await row(updated).innerText()).includes('401 Example Ave'), 'edited address persisted');
    if (noun === 'van')
      check((await row(updated).innerText()).includes('7 available seats'), 'seven seats persisted');
    await shot('edited');
    await button('Delete', row(updated));
    await confirm(false);
    await button('Delete', row(updated));
    await confirm();
    await gone(row(updated));
    await go('/' + kind);
    await gone(row(updated));
    if (soft) {
      await button('Deleted');
      await visible(row(updated));
      await shot('deleted');
      await button('Restore', row(updated));
      await gone(row(updated));
      await button('Active');
      await go('/' + kind);
      await visible(row(updated));
    }
  });
  if (!person) continue;
  test(kind + '-browse', async ({ go, css, click, button, fill, visible, gone, check, see, shot }) => {
    await go('/' + kind);
    const first = css('#' + kind + '-tbody [data-search]').first();
    const original = await first.getAttribute('data-search');
    await button('Next');
    await visible(css('[data-page=prev]'));
    check((await first.getAttribute('data-search')) !== original, 'next page changed');
    await button('Previous');
    await visible(css('[data-offset="0"]'));
    const search = '#' + kind + '-search';
    await fill(search, 'unfindable');
    await gone(first);
    const name = 'Synthetic ' + (noun === 'driver' ? 'driver' : 'rider') + ' 01';
    await fill(search, name);
    await visible(first.filter({ hasText: name }));
    await click(first.locator('[data-address-marker]'));
    await visible(css('.address-match-dialog[open]'));
    await button('Close', css('.address-match-dialog'));
    await button('Labels');
    await button('Select visible');
    await button('Clear selection');
    await click(css('[aria-label="Select all visible ' + kind + '"]'));
    for (const action of ['Add', 'Remove']) {
      await button(action + ' label');
      await fill('#catalog-search', 'neighbors');
      await button('Search', css('#route-editor'));
      await click(css('.route-editor-choice').filter({ hasText: 'Synthetic neighbors' }));
      await button('Choose');
      const tag = first.getByText('Synthetic neighbors');
      if (action === 'Add') {
        await visible(tag);
        await shot('added');
      } else await gone(tag);
      await go('/' + kind);
      await fill(search, name);
      await visible(first.filter({ hasText: name }));
      if (action === 'Add') {
        await visible(tag);
        await button('Labels');
        await click(first.locator('[type=checkbox]'));
      } else await gone(tag);
    }
  });
  test(kind + '-match', async ({ go, css, click, visible, role, fill }) => {
    sql('UPDATE ' + kind + " SET address_match='guessed' WHERE id IN (12,13)");
    await go('/' + kind);
    await click(css('[data-match=guessed][data-id="12"]'));
    await click(css('[data-address-action=fix]'));
    await fill(
      'dialog[open] [name=address]',
      (role === 'member' ? '612' : '613') + ' Example Street, Durham NC 27701',
    );
    await click(css('dialog[open] [type=submit]'));
    await visible(css('[data-match=verified][data-id="12"]'));
    await click(css('[data-match=guessed]').first());
    await visible(css('[data-address-action=fix]'));
    await click(css('[data-address-action=confirm]'));
    await visible(css('[data-match=confirmed][data-id="13"]'));
    await go('/' + kind);
    await visible(css('[data-match=confirmed][data-id="13"]'));
  });
  for (const format of ['csv', 'xlsx']) {
    test(
      kind + '-' + format,
      async ({ p, role, go, css, button, click, fill, visible, gone, shot, check }) => {
        await go('/' + kind);
        const steps = css('#import-steps'),
          file = css('#import-file');
        const prefix = 'Imp ' + role + ' ' + format + ' ' + noun;
        const rows = [
          ['Name', 'Address', 'Location name'],
          ...[1, 2, 3].map((n) => [prefix + n, n + ' Example Rd, Durham NC 27701', 'House ' + n]),
        ];
        if (noun === 'driver' && format === 'xlsx')
          rows.forEach((row, i) => row.push(i ? '5' : 'Passenger capacity'));
        rows[3][1] = '';
        const sheet = rows.map((row) => row.map((value) => ({ type: String, value })));
        const buffer =
          format === 'csv'
            ? Buffer.from(rows.map((row) => row.map((v) => '"' + v + '"').join(',')).join('\n'))
            : await workbook([sheet.slice(0, 1), sheet], { sheets: ['Skip', 'Roster'], buffer: true });
        await button('Import');
        const upload = async () => {
          check(buffer.length > 0, 'upload synthetic ' + format + ' with three data rows');
          await file.setInputFiles({
            name: 'example.' + format,
            mimeType:
              format === 'csv'
                ? 'text/csv'
                : 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
            buffer,
          });
          await button('Upload');
          if (format === 'xlsx') {
            await css('#import-sheet').selectOption({ label: 'Roster' });
            check(
              (await css('#import-sheet option:checked').innerText()) === 'Roster',
              'selected Roster sheet',
            );
            await button('Use this sheet');
          }
          await visible(steps.locator('[name=column_0]'));
        };
        await upload();
        await button('Cancel', steps);
        await gone(file);
        await button('Import');
        await upload();
        const col = steps.locator('[name=column_0]'),
          value = await col.inputValue();
        await col.selectOption('ignore');
        await button('Continue', steps);
        await visible(steps.locator('.alert-warning'));
        await col.selectOption(value);
        await button('Continue', steps);
        await visible(css('#import-commit-button:enabled'));
        const selected = steps.locator('[name=selected]:enabled');
        check((await selected.count()) === 2, 'only valid rows selectable');
        await selected.nth(1).uncheck();
        await selected.first().uncheck();
        await visible(css('#import-commit-button:disabled'));
        await selected.first().check();
        check(
          (await selected.first().isChecked()) && !(await selected.nth(1).isChecked()),
          'only first valid row selected',
        );
        await visible(css('#import-commit-button:enabled'));
        await shot('review');
        await click(css('#import-commit-button'));
        await visible(steps.locator('.alert-success'));
        await button('Done', steps);
        await go('/' + kind);
        await fill('#' + kind + '-search', prefix);
        await visible(css('tr').filter({ hasText: prefix + '1' }));
        for (const n of [2, 3]) await gone(css('tr').filter({ hasText: prefix + n }));
      },
    );
  }
}
test('label-search', async ({ go, fill, see, gone, p }) => {
  await go('/labels');
  await fill('#labels-search', 'neighbors');
  await see('Synthetic neighbors');
  await gone(p.getByText('Synthetic youth group'));
  await fill('#labels-search', '');
  await see('Synthetic youth group');
});
test('history', async ({ role, go, css, click, button, visible, gone, check, confirm, shot }) => {
  const total = role === 'member' ? 24 : 23;
  await go('/history');
  const items = css('.event-item');
  check((await items.count()) === 20, 'initial page 20');
  await button('Load More');
  await visible(items.nth(total - 1));
  const event = items.filter({ hasText: 'Synthetic history ' + total + '.' });
  await click(event.locator('.event-toggle'));
  await visible(event.locator('.event-detail-body'));
  await shot('details');
  await click(event.locator('.event-toggle'));
  await gone(event.locator('.event-detail-body'));

  await button('Delete', event);
  await confirm(false);
  await button('Delete', event);
  await confirm();
  await gone(event);
  await go('/history');
  await button('Load More');
  await visible(items.nth(total - 2));
  check((await items.count()) === total - 1, 'one less event after reload');
  await gone(event);
});
async function choose({ css, click, button, visible, fill }, kind, numbers) {
  const riders = kind === 'participants';
  await click(css('.choose-people').filter({ hasText: riders ? 'Riders' : 'Drivers' }));
  for (const n of numbers) {
    const name = 'Synthetic ' + (riders ? 'rider' : 'driver') + ' ' + String(n).padStart(2, '0');
    await click(
      css('#' + kind + '-selection [data-search]')
        .filter({ hasText: name })
        .locator('input[type=checkbox]'),
    );
  }
  await button('Done', css('#' + kind + '-dialog'));
  await visible(css('[data-picker-summary=' + kind + ']:text-is("' + numbers.length + '")'));
}
async function locationChoice({ css, click, button, fill, visible }) {
  await click(css('#event-activity-location-select button'));
  await fill('#catalog-search', 'community');
  await button('Search', css('#route-editor'));
  await click(css('.route-editor-choice').filter({ hasText: 'Synthetic community center' }));
  await button('Choose');
  await visible(
    css('#event-activity-location-select button').filter({ hasText: 'Synthetic community center' }),
  );
}
async function plan(t, drivers = [3], count = 3, mode = 'dropoff') {
  const { css, click, visible, fill } = t;
  await locationChoice(t);
  await click(css('label').filter({ has: css('input[value=' + mode + ']') }));
  await fill('#route-time', '18:45');
  await choose(
    t,
    'participants',
    Array.from({ length: count }, (_, i) => i + 1),
  );
  await choose(t, 'drivers', drivers);
  await t.shot('selection');
  await click(css('#calculate-btn'));
  await visible(css('.route-card[data-timings=measured]').first());
  t.check((await css('[data-participant-id]').count()) === count, 'all riders routed');
  return css('.routes-container').getAttribute('data-session-id');
}
test('catalog', async (t) => {
  await t.click(t.css('#event-activity-location-select button'));
  const editor = t.css('#route-editor');
  await t.button('Next', editor);
  await t.button('Previous', editor);
  await t.visible(editor.getByText('Synthetic community center', { exact: true }));
  await t.fill('#catalog-search', 'zzznomatch');
  await t.button('Search', editor);
  await t.see('No matches.', editor);
  await t.click(editor.locator('header button'));
  await t.gone(t.css('#route-editor-dialog'));
  await locationChoice(t);
  await t.fill('#route-time', '');
  await t.click(t.css('#calculate-btn'));
  await t.visible(t.css('#route-time:invalid'));
  await t.fill('#route-time', '23:59');
  const data = {
    activity_location_id: 1,
    participant_ids: [],
    driver_ids: [],
    mode: 'pickup',
    route_time: '23:59',
  };
  await t.api('POST', 'routes/calculate', 400, data);
  await t.api('POST', 'routes/calculate', 400, { ...data, participant_ids: [1] });
  await t.api('POST', 'routes/calculate', 400, {
    ...data,
    participant_ids: [1],
    driver_ids: [3],
    mode: 'invalid',
  });
});
test('label-duplicate', async (t) => {
  await t.go('/labels');
  await t.button('Add label');
  await t.fill('#edit-name', 'Synthetic neighbors');
  await t.click(t.css('dialog[open] [type=submit]'));
  await t.visible(t.css('.toast').filter({ hasText: 'already exists' }));
  await t.button('Cancel');
  await t.go('/labels');
  t.check(
    (await t.css('#labels-tbody tr').filter({ hasText: 'Synthetic neighbors' }).count()) === 1,
    'duplicate did not persist',
  );
});
test(
  'access-change',
  async (t) => {
    const email = 'denied@example.test';
    await t.go('/settings');
    await t.button('Access');
    await t.fill('#approved-email', email);
    await t.button('Approve email');
    await t.see(email);
    await t.signIn('denied', false);
    await t.visible(t.css('#calculate-btn'));
    await t.shot('granted');
    await t.signIn('admin');
    await t.go('/settings');
    await t.button('Access');
    const row = t.css('#access-management li').filter({ hasText: email });
    await t.button('Remove access', row);
    await t.confirm();
    await t.gone(row);
    await t.signIn('denied');
    await t.api('GET', 'events', 403);
  },
  ['admin'],
);
test('pickers', async (t) => {
  const { css, button, click, visible, fill, check, p, shot } = t;
  await locationChoice(t);
  for (const kind of ['participants', 'drivers']) {
    const dialog = css('#' + kind + '-dialog'),
      search = '#' + kind + '-search';
    await click(css('.choose-people').filter({ hasText: kind === 'participants' ? 'Riders' : 'Drivers' }));
    await button('Next', dialog);
    await button('Previous', dialog);
    await fill(search, 'zzznomatch');
    await t.gone(css('#' + kind + '-selection [data-search]').first());
    await button('Clear filters', dialog);
    await click(css('#' + kind + '-label-filters button').filter({ hasText: 'Synthetic youth group' }));
    await visible(css('#' + kind + '-selection [data-search]').first());
    await button('Select all matching', dialog);
    await visible(css('#' + kind + '-selected-count:text-is("' + (kind === 'drivers' ? 28 : 36) + '")'));
    await button('Clear filters', dialog);
    await click(dialog.locator('[aria-label^=Close]'));
  }
  await p.reload();
  await visible(css('[data-picker-summary=participants]:text-is("36")'));
  await visible(css('[data-picker-summary=drivers]:text-is("28")'));
  await shot('restored');
  await button('Clear all');
  for (const kind of ['participants', 'drivers'])
    await visible(css('[data-picker-summary=' + kind + ']:text-is("0")'));
});
test('shortage', async (t) => {
  const { css, button, visible, click, fill, shot } = t;
  await locationChoice(t);
  await choose(t, 'participants', [1, 2, 3]);
  await choose(t, 'drivers', [1]);
  await click(css('#calculate-btn'));
  await visible(css('#capacity-status'));
  await shot('short');
  await button('Change vehicle', css('#recalc-form'));
  await fill('#vehicle-editor-search', 'minibus');
  await button('Search', css('#route-editor'));
  await click(css('.route-editor-choice').filter({ hasText: 'Synthetic minibus' }));
  await button('Use vehicle');
  await click(css('#recalc-btn'));
  await visible(css('.route-card.org-vehicle').filter({ hasText: 'Synthetic minibus' }));
});
test('vans-picker', async (t) => {
  const { css, button, click, visible, p } = t;
  await choose(t, 'drivers', [3]);
  await click(css('.choose-people').filter({ hasText: 'Drivers' }));
  for (const name of ['Synthetic compact', 'Personal vehicle', 'Synthetic van']) {
    await button('Change vehicle', css('#drivers-dialog'));
    await button('Next', css('#route-editor'));
    await button('Previous', css('#route-editor'));
    await click(css('.route-editor-choice').filter({ hasText: name }));
    await button('Use vehicle');
    await visible(css('.van-assignment-current:visible').filter({ hasText: name }));
  }
  await button('Done', css('#drivers-dialog'));
  await p.reload();
  await visible(css('[data-picker-summary=seats]:text-is("8")'));
});
test('pickup', async (t) => {
  const { css, p, button, visible, click, fill, shot } = t;
  await plan(t, [3], 3, 'pickup');
  await t.see('Pickup routes');
  await click(css('.ride-extra summary'));
  await visible(css('[data-summary=average-detour]'));
  await click(css('.leg-distances summary'));
  await visible(css('.leg-distances dl'));
  await p.reload();
  await button('Show timings');
  await visible(css('[data-timings=measured]'));
  await button('Edit plan');
  await button('Back to routes');
  await button('Edit plan');
  await fill('#route-time', '19:15');
  await button('Discard changes');
  await visible(css('.ride-hero time').filter({ hasText: '6:45 PM' }));
  await shot('back');
  await button('Edit plan');
  await fill('#route-time', '20:00');
  await click(css('#calculate-btn'));
  await visible(css('.ride-hero time').filter({ hasText: '8:00 PM' }));
});
test('mobile-menu', async (t) => {
  const { css, p, click, button, visible } = t;
  await p.setViewportSize({ width: 390, height: 844 });
  await plan(t);
  await button('Open navigation');
  await button('Close navigation');
  for (const path of pages.slice(1)) {
    await button('Open navigation');
    await click(css('#nav-sheet a[href="' + path + '"]'));
    await p.waitForURL(url + path);
    await click(css('#primary-navigation a[href="/"]'));
    await visible(css('.route-card'));
  }
  await button('Open navigation');
  await click(css('#nav-sheet a[href="/"]'));
  await visible(css('.route-card'));
});
test('handoff', async (t) => {
  const { p, button, css, visible, check, log, shot } = t;
  await plan(t);
  for (const label of ['Copy for driver', 'Copy for parents', 'Copy all routes']) {
    await button(label);
    await p.waitForFunction(async () => Boolean(await navigator.clipboard.readText()));
    const value = await p.evaluate(() => navigator.clipboard.readText());
    check(value.includes('Synthetic'), 'clipboard contains synthetic itinerary for ' + label);
    await p.evaluate(() => navigator.clipboard.writeText(''));
  }
  await button('Preview');
  const dialog = css('#message-preview');
  const driver = await dialog.locator('pre').innerText();
  await button('Parents', dialog);
  const parents = await dialog.locator('pre').innerText();
  check(
    driver.includes('100 Example Lane') &&
      driver.includes('www.google.com/maps') &&
      !parents.includes('100 Example Lane') &&
      !parents.includes('www.google.com/maps'),
    'parent preview omits home and map',
  );
  await shot('parents');
  await button('Copy message');
  await t.gone(dialog);
  check(
    (await p.evaluate(() => navigator.clipboard.readText())).trim() === parents.trim(),
    'clipboard matches preview',
  );
  await button('Preview');
  await t.click(dialog.locator('header button'));
  await t.gone(dialog);
  await button('Preview');
  await button('Driver', dialog);
  await Promise.all([
    p
      .context()
      .waitForEvent('request', {
        predicate: (r) =>
          new URL(r.url()).hostname === 'www.google.com' && new URL(r.url()).pathname === '/maps/dir/',
        timeout: 6000,
      }),
    button('Google Maps'),
  ]);
  check(log.external.length > 0, 'map navigation intercepted');
  await p.bringToFront();
});
async function edit(t, action) {
  const { css, click, button, gone } = t;
  await click(css('[data-editor-url*="action=' + action + '"]:visible').first());
  await click(css('.route-editor-choice').first());
  await button({ move: 'Move rider', swap: 'Swap drivers', add: 'Add driver' }[action], css('#route-editor'));
  await gone(css('#route-editor-dialog'));
}
test('editing', async (t) => {
  const { css, click, visible, button, check, confirm, shot } = t;
  await plan(t, [3, 4], 9);
  const card = css('.route-card').first();
  const driver = await card.getAttribute('data-driver-name');
  const rider = await card.locator('[data-participant-name]').first().getAttribute('data-participant-name');
  await t.p.setViewportSize({ width: 390, height: 844 });
  await click(card.locator('.car-toggle'));
  await t.gone(card.locator('.car-body'));
  await click(card.locator('.car-toggle'));
  await visible(card.locator('.car-body'));
  await t.p.setViewportSize({ width: 1280, height: 844 });
  await edit(t, 'move');
  await t.gone(card.getByText(rider, { exact: true }));
  await shot('moved');
  await button('Undo');
  await visible(card.getByText(rider, { exact: true }));
  await edit(t, 'swap');
  await visible(card.filter({ hasNotText: driver }));
  await shot('swapped');
  await button('Reset changes');
  await confirm(false);
  await button('Reset changes');
  await confirm();
  await visible(card.filter({ hasText: driver }));
});
test('additional-driver', async (t) => {
  const { css, click, button, visible, fill, check } = t;
  await plan(t, [3, 4, 5], 1);
  await click(css('.unused-drivers-add'));
  await fill('#route-editor-search', 'unfindable');
  await button('Search', css('#route-editor'));
  await t.see('No matching drivers.');
  await button('Close editor');
  await edit(t, 'add');
  await visible(css('.route-card').nth(1));
  await t.p.reload();
  await visible(css('.route-card').nth(1));
});
test('save', async (t) => {
  const { css, role, button, visible, fill, go, click, api, check, shot, p } = t;
  const session = await plan(t, [3, 4], 9);
  await edit(t, 'swap');
  await visible(css('#undo-route'));
  check(!(await css('[data-session-action=feedback]').count()), 'untrusted session has no feedback button');
  await api('GET', 'routes/feedback?session_id=' + encodeURIComponent(session), 403);
  const panel = css('#save-event-panel'),
    note = 'Synthetic proof ' + role;
  await click(css('.routes-actions [data-session-action=save]'));
  await visible(panel);
  await click(panel.locator('header button'));
  await t.gone(panel);
  await button('Save event');
  await fill('#save-event-notes', note);
  const date = await css('#save-event-date').inputValue();
  await shot('saving');
  await Promise.all([
    p.waitForResponse((r) => r.status() === 201 && r.url().endsWith('/events')),
    button('Save event', panel),
  ]);
  await go('/history');
  const item = css('.event-item').filter({ hasText: note });
  await click(item.locator('.event-toggle'));
  await visible(item.locator('.event-detail-body'));
  check((await item.locator('.route-card').count()) === 2, 'two saved routes');
  await api('POST', 'events', 409, { session_id: session, event_date: date, notes: note });
  await go('/history');
  check((await item.count()) === 1, 'replay created no duplicate');
  await api('GET', 'routes/session?session_id=' + encodeURIComponent(session), 204);
});
test(
  'reviewer',
  async (t) => {
    const { css, button, fill, check, visible, api, p } = t;
    await plan(t, [3, 4], 9);
    await edit(t, 'swap');
    await visible(css('#undo-route'));
    if (!(await css('[data-session-action=feedback]').count()))
      blocked('Dev runner has no trusted Cloudflare Access reviewer identity');
    await button('Give feedback');
    await button('Not now');
    await button('Give feedback');
    await fill('#route-feedback-note', 'Synthetic review');
    await button('Submit', css('#route-editor'));
    await t.gone(css('#route-editor-dialog'));
    await button('Give feedback');
    check((await css('#route-feedback-note').inputValue()) === 'Synthetic review', 'review note persisted');
    await button('Not now');
    await button('Save event');
    await Promise.all([
      p.waitForResponse((r) => r.status() === 201),
      button('Save event', css('#save-event-panel')),
    ]);
    check(
      sql("SELECT count(*) FROM route_feedback WHERE reviewer_note='Synthetic review'") === '1',
      'one reviewer record saved',
    );
  },
  ['admin'],
);
test(
  'activity',
  async ({ go, button, css, click, visible, gone, check }) => {
    await go('/settings');
    await button('Activity');
    const day = css('.calculation-day').first();
    await visible(day.locator('time').first());
    check((await day.locator('time').count()) >= 2, 'multiple calculations recorded');
    await click(day.locator('summary'));
    await gone(day.locator('time').first());
    await click(day.locator('summary'));
    await visible(day.locator('time').first());
  },
  ['admin'],
);
test(
  'older-activity',
  async ({ go, button, btn, css, check }) => {
    sql("INSERT INTO route_calculations SELECT now()-i*interval '1 day' FROM generate_series(1,16) i");
    await go('/settings');
    await button('Activity');
    await css('.calculation-day').first().waitFor();
    await btn('Show older days').waitFor();
    const before = await css('.calculation-day').count();
    await button('Show older days');
    await css('.calculation-day').nth(before).waitFor();
  },
  ['admin'],
);
test(
  'keys',
  async ({ p, go, button, fill, confirm, see, visible, css, shot, api }) => {
    await go('/settings');
    await fill('#google-key-input', '********');
    await Promise.all([p.waitForResponse((r) => r.status() === 400), button('Replace key')]);
    await fill('#google-key-input', 'proof-only');
    await Promise.all([
      p.waitForResponse((r) => r.request().method() === 'PUT' && r.ok()),
      button('Replace key'),
    ]);
    await go('/settings');
    await button('Delete key');
    await confirm(false);
    await button('Delete key');
    await confirm();
    await see('Not configured');
    await shot('removed');
    const request = {
      activity_location_id: 1,
      participant_ids: [1],
      driver_ids: [3],
      mode: 'dropoff',
      route_time: '19:30',
    };
    const route = await (await api('POST', 'routes/calculate', 200, request)).json();
    assert.equal(route.timings[0].status, 'unavailable');
    await go('/settings');
    await fill('#google-key-input', 'synthetic-local-only');
    await button('Save key');
    await visible(css('[aria-label="Key configured"]'));
    await go('/settings');
    await visible(css('[aria-label="Key configured"]'));
  },
  ['admin'],
);
test('api', async ({ api, check }) => {
  for (const path of [
    'health',
    'ready',
    'settings',
    'participants',
    'drivers',
    'labels',
    'org-vehicles',
    'activity-locations',
    'events',
  ]) {
    const response = await api('GET', path, 200);
    check(Boolean(await response.json()), path + ' returned JSON');
  }
  await api('POST', 'routes/calculate', 400, { mode: 'pickup', route_time: '25:00' });
  const input = {
    mode: 'dropoff',
    route_time: '18:45',
    activity_location_id: 1,
    participant_ids: [1, 2, 3, 4, 5, 6, 7, 8, 9],
    driver_ids: [3, 4, 5],
  };
  const { session_id, routes } = await (await api('POST', 'routes/calculate', 200, input)).json();
  check(session_id && routes.length >= 2, 'got session and routes');
  const query = '?session_id=' + encodeURIComponent(session_id);
  await api('GET', 'routes/session' + query, 200);
  await api('POST', 'routes/session/timings', 200, { session_id, route_index: 0 });
  await api('POST', 'routes/edit/swap-drivers', 200, { session_id, route_index_1: 0, route_index_2: 1 });
  await api('POST', 'routes/edit/reset' + query, 200, {});
  const move = {
    participant_id: routes[0].stops[0].participant.id,
    from_route_index: 0,
    to_route_index: 1,
    insert_at_position: -1,
  };
  await api('POST', 'routes/edit/move-participant', 200, { session_id, ...move });
  await api('POST', 'routes/edit/move-participant', 400, { session_id, ...move });
  await api('POST', 'routes/edit/move-participant', 200, {
    session_id,
    moves: [{ ...move, from_route_index: 1, to_route_index: 0 }],
  });
  await api('POST', 'routes/edit/add-driver', 400, { session_id, driver_id: 56 });
  await api('POST', 'routes/session/timings', 400, { session_id, route_index: 99 });
  await api('GET', 'routes/session?session_id=missing', 204);
});

for (const kind of ['participants', 'drivers']) {
  test(kind + '-pages', async ({ go, button, css, visible, click, check, shot, gone, p }) => {
    await go('/' + kind);
    await button('Import');
    const steps = css('#import-steps');
    const rows = Array.from(
      { length: 51 },
      (_, i) => 'Example ' + i + ',' + (700 + i) + ' Example Road Durham NC 27701',
    );
    const upload = async (name, body) => {
      await css('#import-file').setInputFiles({ name, mimeType: 'text/csv', buffer: Buffer.from(body) });
      await button('Upload');
    };
    await upload('broken.csv', '');
    await visible(steps.locator('.alert-warning'));
    await upload('pages.csv', ['Name,Address', ...rows].join('\n'));
    await button('Continue', steps);
    await visible(css('#import-selection-form'));
    await visible(css('#import-progress[data-import-poll]'));
    await click(css('#import-panel summary'));
    await gone(css('#import-file'));
    const polls = () =>
      p.evaluate(
        () => performance.getEntriesByType('resource').filter((e) => e.name.includes('progress=1')).length,
      );
    const before = await polls();
    await p.waitForTimeout(2300);
    check((await polls()) === before, 'no progress polling while collapsed');
    await button('Import');
    await visible(css('#import-file'));
    await css('#import-commit-button:enabled').waitFor({ timeout: 60000 });
    const first = steps.locator('[name=selected]').first();
    await first.uncheck();
    await button('Next', steps);
    await visible(steps.getByText('Example 50', { exact: true }));
    await shot('second');
    await button('Previous', steps);
    await visible(steps.getByText('Example 0', { exact: true }));
    check(!(await first.isChecked()), 'deselection survived paging');
    await button('Cancel', steps);
    await gone(css('#import-file'));
    check(sql('SELECT count(*) FROM ' + kind + " WHERE name='Example 50'") === '0', 'cancel wrote no rows');
  });
}
test('overload', async (t) => {
  await plan(t, [3, 4], 12);
  await edit(t, 'move');
  await t.visible(t.css('[data-out-of-balance=true]'));
  for (const action of ['save', 'copy'])
    t.check(
      await t
        .css('[data-session-action=' + action + ']')
        .first()
        .isDisabled(),
      action + ' disabled',
    );
  await t.shot('overloaded');
  await t.button('Reset changes');
  await t.confirm();
  await t.visible(t.css('[data-out-of-balance=false]'));
  await t.visible(t.css('#copy-all-btn:enabled'));
});
test('expiry', async (t) => {
  const session = await plan(t);
  assert.match(session, /^[a-zA-Z0-9_-]+$/);
  await t.button('Save event');
  await t.fill('#save-event-notes', 'Expired example');
  sql(
    "UPDATE workflow_sessions SET expires_at=now()-interval '1 minute' WHERE kind='route' AND id='" +
      session +
      "'",
  );
  await Promise.all([
    t.p.waitForResponse((r) => r.status() === 409 && r.url().endsWith('/events')),
    t.button('Save event', t.css('#save-event-panel')),
  ]);
  await t.shot('expired');
  await t.p.reload();
  await t.visible(t.css('#calculate-btn'));
  await t.gone(t.css('.routes-container'));
  t.check(
    sql("SELECT count(*) FROM events WHERE notes='Expired example'") === '0',
    'expired save wrote no event',
  );
});
test('editor-page', async (t) => {
  const { p, css, button, click, visible, api, check, shot } = t;
  const input = {
    mode: 'dropoff',
    route_time: '19:30',
    activity_location_id: 1,
    participant_ids: [1],
    driver_ids: Array.from({ length: 35 }, (_, i) => i + 1),
  };
  const { session_id } = await (await api('POST', 'routes/calculate', 200, input)).json();
  const path = '/api/v1/routes/editor?session_id=' + encodeURIComponent(session_id) + '&action=add';
  await p.goto(url + path);
  await click(p.getByRole('link', { name: 'Next' }));
  await click(p.getByRole('link', { name: 'Previous' }));
  await shot('choices');
  await click(css('.route-editor-choice').first());
  await button('Add driver');
  await visible(css('.route-card').nth(1));
  const current = await (
    await api('GET', 'routes/session?session_id=' + encodeURIComponent(session_id), 200)
  ).json();
  check(current.routes.length === 2, 'standalone form added driver');
});
test(
  'automatic-login',
  async ({ p, visible, css, check }) => {
    await p.context().clearCookies();
    await p.goto(url + '/');
    check(new URL(p.url()).pathname === '/sign-in', 'anonymous user redirected');
    await p.goto(login);
    await visible(css('#calculate-btn'));
    await p.goto(url + '/settings');
    check(!(await css('#sme-email').count()), 'automatic login is a member');
  },
  ['member'],
);

test('oversized', async (t) => {
  await locationChoice(t);
  await choose(t, 'participants', [1, 2, 3]);
  await choose(t, 'drivers', [1, 2]);
  await t.click(t.css('#calculate-btn'));
  await t.visible(t.css('.route-card').nth(1));
  const sizes = await t
    .css('.route-card')
    .evaluateAll((cards) => cards.map((c) => c.querySelectorAll('[data-participant-id]').length).sort());
  t.check(sizes.join(',') === '1,2', 'oversized household split within both capacities');
});
test('households', async (t) => {
  await locationChoice(t);
  await choose(t, 'participants', [1, 2, 3, 4, 5, 7, 8]);
  await choose(t, 'drivers', [1, 3]);
  await t.click(t.css('#calculate-btn'));
  await t.see('Households do not fit the selected vehicles');
  await t.shot('split');
  await t.click(t.css('#recalc-form button').filter({ hasText: 'Change vehicle' }).first());
  await t.click(t.css('.route-editor-choice').filter({ hasText: 'Synthetic van' }));
  await t.button('Use vehicle');
  await t.click(t.css('#recalc-btn'));
  await t.visible(t.css('.route-card.org-vehicle'));
});
test('quota', async (t) => {
  const ceiling = sql(
    "SELECT ceiling FROM google_usage WHERE sku='routes' ORDER BY month_start DESC LIMIT 1",
  );
  assert.match(ceiling, /^[0-9]+$/);
  sql("UPDATE google_usage SET ceiling=reserved WHERE sku='routes'");
  try {
    await locationChoice(t);
    await choose(t, 'participants', [1]);
    await choose(t, 'drivers', [3]);
    await t.click(t.css('#calculate-btn'));
    await t.visible(t.css('[data-timings=exhausted]'));
    await t.see('Timings unavailable this month.');
    await t.visible(t.css('#copy-all-btn:enabled'));
  } finally {
    sql('UPDATE google_usage SET ceiling=' + ceiling + " WHERE sku='routes'");
  }
});
test('long-handoff', async (t) => {
  await locationChoice(t);
  await choose(t, 'participants', [1, 4, 7, 10, 13, 16, 19, 22, 25, 28, 31, 34]);
  await choose(t, 'drivers', [3]);
  await t.click(t.css('.choose-people').filter({ hasText: 'Drivers' }));
  await t.button('Change vehicle', t.css('#drivers-dialog'));
  await t.click(t.css('.route-editor-choice').filter({ hasText: 'Synthetic minibus' }));
  await t.button('Use vehicle');
  await t.button('Done', t.css('#drivers-dialog'));
  await t.click(t.css('#calculate-btn'));
  await t.visible(t.css('[data-timings=measured]'));
  await t.button('Preview');
  const text = await t.css('#message-preview pre').innerText();
  t.check(
    text.includes('Maps leg 1 of 4') && text.includes('Maps leg 4 of 4'),
    'four numbered legs for twelve stops',
  );
});
test('legacy-history', async (t) => {
  sql(
    "INSERT INTO events(event_date,notes,mode) VALUES (current_date+1,'No details " + t.role + "','dropoff')",
  );
  await t.go('/history');
  const item = t.css('.event-item').filter({ hasText: 'No details ' + t.role });
  await t.click(item.locator('.event-toggle'));
  await t.see('This event was saved without route details.', item);
  await t.button('Delete', item);
  await t.confirm();
  await t.gone(item);
  await t.go('/history');
  await t.gone(item);
});

for (const resource of ['participants', 'drivers', 'labels', 'activity-locations', 'org-vehicles']) {
  test(resource + '-http', async ({ role, api, check, p, note }) => {
    const data = { name: 'HTTP ' + resource + ' ' + role };
    const person = ['participants', 'drivers'].includes(resource);
    const restorable = person || resource === 'activity-locations';
    if (restorable) data.address = '800 Example Avenue, Durham NC 27701';
    if (resource === 'drivers') data.vehicle_capacity = 4;
    if (resource === 'org-vehicles') data.capacity = 4;
    await api('POST', resource, 400, {});
    const { id } = await (await api('POST', resource, 201, data)).json();
    assert.ok(id > 0);
    const path = resource + '/' + id;
    data.name += ' edited';
    await api('PUT', path, 200, data);
    check((await (await api('GET', path, 200)).json()).name === data.name, 'updated record read back');
    await api('DELETE', path, 204);
    await api('GET', path, 404);
    if (restorable) {
      const deleted = await api('GET', resource + '/deleted', 200);
      check((await deleted.text()).includes(data.name), 'deleted list contains record');
      const response = await p.request.post(url + '/api/v1/' + resource + '/restore', {
        headers: { Origin: url },
        form: { id },
      });
      note('POST ' + resource + '/restore ' + response.status());
      assert.equal(response.status(), 204);
      await api('GET', path, 200);
    }
  });
}
test('import-http', async ({ role, p, api, check, note }) => {
  const name = 'HTTP import ' + role;
  const upload = async () => {
    const response = await p.request.post(url + '/api/v1/imports', {
      headers: { Origin: url, 'HX-Request': 'true' },
      multipart: {
        kind: 'participant',
        file: {
          name: 'people.csv',
          mimeType: 'text/csv',
          buffer: Buffer.from('Name,Address\n' + name + ',801 Example Road Durham NC 27701'),
        },
      },
    });
    note('POST imports ' + response.status());
    assert.equal(response.status(), 201);
    return 'imports/' + (await response.json()).id;
  };
  const cancelled = await upload();
  await api('DELETE', cancelled, 204);
  await api('GET', cancelled, 404);
  const path = await upload();
  await api('PUT', path + '/mapping', 200, { name_column: 0, address_column: 1 });
  let snapshot;
  for (let i = 0; i < 30; i++) {
    snapshot = await (await api('GET', path, 200)).json();
    if (!snapshot.geocode_progress.running) break;
    await p.waitForTimeout(500);
  }
  check(snapshot.rows[0].has_coordinates, 'address lookup complete');
  await api('PUT', path + '/selection', 200, [true]);
  const saved = await (await api('POST', path + '/commit', 200, {})).json();
  check(saved.created === 1, 'one participant created');
  await api('POST', path + '/commit', 409, {});
  check(
    sql("SELECT count(*) FROM participants WHERE name='" + name + "'") === '1',
    'no duplicate after replay',
  );
});
test('event-http', async ({ role, api, check }) => {
  const input = {
    mode: 'pickup',
    route_time: '07:30',
    activity_location_id: 1,
    participant_ids: [1, 2, 3],
    driver_ids: [3, 4],
  };
  const { session_id, routes } = await (await api('POST', 'routes/calculate', 200, input)).json();
  const driver_id = routes[0].driver.id === 3 ? 4 : 3;
  await api('POST', 'routes/edit/add-driver', 200, { session_id, driver_id });
  await api('POST', 'routes/edit/add-driver', 400, { session_id, driver_id });
  await api('POST', 'events', 400, { session_id, event_date: 'invalid' });
  const notes = 'HTTP event ' + role;
  const { id } = await (
    await api('POST', 'events', 201, { session_id, event_date: '2026-01-02', notes })
  ).json();
  const detail = await api('GET', 'events/' + id, 200);
  check((await detail.text()).includes(notes), 'saved pickup notes');
  await api('DELETE', 'events/' + id, 204);
  await api('GET', 'events/' + id, 404);
});
test('no-vans', async (t) => {
  sql('DELETE FROM organization_vehicles');
  await locationChoice(t);
  await choose(t, 'participants', [1, 2, 3]);
  await choose(t, 'drivers', [1]);
  await t.click(t.css('#calculate-btn'));
  await t.click(t.css('.capacity-shortage-container a[href="/vans"]'));
  await t.see('No vans yet. Add one above.');
});
test('empty-links', async (t) => {
  sql(
    'DELETE FROM events; UPDATE participants SET deleted_at=now(); UPDATE drivers SET deleted_at=now(); UPDATE activity_locations SET deleted_at=now()',
  );
  await t.go('/history');
  await t.click(t.css('main a[href="/"]'));
  await t.click(t.css('.ride-location a[href="/activity-locations"]'));
  await t.button('Deleted');
  await t.visible(t.css('[id^=deleted-activity-location-]').first());
  for (const kind of ['participants', 'drivers']) {
    await t.go('/');
    await t.click(
      t.css('.choose-people').filter({ hasText: kind === 'participants' ? 'Riders' : 'Drivers' }),
    );
    await t.click(t.css('#' + kind + '-dialog a[href="/' + kind + '"]'));
    await t.button('Deleted');
    await t.visible(t.css('tr[id^=deleted-]').first());
  }
});
async function main() {
  const index = fs.readFileSync(__dirname + '/features/README.md', 'utf8');
  const listed = [...index.matchAll(/^\| \`([a-z0-9-]+)\` \| (\w+) \|/gm)].flatMap(([, id, role]) =>
    (role === 'both' ? shared : [role]).map((r) => r + '/' + id),
  );
  assert.deepEqual(
    listed.sort(),
    cases.map((c) => c.role + '/' + c.id).sort(),
    'index and executable journeys differ',
  );

  const browser = await chromium.launch({ executablePath: process.env.BROWSER_TEST_BINARY });
  try {
    for (const entry of cases) await drive(browser, entry);
  } finally {
    await browser.close();
  }
  if (results.some((r) => r.status === 'fail')) process.exitCode = 1;
}
main().catch((e) => {
  console.error(e.name, e.code || '', e.message.split('\n')[0].replace(/https?:\S+/g, '[url]'));
  process.exitCode = 1;
});
