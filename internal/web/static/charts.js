'use strict';
// The two charts of section 5: plain SVG, placed in percentages so that text
// stays readable at any width. A missing value stays a gap with a text.

const SVG_NS = 'http:' + '//www.w3.org/2000/svg';

function svg(tag, attrs, ...children) {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs || {})) if (v !== undefined && v !== null) el.setAttribute(k, v);
  for (const c of children.flat()) if (c !== undefined && c !== null && c !== false) el.append(c);
  return el;
}

const dayNumber = (d) => Date.parse(d + 'T00:00:00Z') / 86400000;
const signed = (n) => (n > 0 ? '+' : '') + n;

function tableView(heads, rows) {
  return h('details', null, h('summary', null, t('asTable')), table(heads, rows));
}

function openRecord(p, id, label, cls) {
  return h('button', { type: 'button', class: 'link ' + (cls || ''), dir: 'auto', onclick: (e) => run(e.currentTarget, async () => {
    recordDialog(p, await api('GET', `/api/projects/${p.id}/records/${id}`), render);
  }) }, label);
}

function slipText(row) {
  const parts = [];
  if (row.done_on) parts.push(t('s_done'));
  if (row.slip === null || row.slip === undefined) parts.push(row.baseline ? t('noForecast') : t('noContractDate'));
  else parts.push(t('slipDays', { n: signed(row.slip) }));
  return h('span', { class: row.slip > 0 ? 'late' : '' }, parts.join(' · '), row.cost ? [' · ', t('damagesShort'), ' ', money(row.cost, row.currency)] : null,
    row.cost_unknown ? [' · ', t('damagesShort'), ': ', t('cannotCompute')] : null);
}

function milestoneChart(p, chart, today) {
  if (!chart.show) {
    const n = chart.rows.filter((r) => r.baseline).length;
    return h('p', { class: 'muted' }, t('chartNeedsMilestones', { n }));
  }
  const rtl = document.documentElement.dir === 'rtl';
  const all = chart.rows.flatMap((r) => [r.baseline, r.done_on || r.due]).filter(Boolean).concat(today).map(dayNumber);
  const min = Math.min(...all);
  const span = Math.max(1, Math.max(...all) - min);
  const at = (d) => {
    const place = 2 + ((dayNumber(d) - min) / span) * 96;
    return rtl ? 100 - place : place;
  };
  const x = (d) => at(d).toFixed(2) + '%';
  const marker = () => svg('line', { class: 'now', x1: x(today), x2: x(today), y1: '0', y2: '100%' });
  const rows = chart.rows.map((r) => {
    const actual = r.done_on || r.due;
    const label = [r.title, r.baseline ? `${t('f_baseline')} ${r.baseline}` : '', actual ? `${r.done_on ? t('f_done_on') : t('f_due')} ${actual}` : t('noForecast')].filter(Boolean).join(', ');
    return h('div', { class: 'gantt' }, h('div', null, openRecord(p, r.record_id, r.title)),
      svg('svg', { width: '100%', height: '22', role: 'img', 'aria-label': label },
        svg('title', null, label), marker(),
        r.baseline && actual ? svg('line', { class: r.slip > 0 ? 'link-late' : 'link-line', x1: x(r.baseline), x2: x(actual), y1: '11', y2: '11' }) : null,
        r.baseline ? svg('circle', { class: 'contract', cx: x(r.baseline), cy: '11', r: '6' }) : null,
        actual ? svg('circle', { class: r.done_on ? 'actual' : 'forecast', cx: x(actual), cy: '11', r: '4' }) : null),
      h('div', { class: 'small' }, slipText(r)));
  });
  const first = new Date(min * 86400000).toISOString().slice(0, 10);
  const last = new Date((min + span) * 86400000).toISOString().slice(0, 10);
  return h('div', null,
    h('p', { class: 'muted small' }, t('milestoneLegend')),
    h('div', { class: 'gantt axis muted small' }, h('span'), h('div', null,
      h('div', { class: 'ends' }, isoDate(first), isoDate(last)),
      svg('svg', { width: '100%', height: '18', 'aria-hidden': 'true' },
        svg('text', { x: x(today), y: '13', 'text-anchor': at(today) < 15 ? 'start' : at(today) > 85 ? 'end' : 'middle' }, `${t('todayWord')} \u2066${today}\u2069`))), h('span')),
    rows,
    chart.unmarked_damages ? h('p', { class: 'muted small' }, t('unmarkedDamages')) : null,
    tableView([t('title'), t('f_baseline'), t('f_due'), t('f_done_on'), t('slip'), t('damagesShort')], chart.rows.map((r) => [
      openRecord(p, r.record_id, r.title), r.baseline ? isoDate(r.baseline) : t('unknown'), r.due ? isoDate(r.due) : t('noForecast'),
      r.done_on ? isoDate(r.done_on) : '', r.slip === null || r.slip === undefined ? '' : num(signed(r.slip)), r.cost ? money(r.cost, r.currency) : r.cost_unknown ? t('cannotCompute') : (r.damages ? '' : t('noDamages')),
    ])));
}

