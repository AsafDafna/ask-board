'use strict';

const barTitle = document.querySelector('.bar-title');
const barCount = document.querySelector('.bar-count');
const countNum = barCount.querySelector('.count-num');
const countWord = barCount.querySelector('.count-word');
const alertsOff = document.getElementById('alerts-off');
const alertsOffText = alertsOff.querySelector('.notice-text');
const alertsOn = document.getElementById('alerts-on');
const alertsButton = alertsOn.querySelector('button');
const notSent = document.getElementById('not-sent');
const nsList = notSent.querySelector('.ns-list');
const empty = document.getElementById('empty');
const waiting = document.getElementById('waiting');
const answered = document.getElementById('answered');
const answeredList = answered.querySelector('.answered-list');
const later = document.getElementById('later');
const laterFold = later.querySelector('.later-fold');
const laterNew = later.querySelector('.later-new');
const laterNewCount = later.querySelector('.later-new-count');
const laterCount = later.querySelector('.sec-count');
const laterList = later.querySelector('.later-list');
const keyForm = document.getElementById('key-form');
const keyInput = document.getElementById('key-input');
const keyError = document.getElementById('key-error');
const unlockButton = keyForm.querySelector('button');
const SECTIONS = ['waiting', 'answered', 'later'];
const PROJECT = { tag: 'section', className: 'project', headTag: 'h2', headClass: 'project-name' };
const SESSION = { tag: 'div', className: 'session', headTag: 'h3', headClass: 'session-name' };
const ANSWERED_PROJECT = { tag: 'details', className: 'answered-project', headTag: 'h3', headClass: 'answered-project-name' };

const questions = new Map();
const blocks = new Map();
const nsRows = new Map();
const userOpen = new Map();
const stay = new Set();
let pendingMove = null;
let mouseHeld = false;
let lastUnfold = 0;
let firstRender = true;
let lastView = null;
let pageVersion = '';
let pushReg = null;
let pushStarted = false;
let alertsButtonShown = false;
let alertsError = '';

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function textSpan(className) {
  const node = el('span', className);
  node.dir = 'auto';
  return node;
}

function button(className, text, onClick) {
  const node = el('button', className, text);
  node.type = 'button';
  node.addEventListener('click', onClick);
  return node;
}

function setText(node, text) {
  if (node.textContent !== text) node.textContent = text;
  node.hidden = !text;
}

function hasText(rec) {
  return rec.text.value.trim() !== '';
}

