'use strict';

const STRINGS = {
  en: {
    connectTitle: 'Connect to ProjectManager', connectHelp: 'In pm open Settings, "E-mail helper", press Connect, and paste the code here.',
    code: 'Code', connect: 'Connect', project: 'Project', summarise: 'Summarise / what is new', useSelection: 'Summarise the selected text',
    pasted: 'Or paste the text here', usePasted: 'Summarise the pasted text', eml: 'Or choose a saved e-mail file (.eml)',
    reading: 'Reading the page…', working: 'The agent is reading. This can take a minute or two…',
    nothing: 'No messages found on this page. Select the text of the e-mail, paste it, or choose an .eml file.',
    read: 'Messages read from the page: {n}.', collapsed: 'Closed messages that were not read: {n}. Expand all in the mail page, then summarise again.',
    removed: 'Repeated sentences left out: {n}.', notice: 'The text of the thread goes to Anthropic under your own Claude account. A copy is kept on this computer until you press Forget.',
    unconfirmed: 'Not confirmed. Only what you add is saved in the project.', overview: 'In short', attention: 'Needs attention',
    decision: 'Decisions', action: 'Actions', date: 'Dates', money: 'Money', question: 'Open questions', risk: 'Risks',
    us: 'For us', them: 'For them', agreed: 'Agreed', asked: 'Asked', open: 'Open',
    contradicts: 'Differs from the contract', starts_notice: 'May start a notice period', unsigned_scope: 'Work without a signed order',
    moves_milestone: 'May move a milestone', payment: 'Affects a payment', bank_change: 'Bank details changed: confirm by phone before paying',
    check_number: 'Check the number against the sentence.', check_date: 'The date is not written in the sentence.', quoted_copy: 'Taken from a quoted copy that a later sender could edit.',
    answered: 'Answered later', changed: 'Changed later', cancelled: 'Cancelled later',
    add: 'Add to project', reject: 'Not needed', save: 'Save', title: 'Title', due: 'Due date (optional)',
    added: 'Added to the project', proposed: 'Waiting for your approval in pm', rejected: 'Put aside',
    attachments: 'Attachments', attachHelp: 'Download the file from the mail, then choose it here. After that, summarise again to read it.', saved: 'Saved in the project',
    suspicious: 'Sentences that try to give orders to an assistant. They were ignored:',
    ask: 'Ask about this thread', askButton: 'Ask', noAnswer: 'This is not in the thread.',
    timeline: 'Timeline', decided: 'First said', inProject: 'This is in your project and changed since.', tellProject: 'Propose the update to the record', told: 'Update proposed: approve it in pm', changes_record: 'Changes something already recorded', unread: 'Messages not read yet: {n}. Press Summarise again to read them.', copy: 'Copy', copied: 'Copied', forget: 'Forget this thread', disconnect: 'Disconnect', empty: 'Nothing that needs you was found.',
    offline: 'pm is not running. Start it and try again.', notPm: 'The program on this port is not your pm. Connect again.', language: 'العربية',
  },
  ar: {
    connectTitle: 'اربط بـ ProjectManager', connectHelp: 'في pm افتح الإعدادات، "مساعد الإيميل"، اضغط "ربط"، والصق الكود هنا.',
    code: 'الكود', connect: 'ربط', project: 'المشروع', summarise: 'لخّص / إيه الجديد', useSelection: 'لخّص النص المحدد',
    pasted: 'أو الصق النص هنا', usePasted: 'لخّص النص الملصوق', eml: 'أو اختر ملف إيميل محفوظ (eml.)',
    reading: 'جاري قراءة الصفحة…', working: 'الإيجنت بيقرا. ممكن ياخد دقيقة أو اتنين…',
    nothing: 'مفيش رسائل في الصفحة دي. حدد نص الإيميل، أو الصقه، أو اختر ملف eml.',
    read: 'رسائل اتقرت من الصفحة: {n}.', collapsed: 'رسائل مقفولة ما اتقرتش: {n}. افتح الكل في صفحة الإيميل ولخّص تاني.',
    removed: 'جمل مكررة اتشالت: {n}.', notice: 'نص الإيميلات بيروح لـ Anthropic بحساب Claude بتاعك. ونسخة بتفضل على الجهاز ده لحد ما تضغط "انسَ".',
    unconfirmed: 'غير مؤكد. اللي بتضيفه بس هو اللي بيتحفظ في المشروع.', overview: 'باختصار', attention: 'محتاج انتباهك',
    decision: 'القرارات', action: 'المطلوب', date: 'المواعيد', money: 'الفلوس', question: 'أسئلة مفتوحة', risk: 'المخاطر',
    us: 'علينا', them: 'عليهم', agreed: 'متفق عليه', asked: 'مطلوب', open: 'مفتوح',
    contradicts: 'مختلف عن العقد', starts_notice: 'ممكن يبدأ مهلة إخطار', unsigned_scope: 'شغل من غير أمر موقّع',
    moves_milestone: 'ممكن يحرّك مرحلة', payment: 'بيأثر على دفعة', bank_change: 'بيانات البنك اتغيرت: أكّد بالتليفون قبل أي دفع',
    check_number: 'راجع الرقم على الجملة.', check_date: 'التاريخ مش مكتوب في الجملة.', quoted_copy: 'من نسخة مقتبسة ممكن يكون راسل لاحق عدّلها.',
    answered: 'اترد عليه بعدين', changed: 'اتغير بعدين', cancelled: 'اتلغى بعدين',
    add: 'أضف للمشروع', reject: 'مش مهم', save: 'حفظ', title: 'العنوان', due: 'تاريخ الاستحقاق (اختياري)',
    added: 'اتضاف للمشروع', proposed: 'مستني موافقتك في pm', rejected: 'اتساب',
    attachments: 'المرفقات', attachHelp: 'نزّل الملف من الإيميل واختاره هنا. بعدها لخّص تاني عشان يتقري.', saved: 'محفوظ في المشروع',
    suspicious: 'جمل بتحاول تدي أوامر لمساعد آلي. اتجاهلت:',
    ask: 'اسأل عن الإيميلات دي', askButton: 'اسأل', noAnswer: 'ده مش موجود في الإيميلات.',
    timeline: 'الخط الزمني', decided: 'اتقال أول مرة', inProject: 'ده متسجل في مشروعك واتغير بعدها.', tellProject: 'اقترح تحديث السجل', told: 'التحديث اتقترح: وافق عليه في pm', changes_record: 'بيغيّر حاجة متسجلة', unread: 'رسائل لسه ما اتقرتش: {n}. اضغط "لخّص" تاني عشان تتقري.', copy: 'نسخ', copied: 'اتنسخ', forget: 'انسَ الإيميل ده', disconnect: 'فك الربط', empty: 'مفيش حاجة محتاجاك.',
    offline: 'pm مش شغال. شغّله وجرب تاني.', notPm: 'البرنامج اللي على البورت ده مش pm بتاعك. اربط تاني.', language: 'English',
  },
};

