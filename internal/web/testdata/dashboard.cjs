'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

class Element {
  constructor(tag) {
    this.tagName = tag.toUpperCase();
    this.children = [];
    this.attrs = {};
    this.listeners = {};
    this.value = '';
    this.className = '';
    this.classList = { contains: (value) => this.className.split(' ').includes(value) };
  }
  get textContent() {
    return this.children.map((child) => child instanceof Element ? child.textContent : String(child)).join('');
  }
  set textContent(value) { this.children = [value]; }
  setAttribute(key, value) { this.attrs[key] = String(value); }
  addEventListener(key, fn) { this.listeners[key] = fn; }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = children; }
  focus() { this.focused = true; }
}

function all(element, match) {
  if (!(element instanceof Element)) return [];
  return [...(match(element) ? [element] : []), ...element.children.flatMap((child) => all(child, match))];
}

function dashboard() {
  const containers = new Map();
  const streams = [];
  class Stream {
    static CLOSED = 2;
    constructor(path) {
      this.path = path;
      this.handlers = {};
      streams.push(this);
    }
    addEventListener(event, fn) { this.handlers[event] = fn; }
    close() { this.readyState = Stream.CLOSED; }
  }
  const document = {
    documentElement: { dir: 'ltr', scrollHeight: 100 },
    createElement: (tag) => new Element(tag),
    getElementById: (key) => {
      if (!containers.has(key)) containers.set(key, new Element('div'));
      return containers.get(key);
    },
    addEventListener() {},
  };
  const context = vm.createContext({
    document, HTMLTableCellElement: Element, EventSource: Stream, URLSearchParams,
    setTimeout: () => 1, clearTimeout: () => {},
    window: { innerHeight: 100, scrollY: 0, scrollTo() {} },
  });
  const run = (source) => vm.runInContext(source, context);
  run(fs.readFileSync('static/i18n.js', 'utf8'));
  run(fs.readFileSync('static/app.js', 'utf8').replace(/\nstart\(\);\s*$/, ''));
  const view = {
    alive: () => view.active,
    active: true,
    cleanups: [],
    show: (...nodes) => { view.root = new Element('main'); view.root.append(...nodes); },
    cleanup: (fn) => view.cleanups.push(fn),
  };
  context.view = view;
  context.project = { id: 1, name: 'Alpha', root_dir: '/project', docs_dir: '/project/docs' };
  const useAPI = (fn) => { context.stubAPI = fn; run('api = stubAPI'); };
  const find = (tag) => all(view.root, (el) => el.tagName === tag.toUpperCase());
  return { context, document, find, run, streams, useAPI, view };
}

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

test('an abandoned chat POST cannot attach a stream', async () => {
  const { find, run, streams, useAPI, view } = dashboard();
  const posted = deferred();
  useAPI(async (method, path) => {
    if (method === 'POST') return posted.promise;
    return path.includes('proposals') ? { proposals: [] } : { turns: [] };
  });
  await run('viewChat(view, project)');
  find('textarea')[0].value = 'Question';
  find('form')[0].listeners.submit({ preventDefault() {} });
  view.active = false;
  posted.resolve({ turn_id: 'discarded' });
  await new Promise(setImmediate);
  assert.equal(streams.length, 0);
});

test('a chat stream ignores late events after view change', async () => {
  const { find, run, streams, useAPI, view } = dashboard();
  const props = deferred();
  let requests = 0;
  useAPI(async (_method, path) => {
    if (path.includes('proposals')) return ++requests === 1 ? { proposals: [] } : props.promise;
    return { turns: [{ id: 't', question: 'Question', status: 'running' }] };
  });
  await run('viewChat(view, project)');
  const stream = streams[0];
  stream.handlers.activity({ data: JSON.stringify({ tool: 'kb_search', detail: 'actual search' }) });
  assert.match(find('ul')[0].textContent, /Searched for “actual search”/);
  const done = stream.handlers.done({ data: JSON.stringify({ status: 'refused' }) });
  view.active = false;
  view.cleanups.forEach((cleanup) => cleanup());
  stream.handlers.open();
  stream.handlers.activity({ data: '{"tool":"kb_search","detail":"late"}' });
  stream.handlers.error();
  props.resolve({ proposals: [] });
  await done;
  assert.equal(stream.readyState, 2);
  assert.match(find('ul')[0].textContent, /actual search/);
  assert.doesNotMatch(view.root.textContent, /\blate\b|withheld/i);
});

test('mixed-language replies choose one direction for prose, lists, and tables', () => {
  const { run } = dashboard();
  const answer = 'OK. العربية أطول بكثير من الإنجليزية هنا.\n- item\n\n| Name | Count |\n|---|---|\n| بند | 123 |';
  const reply = run(`markdown(${JSON.stringify(answer)}, [], answerDirection(${JSON.stringify(answer)}))`);
  assert.equal(reply.attrs.dir, 'rtl');
  for (const tag of ['P', 'LI', 'TD', 'TH']) {
    const elements = all(reply, (e) => e.tagName === tag);
    assert.ok(elements.length > 0);
    assert.ok(elements.every((e) => e.attrs.dir === undefined));
  }
  assert.equal(run('answerDirection("العربية. This answer has many more English letters.")'), 'ltr');
  const header = all(reply, (e) => e.tagName === 'TH' && e.textContent === 'Count')[0];
  assert.ok(header.classList.contains('num'));
});

