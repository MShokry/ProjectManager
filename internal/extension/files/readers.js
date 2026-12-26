'use strict';
// Injected into the open page when the user asks. It only reads what the page
// shows; it clicks and changes nothing. The last line is the result.
(() => {
  const BLOCK = new Set(['ADDRESS', 'ARTICLE', 'BLOCKQUOTE', 'BR', 'DIV', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'HR', 'LI', 'OL', 'P', 'PRE', 'SECTION', 'TABLE', 'TR', 'UL']);
  const SKIP = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'IFRAME', 'OBJECT', 'SVG', 'BUTTON', 'IMG']);

  const isQuote = (el) => el.tagName === 'BLOCKQUOTE' || /(^|\s)(gmail_quote|gmail_extra|moz-cite-prefix|yahoo_quoted)(\s|$)/.test(el.getAttribute('class') || '');

  // Text that a reader cannot see is a way to hide orders to the agent.
  function hidden(el) {
    if (el.hidden || el.getAttribute('aria-hidden') === 'true') return true;
    const style = typeof getComputedStyle === 'function' ? getComputedStyle(el) : el.style;
    if (!style) return false;
    return style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0' || parseFloat(style.fontSize) < 2;
  }

  // text returns the visible text of an element. Quoted lines start with ">",
  // and are kept even when the page keeps them folded.
  function text(root) {
    const lines = [''];
    const quotedLine = [false];
    const end = (quoted) => {
      if (lines[lines.length - 1].trim()) { lines.push(''); quotedLine.push(quoted); }
      else quotedLine[quotedLine.length - 1] = quoted;
    };
    const walk = (node, quoted) => {
      if (node.nodeType === 3) {
        lines[lines.length - 1] += node.textContent.replace(/\s+/g, ' ');
        return;
      }
      if (node.nodeType !== 1) return;
      const tag = node.tagName.toUpperCase();
      const inQuote = quoted || isQuote(node);
      if (SKIP.has(tag) || (!inQuote && node !== root && hidden(node))) return;
      const block = BLOCK.has(tag);
      if (block) end(inQuote);
      for (const child of node.childNodes) walk(child, inQuote);
      if (block) end(quoted);
    };
    walk(root, false);
    return lines.map((l, i) => (l.trim() ? (quotedLine[i] ? '> ' : '') + l.trim() : '')).filter(Boolean).join('\n');
  }

  const all = (root, selector) => Array.from(root.querySelectorAll(selector));
  const first = (root, selector) => root.querySelector(selector);
  const value = (el, attribute) => (el ? el.getAttribute(attribute) || '' : '');
  const shown = (el) => (el ? (el.textContent || '').trim() : '');

  function gmail(doc) {
    const out = { provider: 'gmail', id: value(first(doc, '[data-legacy-thread-id]'), 'data-legacy-thread-id'), subject: shown(first(doc, 'h2.hP')), messages: [], collapsed: 0 };
    for (const box of all(doc, '[data-message-id], .kv, .kQ')) {
      const body = first(box, '.a3s');
      if (!body) { out.collapsed += 1; continue; }
      const sender = first(box, '.gD');
      const address = value(sender, 'email');
      const date = first(box, '.g3');
      const files = all(box, '[download_url]').map((el) => value(el, 'download_url').split(':')[1])
        .concat(all(box, '.aV3').map(shown)).filter(Boolean);
      out.messages.push({
        id: value(box, 'data-legacy-message-id') || value(box, 'data-message-id'),
        from: [value(sender, 'name') || shown(sender), address && '<' + address + '>'].filter(Boolean).join(' '),
        date: value(date, 'title') || shown(date),
        text: text(body),
        attachments: Array.from(new Set(files)),
      });
    }
    return out;
  }

  const OUTLOOK_BODY = '[id^="UniqueMessageBody"], [aria-label="Message body"], [aria-label="نص الرسالة"]';

  function outlook(doc) {
    const main = first(doc, '[role="main"]') || doc.body;
    const out = { provider: 'outlook', id: '', subject: shown(first(main, '[role="heading"]')), messages: [], collapsed: 0 };
    const bodies = all(main, OUTLOOK_BODY).filter((el, i, list) => !list.some((other) => other !== el && other.contains(el)));
    for (const body of bodies) {
      // The header of a message is in the nearest parent that holds only it.
      let box = body.parentElement;
      let sender = null;
      let date = null;
      while (box && box !== main && all(box, OUTLOOK_BODY).filter((el) => bodies.includes(el)).length === 1) {
        sender = sender || first(box, '[title*="@"], [aria-label^="From:"]');
        date = date || first(box, '[data-testid="SentReceivedSavedTime"]');
        box = box.parentElement;
      }
      const files = box ? all(body.parentElement, '[role="listbox"] [role="option"]').map((el) => value(el, 'aria-label').split(' Open')[0]).filter((name) => /\.\w{2,5}/.test(name)) : [];
      out.messages.push({
        id: '',
        from: value(sender, 'title') || shown(sender),
        date: shown(date),
        text: text(body),
        attachments: files,
      });
    }
    return out;
  }

  function read(doc, host, selection) {
    let out = { provider: '', id: '', subject: '', messages: [], collapsed: 0 };
    if (host === 'mail.google.com') out = gmail(doc);
    else if (/^outlook\.(office|office365|live)\.com$|^outlook\.cloud\.microsoft$/.test(host)) out = outlook(doc);
    out.messages = out.messages.filter((m) => m.text || m.attachments.length);
    out.selection = selection;
    return out;
  }

  if (typeof module !== 'undefined') { module.exports = { read, text }; return undefined; }
  return read(document, location.hostname, String(getSelection() || ''));
})();