async function request(path, body) {
  let res;
  try {
    res = await fetch(path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  } catch {
    return { status: 0, error: 'Could not reach the server. Try again.' };
  }
  if (res.ok) return { status: res.status, error: '' };
  let error = '';
  try {
    error = (await res.json()).error;
  } catch {}
  return { status: res.status, error: error || `The server answered with status ${res.status}.` };
}

async function post(path, body) {
  const { status, error } = await request(path, body);
  if (status === 401) {
    showKeyForm();
    return 'This browser has no key. Unlock the page, then try again.';
  }
  if (status === 409) return 'This question was closed meanwhile.';
  return error;
}

async function refreshState() {
  let view;
  try {
    const res = await fetch('/api/state');
    if (res.status === 401) {
      showKeyForm();
      return false;
    }
    if (!res.ok) return false;
    view = await res.json();
  } catch {
    return false;
  }
  render(view);
  return true;
}

async function act(rec, action, body) {
  if (rec.busy) return false;
  rec.busy = true;
  rec.buttons.forEach((b) => { b.disabled = true; });
  rec.error.hidden = true;
  try {
    const error = await post(`/api/questions/${rec.id}/${action}`, body);
    rec.error.textContent = error;
    rec.error.hidden = !error;
    return !error;
  } finally {
    rec.busy = false;
    rec.later.disabled = false;
    rec.close.disabled = false;
    updateSend(rec);
  }
}

function pressedOption(rec) {
  return rec.options.find((b) => b.getAttribute('aria-pressed') === 'true');
}

function updateSend(rec) {
  const pressed = pressedOption(rec);
  setText(rec.sendLabel, pressed ? 'Send: ' : 'Send');
  setText(rec.sendPick, pressed ? pressed.querySelector('.option-text').textContent : '');
  rec.sendButton.disabled = rec.busy || (!pressed && !hasText(rec));
}

function pressOption(rec, pressed) {
  for (const b of rec.options) b.setAttribute('aria-pressed', String(b === pressed));
  updateSend(rec);
}

function focusNext() {
  const rec = questions.get(lastView.unfold);
  if (!rec) {
    barTitle.focus();
    return;
  }
  rec.root.open = true;
  rec.head.focus();
}

// Reading the state here, not waiting for the stream, moves the question at once also when the stream is down.
// Focus that went to another element, or into this note to type more, during the request stays there.
// A failed read leaves a view whose next question can be the one just sent, so focus then stays put.
async function moveOn(rec) {
  updateSend(rec);
  if (!await refreshState()) return;
  const active = document.activeElement;
  const typingMore = active === rec.text && rec.text.value !== '';
  if (!active || active === document.body || (rec.root.contains(active) && !typingMore)) focusNext();
}

async function send(rec) {
  const pressed = pressedOption(rec);
  const text = rec.text.value;
  if (!await act(rec, 'answer', { option: pressed ? Number(pressed.dataset.option) : 0, text, draftVersion: rec.q.draft?.version ?? 0 })) return;
  if (rec.text.value === text) rec.text.value = '';
  if (pressedOption(rec) === pressed) pressOption(rec, null);
  if (!hasText(rec)) rec.root.open = false;
  await moveOn(rec);
}

async function closeQuestion(rec) {
  const note = rec.text.value;
  if (!await act(rec, 'close', { note })) return;
  if (rec.text.value === note) rec.text.value = '';
  await moveOn(rec);
}

async function laterQuestion(rec) {
  if (await act(rec, 'later', {})) await moveOn(rec);
}

function ago(at, now, suffix) {
  const minutes = Math.floor((now - at) / 60000);
  if (minutes < 1) return 'just now';
  let text;
  if (minutes < 60) text = `${minutes} min`;
  else if (minutes < 1440) text = `${Math.floor(minutes / 60)} h`;
  else text = `${Math.floor(minutes / 1440)} d`;
  return suffix ? `${text} ago` : text;
}

function messageStatus(sends) {
  const retrying = sends.find((s) => s.status === 'pending' && s.reason);
  if (sends.some((s) => s.status === 'failed')) return { text: 'Not sent', className: 'is-failed' };
  if (retrying) return { text: `Retrying: ${retrying.reason}`, className: 'is-retrying' };
  if (sends.some((s) => s.status === 'pending')) return { text: 'Sending…', className: 'is-sending' };
  if (sends.some((s) => s.status === 'dismissed')) return { text: 'Not sent', className: 'is-dismissed' };
  return { text: 'Sent', className: 'is-sent' };
}

function failedLine(s) {
  return `${s.copy ? 'Copy not sent' : 'Not sent'} to ${s.toName}${s.reason ? `: ${s.reason}` : ''}`;
}

function optionLabel(q, m) {
  return q.options[m.option - 1] ?? `Option ${m.option}`;
}

// Option text comes from the agent, so it goes in as text; only the server's escaped html goes in as HTML.
function fillMessage(node, q, m) {
  node.replaceChildren();
  if (m.option > 0) node.append(optionLabel(q, m));
  if (m.option > 0 && m.html) node.append(' · ');
  node.insertAdjacentHTML('beforeend', m.html);
}

// Parsed in a template, so the html never reaches the live page.
function messageLine(q, m) {
  const parsed = document.createElement('template');
  parsed.innerHTML = m.html;
  for (const br of parsed.content.querySelectorAll('br')) br.replaceWith(' ');
  const parts = [];
  if (m.option > 0) parts.push(optionLabel(q, m));
  const text = parsed.content.textContent.trim();
  if (text) parts.push(text);
  return parts.join(' · ');
}

function optionButton(rec, text, number, recommended) {
  const b = button('option', undefined, () => {
    pressOption(rec, b.getAttribute('aria-pressed') === 'true' ? null : b);
  });
  b.dataset.option = String(number);
  b.setAttribute('aria-pressed', 'false');
  const label = textSpan('option-text');
  label.textContent = text;
  b.append(el('span', 'option-key', String(number)), ' ', label);
  if (recommended) b.append(' ', el('span', 'rec', 'Recommended'));
  return b;
}

function fileSize(bytes) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

// In the iPhone's Home Screen app an opened file has no way back to the page (WebKit bug 290847), so the share sheet opens it.
async function shareFile(link, file, note) {
  if (link.busy) return;
  link.busy = true;
  note.hidden = true;
  const ready = Boolean(link.file);
  try {
    if (!link.file) {
      const res = await fetch(link.href);
      if (res.status === 401) {
        showKeyForm();
        return;
      }
      if (!res.ok) throw new Error(`the server answered with status ${res.status}`);
      const blob = await res.blob();
      link.file = new File([blob], file.name, { type: blob.type });
    }
    await navigator.share({ files: [link.file] });
  } catch (e) {
    if (e.name === 'AbortError') return;
    // iOS lets a page share only shortly after a tap, and a slow download can take longer.
    setText(note, e.name === 'NotAllowedError' && !ready ? 'The file is ready. Tap it again.' : `Could not open the file: ${e.message || e.name}`);
  } finally {
    link.busy = false;
  }
}

function fileLink(q, file, note) {
  const link = el('a', 'draft-file');
  link.href = `/api/questions/${q.id}/files/${file.id}`;
  link.target = '_blank';
  link.rel = 'noopener';
  const name = textSpan('draft-file-name');
  name.textContent = file.name;
  link.append(name, ' ', el('span', 'draft-file-size', fileSize(file.size)));
  if (navigator.standalone) {
    link.addEventListener('click', (e) => {
      e.preventDefault();
      shareFile(link, file, note);
    });
  }
  return link;
}

// The first word cannot decide: a Hebrew email can start with an English name.
function textDirection(text) {
  const words = text.split(/\s+/);
  const rtl = words.filter((w) => /[\u0590-\u08FF]/.test(w)).length;
  const latin = words.filter((w) => /^[^a-z]?[a-z]+[^a-z]?$/i.test(w)).length;
  return rtl > latin ? 'rtl' : 'ltr';
}

// A mail editor takes the HTML copy and has none of this page's styles, so the copy carries its direction
// and the table's lines. A plain-text field takes the plain copy.
async function copyDraft(text, node) {
  const copy = node.cloneNode(true);
  for (const block of copy.children) block.dir = node.dir;
  for (const table of copy.querySelectorAll('table')) table.style.borderCollapse = 'collapse';
  for (const cell of copy.querySelectorAll('th, td')) {
    cell.style.border = '1px solid #999999';
    cell.style.padding = '4px 8px';
    cell.style.textAlign = node.dir === 'rtl' ? 'right' : 'left';
  }
  const item = new ClipboardItem({
    'text/html': new Blob([copy.innerHTML], { type: 'text/html' }),
    'text/plain': new Blob([text], { type: 'text/plain' }),
  });
  await navigator.clipboard.write([item]);
}

function draftField(label, text) {
  const p = el('p', 'draft-field');
  const value = el('bdi', '', text);
  p.append(el('span', 'draft-label', label), ' ', value);
  return p;
}

function fillDraft(rec, q) {
  const d = q.draft;
  const note = el('p', 'draft-note');
  note.setAttribute('role', 'status');
  note.hidden = true;
  const head = el('div', 'draft-head');
  head.append(el('span', 'draft-title', d.version > 1 ? `Draft · version ${d.version}` : 'Draft'));
  const parts = [head];
  if (d.to) parts.push(draftField('To', d.to));
  if (d.subject) parts.push(draftField('Subject', d.subject));
  if (d.html) {
    const text = el('div', 'draft-text');
    const copy = button('draft-copy', 'Copy', async () => {
      try {
        await copyDraft(d.text, text);
        copy.textContent = 'Copied';
        setTimeout(() => { copy.textContent = 'Copy'; }, 2000);
        note.hidden = true;
      } catch {
        setText(note, 'Could not copy. Select the text and copy it.');
      }
    });
    head.append(copy);
    text.dir = textDirection(d.text);
    text.innerHTML = d.html;
    parts.push(text);
  }
  if (d.files) {
    const files = el('div', 'draft-files');
    files.append(...d.files.map((file) => fileLink(q, file, note)));
    parts.push(files);
  }
  rec.draft.replaceChildren(...parts, note);
}

function createQuestion(q) {
  const rec = { id: q.id, q, json: '', bodyHtml: null, draftJson: '', section: '', busy: false, image: null, times: [] };
  rec.root = el('details', 'q');
  rec.root.id = `q${q.id}`;
  rec.root.addEventListener('toggle', () => showSummary(rec));

  rec.head = el('summary', 'q-head');
  rec.head.addEventListener('click', () => userOpen.set(q.id, !rec.root.open));
  const mark = el('span', 'q-state');
  mark.setAttribute('aria-hidden', 'true');
  rec.session = textSpan('q-session');
  rec.title = textSpan('q-title');
  rec.line = el('span', 'q-line');
  rec.meta = textSpan('q-meta');
  rec.age = el('span', 'q-age');
  rec.you = el('span', 'ra-you');
  rec.answer = textSpan('ra-text');
  rec.status = el('span', 'ra-status');
  rec.line.append(rec.you, ' ', rec.answer, ' ', rec.status);
  const main = el('span', 'q-main');
  main.append(rec.session, ' ', rec.title, ' ', rec.line, ' ', rec.meta);
  rec.head.append(mark, main, ' ', rec.age);

  rec.body = el('div', 'q-body');
  rec.body.dir = 'auto';
  rec.draft = el('section', 'draft');
  rec.draft.setAttribute('aria-label', 'Draft');
  rec.draft.hidden = true;
  rec.thread = el('ol', 'thread');

  rec.options = q.options.map((text, i) => optionButton(rec, text, i + 1, q.recommended === i + 1));
  rec.text = el('textarea', 'answer-text');
  rec.text.dir = 'auto';
  rec.text.placeholder = q.options.length ? 'Add a note (optional)' : 'Write a reply';
  rec.text.setAttribute('aria-label', 'Answer');
  rec.text.addEventListener('input', () => {
    // On a new line, iOS writes the keyboard's direction on the box, and it would stay there for good.
    rec.text.dir = 'auto';
    updateSend(rec);
  });
  rec.text.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && e.metaKey && !e.isComposing) {
      e.preventDefault();
      if (!rec.sendButton.disabled) send(rec);
    }
  });
  rec.sendButton = el('button', 'send');
  rec.sendButton.type = 'submit';
  rec.sendLabel = el('span', 'send-label', 'Send');
  rec.sendPick = textSpan('send-pick');
  rec.sendButton.append(rec.sendLabel, rec.sendPick);
  rec.later = button('later', 'Later', () => laterQuestion(rec));
  rec.close = button('close', 'Close', () => closeQuestion(rec));
  rec.buttons = [rec.sendButton, rec.later, rec.close];

  rec.form = el('form', 'answer-form');
  rec.form.addEventListener('submit', (e) => {
    e.preventDefault();
    send(rec);
  });
  if (rec.options.length) {
    const group = el('div', 'options');
    group.setAttribute('role', 'group');
    group.setAttribute('aria-label', 'Options');
    group.append(...rec.options);
    rec.form.append(group);
  }
  const quiet = el('span', 'actions-quiet');
  quiet.append(rec.later, rec.close);
  const actions = el('div', 'actions');
  actions.append(rec.sendButton, quiet);
  rec.form.append(rec.text, actions);

  rec.error = el('p', 'question-error');
  rec.error.setAttribute('role', 'alert');
  rec.error.hidden = true;

  const content = el('div', 'q-content');
  content.append(rec.body, rec.draft, rec.thread, rec.form, rec.error);
  rec.root.append(rec.head, content);
  return rec;
}