const STATES = ['paid', 'late', 'expected'];

function paymentChart(p, chart, index) {
  const rtl = document.documentElement.dir === 'rtl';
  const total = (m) => STATES.reduce((n, s) => n + Number(m[s]), 0);
  const max = Math.max(1, ...chart.months.map(total));
  const stripes = 'stripes' + index;
  const amounts = (get) => STATES.filter((s) => Number(get(s))).map((s) => h('span', { class: 'amount ' + s }, t('pay_' + s), ' ', money(get(s))));
  const rows = chart.months.map((m) => {
    let at = 0;
    const bars = STATES.filter((s) => Number(m[s])).map((s) => {
      const width = (Number(m[s]) / max) * 100;
      const rect = svg('rect', { class: 'bar-' + s, x: (rtl ? 100 - at - width : at).toFixed(2) + '%', y: '2', width: width.toFixed(2) + '%', height: '18', fill: s === 'late' ? `url(#${stripes})` : undefined },
        svg('title', null, `${t('pay_' + s)} ${m[s]}`));
      at += width;
      return rect;
    });
    const lines = chart.lines.filter((l) => l.state !== 'waiting' && (l.date || '').slice(0, 7) === m.month);
    return h('div', { class: 'gantt' }, h('div', null, m.month ? isoDate(m.month) : t('dateUnknown')),
      h('div', null, svg('svg', { width: '100%', height: '22', 'aria-hidden': 'true' }, bars),
        h('div', { class: 'row small' }, lines.map((l) => openRecord(p, l.record_id, l.title)))),
      h('div', { class: 'small' }, amounts((s) => m[s])));
  });
  const waiting = chart.lines.filter((l) => l.state === 'waiting');
  return h('div', null,
    chart.currency ? h('h3', null, isoDate(chart.currency)) : null,
    h('p', { class: 'totals' }, STATES.map((s) => h('span', { class: 'amount ' + s }, t('pay_' + s), ' ', h('strong', null, money(chart[s])))),
      chart.price ? h('span', { class: 'muted' }, t('ofPrice'), ' ', money(chart.price, chart.currency)) : h('span', { class: 'muted' }, t('priceUnknown'))),
    svg('svg', { width: '0', height: '0', 'aria-hidden': 'true' }, svg('defs', null,
      svg('pattern', { id: stripes, width: '6', height: '6', patternUnits: 'userSpaceOnUse', patternTransform: 'rotate(45)' },
        svg('rect', { class: 'bar-late', width: '6', height: '6' }), svg('line', { class: 'stripe', x1: '0', y1: '0', x2: '0', y2: '6' })))),
    rows,
    waiting.length ? h('div', { class: 'excerpt near' }, h('ul', null, waiting.map((l) => h('li', null, openRecord(p, l.record_id, l.title), ' · ', money(l.amount, chart.currency), ' · ',
      l.term_unknown ? t('termUnknown') : l.waiting ? [t('waitingFor'), ' ', user('bdi', l.waiting)] : t('noDateYet'),
      l.promise ? [' · ', t('promised'), ' ', isoDate(l.promise)] : null)))) : null,
    tableView([t('title'), t('amount'), t('status'), t('date')], chart.lines.map((l) => [
      openRecord(p, l.record_id, l.title), h('td', { class: 'num' }, money(l.amount, chart.currency)), t('pay_' + l.state),
      h('span', null, l.date ? [isoDate(l.date), l.expected ? ' · ' + t('pay_expected') : '']
        : l.state === 'paid' ? t('dateUnknown') : l.term_unknown ? t('termUnknown') : l.waiting ? [t('waitingFor'), ' ', user('bdi', l.waiting)] : t('noDateYet'),
      l.promise ? [' · ', t('promised'), ' ', isoDate(l.promise)] : null),
    ])));
}

function paymentCharts(p, charts) {
  if (!charts.length) return h('p', { class: 'muted' }, t('chartNeedsPayments'));
  return h('div', null, charts.map((c, i) => paymentChart(p, c, i)));
}
