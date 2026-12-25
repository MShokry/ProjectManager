'use strict';
// All DOM is built with createElement and textContent: document text is never
// parsed as HTML.

const state = { projects: [], settings: { language: 'en', focused_project: 0 }, health: null };
let generation = 0;      // increases with every view; late replies are dropped
let cleanups = [];       // timers and event streams of the current view
let sourceOpener = null;

const $ = (id) => document.getElementById(id);

function t(key, vars) {
  const table = STRINGS[state.settings.language] || STRINGS.en;
  let s = table[key] ?? STRINGS.en[key] ?? key;
  for (const [k, v] of Object.entries(vars || {})) s = s.replace('{' + k + '}', v);
  return s;
}

function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'class') el.className = v;
    else if (k === 'value') el.value = v;
    else if (k === 'checked' || k === 'selected' || k === 'disabled' || k === 'hidden') el[k] = true;
    else el.setAttribute(k, v);
  }
  for (const c of children.flat()) {
    if (c !== undefined && c !== null && c !== false) el.append(c);
  }
  return el;
}

// User content takes its own direction.
const user = (tag, text, attrs) => h(tag, { dir: 'auto', ...attrs }, text ?? '');

async function api(method, path, body) {
  const opts = { method, headers: {} };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch(path, opts);
  } catch {
    throw { code: 'network', message: t('errNetwork') };
  }
  const type = res.headers.get('Content-Type') || '';
  const data = res.status === 204 ? null : type.includes('json') ? await res.json() : await res.text();
  if (!res.ok) {
    const e = data && data.error ? data.error : { code: 'internal', message: res.statusText };
    if (e.code === 'unauthorized') e.message = t('errSession');
    throw e;
  }
  return data;
}

function toast(message, bad) {
  const p = user('p', message, { class: bad ? 'bad' : '' });
  $('toast').append(p);
  setTimeout(() => p.remove(), bad ? 12000 : 5000);
}

// run wraps an action of a button: it disables it and reports failures.
async function run(button, fn) {
  if (button) button.disabled = true;
  try {
    await fn();
  } catch (e) {
    toast(e.message || String(e), true);
  } finally {
    if (button) button.disabled = false;
  }
}

const btn = (label, fn, cls) => h('button', { type: 'button', class: cls, onclick: (ev) => run(ev.currentTarget, () => fn(ev)) }, label);
const field = (label, control, hint) => h('label', { class: 'field' }, h('span', null, label), control, hint);
const panel = (title, ...children) => h('section', { class: 'panel' }, title ? h('h2', null, title) : null, ...children);
const empty = (key) => h('p', { class: 'muted' }, t(key));
const statusName = (s) => t('s_' + s);
const select = (options, value, attrs) => {
  const s = h('select', attrs, options.map(([v, label]) => h('option', { value: v, dir: 'auto' }, label)));
  s.value = String(value);
  return s;
};

function badge(value, label) {
  const tone = { red: 'red', blocked: 'red', failed: 'red', amber: 'amber', at_risk: 'amber', needs_ocr: 'amber', missing: 'amber', green: 'green', ready: 'green', done: 'green' }[value] || '';
  return h('span', { class: 'state ' + tone }, label);
}

function table(heads, rows) {
  return h('div', { class: 'scroll' }, h('table', null,
    h('thead', null, h('tr', null, heads.map((x, i) => h('th', { scope: 'col', class: rows.some((r) => r[i]?.classList?.contains('num')) ? 'num' : undefined }, x)))),
    h('tbody', null, rows.map((cells) => h('tr', null, cells.map((c) => (c instanceof HTMLTableCellElement ? c : h('td', null, c))))))));
}
const num = (n) => h('td', { class: 'num' }, String(n));
const date = (d, open) => h('td', { class: 'nowrap' }, h('span', { class: open && d && d < todayISO() ? 'late' : '' }, d || ''));

function todayISO() {
  const d = new Date();
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 10);
}
function localTime(iso) {
  const d = new Date(iso);
  return isNaN(d) ? iso : d.toLocaleString(state.settings.language === 'ar' ? 'ar-u-nu-latn' : 'en-GB', { dateStyle: 'medium', timeStyle: 'short' });
}

// ---------- shell ----------