function messageItem(rec, q, m) {
  const you = m.author === 'owner';
  const item = el('li', you ? 'msg msg-you' : 'msg msg-agent');
  const time = el('span', 'msg-time');
  rec.times.push([time, new Date(m.at)]);
  const who = el('p', 'msg-who', you ? 'You' : 'Agent');
  who.append(' ', time);
  const text = el('div', 'msg-text');
  text.dir = 'auto';
  fillMessage(text, q, m);
  item.append(who, text);
  if (you && m.sends.length) {
    const status = messageStatus(m.sends);
    const lines = status.className === 'is-failed'
      ? m.sends.filter((s) => s.status === 'failed').map(failedLine)
      : [status.text];
    for (const line of lines) {
      const p = el('p', `msg-status ${status.className}`, line);
      p.dir = 'auto';
      item.append(p);
    }
  }
  return item;
}

function updateQuestion(rec, q) {
  rec.q = q;
  const json = JSON.stringify(q);
  if (json === rec.json) return;
  rec.json = json;
  const closed = q.state === 'closed';

  rec.root.classList.toggle('is-waiting', q.waiting);
  rec.root.classList.toggle('is-closed', closed);
  rec.root.classList.toggle('has-reply', q.laterReply);
  rec.session.textContent = q.session;
  rec.title.textContent = q.title;

  // A closed row shows its closing note in the answer's place, so the status stays at the line end.
  const answer = q.messages.findLast((m) => m.author === 'owner' && m.kind === 'text');
  const noted = closed && q.closeNote;
  setText(rec.you, noted ? (q.closedBy === 'owner' ? 'You:' : 'Agent:') : answer ? 'You:' : '');
  setText(rec.answer, noted ? q.closeNote : answer ? messageLine(q, answer) : '');
  let status = answer ? messageStatus(answer.sends) : null;
  if (closed) {
    const closing = q.messages.findLast((m) => m.kind === 'close');
    const sent = messageStatus(closing ? closing.sends : []);
    status = sent.className === 'is-sent'
      ? { text: 'Closed', className: 'is-closed' }
      : { text: `Closed · ${sent.text}`, className: sent.className };
  }
  rec.status.className = status ? `ra-status ${status.className}` : 'ra-status';
  setText(rec.status, status ? status.text : '');

  if (q.bodyHtml !== rec.bodyHtml) {
    rec.bodyHtml = q.bodyHtml;
    rec.body.innerHTML = q.bodyHtml;
    rec.body.hidden = !q.bodyHtml;
  }
  // Filled again only when it changed, so a text selection in the draft stays.
  const draftJson = JSON.stringify(q.draft ?? null);
  if (q.draft && draftJson !== rec.draftJson) {
    fillDraft(rec, q);
    // A pick made on the old version must not approve the new one.
    pressOption(rec, null);
  }
  rec.draftJson = draftJson;
  rec.draft.hidden = !q.draft;
  if (q.hasImage && !rec.image) {
    rec.image = el('img', 'q-image');
    rec.image.src = `/api/questions/${q.id}/image.svg`;
    rec.image.alt = 'Diagram';
    rec.body.after(rec.image);
  }

  rec.times = [];
  rec.thread.replaceChildren(...q.messages.map((m) => messageItem(rec, q, m)));
  rec.thread.hidden = q.messages.length === 0;
  rec.later.hidden = q.state === 'later';
  updateSend(rec);
}

