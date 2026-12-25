'use strict';
// Records: the table, the form of each type, date previews and history.
// Loaded before app.js; nothing here runs until a view asks for it.

const KINDS = ['task', 'milestone', 'deliverable', 'obligation', 'payment', 'risk', 'issue', 'change', 'decision', 'term', 'assumption', 'dependency', 'meeting', 'stakeholder'];
const STATUSES = {
  task: ['todo', 'in_progress', 'blocked', 'done', 'cancelled'], risk: ['open', 'mitigating', 'closed'], issue: ['open', 'in_progress', 'closed'],
  assumption: ['open', 'validated', 'invalid'], dependency: ['open', 'met', 'blocked'], decision: ['proposed', 'approved', 'superseded'],
  milestone: ['planned', 'at_risk', 'done'], meeting: ['planned', 'held', 'cancelled'], change: ['requested', 'accepted', 'rejected', 'implemented'],
  stakeholder: ['active', 'inactive'], payment: ['planned', 'invoiced', 'approved', 'paid', 'disputed'],
  obligation: ['open', 'met', 'missed', 'waived'], term: ['active', 'superseded'], deliverable: ['planned', 'submitted', 'approved', 'rejected'],
};
const CLOSED = {
  task: ['done', 'cancelled'], risk: ['closed'], issue: ['closed'], assumption: ['validated', 'invalid'], dependency: ['met'],
  decision: ['approved', 'superseded'], milestone: ['done'], meeting: ['held', 'cancelled'], change: ['rejected', 'implemented'],
  stakeholder: ['inactive'], payment: ['paid'], obligation: ['met', 'missed', 'waived'], term: ['superseded'], deliverable: ['approved'],
};
// What each type asks for. The second list is folded away.
const FIELDS = {
  task: [['owner', 'due', 'priority'], []],
  milestone: [['baseline', 'due', 'owner', 'damages'], ['rule', 'clause']],
  deliverable: [['baseline', 'due', 'owner'], ['clause']],
  obligation: [['side', 'baseline', 'due', 'loses_right', 'owner'], ['notice_days', 'repeat', 'rule', 'clause']],
  payment: [['amount', 'currency', 'direction', 'due', 'trigger', 'invoiced_on'], ['baseline', 'rule', 'clause', 'owner']],
  term: [['term_key', 'value', 'unit'], ['amount', 'currency', 'clause']],
  change: [['owner', 'signed_on', 'work_started'], ['days_effect', 'amount', 'currency', 'due']],
  risk: [['owner', 'probability', 'impact', 'response'], ['reviewed_on', 'due', 'priority']],
  issue: [['owner', 'priority', 'due'], ['response', 'reviewed_on']],
  decision: [['owner', 'due'], []], assumption: [['owner', 'due'], ['clause']], dependency: [['owner', 'due'], []],
  meeting: [['due', 'owner'], []], stakeholder: [['side'], ['clause']],
};
const TERM_KEYS = ['price', 'ld_amount', 'ld_period', 'ld_cap', 'payment_days', 'warranty_months', 'notice_method'];
const DATED = ['milestone', 'deliverable', 'obligation', 'payment'];
const filters = { kind: '', status: 'open', q: '' };

const isClosed = (kind, status) => (CLOSED[kind] || []).includes(status);
const effective = (r) => r.due || r.baseline || '';
const isoDate = (d) => h('bdi', { dir: 'ltr' }, d);

// The date of a record as the app reads it: the forecast, else the contract date.
function dateCell(r) {
  const d = effective(r);
  const late = d && !isClosed(r.kind, r.status) && d < todayISO();
  return h('td', { class: 'nowrap' }, h('span', { class: late ? 'late' : '' }, d ? isoDate(d) : ''),
    DATED.includes(r.kind) && d && !r.due ? h('div', { class: 'muted small' }, t('noForecast')) : null);
}