function route() {
  const parts = location.hash.replace(/^#\/?/, '').split('/');
  if (parts[0] === 'p') return { id: Number(parts[1]) || 0, view: parts[2] || 'today', record: Number(parts[3]) || 0 };
  return { id: 0, view: ['ask', 'settings', 'new'].includes(parts[0]) ? parts[0] : 'portfolio' };
}

const PROJECT_TABS = [['today', 'today'], ['chat', 'chat'], ['documents', 'documents'], ['records', 'records'], ['report', 'report'], ['settings', 'settings']];
const GLOBAL_TABS = [['portfolio', 'portfolio'], ['ask', 'chat'], ['settings', 'settings']];

function header(r) {
  const known = state.projects.filter((p) => !p.archived || p.id === r.id);
  const switcher = select([['0', t('allProjects')], ...known.map((p) => [String(p.id), p.name])], r.id, {
    id: 'switcher',
    onchange: (e) => {
      const id = Number(e.target.value);
      const tab = r.id && PROJECT_TABS.some(([v]) => v === r.view) ? r.view : 'today';
      location.hash = id ? `#/p/${id}/${tab}` : '#/portfolio';
    },
  });
  const lang = select([['en', 'English'], ['ar', 'العربية']], state.settings.language, {
    'aria-label': t('language'),
    onchange: (e) => run(e.target, () => setLanguage(e.target.value)),
  });
  const tabs = (r.id ? PROJECT_TABS : GLOBAL_TABS).map(([view, key]) => h('a', {
    href: r.id ? `#/p/${r.id}/${view}` : `#/${view}`,
    'aria-current': view === r.view ? 'page' : undefined,
  }, t(key)));
  $('top').replaceChildren(
    h('div', { class: 'bar' },
      h('span', { class: 'brand' }, 'ProjectManager'),
      h('div', { class: 'switch' }, h('label', { for: 'switcher', class: 'vh' }, t('project')), switcher),
      h('a', { class: 'button', href: '#/new' }, t('newProject')),
      lang),
    h('nav', null, tabs));
}

async function setLanguage(lang) {
  state.settings = await api('PUT', '/api/settings', { language: lang });
  applyLanguage();
  await render();
}

function applyLanguage() {
  document.documentElement.lang = state.settings.language;
  document.documentElement.dir = state.settings.language === 'ar' ? 'rtl' : 'ltr';
  $('skip').textContent = t('skip');
}

function banner() {
  const a = state.health && state.health.agent;
  const lines = [];
  if (a && a.api_key_env) lines.push(t('apiKeyWarn', { v: a.api_key_env }));
  if (a && a.problem) lines.push(t('agentProblem') + ' ' + a.problem);
  $('banner').replaceChildren(...lines.map((l) => user('p', l)), updateBanner());
}

async function loadProjects() {
  state.projects = (await api('GET', '/api/projects?archived=1')).projects;
}

async function render() {
  const mine = ++generation;
  cleanups.forEach((fn) => fn());
  cleanups = [];
  closeSource();
  if ($('dialog').open) $('dialog').close();
  const r = route();
  const main = $('main');
  header(r);
  banner();
  main.replaceChildren(empty('loading'));
  const view = { record: r.record, cleanup: (fn) => { if (mine === generation) cleanups.push(fn); else fn(); }, alive: () => mine === generation, show: (...nodes) => { if (mine === generation) main.replaceChildren(...nodes.filter(Boolean)); } };
  try {
    await loadProjects();
    if (!view.alive()) return;
    header(r);
    const project = state.projects.find((p) => p.id === r.id);
    if (r.id && !project) { location.hash = '#/portfolio'; return; }
    await focusProject(r.id);
    if (!view.alive()) return;
    if (r.view === 'new' || (!state.projects.length && r.view !== 'settings')) return await viewNew(view);
    if (!project) {
      if (r.view === 'ask') return await viewChat(view, null);
      if (r.view === 'settings') return await viewSettings(view, null);
      return await viewPortfolio(view);
    }
    const views = { today: viewToday, chat: viewChat, documents: viewDocuments, records: viewRecords, report: viewReport, settings: viewSettings };
    await (views[r.view] || viewToday)(view, project);
  } catch (e) {
    view.show(h('div', { class: 'panel error', role: 'alert' }, user('p', e.message || String(e)), btn(t('retry'), render)));
  }
}

async function focusProject(id) {
  if (!id || state.settings.focused_project === id) return;
  state.settings = await api('PUT', '/api/settings', { focused_project: id });
}

// ---------- portfolio and today ----------

async function viewPortfolio(view) {
  const data = await api('GET', '/api/portfolio');
  const link = (p) => user('a', p.name, { href: `#/p/${p.id}/today` });
  const rows = data.projects.map((s) => [
    link(s.project), badge(s.health, t(s.health)), num(s.open_tasks), num(s.overdue), num(s.due_soon), num(s.blocked),
    num(s.high_risks), num(s.open_issues), num(s.pending_proposals), num(s.documents),
    h('td', null, user('div', s.next_milestone), h('bdi', { class: 'muted small', dir: 'ltr' }, s.next_milestone_due)),
  ]);
  const name = (id) => state.projects.find((p) => p.id === id);
  const list = (title, records, risk) => panel(title, records.length ? table(
    [t('project'), t('title'), t('owner'), risk ? t('score') : t('due')],
    records.map((r) => [name(r.project_id) ? link(name(r.project_id)) : '', user('a', r.title, { href: `#/p/${r.project_id}/records/${r.id}` }), user('span', r.owner), risk ? num(r.probability * r.impact) : date(r.due, true)]),
  ) : empty('nothing'));
  view.show(
    h('div', { class: 'head' }, h('h1', null, t('portfolio'))),
    panel(null, rows.length ? table(
      [t('project'), t('health'), t('openTasks'), t('overdue'), t('dueSoon'), t('blocked'), t('highRisks'), t('openIssues'), t('pending'), t('docCount'), t('nextMilestone')],
      rows) : empty('noProjects')),
    h('div', { class: 'grid' }, list(t('overdue'), data.overdue, false), list(t('highRisks'), data.high_risks, true)));
}

async function viewToday(view, p) {
  const data = await api('GET', `/api/projects/${p.id}/today`);
  const s = data.summary;
  const section = (title, records, risk) => panel(`${title} (${records.length})`, records.length ? table(
    [t('title'), t('owner'), risk ? t('score') : t('due'), t('status')],
    records.map((r) => [
      recordLink(p, r), user('span', r.owner), risk ? num(r.probability * r.impact) : date(r.due, true), badge(r.status, statusName(r.status)),
    ])) : empty('nothing'));
  const quiet = !data.overdue.length && !data.due_soon.length && !data.blocked.length && !data.high_risks.length && !data.proposals.length;
  view.show(
    h('div', { class: 'head' },
      h('div', null, user('h1', p.name), user('div', p.description, { class: 'muted' })),
      h('div', { class: 'row' }, badge(s.health, `${t('health')}: ${t(s.health)}`),
        h('span', { class: 'muted' }, `${t('openTasks')}: ${s.open_tasks} · ${t('openIssues')}: ${s.open_issues}`),
        s.next_milestone ? h('span', { class: 'muted' }, `${t('nextMilestone')}: `, user('bdi', s.next_milestone), ' ', h('bdi', { dir: 'ltr' }, s.next_milestone_due)) : null)),
    quiet ? panel(null, empty('nothingToday')) : null,
    ...data.proposals.map((x) => proposalCard(p, x, render)),
    h('div', { class: 'grid' }, section(t('overdue'), data.overdue), section(t('dueSoon'), data.due_soon),
      section(t('blocked'), data.blocked), section(t('highRisks'), data.high_risks, true)));
}

function recordLink(p, r) {
  return h('button', { type: 'button', class: 'link', dir: 'auto', onclick: () => recordDialog(p, r, render) }, r.title);
}

function proposalCard(p, x, done) {
  const rows = [];
  const value = (key, v) => {
    if (v === '' || v === undefined || v === null || (Array.isArray(v) && !v.length)) return t('emptyValue');
    if (key === 'sources') return v.map((src) => `${src.doc_title} · ${src.locator}`).join(', ');
    if (typeof v === 'object') return JSON.stringify(v);
    return key === 'kind' ? t('k_' + v) : key === 'status' ? statusName(v) : key === 'priority' ? t(v) : String(v);
  };
  for (const [k, v] of Object.entries(x.fields)) {
    const label = { kind: t('kind'), title: t('title'), body: t('details'), status: t('status'), owner: t('owner'), due: t('due'), priority: t('priority'), probability: t('probability'), impact: t('impact'), sources: t('sources') }[k] || k;
    const next = h('bdi', null, value(k, v));
    const change = x.previous ? [h('bdi', null, value(k, x.previous[k])), ' → ', next] : [next];
    rows.push(h('dt', null, label), h('dd', null, change));
  }
  const card = h('section', { class: 'panel proposal' });
  const decide = async (accept) => {
    await api('POST', `/api/projects/${p.id}/proposals/${x.id}`, { accept });
    toast(t(accept ? 'accepted' : 'rejected'));
    card.remove();
    if (done) await done();
  };
  card.append(
    h('h2', null, t(x.action === 'create' ? 'propCreate' : 'propUpdate'), ' · ', badge('', t('pending'))),
    x.action === 'update' ? h('button', { type: 'button', class: 'link', onclick: (e) => run(e.target, async () => recordDialog(p, await api('GET', `/api/projects/${p.id}/records/${x.record_id}`), done)) }, t('open')) : '',
    h('dl', null, rows),
    x.reason ? h('p', { class: 'muted' }, t('reason') + ': ', user('bdi', x.reason)) : '',
    sourceList(p.id, x.sources),
    h('div', { class: 'row' }, x.action === 'create' || x.previous ? btn(t('accept'), () => decide(true), 'primary') : null, btn(t('reject'), () => decide(false))));
  return card;
}

function sourceList(projectID, sources) {
  if (!sources || !sources.length) return '';
  return h('div', { class: 'row small' }, h('span', { class: 'muted' }, t('sources') + ':'),
    sources.map((s) => h('button', { type: 'button', class: 'link', dir: 'auto', onclick: (e) => openRef(projectID, s, e.currentTarget) }, `${s.doc_title} · ${s.locator}`)));
}

// ---------- source panel ----------

async function openRef(projectID, src, opener) {
  await run(null, async () => {
    const [type, id] = src.ref.split(':');
    let text, main;
    if (type === 'c') {
      const got = await api('GET', `/api/projects/${projectID}/chunks/${id}?around=0`);
      text = got.chunks.map((c) => c.body).join('\n');
      main = got.chunks[0]?.main;
    } else {
      const r = await api('GET', `/api/projects/${projectID}/records/${id}`);
      text = [r.title, r.body].filter(Boolean).join('\n');
    }
    showSource({ ref: src.ref, project_id: projectID, title: src.doc_title, locator: src.locator, text, main }, opener);
  });
}

function closeSource() {
  const box = $('source');
  if (box.hidden) return;
  box.hidden = true;
  box.replaceChildren();
  if (sourceOpener && sourceOpener.isConnected) sourceOpener.focus();
}

function showSource(c, opener) {
  sourceOpener = opener;
  const box = $('source');
  const around = h('div');
  const close = h('button', { type: 'button', onclick: closeSource }, t('close'));
  const [type, id] = c.ref.split(':');
  const more = type === 'c' ? btn(t('moreContext'), async (e) => {
    try {
      const got = await api('GET', `/api/projects/${c.project_id}/chunks/${id}?around=0`);
      around.replaceChildren(...got.chunks.map((x) => h('div', null, h('div', { class: 'muted small', dir: 'auto' }, x.locator),
        user('div', x.body, { class: 'excerpt' }))));
      e.target.hidden = true;
    } catch (err) {
      if (err.code !== 'not_found') throw err;
      around.replaceChildren(h('p', { class: 'muted' }, t('contextGone')));
    }
  }) : null;
  let snapshot = user('div', c.text, { class: 'excerpt' });
  if (type === 'p') {
    try {
      const labels = { project: 'project', name: 'name', health: 'health', today: 'today', open_tasks: 'openTasks', overdue: 'overdue',
        overdue_tasks: 'summaryOverdueTasks', due_soon: 'dueSoon', blocked: 'blocked', high_risks: 'highRisks', open_issues: 'openIssues',
        pending_proposals: 'pending', next_milestone: 'nextMilestone', next_milestone_due: 'due' };
      snapshot = h('div', null, [...new Set(c.text.split('\n'))].map((item) =>
        h('dl', null, Object.entries(JSON.parse(item)).flatMap(([key, value]) => [
          h('dt', null, t(labels[key] || key)), user('dd', key === 'health' ? t(value) : String(value)),
        ]))));
    } catch { /* A plain-text snapshot is still readable. */ }
  }
  box.setAttribute('aria-label', t('source'));
  box.replaceChildren(
    h('div', { class: 'head' }, h('h2', null, c.n ? t('sourceN', { n: c.n }) : t('source')), close),
    user('h3', c.title), h('div', { class: 'muted small', dir: 'auto' }, type === 'r' ? t('k_' + c.locator) : type === 'p' ? t('projectSummary') : c.locator),
    c.main ? h('p', null, h('strong', null, t('mainDocument'))) : '',
    c.warning ? h('p', null, h('span', { class: 'flag' }, t('check')), ' ', t('checkHint')) : '',
    snapshot,
    more || '', around);
  box.hidden = false;
  close.focus();
}

document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && !$('dialog').open) closeSource(); });