function writeTimes(rec, now) {
  const q = rec.q;
  const folded = !rec.root.open;
  setText(rec.age, rec.section === 'waiting' ? ago(new Date(q.waitingAt), now, false) : '');
  let meta = '';
  if (folded && rec.section === 'answered') meta = `${q.session} · ${ago(new Date(q.lastAt), now, true)}`;
  if (folded && rec.section === 'later') meta = `${q.session} · ${ago(new Date(q.waitingAt), now, false)}`;
  setText(rec.meta, meta);
  for (const [node, at] of rec.times) setText(node, `· ${ago(at, now, true)}`);
}

function showSummary(rec) {
  const shelved = rec.section === 'answered' || rec.section === 'later';
  rec.session.hidden = !(shelved && rec.root.open);
  rec.line.hidden = rec.section !== 'answered';
  writeTimes(rec, new Date());
}

async function notSentAction(row, action) {
  if (row.busy) return;
  row.busy = true;
  row.send.disabled = true;
  row.dismiss.disabled = true;
  row.error.hidden = true;
  try {
    setText(row.error, await post(`/api/questions/${row.id}/${action}`, { message: row.message }));
  } finally {
    row.busy = false;
    row.send.disabled = false;
    row.dismiss.disabled = false;
  }
  await refreshState();
}