function warningBadges(r) {
  return (r.warnings || []).map((w) => h('div', null, h('span', { class: 'flag' }, t('w_' + w))));
}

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
    const k = filters.kind;
    const extra = k === 'risk' ? ['score'] : k === 'payment' ? ['amount'] : k === 'term' ? ['value'] : k === 'obligation' ? ['side'] : [];
    const extraCell = (r) => ({
      score: () => num(r.probability * r.impact || ''),
      amount: () => h('td', { class: 'num' }, money(r.amount, r.currency)),
      value: () => user('span', [r.value, r.unit].filter(Boolean).join(' ')),
      side: () => h('td', null, r.side ? t('side_' + r.side) : '', r.loses_right ? h('div', null, h('span', { class: 'flag' }, t('losesRightShort'))) : null),
    });
    list.replaceChildren(records.length ? table(
      [t('title'), ...(k ? [] : [t('kind')]), t('status'), t('owner'), t('date'), ...extra.map((x) => t(x))],
      records.map((r) => [
        h('td', null, h('button', { type: 'button', class: 'link', dir: 'auto', onclick: () => recordDialog(p, r, refresh) }, r.title), warningBadges(r)),
        ...(k ? [] : [t('k_' + r.kind)]),
        badge(r.status, statusName(r.status)), user('span', r.owner), dateCell(r),
        ...extra.map((x) => extraCell(r)[x]()),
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

function money(amount, currency) {
  if (amount === '' || amount === undefined || amount === null) return '';
  const [whole, frac] = String(amount).split('.');
  return h('bdi', { dir: 'ltr' }, whole.replace(/\B(?=(\d{3})+(?!\d))/g, ',') + (frac ? '.' + frac : '') + (currency ? ' ' + currency : ''));
}

function movesList(moves) {
  return h('ul', { class: 'moves' }, moves.map((m) => h('li', null, user('bdi', m.title), ` · ${t('f_' + m.field)}: `,
    isoDate(m.old || t('emptyValue')), ' → ', isoDate(m.new || t('emptyValue')), m.provisional ? ' · ' + t('provisional') : '')));
}

// preset opens the dialog with another status chosen; the date stays empty,
// because an old date is not guessed.
async function recordDialog(p, record, done, preset) {
  const dialog = $('dialog');
  const base = `/api/projects/${p.id}/records`;
  const isNew = !record.id;
  let others = [];
  let history = [];
  await run(null, async () => {
    others = (await api('GET', `${base}?links=1`)).records || [];
    if (!isNew) history = (await api('GET', `${base}/${record.id}/history`)).history || [];
  });
  let extraIn = record.extra || {};
  if (typeof extraIn !== 'object') extraIn = {};
  const kind = select(KINDS.map((k) => [k, t('k_' + k)]), record.kind, isNew ? {} : { disabled: true });
  const title = h('input', { required: '', dir: 'auto', value: record.title || '', maxlength: '500' });
  const status = h('select');
  const body = h('textarea', { rows: '4', dir: 'auto' });
  body.value = record.body || '';
  const text = (v, attrs) => h('input', { dir: 'auto', value: v || '', ...attrs });
  const dateBox = (v) => h('input', { type: 'date', value: v || '' });
  const numberBox = (v) => h('input', { type: 'number', step: '1', value: v ? String(v) : '' });
  const check = (v) => h('input', { type: 'checkbox', checked: !!v });
  const scale = () => [['0', t('unset')], ...[1, 2, 3, 4, 5].map((n) => [String(n), String(n)])];
  const links = others.filter((r) => r.id !== record.id && (r.kind === 'milestone' || r.kind === 'deliverable'));
  // The current link is always an option, or saving would clear it.
  const keep = (options, value) => (value && !options.some(([v]) => v === value) ? [...options, [value, value]] : options);
  const inputs = {
    owner: text(record.owner), baseline: dateBox(record.baseline), due: dateBox(record.due), done_on: dateBox(record.done_on),
    priority: select([['', t('unset')], ['low', t('low')], ['medium', t('medium')], ['high', t('high')]], record.priority || ''),
    side: select([['', t('unknown')], ['us', t('side_us')], ['them', t('side_them')], ['other', t('side_other')]], record.side || ''),
    loses_right: check(record.loses_right), damages: check(extraIn.damages), work_started: check(extraIn.work_started),
    notice_days: numberBox(record.notice_days), amount: text(record.amount, { inputmode: 'decimal', dir: 'ltr' }),
    currency: text(record.currency || (isNew ? p.currency : ''), { dir: 'ltr', maxlength: '10' }),
    direction: select([['in', t('dir_in')], ['out', t('dir_out')]], record.direction || 'in'),
    trigger: select(keep([['', t('none')], ...links.map((r) => [`r:${r.id}`, r.title])], record.trigger), record.trigger || ''),
    invoiced_on: dateBox(record.invoiced_on), signed_on: dateBox(record.signed_on), reviewed_on: dateBox(record.reviewed_on),
    days_effect: numberBox(record.days_effect), response: text(record.response), value: text(record.value), unit: text(record.unit),
    term_key: text(record.term_key, { list: 'termKeys', dir: 'ltr' }), clause: text(record.clause),
    probability: select(scale(), record.probability || 0), impact: select(scale(), record.impact || 0),
  };

  // Repeat: none, weekly, on a day of the month, or on the last weekday.
  const weekdays = [0, 1, 2, 3, 4, 5, 6].map((n) => [String(n), t('wd' + n)]);
  const repeatMode = select(['none', 'weekly', 'monthly_day', 'monthly_last_weekday'].map((m) => [m, t('rep_' + m)]), record.repeat?.mode || 'none');
  const repeatDay = h('input', { type: 'number', min: '1', max: '31', value: String(record.repeat?.day || 1), 'aria-label': t('dayOfMonth') });
  // Sunday is 0: only a record without a repeat starts at Thursday.
  const repeatWeekday = select(weekdays, record.repeat ? record.repeat.weekday ?? 0 : 4, { 'aria-label': t('weekday') });
  const repeatChanged = () => { repeatDay.hidden = repeatMode.value !== 'monthly_day'; repeatWeekday.hidden = repeatMode.value !== 'monthly_last_weekday'; };
  repeatMode.addEventListener('change', repeatChanged);
  repeatChanged();

  // Date rule: so many days, weeks or months after or before a record or a date.
  const rule = record.date_rule;
  const ruleSources = others.filter((r) => r.id !== record.id && DATED.includes(r.kind));
  const after = rule?.after || '';
  const ruleBase = select(keep([['', t('none')], ['date', t('aDate')], ...ruleSources.map((r) => [`r:${r.id}`, r.title]),
    ...(after.startsWith('event:') ? [[after, after.slice(6)]] : [])], /^\d{4}-/.test(after) ? '' : after), /^\d{4}-/.test(after) ? 'date' : after, { 'aria-label': t('ruleBase') });
  const ruleDateBox = h('input', { type: 'date', value: /^\d{4}-/.test(after) ? after : '', 'aria-label': t('aDate') });
  const ruleN = h('input', { type: 'number', min: '0', value: String(rule?.n ?? 14), 'aria-label': t('ruleCount') });
  const ruleUnit = select(['calendar', 'business', 'week', 'month'].map((u) => [u, t('u_' + u)]), rule?.unit || 'calendar', { 'aria-label': t('ruleUnit') });
  const ruleDir = select([['after', t('after')], ['before', t('before')]], rule?.dir || 'after', { 'aria-label': t('ruleDir') });
  const ruleChanged = () => { for (const x of [ruleN, ruleUnit, ruleDir]) x.hidden = !ruleBase.value; ruleDateBox.hidden = ruleBase.value !== 'date'; };
  ruleBase.addEventListener('change', ruleChanged);
  ruleChanged();

  // A contract date may only move because of an accepted change.
  const changes = others.filter((r) => r.kind === 'change' && (r.status === 'accepted' || r.status === 'implemented'));
  const source = select([['', t('choose')], ...changes.map((r) => [`r:${r.id}`, r.title])], '');
  const sourceField = field(t('baselineSource'), source, h('small', { class: 'muted' }, t('baselineHint')));
  sourceField.hidden = true;
  // Typing a contract date or changing the rule that gives it both need a source.
  const moving = () => { sourceField.hidden = !record.baseline; };
  inputs.baseline.addEventListener('input', () => { sourceField.hidden = !record.baseline || inputs.baseline.value === record.baseline; });
  for (const x of [ruleBase, ruleN, ruleUnit, ruleDir, ruleDateBox]) x.addEventListener('change', moving);

  const control = (name) => {
    if (name === 'repeat') return h('fieldset', { class: 'row' }, h('legend', null, t('f_repeat')), repeatMode, repeatDay, repeatWeekday);
    if (name === 'rule') return h('fieldset', { class: 'row' }, h('legend', null, t('f_rule')), ruleN, ruleUnit, ruleDir, ruleBase, ruleDateBox);
    if (name === 'loses_right' || name === 'damages' || name === 'work_started') return h('label', { class: 'check' }, inputs[name], t('f_' + name));
    return field(t('f_' + name), inputs[name], name === 'baseline' ? sourceField : null);
  };

  const main = h('div', { class: 'fields' });
  const more = h('div', { class: 'fields' });
  const folded = h('details', null, h('summary', null, t('moreFields')), more);
  const doneField = field(t('f_done_on'), inputs.done_on);
  const statusChanged = () => {
    const closed = isClosed(kind.value, status.value);
    doneField.hidden = !closed || kind.value === 'term' || kind.value === 'stakeholder';
    // Asked when closing, today suggested. An old record is not guessed.
    if (closed && !doneField.hidden && !inputs.done_on.value && status.value !== record.status && status.value !== 'cancelled' && status.value !== 'rejected') inputs.done_on.value = todayISO();
  };
  const kindChanged = () => {
    const options = STATUSES[kind.value];
    status.replaceChildren(...options.map((s) => h('option', { value: s }, statusName(s))));
    status.value = options.includes(record.status) ? record.status : options[0];
    const [shown, hidden] = FIELDS[kind.value];
    main.replaceChildren(...shown.map(control));
    more.replaceChildren(...hidden.map(control), field(t('details'), body));
    folded.hidden = false;
    statusChanged();
  };
  kind.addEventListener('change', kindChanged);
  status.addEventListener('change', statusChanged);
  kindChanged();
  if (preset) {
    status.value = preset;
    statusChanged();
    inputs.done_on.value = '';
  }

  const values = () => {
    const names = [...FIELDS[kind.value][0], ...FIELDS[kind.value][1]];
    const data = { title: title.value.trim(), status: status.value, body: body.value };
    const extra = { ...extraIn };
    for (const name of names) {
      if (name === 'repeat') {
        data.repeat = { mode: repeatMode.value };
        if (repeatMode.value === 'monthly_day') data.repeat.day = Number(repeatDay.value);
        if (repeatMode.value === 'monthly_last_weekday') data.repeat.weekday = Number(repeatWeekday.value);
      } else if (name === 'rule') {
        const from = ruleBase.value === 'date' ? ruleDateBox.value : ruleBase.value;
        data.date_rule = from ? { after: from, n: Number(ruleN.value), unit: ruleUnit.value, dir: ruleDir.value } : {};
      } else if (name === 'damages' || name === 'work_started') {
        if (inputs[name].checked !== !!extraIn[name]) data.extra = Object.assign(extra, { [name]: inputs[name].checked });
      } else if (name === 'loses_right') data.loses_right = inputs[name].checked;
      else if (['notice_days', 'days_effect', 'probability', 'impact'].includes(name)) data[name] = Number(inputs[name].value) || 0;
      else data[name] = inputs[name].value.trim();
    }
    if (!doneField.hidden) data.done_on = inputs.done_on.value;
    if (!sourceField.hidden && source.value) data.baseline_source = source.value;
    return data;
  };
  // Only what the user changed is sent, so nothing else can move a date.
  const changed = (data) => {
    const before = {
      repeat: record.repeat ? { mode: record.repeat.mode, ...(record.repeat.mode === 'monthly_day' ? { day: record.repeat.day } : {}), ...(record.repeat.mode === 'monthly_last_weekday' ? { weekday: record.repeat.weekday || 0 } : {}) } : { mode: 'none' },
      date_rule: record.date_rule ? { after: record.date_rule.after, n: record.date_rule.n, unit: record.date_rule.unit, dir: record.date_rule.dir } : {},
      direction: record.direction || 'in',
    };
    return Object.fromEntries(Object.entries(data).filter(([k, v]) => {
      const old = k in before ? before[k] : record[k] ?? (typeof v === 'number' ? 0 : typeof v === 'boolean' ? false : '');
      return k === 'extra' || k === 'baseline_source' || JSON.stringify(v) !== JSON.stringify(old);
    }));
  };

  const finish = async () => {
    dialog.close();
    toast(t('saved'));
    if (done) await done();
  };
  const confirmBox = h('div', { role: 'alert' });
  const submit = async () => {
    confirmBox.replaceChildren();
    const data = values();
    if (isNew) {
      const fresh = Object.fromEntries(Object.entries(data).filter(([k, v]) => v !== '' && v !== 0 && v !== false && !(k === 'repeat' && v.mode === 'none') && !(k === 'date_rule' && !v.after)));
      await api('POST', base, { kind: kind.value, ...fresh });
      return finish();
    }
    const patch = changed(data);
    if (!Object.keys(patch).length) return finish();
    const preview = await api('POST', `${base}/${record.id}/dates/preview`, patch);
    if (!preview.moves?.length) {
      await api('PATCH', `${base}/${record.id}`, patch);
      return finish();
    }
    confirmBox.replaceChildren(h('div', { class: 'excerpt' }, h('strong', null, t('datesWillMove', { n: preview.moves.length })), movesList(preview.moves),
      btn(t('confirmMoves'), async () => {
        await api('POST', `${base}/${record.id}/dates/apply`, { fields: patch, token: preview.token });
        await finish();
      }, 'primary')));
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
  const past = history.length ? h('details', null, h('summary', null, t('history', { n: history.length })),
    table([t('date'), t('field'), t('before_'), t('after_')], history.map((x) => [
      isoDate(x.changed_at.slice(0, 10)), t('f_' + x.field),
      user('span', x.field === 'status' && x.old ? statusName(x.old) : x.old), user('span', x.field === 'status' ? statusName(x.new) : x.new),
    ]))) : null;
  const save = h('button', { type: 'submit', class: 'primary' }, t('save'));
  dialog.replaceChildren(h('form', { onsubmit: (e) => { e.preventDefault(); run(save, submit); } },
    h('h2', null, t(isNew ? 'newRecord' : 'editRecord')),
    warningBadges(record),
    field(t('kind'), kind), field(t('title'), title),
    h('div', { class: 'row' }, field(t('status'), status), doneField),
    main, folded, h('datalist', { id: 'termKeys' }, TERM_KEYS.map((k) => h('option', { value: k }))),
    sourceList(p.id, record.sources), past, confirmBox,
    h('div', { class: 'row' }, save, h('button', { type: 'button', onclick: () => dialog.close() }, t('cancel')), remove)));
  // The source panel would be hidden behind the dialog.
  dialog.querySelectorAll('.link').forEach((b) => b.addEventListener('click', () => dialog.close()));
  dialog.setAttribute('aria-label', t(isNew ? 'newRecord' : 'editRecord'));
  dialog.showModal();
}