// ---------- a small, safe Markdown renderer ----------

// inline handles bold, code and citation numbers. It creates no links or images.
function inline(el, text, cites) {
  const re = /(\*\*[^*]+\*\*|`[^`]+`|\[\d+\])/g;
  let last = 0;
  for (const m of text.matchAll(re)) {
    el.append(text.slice(last, m.index));
    const tok = m[0];
    last = m.index + tok.length;
    if (tok.startsWith('**')) el.append(inline(h('strong'), tok.slice(2, -2), cites));
    else if (tok.startsWith('`')) el.append(h('code', null, tok.slice(1, -1)));
    else {
      const c = cites && cites.get(Number(tok.slice(1, -1)));
      if (!c) { el.append(tok); continue; }
      el.append(h('button', { type: 'button', class: 'cite', 'aria-label': `${t('sourceN', { n: c.n })}: ${c.title}, ${c.locator}`, onclick: (e) => showSource(c, e.currentTarget) }, String(c.n)));
      if (c.warning) el.append(h('span', { class: 'flag', title: t('checkHint') }, t('check')));
    }
  }
  el.append(text.slice(last));
  return el;
}

function answerDirection(text) {
  let rtl = 0;
  let ltr = 0;
  for (const ch of text) {
    if (!/\p{L}/u.test(ch)) continue;
    if (/[\p{Script=Arabic}\p{Script=Hebrew}\p{Script=Syriac}\p{Script=Thaana}\p{Script=Nko}\p{Script=Adlam}]/u.test(ch)) rtl++;
    else ltr++;
  }
  return rtl === ltr ? document.documentElement.dir : rtl > ltr ? 'rtl' : 'ltr';
}