const state = { lang: (navigator.language || '').startsWith('ar') ? 'ar' : 'en', port: '', token: '', project: 0, projects: [], view: null, page: null, info: [], answer: null, busy: '' };
const t = (key, vars = {}) => Object.entries(vars).reduce((s, [k, v]) => s.replace('{' + k + '}', v), STRINGS[state.lang][key] || key);

function h(tag, attributes = {}, ...children) {
  const el = document.createElement(tag);
  for (const [key, val] of Object.entries(attributes)) {
    if (key.startsWith('on')) el.addEventListener(key.slice(2), val);
    else if (val !== false && val !== undefined) el.setAttribute(key, val === true ? '' : val);
  }
  el.append(...children.flat(Infinity).filter((c) => c !== null && c !== false && c !== undefined && c !== ''));
  return el;
}
const button = (label, onclick, primary) => h('button', { type: 'button', class: primary ? 'primary' : '', onclick, disabled: !!state.busy }, label);
// Text from a mail sets its own direction.
const p = (value, cls) => h('p', { dir: 'auto', class: cls }, value);

const hex = (buffer) => Array.from(new Uint8Array(buffer), (b) => b.toString(16).padStart(2, '0')).join('');
const bytes = (s) => new TextEncoder().encode(s);

async function call(path, body) {
  const headers = {};
  if (state.token) headers.Authorization = 'Bearer ' + state.token;
  if (!(body instanceof FormData)) { headers['Content-Type'] = 'application/json'; body = JSON.stringify(body || {}); }
  let res;
  try { res = await fetch('http://127.0.0.1:' + state.port + path, { method: 'POST', headers, body }); }
  catch (_) { throw new Error(t('offline')); }
  if (res.status === 204) return {};
  const data = await res.json().catch(() => ({}));
  if (res.status === 401) { state.token = ''; await chrome.storage.local.remove('token'); }
  if (!res.ok) throw new Error((data.error && data.error.message) || 'HTTP ' + res.status);
  return data;
}