function notSentRow(entry) {
  const key = `${entry.id}:${entry.message}`;
  let row = nsRows.get(key);
  if (!row) {
    row = { id: entry.id, message: entry.message, json: '', busy: false, reasons: [] };
    row.root = el('div', 'ns-row');
    row.title = button('ns-open ra-title', undefined, () => {
      const rec = questions.get(row.id);
      if (!rec) return;
      openQuestion(rec);
      rec.head.focus();
    });
    row.title.dir = 'auto';
    row.text = textSpan('ra-text');
    row.answer = el('p', 'ra-answer');
    row.answer.append(el('span', 'ra-you', 'You:'), ' ', row.text);
    row.send = button('ns-send', 'Send again', () => notSentAction(row, 'resend'));
    row.dismiss = button('ns-dismiss', 'Dismiss', () => notSentAction(row, 'dismiss'));
    row.actions = el('div', 'ns-actions');
    row.actions.append(row.send, row.dismiss);
    row.error = el('p', 'ns-error');
    row.error.setAttribute('role', 'alert');
    row.error.hidden = true;
    nsRows.set(key, row);
  }
  const json = JSON.stringify(entry);
  if (json !== row.json) {
    row.json = json;
    row.title.textContent = entry.title;
    row.text.textContent = entry.text;
    row.reasons = entry.failed.map((s) => {
      const reason = el('p', 'ns-reason', failedLine(s));
      reason.dir = 'auto';
      return reason;
    });
    row.send.hidden = !entry.canResend;
  }
  placeChildren(row.root, [row.title, row.answer, ...row.reasons, row.actions, row.error]);
  return row;
}