function markdown(source, citations, direction) {
  const cites = new Map((citations || []).map((c) => [c.n, c]));
  const root = h('div', { class: 'reply', dir: direction });
  const lines = source.split('\n');
  const cells = (l) => l.trim().replace(/^\||\|$/g, '').split(/(?<!\\)\|/).map((c) => c.trim().replace(/\\\|/g, '|').replace(/&lt;/g, '<'));
  const isSep = (l) => /^\s*\|?[\s:|-]*-[\s:|-]*\|?\s*$/.test(l || '');
  let list = null;
  let para = null;
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    let m;
    if (!line.trim()) { list = para = null; continue; }
    if ((m = line.match(/^\s*(#{1,6})\s+(.*)$/))) {
      list = para = null;
      root.append(inline(h(m[1].length === 1 ? 'h2' : 'h3', { dir: direction ? undefined : 'auto' }), m[2], cites));
    } else if (line.trim().startsWith('|')) {
      list = para = null;
      const head = isSep(lines[i + 1]) ? cells(line) : null;
      if (head) i += 2;
      const body = [];
      for (; i < lines.length && lines[i].trim().startsWith('|'); i++) if (!isSep(lines[i])) body.push(cells(lines[i]));
      i--;
      const isNumber = (c) => /^[-+−]?[\p{Nd}][\p{Nd}.,٬٫ %٪]*$/u.test((c || '').replace(/\[\d+\]/g, '').trim());
      const numeric = (j) => body.some((row) => isNumber(row[j])) && body.every((row) => !row[j] || isNumber(row[j]));
      root.append(h('div', { class: 'scroll' }, h('table', null,
        head ? h('thead', null, h('tr', null, head.map((c, j) => inline(h('th', { scope: 'col', class: numeric(j) ? 'num' : undefined, dir: direction ? undefined : 'auto' }), c, cites)))) : null,
        h('tbody', null, body.map((row) => h('tr', null, row.map((c, j) => inline(h('td', { class: numeric(j) ? 'num' : undefined, dir: direction ? undefined : 'auto' }), c, cites))))))));
    } else if ((m = line.match(/^\s*(?:([-*+•])|([\d٠-٩۰-۹]{1,3})[.)])\s+(.*)$/))) {
      para = null;
      const tag = m[2] ? 'ol' : 'ul';
      if (!list || list.tagName.toLowerCase() !== tag) {
        list = h(tag, { start: m[2]?.replace(/[٠-٩۰-۹]/g, (d) => String(d.codePointAt(0) & 15)) });
        root.append(list);
      }
      list.append(inline(h('li', { dir: direction ? undefined : 'auto' }), m[3], cites));
    } else {
      list = null;
      if (para) para.append(h('br'));
      else root.append((para = h('p', { dir: direction ? undefined : 'auto' })));
      inline(para, line, cites);
    }
  }
  return root;
}

// ---------- chat ----------

function turnError(err) {
  const i = (err || '').indexOf('|');
  if (i < 0) return t('e_internal');
  const code = err.slice(0, i);
  const msg = err.slice(i + 1);
  if (code === 'cancelled') return t('cancelled');
  let out = STRINGS.en['e_' + code] ? t('e_' + code) : t('e_internal');
  if (code === 'usage_limit') {
    const at = msg.match(/\((\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z)\)/);
    if (at) out += ' ' + t('e_usage_reset', { t: localTime(at[1]) });
  }
  return out;
}

function replyNode(turn) {
  switch (turn.status) {
    case 'not_found':
      return h('div', { class: 'reply' }, h('p', null, t('notInDocs')));
    case 'refused':
      return h('div', { class: 'reply' }, h('p', null, t('notInDocs')), h('p', { class: 'muted' }, t('withheld')));
    case 'cancelled':
      return h('div', { class: 'reply muted' }, h('p', null, t('cancelled')));
    case 'error':
      return h('div', { class: 'panel error', role: 'alert' }, user('div', turnError(turn.error)));
    default: {
      const node = markdown(turn.answer, turn.citations, answerDirection(turn.answer));
      if (turn.removed) node.append(h('p', { class: 'muted small' }, t('removed', { n: turn.removed })));
      return node;
    }
  }
}

function costLine(turn) {
  const tokens = turn.input_tokens + turn.cache_read_tokens + turn.output_tokens;
  return tokens ? h('div', { class: 'cost' }, h('bdi', null, t('cost', { c: turn.cost_usd.toFixed(4), n: tokens.toLocaleString('en') }))) : '';
}

async function viewChat(view, p) {
  const scope = p ? String(p.id) : 'portfolio';
  const chat = await api('GET', `/api/chat/${scope}?limit=50`);
  let proposals = p ? (await api('GET', `/api/projects/${p.id}/proposals?status=pending`)).proposals : [];
  if (!view.alive()) return;

  const log = h('div', { class: 'chat', 'aria-live': 'polite' });
  const extra = h('div', { class: 'chat' });
  const input = h('textarea', { id: 'question', rows: '3', maxlength: '4000', dir: document.documentElement.dir, placeholder: t('questionPlaceholder') });
  input.addEventListener('input', () => { input.dir = input.value ? 'auto' : document.documentElement.dir; });
  const send = h('button', { type: 'submit', class: 'primary' }, t('send'));
  // Follow the newest text, unless the reader has scrolled up.
  const toEnd = () => window.scrollTo(0, document.documentElement.scrollHeight);
  const nearEnd = () => window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 160;
  const stick = (change) => { const follow = nearEnd(); change(); if (follow) toEnd(); };
  let busy = false;
  const setBusy = (v) => { busy = v; send.disabled = v; };

  // Proposals made during a turn appear under it; the rest at the end.
  const placed = new Set();
  const proposalsFor = (turn) => proposals.filter((x) => !placed.has(x.id) && x.created_at >= turn.created_at && (!turn.finished_at || x.created_at <= turn.finished_at))
    .map((x) => { placed.add(x.id); return proposalCard(p, x); });

  const turnNode = (turn) => {
    const reply = h('div');
    const node = h('article', { class: 'chat' },
      h('div', { class: 'question', dir: 'auto' }, h('span', { class: 'vh' }, t('you') + ': '), turn.question), reply);
    if (turn.status === 'running') follow(turn, reply);
    else reply.append(replyNode(turn), costLine(turn), ...(p ? proposalsFor(turn) : []));
    return node;
  };

  function follow(turn, reply) {
    if (!view.alive()) return;
    setBusy(true);
    const steps = h('ul', { class: 'activity' });
    const stop = btn(t('stop'), () => api('POST', `/api/turns/${turn.id}/cancel`));
    reply.replaceChildren(h('div', { class: 'muted' }, t('working')), steps, stop);
    const es = new EventSource(`/api/turns/${turn.id}/events`);
    view.cleanup(() => es.close());
    es.addEventListener('open', () => { if (view.alive()) steps.replaceChildren(); }); // a reconnect replays them
    es.addEventListener('activity', (e) => {
      if (!view.alive()) return;
      const a = JSON.parse(e.data);
      const label = a.tool === 'kb_search' && a.detail ? t('searchedFor') : t('a_' + a.tool);
      stick(() => steps.append(h('li', null, label, a.detail ? ' ' : '', a.detail ? h('bdi', null, `“${a.detail}”`) : null)));
    });
    es.addEventListener('done', async (e) => {
      es.close();
      if (!view.alive()) return;
      const done = JSON.parse(e.data);
      try {
        if (p) proposals = (await api('GET', `/api/projects/${p.id}/proposals?status=pending`)).proposals;
      } catch (err) {
        if (view.alive()) toast(err.message, true);
      }
      if (!view.alive()) return;
      stick(() => reply.replaceChildren(replyNode(done), costLine(done), ...(p ? proposalsFor(done) : [])));
      setBusy(false);
    });
    es.addEventListener('error', () => {
      if (!view.alive() || es.readyState !== EventSource.CLOSED) return; // it reconnects by itself
      reply.replaceChildren(h('div', { class: 'panel error', role: 'alert' }, h('p', null, t('errNetwork')), btn(t('retry'), render)));
      setBusy(false);
    });
  }

  const ask = async () => {
    const question = input.value.trim();
    if (!question || busy) return;
    setBusy(true);
    try {
      const { turn_id: id } = await api('POST', `/api/chat/${scope}`, { question });
      if (!view.alive()) return;
      input.value = '';
      input.dir = document.documentElement.dir;
      intro.hidden = true;
      const node = turnNode({ id, question, status: 'running' });
      log.append(node);
      toEnd();
    } catch (e) {
      if (!view.alive()) return;
      setBusy(false);
      toast(e.message, true);
    }
  };

  const intro = h('div', { hidden: chat.turns.length > 0 },
    h('p', { class: 'muted' }, t(p ? 'chatIntro' : 'chatIntroAll')),
    h('div', { class: 'row starters' }, ['starterActions', 'starterRisks', 'starterDates', 'starterPropose'].map((key) =>
      btn(t(key), () => {
        input.value = t(key);
        input.dir = 'auto';
        input.focus();
      }))));
  log.append(...chat.turns.map(turnNode));
  if (p) extra.append(...proposals.filter((x) => !placed.has(x.id)).map((x) => proposalCard(p, x)));

  const form = h('form', { class: 'composer chat', onsubmit: (e) => { e.preventDefault(); ask(); } },
    h('label', { for: 'question', class: 'vh' }, t('questionLabel')), input,
    h('div', { class: 'row' },
      btn(t('newConversation'), async () => { await api('POST', `/api/chat/${scope}/reset`); toast(t('conversationReset')); }),
      send));
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); ask(); } });
  view.show(h('div', { class: 'chat' }, h('h1', null, t('chat'), p ? ': ' : '', p ? h('bdi', null, p.name) : ''), intro), log, extra, form);
  if (chat.turns.length) toEnd();
  input.focus({ preventScroll: true });
}