// Another program on the same port must not get the token or the mail.
async function checkPm() {
  const nonce = hex(crypto.getRandomValues(new Uint8Array(16)));
  const token = state.token;
  state.token = '';
  let hello;
  try { hello = await call('/ext/hello', { nonce }); } finally { state.token = token; }
  const keyText = hex(await crypto.subtle.digest('SHA-256', bytes(token)));
  const key = await crypto.subtle.importKey('raw', bytes(keyText), { name: 'HMAC', hash: 'SHA-256' }, false, ['sign']);
  if (hex(await crypto.subtle.sign('HMAC', key, bytes(nonce))) !== hello.proof) throw new Error(t('notPm'));
  // A newer pm has already written the newer files.
  if (hello.extension_version) {
    const { extensionVersion } = await chrome.storage.local.get('extensionVersion');
    await chrome.storage.local.set({ extensionVersion: hello.extension_version });
    if (extensionVersion && extensionVersion !== hello.extension_version) chrome.runtime.reload();
  }
}

// run shows progress and errors around one action.
async function run(label, action) {
  if (state.busy) return;
  state.busy = label;
  state.error = '';
  render();
  try { await action(); } catch (e) { state.error = e.message; }
  state.busy = '';
  render();
}

async function loadProjects() {
  await checkPm();
  const data = await call('/ext/projects');
  state.projects = data.projects;
  if (!state.projects.some((x) => x.id === state.project)) state.project = state.projects.length ? state.projects[0].id : 0;
}

async function connect(code) {
  state.port = code.trim().split('-')[0];
  state.token = '';
  if (!/^\d{2,5}$/.test(state.port)) throw new Error(t('connectHelp'));
  state.token = (await call('/ext/pair', { code: code.trim() })).token;
  await chrome.storage.local.set({ port: state.port, token: state.token });
  await loadProjects();
}

async function readPage() {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  try {
    const [result] = await chrome.scripting.executeScript({ target: { tabId: tab.id }, files: ['readers.js'] });
    return result.result;
  } catch (_) {
    return null;
  }
}

const textThread = (text) => ({ id: '', subject: '', messages: [{ id: '', from: '', date: '', text, attachments: [] }] });

async function summarise(thread) {
  await checkPm();
  const body = { project_id: state.project, thread, lang: state.lang };
  state.answer = null;
  state.view = await call('/ext/mail/thread', body);
  if (state.view.unread === 0) return;
  state.busy = t('working');
  render();
  state.view = await call('/ext/mail/read', body);
}