function block(used, kind, id, text) {
  const key = `${kind.className}\n${id}`;
  let b = blocks.get(key);
  if (!b) {
    const name = el(kind.headTag, kind.headClass);
    name.dir = 'auto';
    b = { root: el(kind.tag, kind.className), head: name, name };
    if (kind.tag === 'details') {
      b.head = el('summary', 'answered-summary');
      b.count = el('span', 'sec-count');
      b.head.append(name, ' ', b.count);
    }
    blocks.set(key, b);
  }
  if (b.name.textContent !== text) b.name.textContent = text;
  used.add(key);
  return b;
}

function holdsFocus(node) {
  const active = document.activeElement;
  return Boolean(active) && active !== document.body && node.contains(active);
}

function blockMove() {
  pendingMove = document.activeElement.closest('details.q, .ns-row');
}

// Re-inserting an element blurs the focus inside it, which closes the iPhone keyboard, so the focused element never moves.
function placeChildren(parent, nodes) {
  const want = new Set(nodes);
  for (const child of [...parent.children]) {
    if (want.has(child)) continue;
    if (holdsFocus(child) && !document.activeElement.matches('.answered-summary')) blockMove();
    else if (![...stay].some((root) => child.contains(root))) child.remove();
  }
  let next = parent.firstElementChild;
  for (const node of nodes) {
    if (holdsFocus(node) && node.parentElement !== parent) blockMove();
    else if (holdsFocus(node) || node === next) next = node.nextElementSibling;
    else parent.insertBefore(node, next);
  }
}

function movePending() {
  if (pendingMove && !pendingMove.contains(document.activeElement)) render(lastView);
}

// A move between mousedown and mouseup shifts the page under the pointer and the click is lost, so it waits for mouseup.
// The click is dispatched in the same task as mouseup, so the timeout runs after it.
document.addEventListener('mousedown', () => { mouseHeld = true; }, true);
document.addEventListener('mouseup', () => {
  mouseHeld = false;
  setTimeout(movePending, 0);
}, true);
document.addEventListener('focusout', (e) => {
  if (pendingMove && !pendingMove.contains(e.relatedTarget) && !mouseHeld) setTimeout(movePending, 0);
});

function openQuestion(rec) {
  const fold = rec.root.closest('.later-fold, .answered-project');
  if (fold) fold.open = true;
  rec.root.open = true;
  userOpen.set(rec.id, true);
  rec.root.scrollIntoView({ block: 'start' });
}

function openFromHash() {
  const match = /^#q(\d+)$/.exec(location.hash);
  const rec = match && questions.get(Number(match[1]));
  if (rec) openQuestion(rec);
}

function showAlerts() {
  if (!keyForm.hidden) return;
  const text = alertsError || (lastView && lastView.alertsOff) || '';
  // A flag such as --alerts=false would break after its hyphens, so each one sits in a span that does not wrap.
  if (alertsOffText.textContent !== text) {
    alertsOffText.replaceChildren(...text.split(/(--\S+)/).map((part, i) => (i % 2 ? el('span', 'flag', part) : part)));
  }
  alertsOff.hidden = !text;
  alertsOn.hidden = !alertsButtonShown;
}

function showSections() {
  const shown = keyForm.hidden && lastView !== null;
  barCount.hidden = !shown;
  waiting.hidden = !shown;
  notSent.hidden = !shown || nsList.children.length === 0;
  answered.hidden = !shown || answeredList.children.length === 0;
  later.hidden = !shown || laterList.children.length === 0;
  empty.hidden = !shown || lastView.groups.length > 0;
}