test('the composer and four starter questions work in both interface languages', async () => {
  for (const language of ['en', 'ar']) {
    const { context, find, run, useAPI } = dashboard();
    context.language = language;
    run('state.settings.language = language; applyLanguage()');
    useAPI(async (_method, path) => path.includes('proposals') ? { proposals: [] } : { turns: [] });
    await run('viewChat(view, project)');
    const field = find('textarea')[0];
    assert.equal(field.attrs.dir, language === 'ar' ? 'rtl' : 'ltr');
    const choices = find('button').slice(0, 4);
    assert.equal(choices.length, 4);
    for (const btn of choices) {
      assert.doesNotMatch(btn.textContent, /\p{Extended_Pictographic}/u);
      assert.equal(/\p{Script=Arabic}/u.test(btn.textContent), language === 'ar');
      await btn.listeners.click({ currentTarget: btn });
      assert.equal(field.value, btn.textContent);
      assert.ok(field.focused);
    }
  }
});

test('approval cards display previous values and explicit clears', () => {
  const { run } = dashboard();
  const card = run('proposalCard(project, { action: "update", id: 1, fields: { owner: "", due: "", body: "", status: "done" }, previous: { owner: "Sam", body: "Before", due: "2026-06-12", status: "todo" } })');
  for (const previous of ['Sam', 'Before', '2026-06-12']) {
    assert.ok(card.textContent.includes(previous + ' → (empty)'));
  }
  assert.match(card.textContent, /To do → Done/i);
});

test('source drawer shows exact excerpt first and expands to full chunk', async () => {
  const { document, run, useAPI } = dashboard();
  useAPI(async (_method, path) => {
    assert.equal(path, '/api/projects/1/chunks/7?around=0');
    return { chunks: [{ id: 7, body: 'Surrounding text including the matching passage' }] };
  });
  run('showSource({ ref: "c:7", project_id: 1, title: "Plan", locator: "p. 1", text: "matching passage" })');
  const box = document.getElementById('source');
  let excerpt = all(box, (e) => e.classList.contains('excerpt'));
  assert.equal(excerpt.length, 1);
  assert.equal(excerpt[0].textContent, 'matching passage');
  const more = all(box, (e) => e.textContent === 'Show surrounding text')[0];
  await more.listeners.click({ target: more, currentTarget: more });
  assert.match(box.textContent, /Surrounding text/);

  run('showSource({ ref: "p:1", title: "Alpha", locator: "project summary", text: \'{"overdue_tasks":0}\' })');
  assert.match(box.textContent, /Project summary/);
  assert.match(box.textContent, /Overdue tasks0/);
  assert.doesNotMatch(box.textContent, /overdue_tasks/);
});

test('portfolio uses record links and aligns numeric headers', async () => {
  const { find, run, useAPI } = dashboard();
  const project = { id: 1, name: 'Alpha' };
  const record = { id: 42, project_id: 1, title: 'Overdue record' };
  useAPI(async () => ({ projects: [{ project }], overdue: [record], high_risks: [{ ...record, id: 43, title: 'Risk record', probability: 4, impact: 4 }] }));
  await run('state.projects = [project]; viewPortfolio(view)');
  assert.equal(find('a').find((a) => a.textContent === 'Overdue record').attrs.href, '#/p/1/records/42');
  assert.equal(find('a').find((a) => a.textContent === 'Risk record').attrs.href, '#/p/1/records/43');
  assert.ok(find('th').some((th) => th.textContent === 'Score' && th.classList.contains('num')));
  assert.ok(find('td').some((td) => td.textContent === '16' && td.classList.contains('num')));
});

test('optional path fields show examples supplied by the server', async () => {
  const { find, run, view } = dashboard();
  await run(String.raw`state.projects = [project];
    state.settings.docs_example = 'C:\\Users\\Example\\Documents\\Project files';
    state.settings.root_example = 'C:\\Users\\Example\\ProjectManager\\example-project';
    viewNew(view)`);
  assert.equal(find('small').length, 3);
  assert.match(view.root.textContent, /only reads from this existing folder/i);
  assert.match(view.root.textContent, /C:\\Users\\Example\\Documents/);
  assert.match(view.root.textContent, /C:\\Users\\Example\\ProjectManager/);
});

test('a chosen folder fills the path, and cancelling keeps it', async () => {
  const { find, run, useAPI } = dashboard();
  let path = '/a/b c';
  useAPI(async (method, url) => { assert.equal(`${method} ${url}`, 'POST /api/pick-folder'); return { path }; });
  await run('state.projects = [project]; viewNew(view)');
  const [docs] = find('div').filter((el) => el.classList.contains('pick'));
  const [box, button] = docs.children;
  await button.listeners.click({ currentTarget: button });
  await new Promise((done) => setImmediate(done));
  assert.equal(box.value, '/a/b c');
  path = '';
  await button.listeners.click({ currentTarget: button });
  await new Promise((done) => setImmediate(done));
  assert.equal(box.value, '/a/b c');
});

test('document extraction warnings have a readable label in both languages', async () => {
  const { document, find, run, useAPI } = dashboard();
  const warning = '1 attachment not read: <skip>.zip';
  useAPI(async () => ({
    ingest: {},
    documents: [{ id: 1, title: 'Minutes', rel_path: 'minutes.eml', ext: '.eml', status: 'ready', warning }],
  }));
  for (const [language, label] of [['en', 'Extraction warning'], ['ar', 'تنبيه الاستخراج']]) {
    document.documentElement.dir = language === 'ar' ? 'rtl' : 'ltr';
    run(`state.settings.language = '${language}'`);
    await run('viewDocuments(view, project)');
    const output = find('div').find((el) => el.classList.contains('doc-warning'));
    assert.ok(output);
    assert.equal(output.textContent, label + ' ' + warning);
  }
});