async function summarisePage(selectionOnly) {
  const page = await readPage();
  state.info = [];
  state.view = null;
  if (selectionOnly) {
    if (!page || !page.selection.trim()) throw new Error(t('nothing'));
    await summarise(textThread(page.selection));
    return;
  }
  if (!page || !page.messages.length) throw new Error(t('nothing'));
  state.info.push(t('read', { n: page.messages.length }));
  if (page.collapsed) state.info.push(t('collapsed', { n: page.collapsed }));
  render();
  await summarise({ id: page.id, subject: page.subject, messages: page.messages });
}

async function summariseFile(file) {
  await checkPm();
  const form = new FormData();
  form.append('file', file, file.name);
  state.info = [];
  state.view = null;
  await summarise(await call('/ext/mail/eml', form));
}

async function decide(item, action, fields = {}) {
  await checkPm();
  const updated = await call('/ext/mail/item', Object.assign({ project_id: state.project, thread_id: state.view.thread_id, item_id: item.id, action }, fields));
  state.view.items = state.view.items.map((x) => (x.id === updated.id ? updated : x));
  state.editing = '';
}

async function attach(file, name) {
  await checkPm();
  const form = new FormData();
  form.append('project_id', String(state.project));
  form.append('thread_id', state.view.thread_id);
  form.append('name', name);
  form.append('file', file, file.name);
  await call('/ext/mail/attachment', form);
  const entry = state.view.attachments.find((a) => a.name === name);
  if (entry) entry.saved = true;
}

const sentences = (lines) => (lines || []).map((l) => h('div', { class: 'quote', dir: 'auto' }, l.text, h('div', { class: 'muted' }, [l.from, l.date].filter(Boolean).join(' · '))));

function fileInput(accept, onfile) {
  return h('input', { type: 'file', accept, disabled: !!state.busy, onchange: (e) => { if (e.target.files[0]) onfile(e.target.files[0]); } });
}

// What happened and when, oldest first. A date that cannot be read keeps the
// place that the order of the messages gives it.
function timeline(items) {
  const position = (l) => l.ref.slice(1).split('.').map(Number);
  const events = [];
  for (const item of items) {
    if (item.decision === 'rejected') continue;
    events.push({ line: item.lines[0], state: 'decided', text: item.text });
    for (const note of item.later || []) events.push({ line: note.lines[0], state: note.state, text: note.text });
  }
  events.sort((a, b) => position(a.line)[0] - position(b.line)[0] || position(a.line)[1] - position(b.line)[1]);
  let last = '';
  for (const e of events) e.day = last = e.line.day || last;
  return events.sort((a, b) => a.day.localeCompare(b.day));
}

function itemCard(item) {
  const editing = state.editing === item.id;
  const title = h('input', { dir: 'auto', value: (item.record && item.record.title) || item.text });
  const due = h('input', { type: 'date', value: (item.record && item.record.due) || '' });
  const later = item.later || [];
  const latest = later[later.length - 1];
  return h('div', { class: 'card' },
    latest && h('p', { class: 'warn' }, [t(latest.state), latest.lines[0].day].filter(Boolean).join(' · ')),
    p(item.text, latest && latest.state === 'cancelled' ? 'gone' : ''),
    item.record_id && latest && (later.length > (item.told || 0)
      ? h('div', { class: 'effect' }, p(t('inProject')), button(t('tellProject'), () => run(t('tellProject'), () => decide(item, 'update')), true))
      : p(t('told'), 'muted')),
    (item.side || item.status) && p([item.side && t(item.side), item.status && t(item.status)].filter(Boolean).join(' · '), 'muted'),
    (item.effects || []).map((e) => h('div', { class: 'effect', dir: 'auto' }, h('strong', {}, t(e.type)), p(e.text), e.basis && p(e.basis, 'muted'))),
    (item.later || []).map((n) => h('div', { class: 'effect' }, h('strong', {}, t(n.state)), p(n.text), n.check && p(t('check_number'), 'warn'), sentences(n.lines))),
    sentences(item.lines),
    (item.warnings || []).map((w) => p(t(w), 'warn')),
    item.decision ? p(t(item.decision), 'muted')
      : editing ? [h('label', {}, t('title'), title), h('label', {}, t('due'), due),
        h('div', { class: 'row' }, button(t('save'), () => run(t('save'), () => decide(item, 'add', { title: title.value, due: due.value })), true))]
        : h('div', { class: 'row' },
          button(t('add'), () => { state.editing = item.id; render(); }, true),
          button(t('reject'), () => run(t('reject'), () => decide(item, 'reject')))));
}