function removeGone(targets) {
  for (const [id, rec] of questions) {
    if (targets.has(id)) continue;
    const typed = hasText(rec);
    if (!typed && !holdsFocus(rec.root)) {
      questions.delete(id);
      rec.root.remove();
      continue;
    }
    // Folding would hide the typed text and the message below it, so a gone question keeps its open state.
    rec.section = 'gone';
    if (typed) stay.add(rec.root);
    else pendingMove = rec.root;
    showSummary(rec);
  }
}

function updateForms() {
  for (const rec of questions.values()) {
    const typed = hasText(rec);
    const closed = rec.section === 'gone' || rec.q.state === 'closed';
    rec.form.hidden = closed && !typed;
    if (closed && typed) {
      rec.buttons.forEach((b) => { b.hidden = true; });
      rec.error.textContent = 'This question was closed meanwhile.';
      rec.error.hidden = false;
    }
  }
}

function showCounts(view) {
  const count = view.groups.reduce((sum, g) => sum + g.sessions.reduce((n, s) => n + s.questions.length, 0), 0);
  barCount.classList.toggle('is-zero', count === 0);
  countNum.textContent = String(count);
  countNum.hidden = count === 0;
  countWord.textContent = count ? 'waiting for you' : 'Nothing waiting';

  const replies = view.later.filter((q) => q.laterReply).length;
  laterNew.hidden = replies === 0;
  laterNewCount.textContent = `${replies} new`;
  laterCount.textContent = String(view.later.length);
}

function openUnfold(view) {
  if (view.unfold === lastUnfold) return;
  lastUnfold = view.unfold;
  const rec = questions.get(view.unfold);
  const otherOpen = [...questions.values()].some((r) => r !== rec && r.root.open && !r.root.closest('details:not([open])'));
  if (rec && !otherOpen && userOpen.get(view.unfold) !== false) rec.root.open = true;
}

// An old page can misread the data of a new server. It waits for an answer that is not sent yet.
function reloadIfOld(version) {
  pageVersion ||= version;
  const unsent = [...questions.values()].some((rec) => rec.busy || hasText(rec) || (!rec.form.hidden && pressedOption(rec)));
  if (version !== pageVersion && !unsent && !alertsButton.disabled) location.reload();
}

function render(view) {
  lastView = view;
  pendingMove = null;
  stay.clear();
  showAlerts();

  const targets = new Map();
  const usedBlocks = new Set();
  const placements = [];
  const take = (q, container, section) => {
    let rec = questions.get(q.id);
    if (!rec) {
      rec = createQuestion(q);
      questions.set(q.id, rec);
    }
    updateQuestion(rec, q);
    targets.set(q.id, { container, section });
    return rec.root;
  };

  const projects = view.groups.map((g) => {
    const project = block(usedBlocks, PROJECT, g.project, g.project);
    const seenAddress = new Map();
    const sessions = g.sessions.map((s) => {
      const base = `${g.project}\n${s.address}`;
      const n = (seenAddress.get(base) || 0) + 1;
      seenAddress.set(base, n);
      const session = block(usedBlocks, SESSION, `${base}\n${n}`, s.name);
      placements.push([session.root, [session.head, ...s.questions.map((q) => take(q, session.root, 'waiting'))]]);
      return session.root;
    });
    placements.push([project.root, [project.head, ...sessions]]);
    return project.root;
  });
  placements.push([waiting, projects]);

  const answeredProjects = view.answered.map((g) => {
    const project = block(usedBlocks, ANSWERED_PROJECT, g.project, g.project || 'No project');
    project.count.textContent = String(g.questions.length);
    placements.push([project.root, [project.head, ...g.questions.map((q) => take(q, project.root, 'answered'))]]);
    return project.root;
  });
  placements.push([answeredList, answeredProjects]);
  placements.push([laterList, view.later.map((q) => take(q, laterList, 'later'))]);

  const rows = view.notSent.map(notSentRow);
  placements.push([nsList, rows.map((row) => row.root)]);

  removeGone(targets);
  for (const [parent, nodes] of placements) placeChildren(parent, nodes);

  for (const [id, target] of targets) {
    const rec = questions.get(id);
    if (rec.root.parentElement === target.container && rec.section !== target.section) {
      if (rec.section && !hasText(rec)) rec.root.open = false;
      // A closed group would hide text typed in a question that was answered or closed meanwhile.
      if (target.section === 'answered' && hasText(rec)) target.container.open = true;
      rec.section = target.section;
      for (const s of SECTIONS) rec.root.classList.toggle(`in-${s}`, s === rec.section);
    }
    showSummary(rec);
  }

  updateForms();

  for (const [key, b] of blocks) {
    if (!usedBlocks.has(key) && !b.root.isConnected) blocks.delete(key);
  }
  for (const [key, row] of nsRows) {
    if (!rows.includes(row) && !row.root.isConnected) nsRows.delete(key);
  }

  showCounts(view);
  showSections();
  openUnfold(view);
  if (firstRender) {
    firstRender = false;
    openFromHash();
  }
  reloadIfOld(view.version);
}