// ---------- documents ----------

async function viewDocuments(view, p) {
  const base = `/api/projects/${p.id}`;
  const external = p.docs_dir.replace(/\\/g, '/') !== p.root_dir.replace(/\\/g, '/') + '/docs';
  const status = h('div', { role: 'status' });
  const list = h('div');
  const uploadBar = h('div', { role: 'status' });
  let timer = 0;
  cleanups.push(() => clearTimeout(timer));

  async function refresh() {
    clearTimeout(timer);
    const data = await api('GET', `${base}/documents`);
    if (!view.alive()) return;
    const s = data.ingest;
    status.replaceChildren(
      s.running ? h('div', null, t('scanning', { done: s.done, total: s.total }), ' ', user('bdi', s.current),
        h('progress', { max: String(s.total || 1), value: String(s.done), 'aria-label': t('scanning', { done: s.done, total: s.total }) })) : '',
      !s.running && s.last_scan ? h('div', { class: 'muted small' }, t('lastScan', { t: localTime(s.last_scan) })) : '',
      s.error ? h('p', { class: 'late' }, t('scanError', { e: s.error })) : '');
    const rows = data.documents.slice().sort((a, b) => Number(!!b.main) - Number(!!a.main)).map((d) => [
      h('td', null, user('div', d.title), h('div', { class: 'muted small' }, h('bdi', { dir: 'ltr' }, (d.source === 'notes' ? 'vault/Notes/' : '') + d.rel_path))),
      h('td', { class: 'nowrap' }, d.ext.replace('.', '').toUpperCase()),
      h('td', { class: 'num' }, String(d.pages || ''), d.ocr_pages ? h('div', { class: 'muted small' }, t('ocrPages', { n: d.ocr_pages })) : ''),
      h('td', null, badge(d.status, statusName(d.status)), d.error ? user('div', d.error, { class: 'small' }) : '',
        d.warning ? h('div', { class: 'small doc-warning' }, h('strong', null, t('documentWarning')), ' ', user('bdi', d.warning)) : ''),
      h('label', { class: 'row' }, h('input', { type: 'checkbox', checked: d.main, onchange: (e) => {
        const input = e.target;
        const main = input.checked;
        return run(input, async () => {
          try {
            await api('POST', `${base}/documents/${d.id}/main`, { main });
            await refresh();
          } catch (err) {
            input.checked = !main;
            throw err;
          }
        });
      } }), t('mainDocument')),
      btn(d.status === 'excluded' ? t('include') : t('exclude'), async () => {
        await api('POST', `${base}/documents/${d.id}/exclude`, { excluded: d.status !== 'excluded' });
        await refresh();
      }),
    ]);
    list.replaceChildren(rows.length ? table([t('file'), t('kind'), t('pages'), t('status'), '', ''], rows) : empty('noDocuments'));
    const moving = s.running || data.documents.some((d) => d.status === 'pending' || d.status === 'processing');
    timer = setTimeout(() => refresh().catch((e) => toast(e.message, true)), moving ? 1200 : 8000);
  }

  function upload(files) {
    if (!files.length) return;
    const body = new FormData();
    for (const f of files) body.append('file', f, f.name);
    const bar = h('progress', { max: '1', value: '0', 'aria-label': t('uploading') });
    uploadBar.replaceChildren(t('uploading'), bar);
    const x = new XMLHttpRequest(); // fetch reports no upload progress
    x.open('POST', `${base}/documents`);
    x.upload.addEventListener('progress', (e) => { if (e.lengthComputable) bar.value = e.loaded / e.total; });
    x.addEventListener('loadend', () => {
      uploadBar.replaceChildren();
      let data = null;
      try { data = JSON.parse(x.responseText); } catch { /* handled below */ }
      if (x.status !== 201 || !data) {
        toast(data && data.error ? data.error.message : t('errNetwork'), true);
      } else {
        if (data.saved.length) toast(t('uploaded', { n: data.saved.length }));
        for (const r of data.rejected) toast(t('notAdded', { name: r.name, why: r.reason }), true);
      }
      if (view.alive()) refresh().catch((e) => toast(e.message, true));
    });
    x.send(body);
  }

  const picker = h('input', { type: 'file', multiple: '', class: 'vh', id: 'files', tabindex: '-1', onchange: (e) => { upload(e.target.files); e.target.value = ''; } });
  const drop = h('div', { class: 'drop' },
    h('p', null, t('dropHere'), ' ', h('button', { type: 'button', onclick: () => picker.click() }, t('chooseFiles'))),
    h('p', { class: 'muted small' }, t('fileTypes')), picker);
  for (const ev of ['dragenter', 'dragover']) drop.addEventListener(ev, (e) => { e.preventDefault(); drop.classList.add('over'); });
  for (const ev of ['dragleave', 'drop']) drop.addEventListener(ev, (e) => { e.preventDefault(); drop.classList.remove('over'); });
  drop.addEventListener('drop', (e) => upload(e.dataTransfer.files));

  const q = h('input', { type: 'search', dir: 'auto', 'aria-label': t('searchDocs'), placeholder: t('searchDocs') });
  const hits = h('div');
  const search = h('form', { class: 'row', onsubmit: (e) => {
    e.preventDefault();
    run(null, async () => {
      if (!q.value.trim()) return hits.replaceChildren();
      const got = await api('GET', `${base}/search?q=${encodeURIComponent(q.value)}&limit=8`);
      hits.replaceChildren(...(got.hits.length ? got.hits.map((x) => h('div', null,
        h('button', { type: 'button', class: 'link', dir: 'auto', onclick: (ev) => showSource({ ref: `c:${x.id}`, project_id: p.id, title: x.doc_title, locator: x.locator, text: x.excerpt, main: x.main }, ev.currentTarget) }, `${x.doc_title} · ${x.locator}`),
        user('div', x.excerpt, { class: 'excerpt' }))) : [empty('noHits')]));
    });
  } }, q, h('button', { type: 'submit' }, t('search')));

  view.show(
    h('div', { class: 'head' }, h('h1', null, t('documents')),
      h('div', { class: 'row' },
        btn(t('scanNow'), async () => { await api('POST', `${base}/scan`, { force: false }); await refresh(); }),
        btn(t('rereadAll'), async () => { await api('POST', `${base}/scan`, { force: true }); await refresh(); }))),
    h('p', { class: 'muted small' }, t('folder') + ': ', h('bdi', { dir: 'ltr' }, p.docs_dir)),
    external ? panel(null, h('p', null, t('externalDocs'))) : drop,
    uploadBar, panel(null, h('p', { class: 'muted small' }, t('mainDocumentHint')), status, list), panel(t('searchDocs'), search, hits));
  const waiting = state.pendingFiles; // chosen in the new-project form
  state.pendingFiles = null;
  if (waiting && waiting.id === p.id && !external) upload(waiting.files);
  await refresh();
}