// The copy holds each line with the sentence that supports it.
function report(view) {
  const rows = [t('unconfirmed'), view.subject];
  for (const n of view.overview) rows.push(n.text);
  for (const item of view.items.filter((x) => x.decision !== 'rejected')) {
    rows.push('', '• ' + item.text);
    for (const e of item.effects || []) rows.push('  ' + t(e.type) + ': ' + e.text);
    for (const n of item.later || []) rows.push('  ' + [n.lines[0].day, t(n.state)].filter(Boolean).join(' ') + ': ' + n.text);
    for (const l of item.lines) rows.push('  "' + l.text + '" (' + [l.from, l.date].filter(Boolean).join(', ') + ')');
    for (const w of item.warnings || []) rows.push('  ! ' + t(w));
  }
  return rows.join('\n');
}

async function copy() {
  const plain = report(state.view);
  const box = h('div', { dir: state.lang === 'ar' ? 'rtl' : 'ltr' }, plain.split('\n').map((line) => h('p', { dir: 'auto' }, line || '\u00a0')));
  const html = new XMLSerializer().serializeToString(box);
  await navigator.clipboard.write([new ClipboardItem({ 'text/plain': new Blob([plain], { type: 'text/plain' }), 'text/html': new Blob([html], { type: 'text/html' }) })]);
  state.info = [t('copied')];
}

function results(view) {
  const out = [p(t('unconfirmed'), 'muted'), view.subject && h('h2', { dir: 'auto' }, view.subject)];
  if (view.unread) out.push(p(t('unread', { n: view.unread }), 'warn'));
  if (view.removed) out.push(p(t('removed', { n: view.removed }), 'muted'));
  if (view.overview.length) out.push(h('h2', {}, t('overview')), view.overview.map((n) => p(n.text)));
  const urgent = view.items.filter((x) => (x.effects || []).length);
  if (urgent.length) out.push(h('h2', {}, t('attention')), urgent.map(itemCard));
  for (const kind of ['decision', 'action', 'date', 'money', 'question', 'risk']) {
    const items = view.items.filter((x) => x.kind === kind && !(x.effects || []).length);
    if (items.length) out.push(h('h2', {}, t(kind)), items.map(itemCard));
  }
  if (!view.items.length && view.thread_id) out.push(p(t('empty')));
  const events = timeline(view.items);
  if (events.length > 1) {
    out.push(h('details', {}, h('summary', {}, t('timeline')), events.map((e) => h('div', { class: 'quote' },
      h('div', { class: 'muted' }, [e.day || e.line.date, t(e.state)].filter(Boolean).join(' · ')), p(e.text)))));
  }
  if (view.attachments.length) {
    out.push(h('h2', {}, t('attachments')), p(t('attachHelp'), 'muted'), view.attachments.map((a) => h('div', { class: 'card' },
      p(a.name), a.why && p(a.why, 'muted'),
      a.saved ? p(t('saved'), 'muted') : fileInput('', (file) => run(t('save'), () => attach(file, a.name))))));
  }
  if (view.suspicious.length) out.push(p(t('suspicious'), 'warn'), sentences(view.suspicious));
  if (view.thread_id) {
    const question = h('textarea', { rows: 2, dir: 'auto' });
    question.value = state.question || '';
    question.addEventListener('input', () => { state.question = question.value; });
    out.push(h('h2', {}, t('ask')), question, h('div', { class: 'row' }, button(t('askButton'), () => run(t('working'), async () => {
      await checkPm();
      state.answer = await call('/ext/mail/ask', { project_id: state.project, thread_id: view.thread_id, question: question.value });
    }))));
    if (state.answer) out.push(h('div', { class: 'card' }, p(state.answer.answer || t('noAnswer')), sentences(state.answer.lines)));
    out.push(h('div', { class: 'row' },
      button(t('copy'), () => run(t('copy'), copy)),
      button(t('forget'), () => run(t('forget'), async () => {
        await checkPm();
        await call('/ext/mail/forget', { project_id: state.project, thread_id: view.thread_id });
        state.view = null;
        state.info = [];
      }))));
  }
  return out;
}

