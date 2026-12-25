'use strict';
// "Start from the contract": choose documents, see the cost limit, watch the
// reading, then review every item before it becomes a record.

const SETUP_GROUPS = ['parties', 'terms', 'dates', 'deliverables', 'payments', 'duties', 'assumptions'];

const setupItemTitle = (it) => it.fields.title || it.fields.term_key || it.key;

function setupValue(it) {
  const f = it.fields;
  const parts = [];
  if (f.value) parts.push(h('bdi', null, [f.value, f.unit].filter(Boolean).join(' ')));
  if (f.amount) parts.push(money(f.amount, f.currency));
  if (it.percent) parts.push(h('bdi', { dir: 'ltr' }, it.percent + '%'));
  if (it.computed_date) parts.push(h('span', null, isoDate(it.computed_date)));
  if (f.due && f.due !== it.computed_date) parts.push(h('span', null, t('f_due'), ' ', isoDate(f.due)));
  if (f.done_on) parts.push(h('span', null, t('f_done_on'), ' ', isoDate(f.done_on)));
  if (it.group === 'parties' && it.party) parts.push(user('bdi', it.party));
  if (it.group === 'duties' && it.party) parts.push(user('bdi', it.party));
  if (f.owner) parts.push(h('span', null, t('owner'), ': ', user('bdi', f.owner)));
  if (f.extra?.damages) parts.push(h('span', { class: 'flag' }, t('f_damages')));
  if (!parts.length && f.body) parts.push(user('bdi', f.body));
  return parts.map((x) => h('div', null, x));
}

function setupHow(it) {
  if (it.calculation) return h('bdi', { dir: 'ltr' }, it.calculation);
  if (it.rule) return h('span', null, `${it.rule.n} ${t('u_' + it.rule.unit)} ${t(it.rule.dir)} `, user('bdi', it.waiting_for || it.rule.after));
  return '';
}

function setupState(it) {
  if (it.decision === 'recorded') return [badge('ready', t('alreadyRecorded'))];
  if (it.decision === 'accepted') return [badge('done', t('s_accepted'))];
  if (it.decision === 'rejected') return [badge('', t('s_rejected'))];
  const out = [];
  if (it.state === 'waiting') out.push(h('div', null, t('waitingFor'), ' ', user('bdi', it.waiting_for)));
  else if (it.state === 'no_date') out.push(h('div', null, t('noDateInContract')));
  else if (it.state === 'provisional') out.push(h('div', null, h('span', { class: 'flag' }, t('provisional')), ' ', user('bdi', it.waiting_for)));
  else if (it.state === 'conflict') out.push(h('div', null, badge('red', t('conflict'))));
  for (const w of it.warnings || []) {
    out.push(h('div', null, h('span', { class: 'flag' }, t('w_' + w.code)), w.detail && w.code !== 'conflict' ? [' ', user('bdi', w.detail)] : null));
  }
  if (it.changed_by) out.push(user('div', it.changed_by, { class: 'small' }));
  return out.length ? out : [badge('ready', t('readyToAccept'))];
}