// ---------- records ----------

const KINDS = ['task', 'risk', 'issue', 'assumption', 'dependency', 'decision', 'milestone', 'meeting', 'change', 'stakeholder'];
const STATUSES = {
  task: ['todo', 'in_progress', 'blocked', 'done', 'cancelled'], risk: ['open', 'mitigating', 'closed'], issue: ['open', 'in_progress', 'closed'],
  assumption: ['open', 'validated', 'invalid'], dependency: ['open', 'met', 'blocked'], decision: ['proposed', 'approved', 'superseded'],
  milestone: ['planned', 'at_risk', 'done'], meeting: ['planned', 'held', 'cancelled'], change: ['requested', 'accepted', 'rejected', 'implemented'],
  stakeholder: ['active', 'inactive'],
};
const filters = { kind: 'task', status: 'open', q: '' };

async function viewRecords(view, p) {
  const list = h('div');
  const tabs = h('div', { class: 'tabs', role: 'group', 'aria-label': t('kind') });
  const statusBox = h('span');
  let serial = 0;

  async function refresh() {
    const mine = ++serial;
    const q = new URLSearchParams();
    if (filters.kind) q.set('kind', filters.kind);
    if (filters.status) q.set('status', filters.status);
    if (filters.q) q.set('q', filters.q);
    const { records } = await api('GET', `/api/projects/${p.id}/records?${q}`);
    if (mine !== serial || !view.alive()) return;
    const risk = filters.kind === 'risk';
    list.replaceChildren(records.length ? table(
      [t('title'), ...(filters.kind ? [] : [t('kind')]), t('status'), t('owner'), t('due'), t('priority'), ...(risk ? [t('score')] : [])],
      records.map((r) => [
        h('button', { type: 'button', class: 'link', dir: 'auto', onclick: () => recordDialog(p, r, refresh) }, r.title),
        ...(filters.kind ? [] : [t('k_' + r.kind)]),
        badge(r.status, statusName(r.status)), user('span', r.owner), date(r.due, !['done', 'cancelled', 'closed'].includes(r.status)),
        r.priority ? t(r.priority) : '', ...(risk ? [num(r.probability * r.impact || '')] : []),
      ])) : empty('nothing'));
  }
  const safe = () => refresh().catch((e) => toast(e.message, true));

  function controls() {
    tabs.replaceChildren(...['', ...KINDS].map((k) => h('button', { type: 'button', 'aria-pressed': String(filters.kind === k), onclick: () => {
      filters.kind = k;
      if (filters.status !== 'open') filters.status = '';
      controls();
      safe();
    } }, k ? t('k_' + k) : t('allKinds'))));
    const options = filters.kind ? STATUSES[filters.kind] : [];
    statusBox.replaceChildren(select([['open', t('openOnly')], ['', t('allStatuses')], ...options.map((s) => [s, statusName(s)])], filters.status,
      { 'aria-label': t('status'), onchange: (e) => { filters.status = e.target.value; safe(); } }));
  }
  let typing = 0;
  cleanups.push(() => clearTimeout(typing));
  const text = h('input', { type: 'search', dir: 'auto', value: filters.q, 'aria-label': t('filterText'), placeholder: t('filterText'),
    oninput: (e) => { filters.q = e.target.value; clearTimeout(typing); typing = setTimeout(safe, 250); } });
  controls();
  view.show(
    h('div', { class: 'head' }, h('h1', null, t('records')), btn(t('newRecord'), () => recordDialog(p, { kind: filters.kind || 'task' }, refresh), 'primary')),
    tabs, h('div', { class: 'row' }, statusBox, text), panel(null, list));
  await refresh();
  if (view.record && view.alive()) {
    const rec = await api('GET', `/api/projects/${p.id}/records/${view.record}`);
    if (view.alive()) recordDialog(p, rec, refresh);
  }
}

function recordDialog(p, record, done) {
  const dialog = $('dialog');
  const base = `/api/projects/${p.id}/records`;
  const isNew = !record.id;
  const kind = select(KINDS.map((k) => [k, t('k_' + k)]), record.kind, isNew ? {} : { disabled: true });
  const title = h('input', { required: '', dir: 'auto', value: record.title || '', maxlength: '500' });
  const status = h('select');
  const owner = h('input', { dir: 'auto', value: record.owner || '' });
  const due = h('input', { type: 'date', value: record.due || '' });
  const priority = select([['', t('unset')], ['low', t('low')], ['medium', t('medium')], ['high', t('high')]], record.priority || '');
  const scale = [['0', t('unset')], ...[1, 2, 3, 4, 5].map((n) => [String(n), String(n)])];
  const probability = select(scale, record.probability || 0);
  const impact = select(scale, record.impact || 0);
  const body = h('textarea', { rows: '5', dir: 'auto' });
  body.value = record.body || '';
  const risk = h('div', { class: 'row' }, field(t('probability'), probability), field(t('impact'), impact));
  const kindChanged = () => {
    const options = STATUSES[kind.value];
    status.replaceChildren(...options.map((s) => h('option', { value: s }, statusName(s))));
    status.value = options.includes(record.status) ? record.status : options[0];
    risk.hidden = kind.value !== 'risk';
  };
  kind.addEventListener('change', kindChanged);
  kindChanged();

  const submit = async () => {
    const data = { title: title.value.trim(), status: status.value, owner: owner.value.trim(), due: due.value, priority: priority.value, body: body.value };
    if (kind.value === 'risk') Object.assign(data, { probability: Number(probability.value), impact: Number(impact.value) });
    if (isNew) await api('POST', base, { kind: kind.value, ...data });
    else await api('PATCH', `${base}/${record.id}`, data);
    dialog.close();
    toast(t('saved'));
    if (done) await done();
  };
  const remove = isNew ? null : h('button', { type: 'button', class: 'danger' }, t('delete'));
  if (remove) {
    let armed = false;
    remove.addEventListener('click', () => {
      if (!armed) { armed = true; remove.textContent = t('deleteRecordQ'); return; }
      run(remove, async () => {
        await api('DELETE', `${base}/${record.id}`);
        dialog.close();
        if (done) await done();
      });
    });
  }
  const save = h('button', { type: 'submit', class: 'primary' }, t('save'));
  dialog.replaceChildren(h('form', { onsubmit: (e) => { e.preventDefault(); run(save, submit); } },
    h('h2', null, t(isNew ? 'newRecord' : 'editRecord')),
    field(t('kind'), kind), field(t('title'), title),
    h('div', { class: 'row' }, field(t('status'), status), field(t('owner'), owner), field(t('due'), due), field(t('priority'), priority)),
    risk, field(t('details'), body), sourceList(p.id, record.sources),
    h('div', { class: 'row' }, save, h('button', { type: 'button', onclick: () => dialog.close() }, t('cancel')), remove)));
  // The source panel would be hidden behind the dialog.
  dialog.querySelectorAll('.link').forEach((b) => b.addEventListener('click', () => dialog.close()));
  dialog.setAttribute('aria-label', t(isNew ? 'newRecord' : 'editRecord'));
  dialog.showModal();
}

