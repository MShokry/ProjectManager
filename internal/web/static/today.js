'use strict';
// Today, in the order of section 7.1. It needs no agent; empty blocks are hidden.

function whenText(days) {
  if (days === null || days === undefined) return '';
  if (days === 0) return t('todayWord');
  return days > 0 ? t('inDays', { n: days }) : t('daysLate', { n: -days });
}

function reasonText(r) {
  return t('why_' + r.code, { n: r.days });
}

async function viewToday(view, p) {
  const data = await api('GET', `/api/projects/${p.id}/today`);
  const s = data.summary;
  const charts = data.charts || { milestones: { show: false, rows: [] }, payments: [] };
  const rows = (items, ...extra) => table([t('title'), t('owner'), t('date'), t('when'), ...extra.map((x) => x.head)],
    items.map((i) => [
      h('td', null, recordLink(p, i.record), i.record.loses_right ? h('div', null, h('span', { class: 'flag' }, t('losesRightShort'))) : null),
      user('span', i.record.owner), h('td', { class: 'nowrap' }, i.date ? isoDate(i.date) : '', i.expected ? h('div', { class: 'muted small' }, t('pay_expected')) : null,
        i.promise ? h('div', { class: 'muted small' }, t('promised'), ' ', isoDate(i.promise)) : null,
        i.why?.includes('term_unknown') ? h('div', { class: 'late small' }, t('termUnknown')) : null),
      h('td', { class: 'nowrap' }, h('span', { class: i.days < 0 && !i.expected ? 'late' : '' }, i.expected && i.days < 0 ? '' : whenText(i.days))),
      ...extra.map((x) => x.cell(i)),
    ]));
  const block = (key, ...children) => (children.some(Boolean) ? panel(t(key), ...children) : null);
  const list = (title, items, ...extra) => (items?.length ? h('div', null, h('h3', null, t(title), ` (${items.length})`), rows(items, ...extra)) : null);

  const reasons = s.reasons || [];
  const health = panel(null,
    h('h2', null, badge(s.health, `${t('health')}: ${t(s.health)}`)),
    s.health === 'grey' ? h('p', null, t('greyHint'), ' ', h('a', { href: `#/p/${p.id}/setup` }, t('startFromContract'))) : null,
    reasons.length ? h('ul', { class: 'reasons' }, reasons.map((r) => h('li', null, openRecord(p, r.record_id, r.title), ' · ', reasonText(r)))) : null,
    h('p', { class: 'muted small' }, `${t('openTasks')}: ${s.open_tasks} · ${t('openIssues')}: ${s.open_issues}`,
      s.next_milestone ? [' · ', t('nextMilestone'), ': ', user('bdi', s.next_milestone), ' ', isoDate(s.next_milestone_due)] : null));

  const amountColumn = { head: t('amount'), cell: (i) => h('td', { class: 'num' }, money(i.record.amount, i.record.currency), i.record.direction === 'out' ? h('div', { class: 'muted small' }, t('dir_out')) : null) };
  const whyColumn = { head: t('reason'), cell: (i) => h('td', null, (i.why || []).map((w) => t('risk_' + w)).join(', ')) };
  const hasPayments = charts.payments.length > 0;
  const hasMilestones = charts.milestones.rows.length > 0;
  const changes = data.changes || { documents: [], records: [] };

  const DONE = { milestone: 'done', obligation: 'met', deliverable: 'approved' };
  const passed = data.passed?.length ? panel(t('passedDates'), h('p', { class: 'muted' }, t('passedHint')),
    table([t('title'), t('date'), t('when'), ''], data.passed.map((i) => [
      recordLink(p, i.record), h('td', { class: 'nowrap' }, isoDate(i.date)), h('td', { class: 'nowrap' }, whenText(i.days)),
      h('div', { class: 'row' },
        btn(t('itIsDone'), () => recordDialog(p, i.record, render, DONE[i.record.kind])),
        btn(t('stillOpen'), async () => {
          await api('PATCH', `/api/projects/${p.id}/records/${i.record.id}`, { reviewed_on: data.date });
          await render();
        })),
    ]))) : null;

  const blocks = [
    block('deadlines', data.deadlines?.length ? rows(data.deadlines) : null, list('owedLate', data.owed)),
    block('moneyDue', data.money?.length ? rows(data.money, amountColumn) : null, hasPayments ? paymentCharts(p, charts.payments) : null),
    block('milestonesBlock', hasMilestones ? milestoneChart(p, charts.milestones, data.date) : null),
    block('myWork', list('tasksLate', data.late_tasks), list('dueSoon', data.week_tasks), list('blocked', data.blocked_tasks), list('noOwner', data.ownerless_tasks)),
    block('risksIssues', data.risks_issues?.length ? rows(data.risks_issues, whyColumn) : null,
      ...(data.not_imported || []).map((x) => h('p', { class: 'muted' }, t('notImported_' + x)))),
    block('changesSince',
      changes.records?.length || changes.documents?.length ? h('p', { class: 'muted small' }, t('since'), ' ', isoDate(changes.since)) : null,
      changes.documents?.length ? h('div', null, h('h3', null, t('newDocuments'), ` (${changes.document_count})`),
        h('ul', null, changes.documents.map((d) => h('li', null, user('a', d.title, { href: `#/p/${p.id}/documents` }))))) : null,
      changes.records?.length ? h('div', null, h('h3', null, t('changedValues')),
        h('ul', null, changes.records.map((c) => h('li', null, openRecord(p, c.record_id, c.title), ` · ${t('f_' + c.field)}: `, isoDate(c.old), ' → ', isoDate(c.new || t('emptyValue')))))) : null),
  ];
  const quiet = !blocks.some(Boolean) && !data.proposals.length && !reasons.length;
  view.show(
    h('div', { class: 'head' },
      h('div', null, user('h1', p.name), user('div', p.description, { class: 'muted' })),
      h('a', { class: 'button', href: `#/p/${p.id}/setup` }, t('startFromContract'))),
    health,
    passed,
    quiet ? panel(null, empty('nothingToday')) : null,
    ...blocks,
    data.proposals.length ? h('h2', null, t('pending'), ` (${data.proposals.length})`) : null,
    ...data.proposals.map((x) => proposalCard(p, x, render)));
}