function render() {
  document.documentElement.lang = state.lang;
  document.documentElement.dir = state.lang === 'ar' ? 'rtl' : 'ltr';
  const app = document.getElementById('app');
  const language = button(t('language'), () => { state.lang = state.lang === 'ar' ? 'en' : 'ar'; chrome.storage.local.set({ lang: state.lang }); render(); });
  const status = [state.busy && p(state.busy, 'status'), state.error && p(state.error, 'status warn')];
  if (!state.token) {
    const code = h('input', { dir: 'ltr', autocomplete: 'off', placeholder: t('code') });
    app.replaceChildren(h('div', { class: 'row' }, language), h('h2', {}, t('connectTitle')), p(t('connectHelp')), code,
      h('div', { class: 'row' }, button(t('connect'), () => run(t('connect'), () => connect(code.value)), true)), ...status.filter(Boolean));
    return;
  }
  const select = h('select', { dir: 'auto', disabled: !!state.busy, onchange: (e) => {
    state.project = Number(e.target.value);
    state.view = null;
    state.info = [];
    chrome.storage.local.set({ project: state.project });
    render();
  } }, state.projects.map((x) => h('option', { value: x.id, selected: x.id === state.project }, x.name)));
  const pasted = h('textarea', { rows: 3, dir: 'auto', placeholder: t('pasted') });
  pasted.value = state.pasted || '';
  pasted.addEventListener('input', () => { state.pasted = pasted.value; });
  app.replaceChildren(...[
    h('div', { class: 'row' }, language, button(t('disconnect'), () => run(t('disconnect'), async () => {
      state.token = '';
      state.view = null;
      await chrome.storage.local.remove('token');
    }))),
    h('label', {}, t('project'), select),
    h('div', { class: 'row' }, button(t('summarise'), () => run(t('reading'), () => summarisePage(false)), true),
      button(t('useSelection'), () => run(t('reading'), () => summarisePage(true)))),
    h('details', { open: !!state.pasted }, h('summary', {}, t('pasted')), pasted,
      h('div', { class: 'row' }, button(t('usePasted'), () => run(t('working'), () => summarise(textThread(pasted.value))))),
      h('div', { class: 'drop' }, p(t('eml'), 'muted'), fileInput('.eml,message/rfc822', (file) => run(t('working'), () => summariseFile(file))))),
    p(t('notice'), 'muted'),
    ...status,
    ...state.info.map((line) => p(line, 'status')),
    ...(state.view ? results(state.view).flat() : []),
  ].flat().filter(Boolean));
}

chrome.storage.local.get(['port', 'token', 'project', 'lang']).then((saved) => {
  Object.assign(state, { port: saved.port || '', token: saved.token || '', project: saved.project || 0, lang: saved.lang || state.lang });
  render();
  if (state.token) run('…', loadProjects);
});

// An e-mail file can be dropped anywhere on the panel.
document.addEventListener('dragover', (e) => e.preventDefault());
document.addEventListener('drop', (e) => {
  e.preventDefault();
  const file = e.dataTransfer.files[0];
  if (file && state.token && file.name.toLowerCase().endsWith('.eml')) run('…', () => summariseFile(file));
});