// ---------- report ----------

async function viewReport(view, p) {
  const days = h('input', { type: 'number', min: '1', max: '365', value: '7' });
  const out = h('div');
  const link = h('a', { class: 'button', download: '' }, t('download'));
  const show = async () => {
    const n = Math.min(365, Math.max(1, Number(days.value) || 7));
    const url = `/api/projects/${p.id}/report?days=${n}`;
    link.href = url;
    const md = await api('GET', url);
    out.replaceChildren(markdown(md, []));
  };
  view.show(
    h('div', { class: 'head' }, h('h1', null, t('report')),
      h('form', { class: 'row', onsubmit: (e) => { e.preventDefault(); run(null, show); } },
        h('label', { class: 'row' }, t('days'), days), h('button', { type: 'submit' }, t('preview')), link)),
    h('p', { class: 'muted' }, t('reportIntro')), panel(null, out));
  await show();
}

// ---------- settings ----------

async function loadUpdate() {
  if (state.restarting) return;
  const value = await api('GET', '/api/update');
  if (!state.restarting) {
    state.update = value;
    banner();
  }
}

function updateBanner() {
  const offer = state.update?.available;
  if (state.restarting) return h('div', { class: 'update-notice' }, t('updateRestarting'));
  if (!offer) return h('div', { hidden: true });
  return h('div', { class: 'update-notice' },
    h('strong', null, t('updateAvailable', { v: offer.version })),
    user('div', offer.notes, { class: 'update-notes' }),
    h('div', { class: 'row' }, btn(t('updateInstall'), async () => {
      try {
        await api('POST', '/api/update/apply', { version: offer.version });
        state.restarting = true;
        banner();
      } catch (err) {
        if (err.code === 'update_busy') err.message = t('updateBusy');
        throw err;
      }
    }), btn(t('updateLater'), async () => {
      await api('POST', '/api/update/dismiss', { version: offer.version });
      await loadUpdate();
    })));
}

function updateSettings() {
  const u = state.update;
  const result = h('div', { role: 'status' });
  const toggle = h('input', { type: 'checkbox', checked: u?.automatic, disabled: !u?.enabled, onchange: (e) => {
    const input = e.target;
    const enabled = input.checked;
    run(input, async () => {
      try {
        state.settings = await api('PUT', '/api/settings', { update_check: enabled ? 'on' : 'off' });
        await loadUpdate();
      } catch (err) {
        input.checked = !enabled;
        throw err;
      }
    });
  } });
  return panel(t('updates'), h('div', null, t('updateCurrent', { v: u?.version || state.health?.version || '' })),
    h('label', { class: 'row' }, toggle, t('updateAutomatic')),
    u?.enabled ? btn(t('updateCheck'), async () => {
      try {
        state.update = await api('POST', '/api/update/check');
        banner();
        result.textContent = t(state.update.available ? 'updateFound' : state.update.dismissed ? 'updateDismissed' : 'updateNone');
      } catch (err) {
        result.textContent = t('updateCheckFailed', { e: err.message });
      }
    }) : h('div', { class: 'muted' }, t('updateDisabled')), result);
}

function checksPanel() {
  const x = state.health;
  if (!x) return panel(t('checks'), empty('loading'));
  const a = x.agent;
  const line = (label, ok, detail) => [label, badge(ok ? 'green' : 'red', t(ok ? 'ok' : 'problem')), user('span', detail)];
  return panel(t('checks'), table(['', t('status'), t('details')], [
    line(t('claudeCli'), a.found && !(a.problem && !a.logged_in && !a.version), a.version || a.problem),
    line(t('signIn'), a.logged_in, a.logged_in ? [a.auth_method, a.plan].filter(Boolean).join(' · ') : a.problem),
    line(t('ocr'), x.ocr.engine && x.ocr.engine !== 'none', x.ocr.engine && x.ocr.engine !== 'none' ? x.ocr.engine : x.ocr.hint || t('notAvailable')),
    line(t('arabicOcr'), x.ocr.arabic, x.ocr.arabic ? t('available') : x.ocr.hint || t('notAvailable')),
  ]), btn(t('retry'), async () => { await loadHealth(); await render(); }));
}

function appSettings() {
  const s = state.settings;
  const lang = select([['en', 'English'], ['ar', 'العربية']], s.language);
  const models = ['sonnet', 'haiku', 'opus'];
  if (!models.includes(s.model)) models.push(s.model);
  const model = select(models.map((m) => [m, m]), s.model);
  const effort = select(['low', 'medium', 'high'].map((e) => [e, t(e)]), s.effort);
  const budget = h('input', { type: 'number', min: '0.05', max: '10', step: '0.05', value: String(s.max_budget_usd) });
  const save = h('button', { type: 'submit', class: 'primary' }, t('save'));
  return panel(t('appSettings'), h('form', { onsubmit: (e) => {
    e.preventDefault();
    run(save, async () => {
      state.settings = await api('PUT', '/api/settings', { language: lang.value, model: model.value, effort: effort.value, max_budget_usd: Number(budget.value) });
      applyLanguage();
      toast(t('saved'));
      await render();
    });
  } }, field(t('language'), lang), field(t('model'), model), field(t('effort'), effort), field(t('budget'), budget), save));
}

async function usagePanel() {
  const { usage } = await api('GET', '/api/usage?days=30');
  const name = (id) => (id === 0 ? t('allProjects') : (state.projects.find((p) => p.id === id) || { name: String(id) }).name);
  const n = (v) => num(v.toLocaleString('en'));
  const box = panel(t('usage'), usage.length ? table(
    [t('project'), t('questions'), t('tokensIn'), t('tokensCache'), t('tokensOut'), t('costEst')],
    usage.map((u) => [user('span', name(u.scope)), n(u.turns), n(u.input_tokens), n(u.cache_read_tokens), n(u.output_tokens), num(u.cost_usd.toFixed(3))])) : empty('nothing'));
  box.classList.add('wide');
  return box;
}