async function viewSetup(view, p) {
  const base = `/api/projects/${p.id}`;
  const box = h('div');
  const uploadNote = h('div', { role: 'status' });
  let timers = [];
  view.cleanup(() => timers.forEach(clearTimeout));
  const later = (fn, ms) => timers.push(setTimeout(() => { if (view.alive()) Promise.resolve(fn()).catch((e) => toast(e.message, true)); }, ms));
  const stopTimers = () => { timers.forEach(clearTimeout); timers = []; };

  async function latest() {
    stopTimers();
    const { run: current } = await api('GET', `${base}/setup`);
    if (!view.alive()) return;
    if (!current) return choose();
    if (current.state === 'running') return progress(current);
    return review(current);
  }

  async function choose(selected) {
    stopTimers();
    const data = await api('GET', `${base}/documents`);
    if (!view.alive()) return;
    const docs = data.documents.filter((d) => d.status !== 'excluded' && d.status !== 'missing');
    const ready = docs.filter((d) => d.status === 'ready' || d.status === 'needs_ocr');
    const chosen = selected || new Set(ready.filter((d) => d.current !== false && ['contract', 'amendment'].includes(d.type)).map((d) => d.id));
    const estimate = h('div', { role: 'status' });
    const filter = h('input', { type: 'search', dir: 'auto', placeholder: t('filterDocs'), 'aria-label': t('filterDocs') });
    const listBox = h('div', { class: 'choices' });
    // Contracts and amendments first; a project may hold thousands of files.
    const order = (d) => ['contract', 'amendment', 'minutes', 'scope'].indexOf(d.type) + 1 || 9;
    const sorted = [...ready].sort((a, b) => order(a) - order(b));
    const fill = () => {
      const q = filter.value.trim().toLowerCase();
      const match = sorted.filter((d) => !q || (d.title + ' ' + d.rel_path).toLowerCase().includes(q));
      listBox.replaceChildren(...match.slice(0, 60).map((d) => h('label', { class: 'check' },
        h('input', { type: 'checkbox', checked: chosen.has(d.id), onchange: (e) => { if (e.target.checked) chosen.add(d.id); else chosen.delete(d.id); estimate.replaceChildren(); } }),
        user('span', d.title), h('span', { class: 'muted small' }, t('dt_' + (d.type || 'unknown'))))),
      match.length > 60 ? h('p', { class: 'muted small' }, t('showingFirst', { n: 60, total: match.length })) : '');
    };
    filter.addEventListener('input', fill);
    fill();
    const measure = btn(t('checkSize'), async () => {
      if (!chosen.size) { toast(t('chooseOne'), true); return; }
      const ids = [...chosen];
      const e = await api('POST', `${base}/setup/estimate`, { document_ids: ids });
      if (!view.alive()) return;
      estimate.replaceChildren(h('div', { class: 'excerpt' },
        h('p', null, t('estimate', { all: e.characters.toLocaleString('en'), send: e.send_characters.toLocaleString('en'), usd: e.budget_usd })),
        h('p', { class: 'muted small' }, t('estimateTime')),
        e.unread?.length ? h('p', null, t('willNotRead', { n: e.unread.length })) : null,
        e.looks_unsigned ? h('p', null, h('span', { class: 'flag' }, t('w_looks_unsigned'))) : null,
        btn(t('layOut'), async () => {
          const started = await api('POST', `${base}/setup`, { document_ids: ids });
          if (view.alive()) await progress(started);
        }, 'primary')));
    });
    const picker = h('input', { type: 'file', multiple: '', class: 'vh', id: 'setupFiles', tabindex: '-1', onchange: (e) => run(null, () => upload(e.target.files)) });
    const external = p.docs_dir.replace(/\\/g, '/') !== p.root_dir.replace(/\\/g, '/') + '/docs';
    const pending = docs.length - ready.length;
    box.replaceChildren(panel(t('chooseContract'),
      h('p', null, t('chooseContractHint')),
      external ? h('p', { class: 'muted' }, t('externalDocs')) : h('p', null, h('button', { type: 'button', onclick: () => picker.click() }, t('chooseFiles')), picker),
      pending ? h('p', { class: 'muted' }, t('stillReading', { n: pending })) : null,
      ready.length ? [filter, listBox] : (pending ? null : empty('noDocuments')),
      h('div', { class: 'row' }, ready.length ? measure : null, h('a', { class: 'button', href: `#/p/${p.id}/today` }, t('skip_'))),
      estimate));
    if (pending) later(() => choose(chosen.size ? chosen : undefined), 1500);
  }

  async function upload(files) {
    if (!files.length) return;
    const body = new FormData();
    for (const f of files) body.append('file', f, f.name);
    uploadNote.replaceChildren(t('uploading'));
    let res;
    try {
      res = await fetch(`${base}/documents`, { method: 'POST', body });
    } catch {
      throw new Error(t('errNetwork'));
    } finally {
      uploadNote.replaceChildren();
    }
    const data = await res.json();
    if (!res.ok) throw new Error(data.error?.message || t('errNetwork'));
    for (const r of data.rejected) toast(t('notAdded', { name: r.name, why: r.reason }), true);
    if (view.alive()) await choose();
  }

  function progress(current) {
    stopTimers();
    state.setupStart = state.setupStart || {};
    // A second reading of the same run is timed from when this page first saw it.
    const key = current.session_id || current.id;
    if (!state.setupStart[key]) state.setupStart[key] = current.cost_usd || current.read_more ? Date.now() : Date.parse(current.created_at) || Date.now();
    const elapsed = h('strong');
    const note = h('p', { role: 'status' }, t('readingContract'));
    const tick = () => {
      const sec = Math.max(0, Math.round((Date.now() - state.setupStart[key]) / 1000));
      elapsed.textContent = `${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, '0')}`;
      later(tick, 1000);
    };
    const poll = async () => {
      const got = await api('GET', `${base}/setup/${current.id}`);
      const { items } = await api('GET', `${base}/setup/${current.id}/items`);
      if (!view.alive()) return;
      if (got.state !== 'running') { stopTimers(); return review(got); }
      note.textContent = t('progressNote', { items: items.length, left: got.unread.length, usd: got.cost_usd.toFixed(2), limit: got.budget_usd });
      later(poll, 2500);
    };
    box.replaceChildren(panel(t('readingTitle'), h('p', null, t('elapsed'), ' ', elapsed), h('progress', { 'aria-label': t('readingTitle') }), note,
      h('p', { class: 'muted' }, t('mayLeave')), h('a', { class: 'button', href: `#/p/${p.id}/today` }, t('leave'))));
    tick();
    later(poll, 1000);
  }

  async function review(current) {
    stopTimers();
    let { items } = await api('GET', `${base}/setup/${current.id}/items`);
    if (!view.alive()) return;
    const content = h('div');
    const decide = async (body) => {
      ({ items } = await api('POST', `${base}/setup/${current.id}/decide`, body));
      if (view.alive()) draw();
    };
    const openClause = async (ref, quote, opener) => {
      const c = await api('GET', `${base}/setup/${current.id}/clauses/${ref}`);
      showSource({ ref: c.ref, project_id: p.id, title: c.title, locator: `${t('clause')} ${c.number} ${c.heading}`, text: c.text, quote }, opener);
    };
    const clauseButton = (ref, number, quote) => h('button', { type: 'button', class: 'link', onclick: (e) => run(e.currentTarget, () => openClause(ref, quote, e.target)) },
      `${t('clause')} ${number || '?'}`);

    const editDialog = (it) => {
      const dialog = $('dialog');
      const f = it.fields;
      const fields = {
        title: h('input', { dir: 'auto', required: '', value: f.title || '' }),
        baseline: h('input', { type: 'date', value: f.baseline || it.computed_date || '' }),
        due: h('input', { type: 'date', value: f.due || '' }),
        value: h('input', { dir: 'auto', value: f.value || '' }),
        amount: h('input', { dir: 'ltr', inputmode: 'decimal', value: f.amount || '' }),
        owner: h('input', { dir: 'auto', value: f.owner || '' }),
        side: select([['', t('unknown')], ['us', t('side_us')], ['them', t('side_them')], ['other', t('side_other')]], f.side || ''),
      };
      const names = { parties: ['title'], terms: ['title', 'value', 'amount'], dates: ['title', 'baseline', 'due'], deliverables: ['title', 'baseline', 'owner'],
        payments: ['title', 'amount', 'baseline'], duties: ['title', 'baseline', 'owner', 'side'], assumptions: ['title', 'owner'] }[it.group];
      const before = Object.fromEntries(Object.entries(fields).map(([k, v]) => [k, v.value]));
      const save = h('button', { type: 'submit', class: 'primary' }, t('saveAccept'));
      dialog.replaceChildren(h('form', { onsubmit: (e) => {
        e.preventDefault();
        run(save, async () => {
          const changed = Object.fromEntries(names.filter((n) => fields[n].value !== before[n] || n === 'owner' && fields[n].value).map((n) => [n, fields[n].value.trim()]));
          await decide({ action: 'edit', item_id: it.id, fields: changed });
          dialog.close();
        });
      } }, h('h2', null, t('edit')), names.map((n) => field(t(n === 'title' ? 'title' : 'f_' + n), fields[n])),
      user('p', it.quote, { class: 'excerpt' }),
      h('div', { class: 'row' }, save, h('button', { type: 'button', onclick: () => dialog.close() }, t('cancel')))));
      dialog.setAttribute('aria-label', t('edit'));
      dialog.showModal();
    };

    const row = (it) => [
      h('td', null, user('div', setupItemTitle(it)),
        (it.alternatives || []).length ? h('ul', { class: 'small muted' }, it.alternatives.map((a) => h('li', null, clauseButton(a.ref, a.clause, a.quote), ' ', user('bdi', a.title), ': ', user('bdi', a.fields.value || a.fields.amount || a.percent || a.quote)))) : null),
      h('td', null, setupValue(it)),
      h('td', { class: 'small' }, setupHow(it)),
      h('td', { class: 'nowrap' }, clauseButton(it.ref, it.clause, it.quote)),
      h('td', { class: 'small' }, setupState(it)),
      h('td', null, it.decision === 'pending' ? h('div', { class: 'row' }, btn(t('accept'), () => decide({ action: 'accept', item_id: it.id })),
        btn(t('edit'), () => editDialog(it)), btn(t('reject'), () => decide({ action: 'reject', item_id: it.id })))
        : it.record_id ? openRecord(p, it.record_id, t('open')) : ''),
    ];

    let asking = false;
    const draw = () => {
      const project = state.projects.find((x) => x.id === p.id) || p;
      const shown = items.filter((it) => it.state !== 'superseded' || it.decision === 'recorded');
      const parties = [...new Set(items.filter((it) => it.group === 'parties').map((it) => it.party).filter(Boolean))];
      const unread = current.unread || [];
      const notes = [
        h('p', { class: 'muted' }, t('notLegal')),
        current.looks_unsigned ? h('p', { class: 'flag' }, t('unsignedBanner')) : null,
        current.state === 'budget' ? h('p', { class: 'late' }, t('stoppedBudget')) : null,
        current.state === 'error' ? h('p', { class: 'late' }, t('stoppedError'), ' ', current.error === 'setup_empty_batch' ? t('emptyBatch') : user('bdi', turnError(current.error) === t('e_internal') ? current.error : turnError(current.error))) : null,
      ];
      const again = h('div', { class: 'row' }, btn(t('runAgain'), () => choose()));
      const unreadPanel = () => {
        if (!unread.length) return null;
        const picked = new Set();
        return panel(t('unreadTitle', { n: unread.length }), h('p', null, t('notFullyRead')),
          h('div', { class: 'choices' }, unread.slice(0, 200).map((c) => h('label', { class: 'check' },
            h('input', { type: 'checkbox', onchange: (e) => { if (e.target.checked) picked.add(c.ref); else picked.delete(c.ref); } }),
            user('span', `${c.title} · ${c.number} ${c.heading}`)))),
          btn(t('readThese'), async () => {
            const next = await api('POST', `${base}/setup/${current.id}/read-more`, { refs: [...picked] });
            next.read_more = true;
            if (view.alive()) await progress(next);
          }));
      };
      if (!project.our_party || asking) {
        const other = h('input', { dir: 'auto', 'aria-label': t('otherParty'), placeholder: t('otherParty'), value: project.our_party || '' });
        const answer = async (name) => {
          if (!name.trim()) return;
          await api('POST', `${base}/setup/${current.id}/decide`, { action: 'party', our_party: name.trim() });
          await loadProjects();
          asking = false;
          if (view.alive()) await review(current);
        };
        content.replaceChildren(...notes.filter(Boolean), panel(t('whichParty'), h('p', null, t('whichPartyHint')),
          h('div', { class: 'row' }, parties.map((x) => btn(x, () => answer(x)))),
          h('div', { class: 'row' }, other, btn(t('useThis'), () => answer(other.value), 'primary'))), unreadPanel() || '', again);
        return;
      }
      const clean = items.filter((it) => it.decision === 'pending' && it.state !== 'superseded' && !(it.warnings || []).length);
      const open = items.filter((it) => it.decision === 'pending' && it.state !== 'superseded');
      content.replaceChildren(...[
        ...notes,
        h('div', { class: 'row' }, h('span', null, t('weAre'), ' ', user('strong', project.our_party)),
          h('button', { type: 'button', class: 'link', onclick: () => { asking = true; draw(); } }, t('change')),
          h('span', { class: 'muted' }, t('toDecide', { n: open.length })),
          clean.length ? btn(t('acceptAll', { n: clean.length }), () => decide({ action: 'accept_all' }), 'primary') : null),
        items.length ? null : panel(null, empty('nothingFound')),
        ...SETUP_GROUPS.map((g) => {
          const list = shown.filter((it) => it.group === g);
          return list.length ? panel(`${t('g_' + g)} (${list.length})`, table([t('item'), t('valueDate'), t('howComputed'), t('clause'), t('status'), t('actions')], list.map(row))) : null;
        }),
        unreadPanel(), again,
      ].filter(Boolean));
    };
    box.replaceChildren(content);
    draw();
  }

  view.show(h('div', { class: 'head' }, h('h1', null, t('startFromContract'), ': ', h('bdi', null, p.name))), uploadNote, box);
  const waiting = state.pendingFiles;
  state.pendingFiles = null;
  if (waiting && waiting.id === p.id) await upload(waiting.files);
  else await latest();
}