window.addEventListener('hashchange', openFromHash);

setInterval(() => {
  const now = new Date();
  for (const rec of questions.values()) writeTimes(rec, now);
}, 60000);

function keyBytes(base64url) {
  return Uint8Array.from(atob(base64url.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));
}

// The worker must be active before any subscribe, so this waits for ready.
async function startAlerts() {
  if (!('serviceWorker' in navigator) || !window.PushManager || !lastView.pushKey) return;
  try {
    await navigator.serviceWorker.register('/sw.js');
    pushReg = await navigator.serviceWorker.ready;
    const subscription = await pushReg.pushManager.getSubscription();
    if (!subscription) {
      alertsButtonShown = Notification.permission !== 'denied';
    } else if (lastView.alertsOff) {
      alertsButtonShown = Boolean(await post('/api/push/subscribe', subscription.toJSON()));
    }
  } catch (e) {
    alertsError = `Alerts cannot start: ${e.message || e.name}`;
  }
  showAlerts();
}

// iOS asks for permission only during a tap, so subscribe must be the first awaited call here.
alertsButton.addEventListener('click', async () => {
  alertsButton.disabled = true;
  try {
    const subscription = await pushReg.pushManager.subscribe({
      userVisibleOnly: true,
      applicationServerKey: keyBytes(lastView.pushKey),
    });
    const error = await post('/api/push/subscribe', subscription.toJSON());
    if (error) throw new Error(error);
    alertsButtonShown = false;
    alertsError = '';
  } catch (e) {
    alertsError = `Alerts did not turn on: ${e.message || e.name}`;
  } finally {
    alertsButton.disabled = false;
    showAlerts();
  }
});
let stream = null;
let retryTimer = 0;
let retryDelay = 2000;

function stopStream() {
  if (stream) stream.close();
  stream = null;
  clearTimeout(retryTimer);
  retryTimer = 0;
}

function showKeyForm() {
  stopStream();
  keyForm.hidden = false;
  alertsOff.hidden = true;
  alertsOn.hidden = true;
  showSections();
}

// The browser retries a dropped stream, but not one that got an HTTP error, such as a 401 or Tailscale Serve's 502 during a restart.
function connect() {
  stopStream();
  const source = new EventSource('/api/events');
  stream = source;
  source.addEventListener('state', (e) => {
    retryDelay = 2000;
    render(JSON.parse(e.data));
    if (!pushStarted) {
      pushStarted = true;
      startAlerts();
    }
  });
  source.addEventListener('error', async () => {
    if (source.readyState !== EventSource.CLOSED || stream !== source) return;
    stream = null;
    let status = 0;
    try {
      status = (await fetch('/api/state')).status;
    } catch {}
    if (stream) return;
    if (status === 401) {
      showKeyForm();
    } else if (keyForm.hidden) {
      retryTimer = setTimeout(connect, retryDelay);
      retryDelay = Math.min(retryDelay * 2, 30000);
    }
  });
}

keyForm.addEventListener('submit', async (e) => {
  e.preventDefault();
  if (unlockButton.disabled) return;
  unlockButton.disabled = true;
  keyError.hidden = true;
  try {
    const { status, error } = await request('/api/login', { key: keyInput.value.trim() });
    if (!error) {
      keyInput.value = '';
      keyForm.hidden = true;
      showSections();
      connect();
      return;
    }
    keyError.textContent = status === 401 ? 'That key is wrong.' : error;
    keyError.hidden = false;
  } finally {
    unlockButton.disabled = false;
  }
});

connect();