async function instructionsPanel(p) {
  const path = `/api/projects/${p.id}/instructions`;
  const v = await api('GET', path);
  const text = h('textarea', { rows: '6', dir: 'auto', maxlength: '2000', placeholder: t('instructionsExample') });
  text.value = v.instructions;
  const save = h('button', { type: 'submit', class: 'primary' }, t('save'));
  return panel(t('assistantPanel'), h('form', { onsubmit: (e) => {
    e.preventDefault();
    run(save, async () => {
      await api('PUT', path, { instructions: text.value });
      toast(t('saved'));
    });
  } }, field(t('instructions'), text), h('p', { class: 'muted small' }, t('instructionsHint')), save));
}

function projectSettings(p) {
  const base = `/api/projects/${p.id}`;
  const name = h('input', { required: '', dir: 'auto', value: p.name, maxlength: '120' });
  const desc = h('textarea', { rows: '3', dir: 'auto' });
  desc.value = p.description;
  const status = select([['active', t('s_active_p')], ['on_hold', t('s_on_hold')], ['done', t('s_done')]], p.status);
  const archived = h('input', { type: 'checkbox', checked: p.archived });
  const save = h('button', { type: 'submit', class: 'primary' }, t('save'));
  const general = panel(t('projectSettings'), h('form', { onsubmit: (e) => {
    e.preventDefault();
    run(save, async () => {
      await api('PATCH', base, { name: name.value, description: desc.value, status: status.value, archived: archived.checked });
      toast(t('saved'));
      await render();
    });
  } }, field(t('name'), name), field(t('description'), desc), field(t('projectStatus'), status),
  h('label', { class: 'check' }, archived, t('archived')),
  h('p', { class: 'muted small' }, t('folder') + ': ', h('bdi', { dir: 'ltr' }, p.root_dir)), save));

  const remoteOut = h('div', { role: 'status' });
  const phone = panel(t('phone'), h('p', null, t('phoneHint')), btn(t('startRemote'), async () => {
    const got = await api('POST', `${base}/rc`);
    remoteOut.replaceChildren(h('p', null, t('remoteStarted', { folder: got.folder })), h('pre', { class: 'report excerpt', dir: 'ltr' }, got.command));
  }), remoteOut);

  const vaultOut = h('div', { role: 'status' });
  const openVault = (key, how) => btn(t(key), async () => {
    const got = await api('POST', `${base}/vault/open`, { with: how });
    vaultOut.replaceChildren(h('p', { class: 'small' }, t('folder') + ': ', h('bdi', { dir: 'ltr' }, got.folder)));
  });
  const vault = panel(t('vault'), h('p', null, t('vaultHint')), h('div', { class: 'row' }, openVault('openObsidian', 'obsidian'), openVault('showFolder', 'folder'), btn(t('syncVault'), async () => {
    const v = await api('POST', `${base}/vault/sync`);
    vaultOut.replaceChildren(h('p', null, t('vaultDone', { w: v.written, r: v.removed })),
      v.kept.length ? user('p', t('vaultKept', { files: v.kept.join(', ') })) : '');
  })), vaultOut);

  const confirmBox = h('input', { dir: 'ltr', autocomplete: 'off' });
  const del = panel(t('deleteProject'), h('p', null, t('deleteHint', { slug: p.slug })), h('div', { class: 'row' }, field(p.slug, confirmBox),
    btn(t('deleteProject'), async () => {
      await api('DELETE', base, { confirm: confirmBox.value });
      state.settings.focused_project = 0;
      location.hash = '#/portfolio';
    }, 'danger')));
  return [general, phone, vault, del];
}

async function viewSettings(view, p) {
  const usage = await usagePanel();
  const own = p ? await instructionsPanel(p) : null;
  let archived = null;
  if (!p) {
    const hidden = state.projects.filter((x) => x.archived);
    if (hidden.length) {
      archived = panel(t('showArchived'), h('ul', null, hidden.map((x) => h('li', null, user('a', x.name, { href: `#/p/${x.id}/settings` })))));
    }
  }
  view.show(
    h('div', { class: 'head' }, p ? h('h1', null, t('settings'), ': ', h('bdi', null, p.name)) : h('h1', null, t('settings'))),
    h('div', { class: 'grid' }, p ? projectSettings(p) : null, own, appSettings(), updateSettings(), checksPanel(), usage, archived));
}

// ---------- new project and first run ----------

async function viewNew(view) {
  const name = h('input', { required: '', dir: 'auto', maxlength: '120' });
  const desc = h('input', { dir: 'auto' });
  const docs = h('input', { dir: 'ltr' });
  const root = h('input', { dir: 'ltr' });
  const files = h('input', { type: 'file', multiple: '' });
  const pick = (box) => h('div', { class: 'pick' }, box, btn(t('browse'), async () => {
    const got = await api('POST', '/api/pick-folder');
    if (got.path) box.value = got.path;
  }));
  const create = h('button', { type: 'submit', class: 'primary' }, t('create'));
  const first = !state.projects.length;
  const hint = (key, path) => h('small', { class: 'muted' }, t(key), ' ', h('bdi', { dir: 'ltr' }, path));
  view.show(
    h('div', { class: 'head' }, h('h1', null, t(first ? 'welcome' : 'newProject'))),
    first ? panel(null, h('p', null, t('privacy'))) : null,
    h('div', { class: 'grid' },
      panel(null, h('form', { onsubmit: (e) => {
        e.preventDefault();
        run(create, async () => {
          const p = await api('POST', '/api/projects', { name: name.value, description: desc.value, docs_dir: docs.value, root_dir: root.value });
          await loadProjects();
          if (files.files && files.files.length && !docs.value) state.pendingFiles = { id: p.id, files: files.files };
          location.hash = `#/p/${p.id}/documents`;
        });
      } }, field(`${t('name')} (${t('required')})`, name), field(t('description'), desc), field(t('addFiles'), files, h('small', { class: 'muted' }, t('addFilesHint'))),
      field(t('docsFolder'), pick(docs), hint('docsPathHint', state.settings.docs_example)),
      field(t('rootFolder'), pick(root), hint('rootPathHint', state.settings.root_example)), create)),
      first ? checksPanel() : null));
}

// ---------- start ----------

async function loadHealth() {
  state.health = await api('GET', '/api/health');
  banner();
}

async function start() {
  try {
    state.settings = await api('GET', '/api/settings');
  } catch (e) {
    $('main').replaceChildren(h('div', { class: 'panel error', role: 'alert' }, h('p', null, e.message)));
    return;
  }
  applyLanguage();
  addEventListener('hashchange', render);
  if (!location.hash && state.settings.focused_project) {
    history.replaceState(null, '', `#/p/${state.settings.focused_project}/today`);
    state.settings.focused_project = 0; // open it again, which scans it
  }
  // Known before the first view, so a late reply never redraws a half-filled form.
  $('main').replaceChildren(empty('loading'));
  try {
    await loadHealth();
  } catch (e) {
    toast(e.message, true);
  }
  // The open project is scanned again every minute while the page is visible.
  setInterval(() => {
    const { id } = route();
    if (id && document.visibilityState === 'visible') api('POST', `/api/projects/${id}/scan`, { force: false }).catch(() => {});
  }, 60000);
  await loadUpdate().catch(() => {});
  setInterval(() => loadUpdate().catch(() => {}), 30000);
  await render();
}

start();
