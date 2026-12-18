'use strict';
// The KnockKnockie console. One page, no framework, no inline code. Everything shown is built with DOM calls and
// textContent, never with markup strings, so no value from the server or from a visitor can become markup. The icons
// are path data in ICONS, drawn into SVG elements with createElementNS.

const root = document.getElementById('app');
let me = null;        // { csrf, keyId, name, scopes, serverName, version, address, network, addressShared }; { passkeyRequired, csrf } until a passkey exists
let live = null;      // the open event stream of the overview
let timer = null;     // a polling timer of the current screen
let seq = 0;          // guards against a slow screen replacing a newer one
let progress = null;  // what the setup guide knows: { status, devices }
let landed = false;   // the first screen after sign-in may be the setup guide
let waiting = 0;      // knocks waiting for an answer (the badge of the Overview)
let routedTo = null;  // the screen before this one: a screen change moves, the first screen does not

// put appends children, skipping null, undefined and false (the DOM would write the text "null" for a null child).
function put(parent, ...kids) {
  for (const kid of kids.flat(Infinity)) {
    if (kid === undefined || kid === null || kid === false) continue;
    parent.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
}

// fill replaces the children of parent (replaceChildren would write the text "null" for a null child).
function fill(parent, ...kids) {
  parent.replaceChildren();
  put(parent, kids);
}

function h(tag, attrs, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') e.className = v;
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k === 'value') e.value = v;
    else if (['checked', 'disabled', 'selected', 'readOnly', 'hidden', 'multiple', 'open', 'draggable'].includes(k)) e[k] = true;
    else e.setAttribute(k, v === true ? '' : String(v));
  }
  put(e, kids);
  return e;
}

const has = (scope) => !!me && (me.scopes.includes(scope) || (scope === 'read' && me.scopes.includes('admin')));
const lines = (s) => s.split('\n').map((x) => x.trim()).filter(Boolean);
const words = (s) => s.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);
const rand = (n) => Array.from(crypto.getRandomValues(new Uint8Array(n)), (b) => (b % 36).toString(36)).join('');

// api calls the server. poll marks a call a timer makes (it does not count as activity for the idle timeout; the server
// honours the mark on a few read-only routes only). quiet leaves a 401 to the caller (a probe for a session).
async function api(method, path, body, poll, quiet) {
  const opt = { method, credentials: 'same-origin', headers: {} };
  if (poll && method === 'GET') opt.headers['X-KK-Poll'] = '1';
  if (method !== 'GET') opt.headers['X-CSRF-Token'] = me ? me.csrf : '';
  if (body !== undefined) {
    opt.headers['Content-Type'] = 'application/json';
    opt.body = JSON.stringify(body);
  }
  const res = await fetch(path, opt);
  const text = await res.text();
  let data = null;
  if (text) { try { data = JSON.parse(text); } catch (e) { data = null; } }
  if (res.status === 401 && !quiet && path !== '/ui/login' && path !== '/ui/passkey/login/finish') { signedOut(); throw new Error('unauthorized'); }
  if (res.status === 403 && data && data.error === 'passkey_required') { if (me) me.passkeyRequired = true; route(); throw new Error('passkey_required'); }
  if (!res.ok) {
    const err = new Error((data && data.error) || ('HTTP ' + res.status));
    err.status = res.status; err.data = data;
    throw err;
  }
  return data;
}

// ---- icons: one set, 24 grid, drawn with a 1.75 stroke in currentColor ----
const SVGNS = 'http://www.w3.org/2000/svg';
const ICONS = {
  overview: 'M4 4h7v7H4z M13 4h7v4h-7z M13 10h7v10h-7z M4 13h7v7H4z',
  rules: 'M12 3 5 6v5c0 4.500 3 8 7 10 4-2 7-5.500 7-10V6z M9 12l2 2 4-4',
  apps: 'M4 4h6v6H4z M14 4h6v6h-6z M4 14h6v6H4z M14 14h6v6h-6z',
  devices: 'M8 3h8a1 1 0 0 1 1 1v16a1 1 0 0 1-1 1H8a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1z M11 18h2',
  keys: 'M8 11a4 4 0 1 0 0 8 4 4 0 0 0 0-8z M11 12l8-8 M16 7l2 2 M14 9l2 2',
  webhooks: 'M13 3 5 13h6l-1 8 8-10h-6z',
  appearance: 'M12 3a9 9 0 1 0 0 18c1.100 0 1.500-.8 1.200-1.600-.3-.9.2-1.900 1.300-1.900H17a4 4 0 0 0 4-4c0-5-4-10.500-9-10.500z M7.500 11h.01 M10 7.500h.01 M15 8h.01',
  limits: 'M4 8h9 M17 8h3 M4 16h3 M11 16h9 M15 5v6 M9 13v6',
  about: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M12 11v5 M12 8h.01',
  setup: 'M4 7l2 2 3-3 M4 17l2 2 3-3 M13 8h7 M13 18h7',
  plus: 'M12 5v14 M5 12h14',
  x: 'M6 6l12 12 M18 6 6 18',
  check: 'M5 12.500l4.500 4.500L19 7',
  copy: 'M9 9h10v11H9z M5 15V4h10',
  trash: 'M4 7h16 M10 11v6 M14 11v6 M6 7l1 13h10l1-13 M9 7V4h6v3',
  more: 'M5 12h.01 M12 12h.01 M19 12h.01',
  clock: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M12 7v5l3 2',
  globe: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M3 12h18 M12 3c3 3 3 15 0 18 M12 3c-3 3-3 15 0 18',
  ban: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M5.600 5.600l12.800 12.800',
  xcircle: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M9 9l6 6 M15 9l-6 6',
  checkcircle: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M8.500 12.500l2.500 2.500 4.500-5',
  shieldx: 'M12 3 5 6v5c0 4.500 3 8 7 10 4-2 7-5.500 7-10V6z M9.500 9.500l5 5 M14.500 9.500l-5 5',
  undo: 'M9 14 4 9l5-5 M4 9h10a6 6 0 0 1 0 12h-3',
  search: 'M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14z M21 21l-4.500-4.500',
  chevron: 'M9 6l6 6-6 6',
  down: 'M6 9l6 6 6-6',
  up: 'M6 15l6-6 6 6',
  bell: 'M6 16v-5a6 6 0 0 1 12 0v5l2 2H4z M10 21h4',
  bellx: 'M6 16v-5a6 6 0 0 1 12 0v5l2 2H4z M10 21h4 M3 3l18 18',
  lock: 'M6 11h12v9H6z M8 11V8a4 4 0 0 1 8 0v3',
  link: 'M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1 M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1',
  network: 'M3 10a13 13 0 0 1 18 0 M6 13.500a8.500 8.500 0 0 1 12 0 M9 17a4 4 0 0 1 6 0 M12 20h.01',
  menu: 'M4 7h16 M4 12h16 M4 17h16',
  logout: 'M9 4H5v16h4 M16 8l4 4-4 4 M20 12H9',
  external: 'M14 4h6v6 M20 4l-9 9 M18 14v5H5V6h5',
  grip: 'M9 6h.01 M9 12h.01 M9 18h.01 M15 6h.01 M15 12h.01 M15 18h.01',
  edit: 'M4 20h4L19 9l-4-4L4 16z M13 7l4 4',
  send: 'M21 3 3 10l7 3 3 7z M10 13l11-10',
  refresh: 'M20 11a8 8 0 0 0-14-4L4 9 M4 4v5h5 M4 13a8 8 0 0 0 14 4l2-2 M20 20v-5h-5',
  apple: 'M12 7.500c1-1.500 2.400-2 3.500-1.800-.1 1.600-1 2.600-2.300 3.300 M8.400 8.600C6.500 9.600 5.800 12.200 6.800 15c1 2.800 2.600 5 4.200 5 .8 0 1.200-.4 2-.4s1.200.4 2 .4c1.600 0 3-2.200 3.800-4.300-2.200-.9-2.600-4.200-.3-5.500-1-1.400-2.600-1.700-3.500-1.700-1.200 0-1.800.6-2.800.6s-1.500-.6-2.700-.6c-.4 0-.9.100-1.100.2z',
  android: 'M6.500 14a5.500 5.500 0 0 1 11 0z M9.500 11h.01 M14.500 11h.01 M8.500 6.500 7.500 5 M15.500 6.500l1-1.500 M6.500 16.500h11V19a1 1 0 0 1-1 1h-9a1 1 0 0 1-1-1z',
  windows: 'M4 5.500l7-1V11H4z M13 4.300 20 3v8h-7z M4 13h7v6.500l-7-1z M13 13h7v8l-7-1.300z',
  linux: 'M4 5h16v14H4z M7 10l3 2-3 2 M12 15h4',
  monitor: 'M3 5h18v11H3z M8 20h8 M12 16v4',
  chrome: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z M12 9h8 M9.400 13.500 5.400 6.600 M14.600 13.500l-4 6.900',
  safari: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M15.500 8.500l-2 5-5 2 2-5z',
  firefox: 'M12 3a9 9 0 1 0 9 9c-2 1-5 0-6-2s-1-5-3-7z',
  user: 'M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8z M4 20c0-4 4-6 8-6s8 2 8 6',
  passkeys: 'M9 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8z M2 20c0-3.500 3-5.500 7-5.500 1.200 0 2.200.2 3 .5 M17 12a3 3 0 1 0 0 6 3 3 0 0 0 0-6z M17 18v3 M17 20h2',
};
function icon(name, cls) {
  const s = document.createElementNS(SVGNS, 'svg');
  s.setAttribute('viewBox', '0 0 24 24');
  s.setAttribute('class', 'ic' + (cls ? ' ' + cls : ''));
  s.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS(SVGNS, 'path');
  p.setAttribute('d', ICONS[name] || ICONS.globe);
  s.appendChild(p);
  return s;
}

function osIcon(c) {
  const s = c ? ((c.system || '') + ' ' + (c.device || '')).toLowerCase() : '';
  if (/ios|iphone|ipad|mac/.test(s)) return 'apple';
  if (/android/.test(s)) return 'android';
  if (/windows/.test(s)) return 'windows';
  if (/linux|ubuntu|debian|fedora|chrome os|cros/.test(s)) return 'linux';
  return 'monitor';
}
function browserIcon(c) {
  const b = c ? (c.browser || '').toLowerCase() : '';
  if (/safari/.test(b) && !/chrome/.test(b)) return 'safari';
  if (/firefox|gecko/.test(b)) return 'firefox';
  if (/chrome|chromium|edge|opera|samsung|brave|vivaldi/.test(b)) return 'chrome';
  return 'globe';
}
function platIcon(p) { return p === 'ios' ? 'apple' : p === 'android' ? 'android' : 'devices'; }
// flag turns a two-letter country code into its flag emoji (regional indicator letters); '' when it is not one.
function flag(cc) {
  if (!/^[A-Za-z]{2}$/.test(cc || '')) return '';
  return String.fromCodePoint(...cc.toUpperCase().split('').map((c) => 0x1F1E6 + c.charCodeAt(0) - 65));
}


// ---- motion: one place. Transform and opacity only (height only where there is no transform for it: a disclosure that
// opens), 120-260 ms, strong ease-out for things that enter and leave, ease-in-out for things that move on screen. All of it
// is WAAPI or a CSS transition, so it can be interrupted and retargets from where it is; with reduced motion nothing moves,
// things fade. ----
const EASE = 'cubic-bezier(0.23, 1, 0.32, 1)';
const EASE_MOVE = 'cubic-bezier(0.77, 0, 0.175, 1)';
const calmMotion = window.matchMedia ? window.matchMedia('(prefers-reduced-motion: reduce)') : { matches: false };
const frames = (from, to) => (calmMotion.matches ? [{ opacity: from.opacity === undefined ? 1 : from.opacity }, { opacity: to.opacity === undefined ? 1 : to.opacity }] : [from, to]);
function animate(el, from, to, ms, easing, fill) {
  if (!el.animate) return null;
  return el.animate(frames(from, to), { duration: ms, easing: easing || EASE, fill: fill || 'none' });
}
function inView(r) { return r.bottom > 0 && r.top < window.innerHeight && r.right > 0 && r.left < window.innerWidth; }

// morph replaces the content of a container and animates what changed: an element carrying data-key that is new enters, one
// that is gone leaves (a copy fades where it was), one that is still there moves from where it was to where it is (FLIP).
// The first fill of an empty container does not animate: nothing on first paint delays content.
function morph(container, ...kids) {
  const first = container.childElementCount === 0;
  const olds = new Map();
  const ticks = new Map();
  const anchorKey = (el) => { const p = el.parentElement && el.parentElement.closest('[data-key]'); return p && container.contains(p) ? p.dataset.key : null; };
  if (!first) {
    const rects = new Map();
    const els = [...container.querySelectorAll('[data-key]')];
    for (const el of els) rects.set(el.dataset.key, el.getBoundingClientRect());
    for (const el of els) olds.set(el.dataset.key, { el, rect: rects.get(el.dataset.key), anchor: anchorKey(el) });
    for (const o of olds.values()) o.anchorRect = o.anchor ? rects.get(o.anchor) : null;
    for (const el of container.querySelectorAll('[data-tick]')) ticks.set(el.dataset.tick, el.textContent);
  }
  fill(container, ...kids);
  if (first) return;
  let n = 0;
  const seen = new Set();
  const els = [...container.querySelectorAll('[data-key]')];
  const rects = new Map();
  for (const el of els) rects.set(el.dataset.key, el.getBoundingClientRect());
  for (const el of els) {
    const k = el.dataset.key;
    seen.add(k);
    const was = olds.get(k);
    const anchor = anchorKey(el);
    if (!was) {
      if (anchor && !olds.has(anchor)) continue; // inside something that is itself new: that enters
      const delay = 90 + Math.min(n++, 4) * 40; // the others make room first
      const to = { opacity: 1, transform: 'none' };
      el.animate(frames({ opacity: 0, transform: el.tagName === 'TR' ? 'none' : 'translateY(-6px)' }, to), { duration: 220, easing: EASE, delay, fill: 'backwards' });
      if (el.hasAttribute('data-flash')) { setTimeout(() => el.classList.add('fresh'), delay); setTimeout(() => el.classList.remove('fresh'), 1500 + delay); }
      continue;
    }
    if (el.tagName === 'TR' || calmMotion.matches) continue;
    const now = rects.get(k);
    let dx; let dy;
    if (anchor && anchor === was.anchor && rects.get(anchor)) { // relative to what it sits in: that moves by itself
      const ar = rects.get(anchor);
      dx = (was.rect.left - was.anchorRect.left) - (now.left - ar.left);
      dy = (was.rect.top - was.anchorRect.top) - (now.top - ar.top);
    } else { dx = was.rect.left - now.left; dy = was.rect.top - now.top; }
    if (Math.abs(dx) > 1 || Math.abs(dy) > 1) animate(el, { transform: 'translate(' + dx + 'px,' + dy + 'px)' }, { transform: 'none' }, 240, EASE_MOVE);
  }
  for (const [k, o] of olds) {
    if (seen.has(k) || o.el.tagName === 'TR' || !inView(o.rect)) continue;
    if (o.anchor && !seen.has(o.anchor)) continue; // it goes with what it sat in
    const g = o.el.cloneNode(true);
    g.removeAttribute('data-key');
    for (const x of g.querySelectorAll('[data-key]')) x.removeAttribute('data-key');
    g.setAttribute('aria-hidden', 'true');
    g.classList.add('ghost');
    g.style.left = o.rect.left + 'px'; g.style.top = o.rect.top + 'px'; g.style.width = o.rect.width + 'px'; g.style.height = o.rect.height + 'px';
    document.body.appendChild(g);
    const a = animate(g, { opacity: 1, transform: 'none' }, { opacity: 0, transform: 'translateY(-4px)' }, 160, EASE, 'forwards');
    if (a) a.onfinish = () => g.remove(); else g.remove();
  }
  for (const el of container.querySelectorAll('[data-tick]')) {
    const was = ticks.get(el.dataset.tick);
    if (was !== undefined && was !== el.textContent) tickNumber(el, Number(was), Number(el.textContent));
  }
}
// tickNumber: a counter that changed rolls from the direction it moved
function tickNumber(el, from, to) {
  const up = !(to < from);
  animate(el, { opacity: 0, transform: 'translateY(' + (up ? '45%' : '-45%') + ')' }, { opacity: 1, transform: 'none' }, 200, EASE);
}
// reveal shows or hides an element that carries the class "hidden" (display:none), growing or shrinking it; it returns whether it is shown
function reveal(el, on) {
  const show = on === undefined ? el.classList.contains('hidden') : on;
  if (el._reveal) { el._reveal.cancel(); el._reveal = null; }
  if (show) {
    el.classList.remove('hidden');
    if (calmMotion.matches || !el.animate) return true;
    const hh = el.offsetHeight;
    el.classList.add('moving');
    const a = el._reveal = el.animate([{ height: '0px', opacity: 0 }, { height: hh + 'px', opacity: 1 }], { duration: 200, easing: EASE });
    a.onfinish = a.oncancel = () => { el.classList.remove('moving'); if (el._reveal === a) el._reveal = null; };
    return true;
  }
  if (el.classList.contains('hidden')) return false;
  if (calmMotion.matches || !el.animate) { el.classList.add('hidden'); return false; }
  const hh = el.offsetHeight;
  el.classList.add('moving');
  const a = el._reveal = el.animate([{ height: hh + 'px', opacity: 1 }, { height: '0px', opacity: 0 }], { duration: 160, easing: EASE });
  a.onfinish = () => { el.classList.remove('moving'); el.classList.add('hidden'); if (el._reveal === a) el._reveal = null; };
  return false;
}
// smoothDetails: a <details> whose content grows and shrinks (its last child) instead of snapping
function toggleDetails(el, open) {
  const want = open === undefined ? !el.open : open;
  const content = el.lastElementChild;
  if (el._anim) { el._anim.cancel(); el._anim = null; }
  if (calmMotion.matches || !content || content === el.firstElementChild || !el.animate) { el.open = want; return; }
  const from = el.open ? content.getBoundingClientRect().height : 0;
  if (want) {
    el.open = true;
    const to = content.getBoundingClientRect().height;
    el.classList.add('moving');
    const a = el._anim = content.animate([{ height: from + 'px', opacity: from ? 1 : 0 }, { height: to + 'px', opacity: 1 }], { duration: 200, easing: EASE });
    a.onfinish = a.oncancel = () => { el.classList.remove('moving'); if (el._anim === a) el._anim = null; };
  } else {
    el.classList.add('moving');
    const a = el._anim = content.animate([{ height: from + 'px', opacity: 1 }, { height: '0px', opacity: 0 }], { duration: 160, easing: EASE });
    a.onfinish = () => { el.open = false; el.classList.remove('moving'); if (el._anim === a) el._anim = null; };
    a.oncancel = () => el.classList.remove('moving');
  }
}
document.addEventListener('click', (ev) => {
  const sum = ev.target instanceof Element ? ev.target.closest('details.adv > summary, details.step > summary') : null;
  if (!sum) return;
  ev.preventDefault();
  const el = sum.parentElement;
  const willOpen = !el.open;
  toggleDetails(el);
  // what is open is part of the address: an open guide step, the Advanced disclosure
  if (el.dataset.step) setSub(willOpen ? el.dataset.step : '');
  else if (el.dataset.sub) setSub(willOpen ? el.dataset.sub : '');
});
// the removal of an element from a column: it fades and the ones after it move up
function leave(el) {
  const sibs = [...el.parentElement.children].filter((x) => x !== el);
  const before = sibs.map((x) => x.getBoundingClientRect().top);
  const a = animate(el, { opacity: 1 }, { opacity: 0 }, 140, EASE, 'forwards');
  const done = () => {
    const tops = sibs.map((x) => x.getBoundingClientRect().top);
    el.remove();
    sibs.forEach((x, i) => { const d = before[i] - x.getBoundingClientRect().top; if (Math.abs(d) > 1) animate(x, { transform: 'translateY(' + d + 'px)' }, { transform: 'none' }, 220, EASE_MOVE); void tops; });
  };
  if (a) a.onfinish = done; else done();
}
// skeleton: the shape of a screen while it loads (shown only when loading takes longer than a blink)
function skeleton() {
  const bar = (w, hh) => { const i = h('i'); i.style.width = w; i.style.height = hh; return i; };
  return h('div', { class: 'skel', 'aria-hidden': 'true' }, bar('140px', '22px'), bar('260px', '12px'),
    h('div', { class: 'card flush' }, [0, 1, 2].map(() => h('div', { class: 'li' }, bar('28px', '28px'), h('div', { class: 'main' }, bar('40%', '12px'), bar('65%', '10px'))))));
}

// ---- time: relative in the text, absolute in the title; the page keeps the text fresh ----
const timeEls = new Set();
function rel(iso) {
  const s = Math.round((new Date(iso).getTime() - Date.now()) / 1000);
  const a = Math.abs(s);
  let t;
  if (a < 45) t = a < 5 ? 'now' : a + ' s';
  else if (a < 5400) t = Math.round(a / 60) + ' min';
  else if (a < 129600) t = Math.round(a / 3600) + ' h';
  else t = Math.round(a / 86400) + ' d';
  if (t === 'now') return 'just now';
  return s > 0 ? 'in ' + t : t + ' ago';
}
function when(iso) { return iso ? new Date(iso).toLocaleString() : ''; }
function ago(iso) {
  if (!iso) return h('span', { class: 'faint' }, 'never');
  const el = h('time', { datetime: iso, title: when(iso) }, rel(iso));
  timeEls.add(el);
  return el;
}
// left is the time until an expiry: "55 min left", or "expired".
function left(iso) {
  const s = Math.round((new Date(iso).getTime() - Date.now()) / 1000);
  if (s <= 0) return 'expired';
  if (s < 90) return s + ' s left';
  if (s < 5400) return Math.round(s / 60) + ' min left';
  if (s < 172800) return Math.round(s / 3600) + ' h left';
  return Math.round(s / 86400) + ' d left';
}
function span(secs) {
  if (!secs) return '';
  if (secs % 86400 === 0) return secs / 86400 + ' d';
  if (secs % 3600 === 0) return secs / 3600 + ' h';
  if (secs % 60 === 0) return secs / 60 + ' min';
  return secs + ' s';
}
// rings count down to an expiry: the arc is the time left out of the time the thing lasts
const rings = new Set();
function ring(fromIso, toIso) {
  const R = 15; const C = 2 * Math.PI * R;
  const svg = document.createElementNS(SVGNS, 'svg');
  svg.setAttribute('viewBox', '0 0 36 36');
  const mk = (cls) => { const c = document.createElementNS(SVGNS, 'circle'); c.setAttribute('cx', '18'); c.setAttribute('cy', '18'); c.setAttribute('r', String(R)); c.setAttribute('class', cls); svg.appendChild(c); return c; };
  mk('bg');
  const fg = mk('fg');
  fg.setAttribute('stroke-dasharray', String(C));
  const lab = h('b', null, '');
  const el = h('div', { class: 'ring', role: 'img', 'aria-label': 'time left' }, svg, lab);
  const r = { el, fg, lab, from: new Date(fromIso).getTime(), to: new Date(toIso).getTime(), C };
  rings.add(r);
  tickRing(r);
  return el;
}
function tickRing(r) {
  const now = Date.now();
  const frac = Math.max(0, Math.min(1, (r.to - now) / Math.max(1, r.to - r.from)));
  r.fg.setAttribute('stroke-dashoffset', String(r.C * (1 - frac)));
  const s = Math.max(0, Math.round((r.to - now) / 1000));
  r.lab.textContent = s >= 3600 ? Math.round(s / 3600) + 'h' : s >= 90 ? Math.round(s / 60) + 'm' : s + 's';
  r.el.setAttribute('title', left(new Date(r.to).toISOString()));
}
setInterval(() => {
  for (const el of timeEls) { if (el.isConnected) el.textContent = rel(el.getAttribute('datetime')); else timeEls.delete(el); }
  for (const r of rings) { if (r.el.isConnected) tickRing(r); else rings.delete(r); }
}, 1000);

function client(c) { return c ? [c.browser, c.system, c.device].filter(Boolean).join(' · ') : ''; }
function where(ip, country) { return ip + (country ? ' (' + country + ')' : ''); }
// from: the flag and the address of a visitor
function from(ip, country) {
  return h('span', { class: 'fr', title: country ? where(ip, country) : ip }, flag(country), flag(country) ? ' ' : '', h('span', { class: 'mono' }, ip));
}
// clientBits: the browser and system as two small icons and the browser's name
function clientBits(c) {
  if (!c || (!c.browser && !c.system)) return null;
  return h('span', { class: 'cb', title: client(c) }, icon(browserIcon(c)), c.browser || '', c.system ? icon(osIcon(c)) : null);
}

// ---- small parts ----
function dot(kind) { return h('span', { class: 'dot ' + (kind || '') }); }
function tag(text, kind, title, ic) { return h('span', { class: 'tag ' + (kind || ''), title: title || null }, ic ? icon(ic) : null, text); }
function empty(ic, title, text, ...actions) {
  return h('div', { class: 'empty' }, icon(ic || 'about', 'lg'), h('div', { class: 'grow' }, h('strong', null, title), text), actions.length ? h('div', { class: 'row' }, actions) : null);
}
// btn: opts.kind primary|danger|quiet|ib, opts.icon, opts.title (also the accessible name of an icon-only button)
function btn(label, opts, onclick) {
  const o = opts || {};
  return h('button', {
    type: o.submit ? 'submit' : 'button', class: [o.kind, o.cls].filter(Boolean).join(' ') || null, disabled: o.disabled, title: o.title || null,
    'aria-label': label ? null : (o.title || null), 'aria-expanded': o.expanded, onclick: onclick || null,
  }, o.icon ? icon(o.icon) : null, label);
}
const ib = (ic, title, onclick, kind) => btn('', { kind: 'ib' + (kind ? ' ' + kind : ''), icon: ic, title }, onclick);
function copyButton(text, label, quiet) {
  const b = h('button', { type: 'button', class: quiet ? 'quiet' : null }, icon('copy'), label || 'Copy');
  b.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(typeof text === 'function' ? text() : text);
      fill(b, icon('check'), 'Copied');
      setTimeout(() => { fill(b, icon('copy'), label || 'Copy'); }, 1500);
    } catch (e) { toast('Select the text and copy it yourself: this browser did not allow copying.', 'err'); }
  });
  return b;
}
function codeBlock(text) {
  return h('div', { class: 'pre' }, h('pre', null, text), copyButton(text, 'Copy', true));
}
function sec(title, count, ...right) {
  return h('div', { class: 'sec' }, title, count !== null && count !== undefined && count !== '' ? h('span', { class: 'n' }, count) : null, h('span', { class: 'sp' }), right);
}
function head(title, sub, ...acts) {
  return h('div', { class: 'head' }, h('div', null, h('h1', { tabindex: '-1' }, title), sub ? h('div', { class: 'sub' }, sub) : null), acts.length ? h('div', { class: 'acts' }, acts) : null);
}

let toasts = null;
function toast(text, kind) {
  if (!toasts) { toasts = h('div', { class: 'toasts', role: 'status', 'aria-live': 'polite' }); put(document.body, toasts); }
  const t = h('div', { class: 'toast ' + (kind || '') }, icon(kind === 'err' ? 'xcircle' : 'checkcircle'), text);
  put(toasts, t);
  t.getBoundingClientRect(); // the first frame is the hidden one; the class then lets it come in from the edge it leaves by
  t.classList.add('in');
  setTimeout(() => { t.classList.remove('in'); setTimeout(() => leave(t), 120); }, kind === 'err' ? 7000 : 3200);
}

// ---- popovers: menus and the "?" help ----
let pop = null;
function closePop(back) {
  if (!pop) return;
  const el = pop.el;
  pop.anchor.setAttribute('aria-expanded', 'false');
  if (back) pop.anchor.focus();
  pop = null;
  el.classList.remove('in'); // it leaves the way it came, towards its trigger
  el.setAttribute('aria-hidden', 'true');
  el.style.pointerEvents = 'none';
  setTimeout(() => el.remove(), 130);
}
function openPop(anchor, content, cls) {
  const was = pop && pop.anchor === anchor;
  closePop();
  if (was) return;
  const el = h('div', { class: 'pop ' + (cls || ''), role: cls === 'tip' ? 'tooltip' : 'menu' }, content);
  put(document.body, el);
  anchor.setAttribute('aria-expanded', 'true');
  const r = anchor.getBoundingClientRect();
  const w = el.offsetWidth; const hh = el.offsetHeight;
  let x = Math.min(Math.max(8, r.left), window.innerWidth - w - 8);
  let y = r.bottom + 4;
  if (y + hh > window.innerHeight - 8) y = Math.max(8, r.top - hh - 4);
  el.style.left = x + 'px';
  el.style.top = y + 'px';
  // it grows out of its trigger: the origin is the middle of the anchor, on the edge that faces it
  el.style.transformOrigin = Math.round(Math.min(Math.max(0, r.left + r.width / 2 - x), w)) + 'px ' + (y > r.top ? '0' : '100%');
  el.getBoundingClientRect();
  el.classList.add('in');
  pop = { el, anchor };
  const first = el.querySelector('button');
  if (first && cls !== 'tip') first.focus();
}
document.addEventListener('click', (e) => { if (pop && !pop.el.contains(e.target) && !pop.anchor.contains(e.target)) closePop(false); });
document.addEventListener('keydown', (e) => {
  if (!pop) return;
  if (e.key === 'Escape') { closePop(true); return; }
  if (pop.el.getAttribute('role') === 'menu' && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
    const items = [...pop.el.querySelectorAll('button')];
    const i = items.indexOf(document.activeElement);
    items[(i + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length].focus();
    e.preventDefault();
  }
});
window.addEventListener('scroll', () => closePop(false), true);
window.addEventListener('resize', () => closePop(false));
// menu: items are { label, icon, onclick, danger } or null for a divider
function menuButton(anchor, items) {
  anchor.setAttribute('aria-haspopup', 'menu');
  anchor.setAttribute('aria-expanded', 'false');
  anchor.addEventListener('click', (ev) => {
    ev.stopPropagation();
    openPop(anchor, items().map((it) => (it ? h('button', { type: 'button', class: it.danger ? 'danger' : null, onclick: () => { closePop(false); it.onclick(); } }, it.icon ? icon(it.icon) : null, it.label) : h('div', { class: 'sepl' }))));
  });
  return anchor;
}
function moreMenu(title, items) { return menuButton(ib('more', title, null), items); }
// help: a small "?" that explains in a popover what would otherwise be a paragraph
function help(text) {
  const b = h('button', { type: 'button', class: 'help', 'aria-label': 'What is this?', 'aria-haspopup': 'true', 'aria-expanded': 'false' }, '?');
  b.addEventListener('click', (ev) => { ev.stopPropagation(); openPop(b, text, 'tip'); });
  return b;
}

const FAIL = {
  etag_mismatch: 'The settings changed somewhere else since this page loaded. Reload and make the change again.',
  fixed: 'This is fixed by the configuration file or the environment; change it there.',
  invalid: 'Not saved: that does not validate.',
  scope: 'This key does not have the scope for that.',
  storage_error: 'The change could not be written to the state directory.',
  rate_limited: 'Too many requests. Wait a moment.',
  no_push_registration: 'This phone has not registered for notifications yet. Open the app once.',
  admin_listener_only: 'Admin calls are only accepted on the console listener.',
  passkey_cancelled: 'The passkey prompt was closed or timed out. Try again.',
  passkey_exists: 'This passkey is already registered here.',
  passkey_host: 'Passkeys need a host name, not an IP address. Open the console at its https address (or http://localhost:PORT on the server itself).',
  passkey_invalid: 'That passkey could not be verified. Try again, or use another authenticator.',
  passkey_unsupported: 'This browser cannot make passkeys here. Passkeys need https (or localhost) and a recent browser.',
  passkey_only: 'The console signs in with a passkey now.',
  passkey_limit: 'That is the most passkeys there can be. Remove one first.',
  challenge_expired: 'That took too long. Try again.',
  last_passkey: 'This is the only passkey. Add another one before removing it. If every passkey is lost, run "knockknockie passkeys reset" on the server.',
  unknown_passkey: 'That passkey is gone.',
  recover_unavailable: 'This recovery link has expired or was already used. Run "knockknockie passkeys reset" on the server for a new one.',
  reauth_required: 'Confirm with an existing passkey first.',
  https_required: 'Open the console over https: this page was reached over plain http.',
};
function failText(e) { return FAIL[e.message] || ('Failed: ' + e.message); }
function note(kind, text, details) {
  return h('div', { class: 'msg ' + kind, role: kind === 'err' ? 'alert' : null }, icon(kind === 'err' ? 'xcircle' : kind === 'ok' ? 'checkcircle' : 'about'),
    h('div', null, text, details && details.length ? h('ul', null, details.map((d) => h('li', null, d))) : null));
}
// fail shows an error where it happened (box) and, when there is no box, as a toast.
function fail(box, e) {
  if (e.message === 'unauthorized' || e.message === 'passkey_required') return;
  if (!box) { toast(failText(e), 'err'); return; }
  fill(box, note('err', failText(e), e.data && e.data.details));
}

// field wraps a control with its label, hint and an inline error slot.
function field(label, control, hint, cls) {
  const err = h('div', { class: 'err', hidden: true });
  const f = h('div', { class: 'field ' + (cls || '') }, label ? h('label', null, label) : null, control, hint ? h('div', { class: 'hint' }, hint) : null, err);
  f.invalid = (text) => { err.hidden = !text; err.textContent = text || ''; control.setAttribute('aria-invalid', text ? 'true' : 'false'); };
  return f;
}

// ---- settings document (rules, apps, limits, appearance share one document and one etag) ----
let W = null;
async function loadSettings(poll) {
  const r = await api('GET', '/api/v1/settings', undefined, poll);
  W = { etag: r.etag, doc: r.settings, fixed: r.fixed };
  return W;
}
// commit saves the document as it is. On failure the server's version is loaded again so the screen never lies.
// A failed save is redrawn over by the caller, so its error is carried to the next view that has a message box.
let carriedFail = null;
function showCarried(box) { if (carriedFail) { const e = carriedFail; carriedFail = null; fail(box, e); } }
async function commit(box, okText) {
  try {
    const r = await api('PUT', '/api/v1/settings', { etag: W.etag, settings: W.doc });
    W = { etag: r.etag, doc: r.settings, fixed: r.fixed };
    if (box) box.replaceChildren();
    toast(okText || 'Saved. It applies to the next request.');
    return true;
  } catch (e) {
    fail(box, e);
    try { await loadSettings(); } catch (e2) { /* shown above */ }
    carriedFail = e;
    setTimeout(() => { if (carriedFail === e) carriedFail = null; }, 0);
    return false;
  }
}
const isFixed = (path) => !!W && W.fixed.includes(path);
function fixedTag(path) { return isFixed(path) ? h('span', { class: 'fixed', title: 'Fixed by the configuration file or the environment', 'aria-label': 'fixed by configuration' }, icon('lock')) : null; }
function getPath(o, p) { return p.split('.').reduce((x, k) => x[k], o); }
function setPath(o, p, v) { const ks = p.split('.'); const last = ks.pop(); ks.reduce((x, k) => x[k], o)[last] = v; }

function bound(path, kind, onchange) {
  const cur = getPath(W.doc, path);
  const dis = isFixed(path);
  let el;
  if (kind === 'lines') {
    el = h('textarea', { disabled: dis, onchange: () => { setPath(W.doc, path, lines(el.value)); if (onchange) onchange(); } });
    el.value = cur.join('\n');
  } else if (kind === 'int') {
    el = h('input', { type: 'number', disabled: dis, onchange: () => { setPath(W.doc, path, parseInt(el.value, 10) || 0); if (onchange) onchange(); } });
    el.value = cur;
  } else if (kind === 'bool') {
    el = h('input', { type: 'checkbox', disabled: dis, onchange: () => { setPath(W.doc, path, el.checked); if (onchange) onchange(); } });
    el.checked = !!cur;
  } else if (Array.isArray(kind)) { // a choice: [[value, label], ...]
    el = h('select', { disabled: dis, onchange: () => { setPath(W.doc, path, el.value); if (onchange) onchange(); } }, kind.map(([v, l]) => h('option', { value: v }, l)));
    el.value = cur;
  } else {
    el = h('input', { type: 'text', disabled: dis, onchange: () => { setPath(W.doc, path, el.value); if (onchange) onchange(); } });
    el.value = cur;
  }
  return el;
}
function setting(label, path, kind, hint, onchange) {
  const f = field(null, bound(path, kind, onchange), hint);
  f.prepend(h('label', null, label, fixedTag(path)));
  return f;
}

// srow: one row of a settings list: the label (and a short hint) on the left, the control on the right
function srow(label, control, hint, wide, extra) {
  return h('div', { class: 'srow' }, h('div', { class: 'sl' }, h('b', null, label, extra), hint ? h('small', null, hint) : null), h('div', { class: 'sc' + (wide ? ' wide' : '') }, control));
}
function setrow(label, path, kind, hint, onchange, wide) {
  return srow(label, bound(path, kind, onchange), hint, wide, fixedTag(path));
}

// ---- shell: the sidebar (a rail at medium widths, a drawer on phones) and the page ----
const NAV = [
  ['Activity', [['overview', 'Overview', 'read']]],
  ['Access', [['rules', 'Rules', 'admin'], ['apps', 'Apps', 'admin'], ['devices', 'Devices', 'admin']]],
  ['Integrations', [['keys', 'API keys', 'admin'], ['webhooks', 'Webhooks', 'admin']]],
  ['Settings', [['appearance', 'Appearance', 'admin'], ['limits', 'Limits', 'admin'], ['passkeys', 'Passkeys', 'admin'], ['about', 'About', 'read']]],
];
const TITLES = { notfound: 'Not found', setup: 'Setup', overview: 'Overview', rules: 'Rules', apps: 'Apps', devices: 'Devices', keys: 'API keys', webhooks: 'Webhooks', appearance: 'Appearance', limits: 'Limits', passkeys: 'Passkeys', about: 'About' };

function stopLive() {
  if (live) { live.close(); live = null; }
  if (timer) { clearInterval(timer); timer = null; }
}

let badgeTimer = null;
function signedOut() {
  stopLive();
  clearInterval(badgeTimer); badgeTimer = null;
  me = null; progress = null; landed = false; waiting = 0; shellFor = null; routedTo = null;
  showLogin();
}

function setWaiting(n) {
  const was = waiting;
  waiting = n;
  for (const el of document.querySelectorAll('[data-waiting]')) {
    el.textContent = n;
    if (n !== was && n > 0) animate(el, was === 0 ? { opacity: 0, transform: 'scale(0.7)' } : { opacity: 0, transform: 'translateY(' + (n > was ? '45%' : '-45%') + ')' }, { opacity: 1, transform: 'none' }, 200, EASE);
    el.classList.toggle('hidden', n === 0);
  }
}

// ---- passkeys (WebAuthn): the server sends binary values as base64url, the browser wants buffers ----
function unb64(text) {
  const bin = atob(text.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (text.length % 4)) % 4));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}
function b64u(buf) {
  let bin = '';
  for (const b of new Uint8Array(buf)) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}
const passkeysOK = () => !!(window.PublicKeyCredential && navigator.credentials && navigator.credentials.create);
function packCredential(c) {
  const r = c.response;
  const out = { clientDataJSON: b64u(r.clientDataJSON) };
  if (r.attestationObject) out.attestationObject = b64u(r.attestationObject);
  if (r.authenticatorData) out.authenticatorData = b64u(r.authenticatorData);
  if (r.signature) out.signature = b64u(r.signature);
  if (r.userHandle && r.userHandle.byteLength) out.userHandle = b64u(r.userHandle);
  return { id: c.id, rawId: b64u(c.rawId), type: c.type, response: out };
}
// ceremony runs one WebAuthn exchange: the server's options (begin), the browser's prompt, and the answer back (finish).
// kind is 'create' (register a passkey) or 'get' (prove one).
async function ceremony(kind, beginPath, beginBody, finishPath, finishExtra) {
  if (!passkeysOK()) throw new Error('passkey_unsupported');
  const r = await api('POST', beginPath, beginBody);
  const pk = r.publicKey;
  let cred;
  try {
    if (kind === 'create') {
      cred = await navigator.credentials.create({ publicKey: { ...pk, challenge: unb64(pk.challenge), user: { ...pk.user, id: unb64(pk.user.id) },
        excludeCredentials: (pk.excludeCredentials || []).map((c) => ({ ...c, id: unb64(c.id) })) } });
    } else {
      cred = await navigator.credentials.get({ publicKey: { ...pk, challenge: unb64(pk.challenge) } });
    }
  } catch (e) {
    throw new Error(e && e.name === 'InvalidStateError' ? 'passkey_exists' : e && e.name === 'SecurityError' ? 'passkey_host' : 'passkey_cancelled');
  }
  if (!cred) throw new Error('passkey_cancelled');
  return api('POST', finishPath, { id: r.id, ...finishExtra, credential: packCredential(cred) });
}
// addPasskey registers another passkey for a signed-in console. A passkey was proven at sign-in, which is good for five
// minutes; later the server asks for a fresh proof first, which is done here with one more prompt.
async function addPasskey(name) {
  const attempt = () => ceremony('create', '/ui/passkey/register/begin', { name }, '/ui/passkey/register/finish', {});
  try { return await attempt(); } catch (e) {
    if (e.message !== 'reauth_required') throw e;
    await ceremony('get', '/ui/passkey/reauth/begin', undefined, '/ui/passkey/reauth/finish', {});
    return attempt();
  }
}

async function showLogin(message) {
  stopLive();
  document.title = 'Sign in · KnockKnockie';
  let info = { passkeys: false };
  try { info = await api('GET', '/ui/signin'); } catch (e) { /* the key form below still works */ }
  const box = h('div', { class: 'msgs' });
  let form;
  if (info.passkeys) {
    const go = async () => {
      fill(box);
      try {
        me = await ceremony('get', '/ui/passkey/login/begin', undefined, '/ui/passkey/login/finish', {});
        route();
      } catch (e) {
        put(box, note('err', e.message === 'rate_limited' ? 'Too many attempts. Wait a few minutes.' : e.message === 'unauthorized' ? 'That passkey was not accepted.' : failText(e)));
      }
    };
    form = h('div', { class: 'col' }, box, btn('Sign in with a passkey', { kind: 'primary', icon: 'lock' }, go),
      h('div', { class: 'sub' }, 'Lost your passkeys? On the server run ', h('code', null, 'knockknockie passkeys reset'), ' for a one-time link.'));
  } else {
    const key = h('input', { type: 'password', autocomplete: 'off', placeholder: 'kk_…', spellcheck: 'false', 'aria-label': 'Admin API key' });
    const go = async (ev) => {
      ev.preventDefault();
      fill(box);
      try {
        me = await api('POST', '/ui/login', { key: key.value });
        key.value = '';
        route();
      } catch (e) {
        key.value = '';
        if (e.message === 'passkey_only') { showLogin(failText(e)); return; }
        put(box, note('err', e.message === 'https_required' ? 'Sign in over https: this page was reached over plain http.' : e.message === 'rate_limited' ? 'Too many attempts. Wait a few minutes.' : 'That key was not accepted.'));
      }
    };
    form = h('form', { class: 'col', onsubmit: go }, field(null, key), box, btn('Sign in', { kind: 'primary', submit: true, icon: 'keys' }),
      h('div', { class: 'sub' }, 'The admin key signs in once; you add a passkey next, and from then on the console signs in with it. No key yet? ', h('code', null, 'knockknockie keys create --name console --scope admin')));
    setTimeout(() => key.focus(), 0);
  }
  fill(root, h('div', { class: 'login' },
    h('div', { class: 'logo' }, h('img', { src: '/ui/mark.svg', alt: '' }), h('div', null, h('h1', null, 'KnockKnockie'), h('div', { class: 'sub' }, info.passkeys ? 'Sign in with a passkey' : 'Sign in with an admin key'))),
    message ? note('ok', message) : null, form));
}

// showAddPasskey is all the console shows after an admin key signed in and before a passkey exists: a key opens nothing else.
function showAddPasskey() {
  stopLive();
  document.title = 'Add a passkey · KnockKnockie';
  const box = h('div', { class: 'msgs' });
  const name = h('input', { type: 'text', value: 'Passkey', maxlength: '60', 'aria-label': 'Name of the passkey', autocomplete: 'off' });
  const go = async (ev) => {
    if (ev) ev.preventDefault();
    fill(box);
    try {
      me = await addPasskey(name.value);
      delete me.passkey;
      route();
    } catch (e) { put(box, note('err', failText(e))); }
  };
  fill(root, h('div', { class: 'login' },
    h('div', { class: 'logo' }, h('img', { src: '/ui/mark.svg', alt: '' }), h('div', null, h('h1', null, 'Add a passkey'), h('div', { class: 'sub' }, me && me.serverName || 'KnockKnockie'))),
    h('div', { class: 'sub' }, 'The console signs in with a passkey (a fingerprint, a face, a device PIN or a security key), not with API keys. Add one now: nothing else opens until you do. You can add more later under Passkeys.'),
    passkeysOK() ? null : note('err', failText(new Error('passkey_unsupported'))),
    h('form', { class: 'col', onsubmit: go }, field('Name', name, 'Shown in the list of passkeys, for example the device it lives on.'), box, btn('Create a passkey', { kind: 'primary', submit: true, icon: 'lock' })),
    h('div', null, btn('Sign out', { icon: 'logout' }, async () => { try { await api('POST', '/ui/logout'); } catch (e) { /* signed out anyway */ } signedOut(); }))));
}

// showRecover is the page of a recovery link (knockknockie passkeys reset): the token in the fragment lets this browser
// register a passkey without signing in.
function showRecover(token) {
  document.title = 'Recover · KnockKnockie';
  const box = h('div', { class: 'msgs' });
  const name = h('input', { type: 'text', value: 'Passkey', maxlength: '60', 'aria-label': 'Name of the passkey', autocomplete: 'off' });
  const go = async (ev) => {
    ev.preventDefault();
    fill(box);
    try {
      me = await ceremony('create', '/ui/recover/begin', { token, name: name.value }, '/ui/recover/finish', { token });
      token = '';
      delete me.passkey;
      history.replaceState(null, '', '/');
      landed = false;
      route();
    } catch (e) { put(box, note('err', e.message === 'rate_limited' ? 'Too many attempts. Wait a few minutes.' : failText(e))); }
  };
  fill(root, h('div', { class: 'login' },
    h('div', { class: 'logo' }, h('img', { src: '/ui/mark.svg', alt: '' }), h('h1', null, 'Recover the console')),
    h('div', { class: 'sub' }, 'This link was made on the server and works once, for 30 minutes. Add a passkey here: it signs this browser in, and the console signs in with it from now on.'),
    passkeysOK() ? null : note('err', failText(new Error('passkey_unsupported'))),
    h('form', { class: 'col', onsubmit: go }, field('Name', name, 'Shown in the list of passkeys, for example the device it lives on.'), box, btn('Create a passkey', { kind: 'primary', submit: true, icon: 'lock' }))));
}

// showSetup is the first-run page: the link carries a one-time token in its fragment; it makes the first admin key.
function showSetup(token) {
  document.title = 'Set up · KnockKnockie';
  const box = h('div', { class: 'msgs' });
  const body = h('div', { class: 'col' });
  const go = async () => {
    fill(box);
    try {
      me = await api('POST', '/ui/setup', { token });
      token = '';
      const key = me.key;
      delete me.key;
      fill(body,
        h('div', { class: 'sub' }, 'This is your admin key. Save it in a password manager now: it is shown only once, and the server keeps only a hash. It signs in once, to add a passkey; after that the console signs in with the passkey, and the key serves scripts and the command line.'),
        h('div', { class: 'secret' }, h('code', null, key), copyButton(key, 'Copy', true)),
        btn('I saved it, continue', { kind: 'primary', icon: 'check' }, () => { navigate('/guide', true); }));
    } catch (e) {
      put(box, note('err', e.message === 'setup_unavailable' ? 'This setup link has expired or was already used. Make a key on the command line instead.' : e.message === 'rate_limited' ? 'Too many attempts. Wait a few minutes.' : e.message === 'https_required' ? 'Open the link over https.' : failText(e)));
    }
  };
  put(body, h('div', { class: 'sub' }, 'No admin key yet. Create the first one: it signs you in, you add a passkey, and a short guide connects your proxy, phone and notifications.'), box,
    btn('Create the admin key', { kind: 'primary', icon: 'keys' }, go));
  fill(root, h('div', { class: 'login' }, h('div', { class: 'logo' }, h('img', { src: '/ui/mark.svg', alt: '' }), h('h1', null, 'Set up KnockKnockie')), body));
}

function closeDrawer() { const l = document.querySelector('.layout'); if (l) l.classList.remove('drawer'); }

function navItem(name, current, label, ic, extra) {
  return h('a', { href: pathOf(name), class: name === current ? 'on' : '', title: label, 'aria-current': name === current ? 'page' : null, onclick: closeDrawer },
    icon(ic || name), h('span', { class: 'lbl' }, label), extra);
}

// ---- routing: every screen has a real address, the History API moves between them ----
// The first path segment names the screen; what follows is a state of it (a guide step, an open panel, the Advanced
// disclosure). The first-run token page keeps /setup; the setup guide is /guide. The server serves this page for these paths.
const PATHS = { overview: '/', rules: '/rules', apps: '/apps', devices: '/devices', keys: '/keys', webhooks: '/webhooks', appearance: '/appearance', limits: '/limits', passkeys: '/passkeys', about: '/about', setup: '/guide' };
const SCREEN_OF = { '': 'overview', overview: 'overview', rules: 'rules', apps: 'apps', devices: 'devices', keys: 'keys', webhooks: 'webhooks', appearance: 'appearance', limits: 'limits', passkeys: 'passkeys', about: 'about', guide: 'setup' };
const pathOf = (name) => PATHS[name] || '/';
let popped = false; // the last move was Back or Forward: the scroll position comes back

function here() {
  const segs = location.pathname.split('/').filter(Boolean);
  return { first: segs[0] || '', screen: SCREEN_OF[segs[0] || ''], sub: segs.slice(1) };
}
function saveScroll() { try { history.replaceState({ ...(history.state || {}), y: window.scrollY }, ''); } catch (e) { /* no history to keep */ } }
function navigate(url, replace) {
  if (replace) history.replaceState({}, '', url);
  else { saveScroll(); history.pushState({}, '', url); }
  return route();
}
// setSub records a state of the screen (an open panel, an open step) in the address without making a history entry
function setSub(sub) {
  const first = location.pathname.split('/').filter(Boolean)[0];
  if (!first) return;
  history.replaceState(history.state, '', '/' + first + (sub ? '/' + sub : '') + location.search);
}
if ('scrollRestoration' in history) history.scrollRestoration = 'manual';
let scrollTimer = null;
window.addEventListener('scroll', () => { clearTimeout(scrollTimer); scrollTimer = setTimeout(saveScroll, 150); }, { passive: true });
window.addEventListener('popstate', () => { popped = true; route(); });
// links inside the console move without a page load
document.addEventListener('click', (ev) => {
  if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || !(ev.target instanceof Element)) return;
  const a = ev.target.closest('a[href^="/"]');
  if (!a || a.target || a.hasAttribute('download')) return;
  const url = new URL(a.href, location.href);
  if (url.origin !== location.origin || url.pathname.startsWith('/ui/') || url.pathname.startsWith('/api/') || url.pathname === '/setup') return;
  if (SCREEN_OF[url.pathname.split('/').filter(Boolean)[0] || ''] === undefined) return;
  ev.preventDefault();
  closeDrawer();
  navigate(url.pathname + url.search);
});
// applySub opens what the address says is open
function applySub(screen, sub) {
  const s = sub[0];
  if (!s) return;
  if ((screen === 'rules' || screen === 'devices') && s === 'advanced') { const d = document.querySelector('details.adv[data-sub="advanced"]'); if (d) d.open = true; return; }
  if (screen === 'setup') {
    const d = document.querySelector('details.step[data-step="' + s.replace(/[^a-z]/g, '') + '"]');
    if (d) { for (const x of document.querySelectorAll('details.step')) x.open = x === d; d.scrollIntoView({ block: 'start' }); }
    return;
  }
  const panel = document.querySelector('[data-panel="' + s.replace(/[^a-z]/g, '') + '"]');
  if (panel) reveal(panel, true);
}
function notFound(why) {
  return [head('Not found', why), empty('about', 'There is nothing at ' + location.pathname + '.', 'The address may be old. ', h('a', { href: '/' }, 'Go to the Overview'))];
}

let shellFor = null; // whose shell is on the page: it stays across screens, so the sidebar keeps its state and its changes can move
function setupItemFor(name, done) {
  const item = h('a', { href: pathOf('setup'), class: 'setupi' + (name === 'setup' ? ' on' : ''), title: 'Setup', 'aria-current': name === 'setup' ? 'page' : null, onclick: closeDrawer },
    icon('setup'), h('span', { class: 'lbl' }, h('span', { class: 'l1' }, 'Finish setup', h('span', { class: 'frac' }, Math.max(0, done) + '/5')), h('span', { class: 'bar' }, barFill(Math.max(0, done) / 5))), null);
  return item;
}

function shell(name, content) {
  const left = progress ? remaining(progress) : 0;
  const done = 5 - left;
  const layout = document.querySelector('.layout');
  if (layout && shellFor === me.keyId) {
    for (const a of layout.querySelectorAll('.side nav a')) {
      const on = a.getAttribute('href') === pathOf(name);
      a.classList.toggle('on', on);
      if (on) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
    }
    layout.querySelector('.topbar .tt').textContent = TITLES[name] || '';
    const item = layout.querySelector('.setupi');
    if (has('admin') && left > 0) {
      if (item) {
        item.querySelector('.frac').textContent = Math.max(0, done) + '/5';
        item.querySelector('.bar i').style.transform = 'scaleX(' + (Math.max(0, done) / 5) + ')';
      } else {
        const nav = layout.querySelector('.side nav');
        const fresh = setupItemFor(name, done);
        nav.insertBefore(fresh, nav.firstChild);
        animate(fresh, { opacity: 0, transform: 'translateY(-6px)' }, { opacity: 1, transform: 'none' }, 220, EASE);
      }
    } else if (item) leave(item);
    fill(layout.querySelector('.page'), content);
    return;
  }
  shellFor = me.keyId;
  const groups = NAV.map(([label, items]) => {
    const shown = items.filter((s) => has(s[2]));
    if (!shown.length) return null;
    return h('div', { class: 'grp' }, h('div', { class: 'gl' }, label), shown.map((s) => navItem(s[0], name, s[1], s[0],
      s[0] === 'overview' ? h('span', { class: 'count' + (waiting ? '' : ' hidden'), 'data-waiting': '', title: 'Knocks waiting for an answer' }, waiting) : null)));
  });
  const setupItem = has('admin') && left > 0 ? setupItemFor(name, done) : null;
  const initial = (me.name || '?').trim().charAt(0).toUpperCase();
  const acct = menuButton(h('button', { type: 'button', class: 'acct', title: me.name + ' · ' + me.scopes.join(', ') },
    h('span', { class: 'ava' }, initial), h('span', { class: 'lbl' }, h('span', { class: 'l1' }, me.name), h('span', { class: 'l2' }, me.scopes.join(' · '))), icon('down')),
  () => [{ label: 'Signed in as ' + me.name, icon: 'user', onclick: () => {} }, null, { label: 'Sign out', icon: 'logout', danger: true, onclick: async () => { try { await api('POST', '/ui/logout'); } catch (e) { /* signed out anyway */ } signedOut(); } }]);
  const brand = h('div', { class: 'brand' }, h('img', { src: '/ui/mark.svg', alt: '' }), h('span', null, me.serverName || 'KnockKnockie'));
  const side = h('aside', { class: 'side', 'aria-label': 'Console' }, brand, h('nav', { 'aria-label': 'Sections' }, setupItem, groups), h('div', { class: 'sp' }), acct);
  const top = h('header', { class: 'topbar' }, ib('menu', 'Menu', () => document.querySelector('.layout').classList.toggle('drawer'), 'lg'),
    h('img', { src: '/ui/mark.svg', alt: '' }), h('span', { class: 'tt' }, TITLES[name] || ''));
  const scrim = h('div', { class: 'scrim', onclick: closeDrawer });
  fill(root, h('div', { class: 'layout' }, top, side, scrim, h('main', { id: 'main' }, h('div', { class: 'page' }, content))));
}

async function route() {
  stopLive();
  closePop(false);
  const my = ++seq;
  const wasPopped = popped; popped = false;
  if (!me) {
    try { me = await api('GET', '/ui/session', undefined, false, true); landed = true; } catch (e) { return showLogin(); } // a reload is not a landing: it stays where it is
  }
  if (me.passkeyRequired) return showAddPasskey(); // an admin key signed in: nothing else opens until a passkey exists
  if (has('admin')) { try { await loadProgress(); } catch (e) { /* the screen shows its own errors */ } }
  const at = here();
  let screen = at.screen;
  if (screen === 'overview' && at.first === 'overview') history.replaceState(history.state, '', '/' + location.search); // one address for the Overview
  if (at.first === '' && !landed && progress && remaining(progress) > 0 && has('admin')) { screen = 'setup'; history.replaceState(history.state, '', pathOf('setup')); }
  landed = true;
  const screens = { setup: [setupGuide, 'admin'], overview: [overview, 'read'], rules: [rules, 'admin'], apps: [apps, 'admin'], devices: [devices, 'admin'], keys: [keys, 'admin'], webhooks: [webhooks, 'admin'], appearance: [appearance, 'admin'], limits: [limits, 'admin'], passkeys: [passkeys, 'admin'], about: [about, 'read'] };
  const known = screen !== undefined;
  const allowed = known && has(screens[screen][1]);
  const shown = allowed ? screen : 'notfound';
  const sub = at.sub;
  document.title = (allowed ? TITLES[screen] : 'Not found') + ' · ' + (me.serverName || 'KnockKnockie');
  const box = h('div', { class: 'body' });
  const changed = routedTo !== null && routedTo !== shown;
  const again = routedTo !== null;
  routedTo = shown;
  shell(shown, box);
  if (changed && !wasPopped) window.scrollTo(0, 0);
  const skelTimer = setTimeout(() => { if (my === seq && !box.childElementCount) put(box, skeleton()); }, 160);
  if (!badgeTimer && has('read')) {
    badgeTimer = setInterval(async () => { if (!me) return; try { setWaiting((await api('GET', '/api/v1/state', undefined, true)).pending.length); } catch (e) { /* the next one */ } }, 15000);
  }
  try {
    const content = allowed ? await screens[screen][0]() : notFound(known ? 'This key may not open that page.' : 'That address is not a page of the console.');
    clearTimeout(skelTimer);
    if (my !== seq) return;
    fill(box, content);
    if (again) animate(box, { opacity: 0, transform: 'translateY(4px)' }, { opacity: 1, transform: 'none' }, 160, EASE);
    applySub(screen, sub);
    // Back and Forward bring the scroll position back; a new screen starts at the top; the heading takes the focus so that
    // a screen reader says where it is
    const y = history.state && history.state.y;
    if (wasPopped && y) window.scrollTo(0, y);
    if (again) { const h1 = box.querySelector('h1'); if (h1) h1.focus({ preventScroll: true }); }
  } catch (e) {
    clearTimeout(skelTimer);
    if (my !== seq) return;
    fail(box, e);
  }
}

// ---- overview: a dashboard ----
async function overview() {
  const wrap = h('div', { class: 'body' });
  const draw = async () => {
    let st; let status = null; let devs = null;
    try { st = await api('GET', '/api/v1/state', undefined, true); } catch (e) { return; }
    if (has('admin')) {
      try { [status, devs] = await Promise.all([api('GET', '/api/v1/status', undefined, true), api('GET', '/api/v1/devices', undefined, true)]); } catch (e) { /* the tiles that need them are left out */ }
    }
    setWaiting(st.pending.length);
    morph(wrap, overviewView(st, status, devs ? devs.devices : null, draw));
  };
  await draw();
  if (window.EventSource) {
    live = new EventSource('/api/v1/events');
    live.addEventListener('change', draw);
    live.onerror = () => { /* the browser reconnects; the poll below covers the gap */ };
  }
  timer = setInterval(draw, 15000);
  return wrap;
}

function decide(req, decision, ttl, scope, redraw, bind) {
  return async () => {
    try {
      const body = { requestId: req.id, decision, ttlSeconds: ttl, scope };
      if (bind) body.bind = bind;
      await api('POST', '/api/v1/decisions', body);
      toast(decision === 'approve' ? 'Let ' + req.host + ' in for ' + span(ttl) + '.' : 'Denied.');
      redraw();
    } catch (e) { fail(null, e); }
  };
}

// undoRefusal takes a refusal back: the address may ask again at once. It approves nothing.
function undoRefusal(requestId, redraw) {
  return async () => {
    try {
      await api('POST', '/api/v1/undo', { requestId });
      toast('They can ask again.');
      redraw();
    } catch (e) { if (e.message === 'nothing_to_undo') { toast('The block has run out already.'); redraw(); } else fail(null, e); }
  };
}
const canUndo = () => has('approve') || has('admin');

// dotSquares draws the code of a knock as the gate's page does: for each digit, that many of nine dots lit, chosen by the
// same SHA-256 shuffle (the phone and the waiting page use it too), so the owner can match what the visitor sees.
async function dotSquares(box, reqId, code) {
  if (!window.crypto || !crypto.subtle) return;
  const enc = new TextEncoder();
  const squares = [];
  for (let i = 0; i < code.length; i++) {
    const d = Math.min(9, Math.max(0, code.charCodeAt(i) - 48));
    const seed = new Uint8Array(await crypto.subtle.digest('SHA-256', enc.encode(reqId + ':' + i)));
    const cells = [0, 1, 2, 3, 4, 5, 6, 7, 8];
    for (let k = 8; k >= 1; k--) { const j = seed[k] % (k + 1); [cells[k], cells[j]] = [cells[j], cells[k]]; }
    const lit = new Set(cells.slice(0, d));
    squares.push(h('div', { class: 'sq' }, [0, 1, 2, 3, 4, 5, 6, 7, 8].map((c) => h('i', { class: lit.has(c) ? 'o' : null }))));
  }
  put(box, squares);
}

function knockRow(r, redraw) {
  const scope = h('select', { 'aria-label': 'What the approval covers', title: 'What the approval covers' }, h('option', { value: 'app' }, 'This app'), h('option', { value: 'all' }, 'Every app'));
  const bind = h('select', { 'aria-label': 'Where the approval works', title: 'Where the approval works' }, h('option', { value: '' }, 'Anywhere'), h('option', { value: 'address' }, 'Only ' + r.ip));
  const dots = h('div', { class: 'dots' });
  dotSquares(dots, r.id, r.code);
  const tags = [];
  if (r.attemptsFromAddress > 1) tags.push(tag(r.attemptsFromAddress + '× today', 'warn', 'This address knocked ' + r.attemptsFromAddress + ' times in the last 24 hours', 'refresh'));
  if (r.letInBefore === true) tags.push(tag('let in before', 'acc', 'Someone at this address was let in earlier. It says nothing about who this is: the address can be shared (a network, a VPN).', 'checkcircle'));
  else if (r.letInBefore === false) tags.push(tag('new address', '', 'Nobody at this address was let in before', 'user'));
  return h('div', { class: 'knock', 'data-key': 'k-' + r.id, 'data-flash': '' },
    h('div', { class: 'code' }, h('span', { class: 'digits', 'aria-label': 'Code ' + r.code }, r.code), dots),
    h('div', { class: 'what' },
      h('div', { class: 't1' }, h('strong', { class: 'trunc' }, r.host), r.path ? h('span', { class: 'muted mono trunc' }, r.path) : null),
      h('div', { class: 'tags' }, h('span', { class: 'muted row' }, from(r.ip, r.country), clientBits(r.client)), r.app.id !== r.host ? tag(r.app.name, '', 'App', 'apps') : null, tags)),
    h('div', { class: 'acts' }, ring(r.createdAt, r.expiresAt),
      has('approve') ? [scope, bind, btn('1 h', { kind: 'primary', icon: 'check', title: 'Let in for 1 hour' }, () => decide(r, 'approve', 3600, scope.value, redraw, bind.value)()),
        btn('8 h', { title: 'Let in for 8 hours' }, () => decide(r, 'approve', 28800, scope.value, redraw, bind.value)()),
        btn('Deny', { kind: 'danger', icon: 'x' }, () => decide(r, 'deny', 0, 'app', redraw)())] : tag('watching', '', 'This key can watch but not decide: answer on your phone', 'about')));
}

// barFill: the filled part of a bar, drawn with a transform so that it can move
function barFill(frac, low) {
  const i = h('i', { class: low ? 'low' : null });
  i.style.transform = 'scaleX(' + frac.toFixed(3) + ')';
  return i;
}

function sessionRow(s, redraw) {
  const total = Math.max(1, new Date(s.expiresAt).getTime() - new Date(s.createdAt).getTime());
  const frac = Math.max(0, Math.min(1, (new Date(s.expiresAt).getTime() - Date.now()) / total));
  const last = s.lastHost ? s.lastHost + (s.lastPath || '') : '';
  return h('div', { class: 'li', 'data-key': 's-' + s.id },
    h('div', { class: 'main' },
      h('div', { class: 'title' }, s.host),
      h('div', { class: 'meta' }, from(s.ip, s.country), clientBits(s.client), s.approvedBy ? h('span', { title: 'Let in by ' + s.approvedBy }, icon('check'), s.approvedBy) : null),
      h('div', { class: 'meta' }, h('span', { class: 'bar', title: left(s.expiresAt) }, barFill(frac, frac < 0.15)), h('span', { class: 'num' }, left(s.expiresAt)),
        s.requests > 0 ? h('span', { title: last ? 'Last: ' + last : null }, s.requests + (s.requests === 1 ? ' request' : ' requests')) : null, h('span', null, 'seen ', ago(s.lastSeenAt))),
      h('div', { class: 'tags' }, s.grants.map((g) => tag(g.app === '*' ? 'every app' : g.appName || g.app, g.app === '*' ? 'acc' : '', (g.approvedByName ? 'Approved by ' + g.approvedByName + '. ' : '') + 'Ends ' + when(g.expiresAt))),
        s.bind ? tag('only ' + s.bindIp, '', 'Works only from ' + (s.bind === 'network' ? 'the network ' : '') + s.bindIp, 'lock') : null
    )),
    has('admin') ? h('div', { class: 'acts' }, ib('x', 'End this session', async () => {
      try { await api('DELETE', '/api/v1/sessions/' + s.id); toast('Session ended.'); redraw(); } catch (e) { fail(null, e); }
    }, 'danger')) : null);
}

const OUTCOME = {
  let_in: ['Let in', 'ok', 'checkcircle'], denied: ['Denied', 'bad', 'xcircle'], expired: ['Unanswered', 'idle', 'clock'], withdrawn: ['Withdrawn', 'warn', 'undo'],
  refused: ['Turned away', 'warn', 'ban'], blocked: ['Blocked', 'bad', 'shieldx'],
};
function outcomeOf(e) {
  if (e.outcome && OUTCOME[e.outcome]) return e.outcome;
  return { approved: 'let_in', denied: 'denied', expired: 'expired', page: 'refused', other: 'refused', pass: 'refused' }[e.kind] || 'refused';
}

// activity: knocks of the last 24 hours by hour (let in below, the rest above) and the timeline of what happened
function sparkline(entries) {
  const HOURS = 24; const now = Date.now(); const start = now - HOURS * 3600e3;
  const good = new Array(HOURS).fill(0); const other = new Array(HOURS).fill(0);
  for (const e of entries) {
    const t = new Date(e.at).getTime();
    if (t < start || t > now + 60e3) continue;
    const i = Math.min(HOURS - 1, Math.floor((t - start) / 3600e3));
    if (outcomeOf(e) === 'let_in') good[i] += e.count || 1; else other[i] += e.count || 1;
  }
  const max = Math.max(1, ...good.map((g, i) => g + other[i]));
  const svg = document.createElementNS(SVGNS, 'svg');
  svg.setAttribute('viewBox', '0 0 240 56');
  svg.setAttribute('preserveAspectRatio', 'none');
  svg.setAttribute('class', 'spark');
  svg.setAttribute('role', 'img');
  svg.setAttribute('aria-label', 'Knocks in the last 24 hours, by hour');
  const rect = (x, y, w, hh, cls) => { const r = document.createElementNS(SVGNS, 'rect'); r.setAttribute('x', x); r.setAttribute('y', y); r.setAttribute('width', w); r.setAttribute('height', hh); r.setAttribute('rx', '1.5'); r.setAttribute('class', cls); svg.appendChild(r); };
  for (let i = 0; i < HOURS; i++) {
    const x = i * 10 + 2;
    const g = (good[i] / max) * 50; const o = (other[i] / max) * 50;
    if (g + o === 0) { rect(x, 53, 6, 3, 'z'); continue; }
    if (g > 0) rect(x, 56 - g, 6, g, 'a');
    if (o > 0) rect(x, 56 - g - o - (g > 0 ? 1 : 0), 6, o, 'b');
  }
  return svg;
}

function eventRow(e, redraw) {
  const o = OUTCOME[outcomeOf(e)];
  const by = e.decidedBy ? [h('span', null, icon('check'), 'by ' + e.decidedBy + (e.ttlSeconds ? ' for ' + span(e.ttlSeconds) : '') + (e.scope === 'all' ? ' · every app' : ''))] : [];
  return h('div', { class: 'ev', 'data-key': 'e-' + (e.id || e.at + e.host), title: o[0] + ' · ' + when(e.at) },
    h('span', { class: 'oi ' + o[1], title: o[0] }, icon(o[2])),
    h('div', { class: 'main' },
      h('div', { class: 'l1' }, h('b', { class: 'trunc' }, e.host), e.path && e.path !== '/' ? h('span', { class: 'p trunc' }, e.path) : null, e.count > 1 ? tag('× ' + e.count, '') : null),
      h('div', { class: 'l2' }, h('span', null, o[0]), from(e.ip, e.country), clientBits(e.client), e.app && e.app.id !== e.host ? h('span', null, icon('apps'), e.app.name) : null, by)),
    h('div', { class: 'row nw' }, e.undone ? tag('refusal taken back', 'acc', 'Taken back' + (e.undoneBy ? ' by ' + e.undoneBy : '') + (e.undoneAt ? ' ' + when(e.undoneAt) : ''), 'undo')
      : e.undoable && canUndo() && redraw ? btn('Let them ask again', { kind: 'quiet', icon: 'undo', title: 'Blocked until ' + when(e.blockedUntil) + '. Nothing is let in: they only get to ask again.' }, undoRefusal(e.requestId, redraw)) : null,
    h('time', { datetime: e.at, title: when(e.at) }, rel(e.at))));
}

function deviceBadges(d) {
  return [
    d.approve ? tag('approves', 'ok', 'This phone can approve knocks', 'checkcircle') : tag('pass only', '', 'This client only passes its own hosts without asking', 'lock'),
    d.passHosts && d.passHosts.length ? tag(d.passHosts.length + ' pass host' + (d.passHosts.length === 1 ? '' : 's'), '', d.passHosts.join(', '), 'globe') : null,
    d.push ? tag('push ' + (d.push === 'apns' ? 'APNs' : d.push === 'fcm' ? 'FCM' : d.push), 'ok', 'Notifications are registered', 'bell') : tag('no push', 'warn', 'This phone has not registered for notifications: it only learns of knocks while the app is open', 'bellx'),
  ];
}

function overviewView(st, status, devs, redraw) {
  const day = Date.now() - 24 * 3600e3;
  const recent = st.entries.filter((e) => new Date(e.at).getTime() >= day);
  const letIn = recent.filter((e) => outcomeOf(e) === 'let_in').length;
  const away = recent.filter((e) => outcomeOf(e) !== 'let_in' && outcomeOf(e) !== 'expired').reduce((n, e) => n + (e.count || 1), 0);
  const phones = status ? status.devices.approvers : st.devices.filter((d) => d.approve).length;
  const si = (ic, k, v, href, hot) => h(href ? 'a' : 'span', { class: 'si', href: href || null }, hot ? dot('acc') : icon(ic), h('span', null, k), h('b', { class: 'num', 'data-tick': k }, v));
  const ps = status && status.push;
  const pushOn = ps && (ps.apns.configured || ps.fcm.configured);
  const summary = h('div', { class: 'summary' }, [
    si('bell', 'Waiting', st.pending.length, null, st.pending.length > 0),
    si('globe', 'Browsers in', st.sessions.length),
    si('checkcircle', 'Let in (24h)', letIn),
    si('ban', 'Refused (24h)', away),
    si('devices', 'Phones', phones, has('admin') ? '/devices' : null),
    status ? si(pushOn ? 'bell' : 'bellx', 'Push', pushOn ? status.devices.push + '/' + status.devices.total : 'off', '/guide') : null,
  ]);
  const unpaired = phones === 0;

  const waitingBox = st.pending.length
    ? h('div', { class: 'card flush' }, st.pending.map((r) => knockRow(r, redraw)))
    : empty('bell', 'Nobody is knocking.', unpaired ? 'Pair a phone first: that is where you answer.' : 'A request shows up here and on your phone.', unpaired && has('admin') ? h('a', { href: '/guide' }, 'Open setup') : null);
  const sessionsBox = st.sessions.length
    ? h('div', { class: 'card flush' }, st.sessions.map((s) => sessionRow(s, redraw)))
    : empty('globe', 'No browser is let in.', 'A session starts when you approve a knock.');
  const devList = devs || st.devices.map((d) => ({ name: d.name, approve: d.approve, platform: 'other', passHosts: [], push: null, lastSeenAt: null, partial: true }));
  const devicesBox = devList.length
    ? h('div', { class: 'card flush' }, devList.map((d) => h(has('admin') && !d.partial ? 'a' : 'div', { class: 'li', 'data-key': 'od-' + (d.id || d.name), href: has('admin') && !d.partial ? '/devices' : null },
      h('span', { class: 'pi' }, icon(platIcon(d.platform))),
      h('div', { class: 'main' }, h('div', { class: 'title' }, d.name), h('div', { class: 'meta' }, d.partial ? (d.approve ? tag('approves', 'ok') : tag('pass only', '')) : deviceBadges(d))),
      d.lastSeenAt ? h('span', { class: 'muted' }, ago(d.lastSeenAt)) : null)))
    : empty('devices', 'No phone is paired.', 'Pair one to answer knocks.', has('admin') ? h('a', { href: '/devices' }, 'Pair a phone') : null);

  const events = st.entries.slice(0, 12);
  const activity = st.entries.length
    ? h('div', { class: 'card flush' },
      h('div', { class: 'li' }, h('div', { class: 'main' }, sparkline(st.entries), h('div', { class: 'legend' }, h('span', null, h('i', { class: 'lgA' }), 'let in'), h('span', null, h('i', { class: 'lgB' }), 'not let in'), h('span', { class: 'sp' }), h('span', null, '24 hours')))),
      events.map((e) => eventRow(e, redraw)),
      st.entries.length > events.length ? h('div', { class: 'more' }, btn('Show ' + Math.min(100, st.entries.length) + ' latest', { kind: 'quiet', icon: 'down' }, (ev) => {
        const card = ev.currentTarget.closest('.card');
        ev.currentTarget.parentElement.remove();
        put(card, st.entries.slice(events.length, 100).map((e) => eventRow(e, redraw)));
      })) : null)
    : empty('clock', 'Nothing yet.', 'Every knock and every request turned away is listed here.');

  const blocked = (st.blocked || []).filter((b) => new Date(b.until).getTime() > Date.now());
  const blockedBox = blocked.length ? h('div', { 'data-key': 'sec-blocked' }, sec('Refused, still blocked', blocked.length),
    h('div', { class: 'card flush' }, blocked.map((b) => h('div', { class: 'li', 'data-key': 'b-' + b.requestId },
      h('div', { class: 'main' }, h('div', { class: 'title' }, b.host, b.path && b.path !== '/' ? h('span', { class: 'muted mono' }, ' ' + b.path) : null),
        h('div', { class: 'meta' }, from(b.ip, b.country), clientBits(b.client), h('span', { title: 'Blocked until ' + when(b.until) }, icon('clock'), 'blocked until ' + new Date(b.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })))),
      canUndo() ? btn('Let them ask again', { icon: 'undo', title: 'Nothing is let in: they only get to ask again.' }, undoRefusal(b.requestId, redraw)) : null)))) : null;
  return [
    head('Overview', h('span', { class: 'row' }, dot('ok pulse'), 'Live: updates by itself')),
    summary,
    h('div', { 'data-key': 'sec-waiting' }, sec('Waiting for an answer', st.pending.length || null), waitingBox),
    blockedBox,
    h('div', { class: 'cols2', 'data-key': 'sec-cols' }, h('div', null, sec('Browsers in', st.sessions.length || null, has('approve') && st.sessions.length ? btn('End all', { kind: 'quiet danger', icon: 'x' }, async () => {
      if (!confirm('End every session and cancel every waiting request?')) return;
      try { await api('POST', '/api/v1/endings', { all: true }); toast('Everything ended.'); redraw(); } catch (e) { fail(null, e); }
    }) : null), sessionsBox),
    h('div', null, sec('Devices', devList.length || null, has('admin') ? h('a', { href: '/devices' }, 'Manage') : null), devicesBox)),
    h('div', { 'data-key': 'sec-activity' }, sec('Activity', null), activity),
  ];
}

// ---- rules: three lanes of chips; the ordered table is behind Advanced; both edit the same document ----
const LANES = [
  { action: 'block', cls: 'never', dot: 'bad', title: 'Never', ic: 'shieldx', tip: 'Never let in: always refused, whatever else says yes.', ph: 'host or host/path' },
  { action: 'challenge', cls: 'ask', dot: 'warn', title: 'Ask', ic: 'bell', tip: 'Ask: held until you approve on your phone. Everything not listed ends up in the lane marked "everything else".', ph: 'host or host/path' },
  { action: 'allow', cls: 'always', dot: 'ok', title: 'Always', ic: 'checkcircle', tip: 'Always let in: no question asked. For public pages and your own network. When a request fits several lanes, the stricter one wins: Never, then Ask, then Always.', ph: 'host or host/path' },
];
const RANK = { block: 0, challenge: 1, allow: 2 };
const LANE_OF = { block: LANES[0], challenge: LANES[1], allow: LANES[2] };

// The lanes can show a document whose rules are in lane order (never, ask, always); any default action fits.
function simpleReason(doc) {
  for (let i = 1; i < doc.rules.length; i++) {
    if (RANK[doc.rules[i].action] < RANK[doc.rules[i - 1].action]) return 'A "' + doc.rules[i].action + '" rule comes after an "' + doc.rules[i - 1].action + '" one.';
  }
  return '';
}
function sortRules(rs) { return rs.map((r, i) => [r, i]).sort((a, b) => RANK[a[0].action] - RANK[b[0].action] || a[1] - b[1]).map((x) => x[0]); }

const cidrLike = (s) => /^[0-9a-fA-F:.]+\/\d{1,3}$/.test(s) || /^[0-9a-fA-F:.]+$/.test(s);
// riskOf says what a network opens when it is wide or probably shared (a proxy's or a container network's address is
// the same for every visitor); '' when there is nothing to warn about.
function riskOf(cidr) {
  const [addr, bits] = cidr.split('/');
  const n = bits === undefined ? null : parseInt(bits, 10);
  if (n === 0) return 'every address on the internet';
  const v4 = addr.split('.').map(Number);
  if (v4.length === 4 && v4.every((x) => x >= 0 && x <= 255)) {
    const priv = v4[0] === 10 || v4[0] === 127 || (v4[0] === 172 && v4[1] >= 16 && v4[1] <= 31) || (v4[0] === 192 && v4[1] === 168) || (v4[0] === 100 && v4[1] >= 64 && v4[1] <= 127) || (v4[0] === 169 && v4[1] === 254);
    if (priv) return 'a private address range, which is often a proxy\'s or container network\'s address shared by every visitor';
    if (n !== null && n < 16) return 'a very large network (' + cidr + ')';
    return '';
  }
  const a = addr.toLowerCase();
  if (a === '::1' || /^f[cd]/.test(a) || /^fe[89ab]/.test(a)) return 'a private address range, which is often a proxy\'s or container network\'s address shared by every visitor';
  if (n !== null && n < 32) return 'a very large network (' + cidr + ')';
  return '';
}
// confirmRule asks before a rule that lets everyone in, or everyone from a wide or shared network: it names what it opens.
function confirmRule(rule) {
  if (rule.action !== 'allow' || !rule.match.some((m) => m === '*')) return true;
  const fr = rule.from || [];
  if (!fr.length) return confirm('This lets EVERYONE in to EVERY site behind the gate, from anywhere, without asking. Continue?');
  const risky = fr.map((f) => [f, riskOf(f)]).filter((x) => x[1]);
  if (!risky.length) return true;
  return confirm('This lets everyone who reaches the gate from ' + risky.map((x) => x[0] + ' (' + x[1] + ')').join(', ') + ' in to EVERY site behind it, without asking. Continue?');
}
// confirmDefault asks before "everything else" is set to Always: every request no rule matches would be let in.
function confirmDefault(action) {
  return action !== 'allow' || confirm('This lets EVERYONE in to anything no rule matches, from anywhere, without asking. Continue?');
}
function newRule(action, patterns, fr, name) {
  const r = { id: 'r-' + rand(6), match: patterns, action };
  if (fr && fr.length) r.from = fr;
  if (name) r.name = name;
  return r;
}
// entry: what was typed or pasted, as a pattern ("https://" and a trailing "/" are dropped); '' when it cannot be one
function asPattern(s) {
  let p = s.trim().replace(/^[a-z][a-z0-9+.-]*:\/\//i, '').replace(/\/+$/, '');
  if (!p || /[\s?#]/.test(p)) return '';
  return p;
}

async function rules() {
  await loadSettings();
  const out = h('div', { class: 'body' });
  const draw = () => morph(out, rulesView(draw));
  draw();
  return out;
}

function rulesView(redraw) {
  const dis = isFixed('rules');
  const box = h('div', { class: 'msgs' });
  showCarried(box);
  const reason = simpleReason(W.doc);
  const dflt = W.doc.defaultAction;
  const colEls = {};

  // what happens to an entry: moving it to another list, limiting it to networks, removing it
  const save = async (okText) => { W.doc.rules = sortRules(W.doc.rules); await commit(box, okText); redraw(); };
  const findRule = (id) => W.doc.rules.find((x) => x.id === id);
  const removePattern = async (rule, p) => {
    rule.match = rule.match.filter((x) => x !== p);
    if (!rule.match.length) W.doc.rules = W.doc.rules.filter((x) => x.id !== rule.id);
    await save('Removed.');
  };
  const movePattern = async (rule, p, action) => {
    if (rule.action === action) return;
    if (rule.match.length > 1) {
      const moved = newRule(action, [p], rule.from, rule.name);
      if (!confirmRule(moved)) return;
      rule.match = rule.match.filter((x) => x !== p);
      W.doc.rules.push(moved);
    } else {
      if (!confirmRule({ ...rule, action })) return;
      rule.action = action;
    }
    await save('Moved to ' + LANE_OF[action].title + '.');
  };
  const limitPop = (anchor, rule) => {
    const inp = h('input', { type: 'text', placeholder: 'e.g. 198.51.100.0/24 (empty: any address)', 'aria-label': 'Only from these networks', spellcheck: 'false' });
    inp.value = (rule.from || []).join(' ');
    const f = field(null, inp);
    const form = h('form', { class: 'col', onsubmit: async (ev) => {
      ev.preventDefault();
      const n = words(inp.value);
      if (n.some((x) => !cidrLike(x))) { f.invalid('A network looks like 198.51.100.0/24, or one address.'); return; }
      if (!confirmRule({ ...rule, from: n })) return;
      closePop(false);
      if (n.length) rule.from = n; else delete rule.from;
      await save('Saved.');
    } }, h('label', null, 'Only from these networks'), f, btn('Save', { kind: 'primary', submit: true }));
    openPop(anchor, form, 'form');
    inp.focus();
  };

  const makeRow = (rule, p) => {
    const nets = rule.from || [];
    const label = p === '*' ? 'everything' : p;
    const shown = rule.name && p === '*' ? rule.name : label;
    const menu = dis ? null : moreMenu('Actions for ' + label, () => [
      ...LANES.filter((l) => l.action !== rule.action).map((l) => ({ label: 'Move to ' + l.title, icon: l.ic, onclick: () => movePattern(rule, p, l.action) })),
      null,
      { label: nets.length ? 'Edit networks…' : 'Limit to networks…', icon: 'network', onclick: () => limitPop(menu, rule) },
      { label: 'Remove', icon: 'trash', danger: true, onclick: () => removePattern(rule, p) },
    ]);
    const row = h('div', { class: 'rrow', 'data-rid': rule.id, 'data-key': 'r-' + p + '|' + nets.join(','), draggable: !dis },
      h('div', { class: 'rt' }, h('span', { class: 'rp', title: label }, shown), nets.length ? h('span', { class: 'rs' }, icon('network'), 'only from ' + nets.join(', ')) : (shown !== label ? h('span', { class: 'rs' }, label) : null)), menu);
    row.addEventListener('dragstart', (ev) => { ev.dataTransfer.setData('text/plain', 'rule|' + rule.id + '|' + p); ev.dataTransfer.effectAllowed = 'move'; row.classList.add('drag'); });
    row.addEventListener('dragend', () => { row.classList.remove('drag'); for (const c of Object.values(colEls)) c.classList.remove('over'); });
    return row;
  };
  const makeDefault = () => {
    const row = h('div', { class: 'rrow def', 'data-default': '', 'data-key': 'r-default', draggable: !isFixed('defaultAction'), title: 'Requests that match nothing end up here. Drag this to another list to change that.' },
      h('div', { class: 'rt' }, h('span', { class: 'rp' }, icon('globe'), 'everything else')));
    row.addEventListener('dragstart', (ev) => { ev.dataTransfer.setData('text/plain', 'default'); ev.dataTransfer.effectAllowed = 'move'; });
    return row;
  };
  const dropOn = async (lane, ev) => {
    ev.preventDefault();
    colEls[lane.action].classList.remove('over');
    const [kind, id, p] = (ev.dataTransfer.getData('text/plain') || '').split('|');
    if (kind === 'default') {
      if (isFixed('defaultAction') || W.doc.defaultAction === lane.action) return;
      if (!confirmDefault(lane.action)) return;
      W.doc.defaultAction = lane.action;
      await save('Everything else now goes to ' + lane.title + '.');
    } else if (kind === 'rule') {
      const rule = findRule(id);
      if (rule && !dis) await movePattern(rule, p, lane.action);
    }
  };

  const adder = (lane) => {
    const pat = h('textarea', { placeholder: 'Add host or host/path', 'aria-label': 'Add to ' + lane.title + ': a host or host/path, or paste several', rows: '1', spellcheck: 'false', autocomplete: 'off' });
    const fromIn = h('input', { type: 'text', placeholder: 'only from: 198.51.100.0/24', 'aria-label': 'Only from these networks', spellcheck: 'false' });
    const fromF = field(null, fromIn);
    const fromRow = h('div', { class: 'rrow add hidden' }, fromF);
    const patF = field(null, pat);
    const add = async () => {
      patF.invalid(''); fromF.invalid('');
      const parts = words(pat.value);
      if (!parts.length) return;
      const pats = parts.map(asPattern);
      if (pats.some((x) => !x)) { patF.invalid('Type hosts or host/path, without spaces, ? or #.'); return; }
      const nets = words(fromIn.value);
      if (nets.some((n) => !cidrLike(n))) { reveal(fromRow, true); fromF.invalid('A network looks like 198.51.100.0/24.'); return; }
      const made = [...new Set(pats)].map((x) => newRule(lane.action, [x], nets));
      if (!made.every(confirmRule)) return;
      W.doc.rules = W.doc.rules.concat(made);
      pat.value = ''; fromIn.value = '';
      await save(made.length > 1 ? made.length + ' entries added.' : 'Added.');
    };
    pat.addEventListener('keydown', (ev) => { if (ev.key === 'Enter' && !ev.shiftKey) { ev.preventDefault(); add(); } });
    pat.addEventListener('paste', () => setTimeout(() => { if (words(pat.value).length > 1) add(); }, 0));
    return [h('div', { class: 'rrow add' }, patF, ib('network', 'Only from certain networks', () => { if (reveal(fromRow)) fromIn.focus(); }),
      ib('plus', 'Add to ' + lane.title, add)), fromRow];
  };

  const column = (l) => {
    const mine = W.doc.rules.filter((r) => r.action === l.action);
    const rows = [];
    for (const r of mine) for (const p of r.match) rows.push(makeRow(r, p));
    if (dflt === l.action) rows.push(makeDefault());
    const el = h('section', { class: 'rcol', 'aria-label': l.title, 'data-lane': l.action },
      h('div', { class: 'rh' }, dot(l.dot), l.title, h('span', { class: 'cnt' }, mine.reduce((n, r) => n + r.match.length, 0)), h('span', { class: 'sp' }), help(l.tip)),
      rows.length ? rows : h('div', { class: 'rrow' }, h('span', { class: 'rs' }, 'Nothing here.')),
      dis ? null : adder(l));
    colEls[l.action] = el;
    el.addEventListener('dragover', (ev) => { ev.preventDefault(); ev.dataTransfer.dropEffect = 'move'; el.classList.add('over'); });
    el.addEventListener('dragleave', (ev) => { if (!el.contains(ev.relatedTarget)) el.classList.remove('over'); });
    el.addEventListener('drop', (ev) => dropOn(l, ev));
    return el;
  };

  return [
    head('Rules', 'Who gets in, who is asked, who never does.', help('Drag an entry to another list, or open its menu, to change what happens. Anything not listed goes where "everything else" sits. A path matches whole segments: stats.example.com/grafana matches /grafana and /grafana/x, not /grafana2.')),
    dis ? note('warn', 'The rules are fixed by the configuration file or the environment: they are shown here but cannot be changed.') : null,
    box,
    tester(),
    reason ? note('info', 'These rules use more than the three lists can show: ' + reason + ' Edit them under Advanced.') : h('div', { class: 'card flush', 'data-key': 'rules-card' }, h('div', { class: 'rcols' }, LANES.map(column))),
    advanced(redraw, !!reason),
  ];
}

function tester() {
  const url = h('input', { type: 'text', placeholder: 'Try a URL: https://stats.example.com/grafana/d/1', 'aria-label': 'Try a URL', spellcheck: 'false' });
  const ip = h('input', { type: 'text', placeholder: me.address || 'from address', 'aria-label': 'From address', title: 'Empty means your address', spellcheck: 'false' });
  const res = h('span', { class: 'verdict', 'aria-live': 'polite' });
  const unhit = () => { for (const e of document.querySelectorAll('.hit')) e.classList.remove('hit'); };
  const run = async (ev) => {
    ev.preventDefault();
    unhit(); fill(res);
    if (!url.value.trim()) return;
    try {
      const r = await api('POST', '/api/v1/policy/test', { url: url.value, ip: ip.value || me.address || '' });
      const v = { allow: ['Always', 'ok', 'checkcircle'], challenge: ['Ask', 'warn', 'bell'], block: ['Never', 'bad', 'shieldx'], refuse: ['Refused', 'bad', 'ban'] }[r.action] || [r.action, '', 'about'];
      fill(res, tag(v[0], v[1], null, v[2]), r.app ? h('span', { class: 'muted' }, r.app.name) : null,
        r.app && r.app.shared && !r.uncertain ? tag('shared app', '', 'Covered by any approval: a browser that is let in anywhere is let in here too. The test cannot know about sessions.', 'link') : null,
        r.ambiguous ? tag('ambiguous path', 'warn', 'The path is not in its normal form: it is never let in by a rule and never narrower than its host') : null,
        r.note ? h('span', { class: 'muted' }, r.note) : null);
      const sel = r.ruleId ? '[data-rid="' + r.ruleId + '"]' : '[data-default]';
      for (const c of document.querySelectorAll(sel)) c.classList.add('hit');
    } catch (e) { fail(null, e); }
  };
  return h('form', { class: 'try', onsubmit: run }, h('div', { class: 'url' }, icon('search'), url), h('div', { class: 'from' }, ip), btn('Test', { kind: 'primary', submit: true }), res);
}

function advanced(redrawAll, forced) {
  const dis = isFixed('rules');
  const msg = h('div', { class: 'msgs' });
  const list = h('div', { class: 'card flush' });
  // Advanced edits a copy: nothing here reaches the lanes, or the server, until its own Save.
  const draft = { rules: JSON.parse(JSON.stringify(W.doc.rules)), defaultAction: W.doc.defaultAction, blockStatus: W.doc.blockStatus };
  // the draft stays bound to the version it was copied from: only an explicit Reload adopts a newer one
  const base = { etag: W.etag, doc: W.doc };
  const redraw = () => {
    fill(list);
    draft.rules.forEach((r, i) => {
      const move = (d) => () => { const j = i + d; if (j < 0 || j >= draft.rules.length) return; const a = draft.rules; [a[i], a[j]] = [a[j], a[i]]; redraw(); };
      const name = h('input', { type: 'text', disabled: dis, placeholder: 'name (optional)', onchange: () => { r.name = name.value || undefined; }, 'aria-label': 'Rule name' }); name.value = r.name || '';
      const match = h('textarea', { disabled: dis, onchange: () => { r.match = lines(match.value); }, 'aria-label': 'Match: one host or host/path per line', placeholder: 'host or host/path' }); match.value = r.match.join('\n');
      const fr = h('textarea', { disabled: dis, placeholder: 'any address', onchange: () => { r.from = lines(fr.value); if (!r.from.length) delete r.from; }, 'aria-label': 'Only from: one network per line' }); fr.value = (r.from || []).join('\n');
      const action = h('select', { disabled: dis, onchange: () => { r.action = action.value; }, 'aria-label': 'Action' }, ['allow', 'challenge', 'block'].map((a) => h('option', { value: a, selected: r.action === a }, LANE_OF[a].title)));
      put(list, h('div', { class: 'rule' }, h('span', { class: 'n', title: 'Rule ' + r.id }, i + 1),
        field(null, match), field(null, fr), field(null, action), field(null, name),
        dis ? null : h('div', { class: 'row' }, ib('up', 'Move up', move(-1)), ib('down', 'Move down', move(1)), ib('trash', 'Remove', () => { draft.rules.splice(i, 1); redraw(); }, 'danger'))));
    });
    if (!draft.rules.length) put(list, empty('rules', 'No rules.', 'Every request gets the default action.'));
  };
  redraw();
  const def = h('select', { disabled: isFixed('defaultAction'), onchange: () => { draft.defaultAction = def.value; }, 'aria-label': 'When no rule matches' }, ['challenge', 'allow', 'block'].map((a) => h('option', { value: a, selected: draft.defaultAction === a }, LANE_OF[a].title)));
  const bsInput = h('input', { type: 'number', disabled: isFixed('blockStatus'), onchange: () => { draft.blockStatus = parseInt(bsInput.value, 10) || 0; }, 'aria-label': 'Status of a blocked request' });
  bsInput.value = draft.blockStatus;
  const defField = field(null, def); defField.prepend(h('label', null, 'Everything else', fixedTag('defaultAction')));
  const bs = field(null, bsInput); bs.prepend(h('label', null, 'Status of a blocked request', fixedTag('blockStatus')));
  return h('details', { class: 'adv', 'data-sub': 'advanced', open: !!forced },
    h('summary', null, 'Advanced: ordered rules'),
    h('div', { class: 'in' },
      h('div', { class: 'card flush' }, srow('Everything else', def, 'What happens to a request no rule matches', false, fixedTag('defaultAction')), srow('Status of a blocked request', bsInput, null, false, fixedTag('blockStatus'))),
      list, msg,
      dis ? null : h('div', { class: 'row' }, btn('Add a rule', { icon: 'plus' }, () => { draft.rules.push(newRule('challenge', [''])); redraw(); }),
        btn('Save rules', { kind: 'primary' }, async () => {
          const before = new Map(W.doc.rules.map((r) => [r.id, JSON.stringify(r)]));
          for (const r of draft.rules) { if (before.get(r.id) !== JSON.stringify(r) && !confirmRule(r)) return; }
          if (draft.defaultAction !== W.doc.defaultAction && !confirmDefault(draft.defaultAction)) return;
          try {
            const r = await api('PUT', '/api/v1/settings', { etag: base.etag, settings: { ...base.doc, rules: draft.rules, defaultAction: draft.defaultAction, blockStatus: draft.blockStatus } });
            W = { etag: r.etag, doc: r.settings, fixed: r.fixed };
            toast('Rules saved.');
            redrawAll();
          } catch (e) {
            // the draft stays on screen, still bound to the old version, so a retry cannot overwrite the other change
            if (e.message === 'etag_mismatch') {
              fill(msg, h('div', { class: 'msg err', role: 'alert' }, icon('xcircle'), h('div', null, 'Settings changed elsewhere. Your edits are not saved.'),
                btn('Reload', { kind: 'quiet' }, async () => { try { await loadSettings(); } catch (e2) { fail(msg, e2); return; } redrawAll(); })));
            } else fail(msg, e);
          }
        }))));
}

// ---- apps ----
function slug(name) { return (name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '') || 'app').slice(0, 40); }
function newAppId(name) {
  const used = new Set(W.doc.apps.map((a) => a.id));
  let id;
  do { id = slug(name) + '-' + rand(4); } while (used.has(id));
  return id;
}
async function apps() {
  await loadSettings();
  const out = h('div', { class: 'body' });
  const draw = () => morph(out, appsView(draw));
  draw();
  return out;
}
const SHARED_HINT = 'A browser that is let in anywhere is let in here too: for a sign-in page or shared assets. A browser with no approval still has to knock.';
function appsView(draw) {
  const dis = isFixed('apps');
  const box = h('div', { class: 'msgs' });
  showCarried(box);
  const host = h('input', { type: 'text', placeholder: 'host or host/path: photos.example.com', 'aria-label': 'Host or host/path', autocomplete: 'off', spellcheck: 'false' });
  const name = h('input', { type: 'text', placeholder: 'name: Photos', 'aria-label': 'Name', autocomplete: 'off', maxlength: '80' });
  const hostField = field(null, host); const nameField = field(null, name);
  const sharedTog = tog('Comes with every approval', false, SHARED_HINT);
  const add = async (ev) => {
    ev.preventDefault();
    hostField.invalid(''); nameField.invalid('');
    const p = asPattern(host.value); const n = name.value.trim();
    if (!p) { hostField.invalid('Type a host, or host/path.'); host.focus(); return; }
    if (!n) { nameField.invalid('Give it a name: the phone shows it.'); name.focus(); return; }
    const made = { id: newAppId(n), name: n, match: [p] };
    if (sharedTog.checked()) made.shared = true;
    W.doc.apps.push(made);
    await commit(box, 'App added.');
    draw();
  };
  const addRow = dis ? null : h('form', { class: 'li add' + (W.doc.apps.length ? ' hidden' : ''), 'data-panel': 'new', onsubmit: add }, hostField, nameField, sharedTog, btn('Add', { kind: 'primary', submit: true, icon: 'plus' }));
  const rows = W.doc.apps.map((a, i) => appRow(a, i, dis, box, draw));
  return [
    head('Apps', 'Group hosts or paths under a name; an approval can cover one app.', help('Without any app, every host is its own app, named by its host. With apps, "this app only" lets a browser into that app and nothing else. The first app that matches a request is its app.'),
      dis ? null : btn('Add app', { kind: 'primary', icon: 'plus' }, () => { const on = reveal(addRow); setSub(on ? 'new' : ''); if (on) host.focus(); })),
    dis ? note('warn', 'The apps are fixed by the configuration file or the environment.') : null, box,
    rows.length || addRow ? h('div', { class: 'card flush', 'data-key': 'apps-card' }, addRow, rows) : empty('apps', 'No apps.', 'Every host is its own app.'),
    rows.length ? h('details', { class: 'adv' }, h('summary', null, 'Advanced: ids'), h('div', { class: 'in' }, h('div', { class: 'card flush' }, W.doc.apps.map((a) => h('div', { class: 'li' }, h('span', { class: 'grow' }, a.name), h('code', null, a.id)))))) : null,
  ];
}
function appRow(a, i, dis, box, draw) {
  const editor = h('div', { class: 'editor hidden' });
  const name = h('input', { type: 'text', 'aria-label': 'Name' }); name.value = a.name;
  const match = h('textarea', { 'aria-label': 'Match: host or host/path per line' }); match.value = a.match.join('\n');
  const shared = tog('Comes with every approval', !!a.shared, SHARED_HINT);
  put(editor, h('div', { class: 'cols2' }, field('Name (shown on the phone)', name), field('Match (one per line)', match)),
    h('div', { class: 'row' }, shared, h('span', { class: 'muted' }, 'For sign-in pages: a browser that is let in anywhere is let in here too.')),
    h('div', { class: 'row' }, btn('Save', { kind: 'primary' }, async () => {
    a.name = name.value.trim() || a.name; a.match = lines(match.value);
    if (shared.checked()) a.shared = true; else delete a.shared;
    await commit(box, 'App saved.');
    draw();
  }), btn('Cancel', { kind: 'quiet' }, () => draw())));
  return h('div', { class: 'li', 'data-key': 'a-' + a.id }, h('span', { class: 'pi' }, icon('apps')),
    h('div', { class: 'main' }, h('div', { class: 'title' }, a.name), h('div', { class: 'meta' }, h('span', { class: 'mono' }, a.match.map((m) => (m === '*' ? 'everything' : m)).join('  ')), a.shared ? tag('every approval', '', SHARED_HINT, 'link') : null)),
    dis ? null : moreMenu('App actions', () => [{ label: 'Edit', icon: 'edit', onclick: () => { reveal(editor); } }, null, { label: 'Remove', icon: 'trash', danger: true, onclick: async () => {
      W.doc.apps.splice(i, 1);
      await commit(box, 'App removed.');
      draw();
    } }]), editor);
}

// ---- devices and pairing ----
async function devices() {
  const out = h('div', { class: 'body' });
  const list = h('div');
  const load = async () => {
    const r = await api('GET', '/api/v1/devices');
    morph(list, r.devices.length ? h('div', { class: 'card flush' }, r.devices.map((d) => deviceRow(d, load))) : empty('devices', 'No phone is paired.', 'Pair one with the button above and scan the code with the Knockie app.'));
    if (progress) { try { await loadProgress(); } catch (e) { /* not needed here */ } }
    return r.devices.length;
  };
  const n = await load();
  const panel = h('div', { class: 'card' + (n ? ' hidden' : ''), 'data-panel': 'pair' }, h('div', { class: 'ch' }, h('h3', null, icon('devices'), 'Pair a phone'), ib('x', 'Close', () => { reveal(panel, false); setSub(''); })), pairPanel(load));
  put(out, head('Devices', 'The phones and clients that answer knocks or pass on their own.', btn('Pair a phone', { kind: 'primary', icon: 'plus' }, () => { reveal(panel, true); setSub('pair'); const b = panel.querySelector('button.primary'); if (b) b.focus(); })),
    panel, h('div', null, sec('Paired', null), list), addPanel(load));
  return out;
}

function deviceRow(d, reload, opts) {
  const o = opts || {};
  const res = h('div', { class: 'res msgs' });
  const test = async () => {
    fill(res, h('span', { class: 'muted' }, 'Sending…'));
    try {
      const r = await api('POST', '/api/v1/push/test', { deviceId: d.id });
      fill(res, note(r.ok ? 'ok' : 'err', r.answer));
    } catch (e) { fail(res, e); }
  };
  const items = () => [...(d.push ? [{ label: 'Send a test notification', icon: 'send', onclick: test }] : []), ...(o.testOnly ? [] : [...(d.push ? [null] : []), { label: 'Remove', icon: 'trash', danger: true, onclick: async () => {
    if (!confirm('Remove "' + d.name + '"? Its approvals and sessions end too.')) return;
    try { await api('DELETE', '/api/v1/devices/' + d.id); toast('Removed ' + d.name + '.'); reload(); } catch (e) { fail(null, e); }
  } }])];
  return h('div', { class: 'li', 'data-key': 'd-' + d.id }, h('span', { class: 'pi' }, icon(platIcon(d.platform))),
    h('div', { class: 'main' }, h('div', { class: 'title' }, d.name), h('div', { class: 'meta' }, h('span', { class: 'mono', title: 'Key fingerprint' }, d.fingerprint), h('span', null, 'seen ', ago(d.lastSeenAt)), deviceBadges(d))),
    items().length ? moreMenu('Device actions', items) : null, res);
}

// pairPanel makes a pairing code and shows it with a live "paired" confirmation. onPaired runs when the phone finishes.
function pairPanel(onPaired, opts) {
  const o = opts || {};
  const name = h('input', { type: 'text', placeholder: 'name (the phone suggests its own)', 'aria-label': 'Name' });
  const approve = h('input', { type: 'checkbox', checked: true, id: 'pair-approve' });
  const hosts = h('input', { type: 'text', placeholder: 'pass hosts (optional)', 'aria-label': 'Hosts this phone may open without asking', spellcheck: 'false' });
  const out = h('div');
  const go = async (ev) => {
    if (ev) ev.preventDefault();
    fill(out);
    try {
      const p = await api('POST', '/ui/pairing', { name: name.value, approve: approve.checked, passHosts: words(hosts.value) });
      const state = h('div', { class: 'live' }, dot('pulse'), h('span', null, 'Waiting for the phone… the code works for ', ago(p.expiresAt).textContent.replace(/^in /, '')));
      put(out, h('div', { class: 'pairing' },
        p.qr ? h('img', { class: 'qr', src: p.qr, alt: 'Pairing QR code' }) : null,
        h('div', { class: 'grow col' }, h('div', { class: 'muted' }, 'Scan with the Knockie app, or type the code'), h('div', { class: 'codeword' }, p.code),
          h('div', { class: 'secret' }, h('code', { class: 'trunc' }, p.link), copyButton(p.link, 'Copy', true)), state)));
      const tick = setInterval(async () => {
        if (!out.isConnected) { clearInterval(tick); return; }
        try {
          const s = await api('GET', '/api/v1/pairings/' + p.id);
          if (s.state === 'paired') {
            clearInterval(tick);
            state.className = 'live ok';
            fill(state, icon('checkcircle'), h('span', null, 'Paired: ' + s.device.name + ' · fingerprint ', h('span', { class: 'mono' }, s.device.fingerprint), '. Check that it matches the phone.'));
            toast('Paired ' + s.device.name + '.');
            if (onPaired) onPaired(s.device);
          } else if (s.state === 'expired') {
            clearInterval(tick);
            state.className = 'live';
            fill(state, dot('bad'), h('span', null, 'This code expired. Make a new one.'));
          }
        } catch (e) { clearInterval(tick); }
      }, 2000);
    } catch (e) { fail(out, e); }
  };
  if (o.compact) return h('div', { class: 'col' }, btn('Show the pairing code', { kind: 'primary', icon: 'devices' }, () => go()), out);
  return h('form', { class: 'col', onsubmit: go }, h('div', { class: 'row' }, h('div', { class: 'grow' }, name), h('div', { class: 'grow' }, hosts), h('label', { class: 'inline', for: 'pair-approve' }, approve, 'Can approve'),
    btn('Make a pairing code', { kind: 'primary', submit: true, icon: 'plus' })), out);
}

function addPanel(reload) {
  const paste = h('textarea', { placeholder: '{ "name": "…", "platform": "other", "publicKey": "…", "approve": true, "passHosts": [] }', 'aria-label': 'Device document' });
  const name = h('input', { type: 'text', 'aria-label': 'Name' });
  const platform = h('select', { 'aria-label': 'Platform' }, ['other', 'ios', 'android'].map((p) => h('option', { value: p }, p)));
  const key = h('textarea', { placeholder: 'P-256, uncompressed (65 bytes), base64url without padding', 'aria-label': 'Public key' });
  const approve = h('input', { type: 'checkbox', checked: true, id: 'add-approve' });
  const hosts = h('textarea', { placeholder: 'one per line (optional)', 'aria-label': 'Pass hosts' });
  const out = h('div', { class: 'msgs' });
  paste.addEventListener('input', () => {
    let d;
    try { d = JSON.parse(paste.value); } catch (e) { return; }
    if (!d || typeof d !== 'object' || Array.isArray(d)) return;
    if (typeof d.name === 'string') name.value = d.name;
    if (['ios', 'android', 'other'].includes(d.platform)) platform.value = d.platform;
    if (typeof d.publicKey === 'string') key.value = d.publicKey;
    if (typeof d.approve === 'boolean') approve.checked = d.approve;
    if (Array.isArray(d.passHosts)) hosts.value = d.passHosts.filter((x) => typeof x === 'string').join('\n');
  });
  const go = async (ev) => {
    ev.preventDefault();
    fill(out);
    try {
      const d = await api('POST', '/api/v1/devices', { name: name.value, platform: platform.value, publicKey: key.value.trim(), approve: approve.checked, passHosts: lines(hosts.value) });
      toast('Added ' + d.name + ' (' + d.fingerprint + ').');
      reload();
    } catch (e) { fail(out, e); }
  };
  return h('details', { class: 'adv', 'data-sub': 'advanced' }, h('summary', null, 'Advanced: add a device by its public key'),
    h('div', { class: 'in' }, h('form', { class: 'card col', onsubmit: go }, field('Paste a device document (the form fills in)', paste),
      h('div', { class: 'cols3' }, field('Name', name), field('Platform', platform), h('label', { class: 'inline', for: 'add-approve' }, approve, 'Can approve')),
      field('Public key', key), field('Pass hosts', hosts), out, h('div', { class: 'row' }, btn('Add the device', { kind: 'primary', submit: true })))));
}

// ---- API keys ----
const SCOPE_HELP = { read: 'see requests, sessions and history', relay: 'forward decisions a phone signed', approve: 'approve or deny by itself (as the key, not a phone)', admin: 'change settings, devices, keys and webhooks; includes read' };
// tog: a toggle chip (on shows a check)
function tog(label, on, title, onchange) {
  const b = h('button', { type: 'button', class: 'tog', 'aria-pressed': on ? 'true' : 'false', title: title || null }, icon('check'), label);
  b.addEventListener('click', () => { const v = b.getAttribute('aria-pressed') !== 'true'; b.setAttribute('aria-pressed', v ? 'true' : 'false'); if (onchange) onchange(v); });
  b.checked = () => b.getAttribute('aria-pressed') === 'true';
  return b;
}
async function keys() {
  const out = h('div', { class: 'body' });
  const list = h('div');
  const created = h('div', { class: 'msgs' });
  const load = async () => {
    const r = await api('GET', '/api/v1/keys');
    morph(list, h('div', { class: 'card flush tablewrap' }, h('table', { class: 'tbl' },
      h('thead', null, h('tr', null, h('th', null, 'Name'), h('th', null, 'Scopes'), h('th', { class: 'hs' }, 'Made'), h('th', null, 'Last used'), h('th', null, ''))),
      h('tbody', null, r.keys.map((k) => h('tr', { 'data-key': 'k-' + k.id },
        h('td', null, h('span', { class: 'row nowrap' }, icon('keys'), h('strong', null, k.name))),
        h('td', null, h('span', { class: 'tags' }, k.scopes.map((s) => tag(s, s === 'admin' ? 'warn' : '', SCOPE_HELP[s])))),
        h('td', { class: 'hs muted' }, ago(k.createdAt)), h('td', { class: 'muted' }, ago(k.lastUsedAt)),
        h('td', { class: 'r' }, h('span', { class: 'hov' }, ib('trash', 'Remove the key ' + k.name, async () => {
          if (!confirm('Remove the key "' + k.name + '"? What it approved is taken back.')) return;
          try { await api('DELETE', '/api/v1/keys/' + k.id); toast('Key removed.'); load(); } catch (e) { fail(null, e); }
        }, 'danger')))))))));
  };
  await load();
  const name = h('input', { type: 'text', placeholder: 'what it is for: home automation', 'aria-label': 'Name', maxlength: '60' });
  const nameField = field(null, name);
  const scopes = ['read', 'relay', 'approve', 'admin'].map((s) => tog(s, s === 'read', SCOPE_HELP[s]));
  const go = async (ev) => {
    ev.preventDefault();
    fill(created);
    nameField.invalid('');
    if (!name.value.trim()) { nameField.invalid('Say what the key is for.'); name.focus(); return; }
    try {
      const k = await api('POST', '/api/v1/keys', { name: name.value, scopes: ['read', 'relay', 'approve', 'admin'].filter((s, i) => scopes[i].checked()) });
      put(created, h('div', { class: 'card col' }, h('div', null, h('strong', null, 'Copy the key now.'), h('span', { class: 'muted' }, ' It is shown only once; the server keeps a hash.')),
        h('div', { class: 'secret' }, h('code', null, k.key), copyButton(k.key, 'Copy', true))));
      name.value = '';
      load();
    } catch (e) { fail(created, e); }
  };
  const form = h('form', { class: 'card col hidden', 'data-panel': 'new', onsubmit: go }, h('div', { class: 'inl' }, nameField, btn('Create', { kind: 'primary', submit: true, icon: 'plus' })), h('div', { class: 'tags' }, scopes));
  put(out, head('API keys', 'Other software and the command line use these on /api/v1. The console itself signs in with a passkey, not with a key.', btn('New key', { kind: 'primary', icon: 'plus' }, () => { const on = reveal(form); setSub(on ? 'new' : ''); if (on) name.focus(); })),
    form, created, h('div', null, sec('Keys', null), list));
  return out;
}

// ---- passkeys ----
async function passkeys() {
  const out = h('div', { class: 'body' });
  const list = h('div');
  const msgs = h('div', { class: 'msgs' });
  const load = async () => {
    const r = await api('GET', '/ui/passkeys');
    const only = r.passkeys.length === 1;
    morph(list, h('div', { class: 'card flush tablewrap' }, h('table', { class: 'tbl' },
      h('thead', null, h('tr', null, h('th', null, 'Name'), h('th', { class: 'hs' }, 'Added'), h('th', null, 'Last used'), h('th', null, ''))),
      h('tbody', null, r.passkeys.map((p) => h('tr', { 'data-key': 'p-' + p.id },
        h('td', null, h('span', { class: 'row nowrap' }, icon('passkeys'), h('strong', null, p.name), p.current ? tag('this session', 'acc') : null)),
        h('td', { class: 'hs muted' }, ago(p.createdAt)), h('td', { class: 'muted' }, ago(p.lastUsedAt)),
        h('td', { class: 'r' }, h('span', { class: 'hov' },
          ib('edit', 'Rename ' + p.name, async () => {
            const name = prompt('Name of the passkey', p.name);
            if (name === null || !name.trim() || name.trim() === p.name) return;
            try { await api('PUT', '/ui/passkeys/' + p.id, { name: name.trim() }); toast('Renamed.'); load(); } catch (e) { fail(null, e); }
          }),
          ib('trash', only ? 'The only passkey cannot be removed: add another one first' : 'Remove the passkey ' + p.name, async () => {
            if (only) { fail(null, new Error('last_passkey')); return; }
            if (!confirm('Remove the passkey "' + p.name + '"?' + (p.current ? ' This is the one you are signed in with: you will be signed out.' : ''))) return;
            try { await api('DELETE', '/ui/passkeys/' + p.id); if (p.current) { signedOut(); return; } toast('Passkey removed.'); load(); } catch (e) { fail(null, e); }
          }, 'danger')))))))));
  };
  await load();
  const name = h('input', { type: 'text', value: 'Passkey', maxlength: '60', 'aria-label': 'Name of the new passkey', autocomplete: 'off' });
  const go = async (ev) => {
    ev.preventDefault();
    fill(msgs);
    try { await addPasskey(name.value); name.value = 'Passkey'; toast('Passkey added.'); load(); } catch (e) { fail(msgs, e); }
  };
  const form = h('form', { class: 'card col hidden', 'data-panel': 'new', onsubmit: go },
    h('div', { class: 'inl' }, field(null, name), btn('Add', { kind: 'primary', submit: true, icon: 'plus' })),
    h('div', { class: 'muted' }, 'The browser asks you to confirm with a passkey you already have, then to make the new one.'));
  put(out, head('Passkeys', 'The console signs in with these. Keep at least two, on different devices.', passkeysOK() ? btn('Add a passkey', { kind: 'primary', icon: 'plus' }, () => { const on = reveal(form); setSub(on ? 'new' : ''); if (on) name.focus(); }) : null),
    form, msgs, h('div', null, sec('Passkeys', null), list),
    h('div', { class: 'muted' }, 'If every passkey is lost, run ', h('code', null, 'knockknockie passkeys reset'), ' on the server: it prints a one-time link that adds a new one.'));
  return out;
}

// ---- webhooks ----
const EVENTS = ['request.created', 'request.decided', 'request.expired', 'request.undone', 'session.created', 'session.ended', 'device.paired', 'device.removed'];
async function webhooks() {
  const out = h('div', { class: 'body' });
  const list = h('div');
  const created = h('div', { class: 'msgs' });
  const load = async () => {
    const r = await api('GET', '/api/v1/webhooks');
    const last = await Promise.all(r.webhooks.map(async (w) => { try { return (await api('GET', '/api/v1/webhooks/' + w.id + '/deliveries')).deliveries; } catch (e) { return []; } }));
    morph(list, r.webhooks.length ? h('div', { class: 'card flush tablewrap' }, h('table', { class: 'tbl' },
      h('thead', null, h('tr', null, h('th', null, 'URL'), h('th', { class: 'hs' }, 'Events'), h('th', null, h('span', { class: 'hs' }, 'Last delivery')), h('th', null, ''))),
      h('tbody', null, r.webhooks.map((w, i) => hookRows(w, last[i], load)))))
      : empty('webhooks', 'No webhooks.', 'Add one to let other software react when someone knocks or you decide.'));
  };
  const hookRows = (w, dels, reload) => {
    const detail = h('div', { class: 'col' });
    const det = h('tr', { class: 'hidden' }, h('td', { colspan: '4' }, detail));
    const msg = h('div', { class: 'msgs' });
    const l = dels && dels[0];
    const status = l ? h('span', { class: 'row', title: l.ok ? 'HTTP ' + l.status : (l.error || 'failed') }, dot(l.ok ? 'ok' : 'bad'), h('span', { class: 'hs' }, ago(l.at))) : h('span', { class: 'muted' }, 'none yet');
    const edit = () => {
      const url = h('input', { type: 'text', 'aria-label': 'URL' }); url.value = w.url;
      const secret = h('input', { type: 'password', autocomplete: 'off', placeholder: w.hasSecret ? 'new secret (empty keeps the current one)' : 'secret', 'aria-label': 'Secret' });
      const evs = EVENTS.map((e) => tog(e, w.events.includes(e)));
      fill(detail, h('div', { class: 'cols2' }, field('URL', url), field('Secret', secret)), h('div', { class: 'tags' }, evs), msg,
        h('div', { class: 'row' }, btn('Save', { kind: 'primary' }, async () => {
          const body = { url: url.value, events: EVENTS.filter((e, i) => evs[i].checked()) };
          if (secret.value) body.secret = secret.value;
          try { await api('PUT', '/api/v1/webhooks/' + w.id, body); toast('Saved.'); reload(); } catch (e) { fail(msg, e); }
        }), btn('Cancel', { kind: 'quiet' }, () => reveal(det, false))));
      reveal(det, true);
    };
    const deliveries = async () => {
      try {
        const r = await api('GET', '/api/v1/webhooks/' + w.id + '/deliveries');
        fill(detail, r.deliveries.length ? h('table', { class: 'tbl' }, h('thead', null, h('tr', null, ['When', 'Event', 'Try', 'Result'].map((x) => h('th', null, x)))),
          h('tbody', null, r.deliveries.map((d) => h('tr', null, h('td', { title: when(d.at) }, ago(d.at)), h('td', null, d.event), h('td', { class: 'num' }, d.attempt), h('td', { title: d.error || '' }, h('span', { class: 'row' }, dot(d.ok ? 'ok' : 'bad'), d.ok ? 'ok (' + d.status + ')' : (d.error || 'failed'))))))) : h('span', { class: 'muted' }, 'No deliveries since the server started.'), btn('Close', { kind: 'quiet' }, () => det.classList.add('hidden')));
        reveal(det, true);
      } catch (e) { fail(null, e); }
    };
    const test = async () => {
      try { const d = await api('POST', '/api/v1/webhooks/' + w.id + '/test'); toast(d.ok ? 'The test delivery was accepted (HTTP ' + d.status + ').' : 'The test delivery failed: ' + d.error, d.ok ? '' : 'err'); reload(); } catch (e) { fail(null, e); }
    };
    const all = w.events.length === EVENTS.length;
    const row = h('tr', { 'data-key': 'w-' + w.id },
      h('td', { class: 'tr' }, h('span', { class: 'row nw' }, icon('webhooks'), h('code', { class: 'trunc', title: w.url }, w.url), w.hasSecret ? h('span', { title: 'Signed with a secret' }, icon('lock')) : null)),
      h('td', { class: 'hs' }, tag(all ? 'all events' : w.events.length + ' events', '', w.events.join(', '))),
      h('td', null, status),
      h('td', { class: 'r' }, h('span', { class: 'row nw' }, ib('send', 'Send a test', test), ib('clock', 'Deliveries', deliveries), moreMenu('Webhook actions', () => [{ label: 'Edit', icon: 'edit', onclick: edit }, null, { label: 'Remove', icon: 'trash', danger: true, onclick: async () => {
        if (!confirm('Remove this webhook?')) return;
        try { await api('DELETE', '/api/v1/webhooks/' + w.id); toast('Webhook removed.'); reload(); } catch (e) { fail(null, e); }
      } }]))));
    return [row, det];
  };
  await load();
  const url = h('input', { type: 'text', placeholder: 'https://example.com/hooks/knockknockie', 'aria-label': 'URL', spellcheck: 'false' });
  const urlField = field(null, url);
  const secret = h('input', { type: 'password', autocomplete: 'off', placeholder: 'secret (optional: one is made)', 'aria-label': 'Secret' });
  const evs = EVENTS.map((e) => tog(e, true));
  const go = async (ev2) => {
    ev2.preventDefault();
    fill(created);
    urlField.invalid('');
    if (!url.value.trim()) { urlField.invalid('Where should the deliveries go?'); url.focus(); return; }
    try {
      const body = { url: url.value, events: EVENTS.filter((e, i) => evs[i].checked()) };
      if (secret.value) body.secret = secret.value;
      const w = await api('POST', '/api/v1/webhooks', body);
      put(created, h('div', { class: 'card col' }, h('div', null, h('strong', null, 'Copy the signing secret now.'), h('span', { class: 'muted' }, ' It is shown only once. Every delivery carries X-KK-Signature: v1=<hex HMAC-SHA256(secret, timestamp + "." + body)>.')),
        h('div', { class: 'secret' }, h('code', null, w.secret), copyButton(w.secret, 'Copy', true))));
      url.value = ''; secret.value = '';
      load();
    } catch (e) { fail(created, e); }
  };
  const form = h('form', { class: 'card col hidden', 'data-panel': 'new', onsubmit: go }, h('div', { class: 'cols2' }, urlField, field(null, secret)), h('div', { class: 'tags' }, evs), h('div', { class: 'row' }, btn('Add the webhook', { kind: 'primary', submit: true, icon: 'plus' })));
  put(out, head('Webhooks', 'Signed JSON posts when something happens. https only; no redirects; no internal addresses.', btn('Add webhook', { kind: 'primary', icon: 'plus' }, () => { const on = reveal(form); setSub(on ? 'new' : ''); if (on) url.focus(); })),
    form, created, h('div', null, sec('Endpoints', null), list));
  return out;
}

// ---- appearance: controls on the left, the gate's own pages on the right ----
function b64(bytes) {
  let s = '';
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(s);
}
// colorRow: a swatch and the text of a colour, kept in step
function colorRow(label, path, refresh) {
  const txt = bound(path, 'text', refresh);
  const sw = h('input', { type: 'color', 'aria-label': label + ' (picker)', disabled: isFixed(path) });
  const hex6 = (v) => { const m = /^#([0-9a-f]{3})$/i.exec(v); return m ? '#' + m[1].split('').map((c) => c + c).join('') : (/^#[0-9a-f]{6}$/i.test(v) ? v : null); };
  const sync = () => { const v = hex6(txt.value.trim()); if (v) sw.value = v.toLowerCase(); };
  sync();
  txt.addEventListener('input', sync);
  sw.addEventListener('input', () => { txt.value = sw.value; setPath(W.doc, path, sw.value); if (refresh) refresh(); });
  return srow(label, h('div', { class: 'colorf' }, sw, txt), null, false, fixedTag(path));
}
async function appearance() {
  await loadSettings();
  let view = 'landing';
  const msg = h('div', { class: 'msgs' });
  const deskF = h('iframe', { title: 'Desktop preview', sandbox: 'allow-same-origin' });
  const phoneF = h('iframe', { title: 'Phone preview', sandbox: 'allow-same-origin' });
  let token = null; let pending = null;
  const show = () => { if (token) { deskF.src = '/ui/preview/' + token + '/' + view; phoneF.src = '/ui/preview/' + token + '/' + view; } };
  const refresh = () => {
    clearTimeout(pending);
    pending = setTimeout(async () => {
      try { token = (await api('POST', '/ui/preview', { page: W.doc.page })).token; show(); fill(msg); } catch (e) { fail(msg, e); }
    }, 350);
  };
  const logo = h('input', { type: 'file', accept: 'image/png,image/svg+xml', disabled: isFixed('page.logo'), 'aria-label': 'Logo', onchange: () => {
    const f = logo.files[0];
    if (!f) return;
    if (f.size > 256 * 1024) { fill(msg, note('err', 'The logo must be at most 256 KiB: it is inlined into every page.')); return; }
    const r = new FileReader();
    r.onload = () => { W.doc.page.logo = b64(new Uint8Array(r.result)); refresh(); };
    r.readAsArrayBuffer(f);
  } });
  const seg = h('div', { class: 'seg', role: 'group', 'aria-label': 'Preview' }, ['landing', 'waiting', 'refused'].map((v) => {
    const b = h('button', { type: 'button', 'aria-pressed': v === view ? 'true' : 'false' }, { landing: 'Landing', waiting: 'Waiting', refused: 'Refused' }[v]);
    b.addEventListener('click', () => { view = v; for (const x of seg.querySelectorAll('button')) x.setAttribute('aria-pressed', x === b ? 'true' : 'false'); show(); });
    return b;
  }));
  refresh();
  return [
    head('Appearance', 'The page a visitor sees at the gate.', btn('Save', { kind: 'primary', icon: 'check' }, () => commit(msg, 'Appearance saved.'))),
    msg,
    h('div', { class: 'split' },
      h('div', { class: 'body' },
        h('div', null, sec('Look', null), h('div', { class: 'card flush' },
          colorRow('Accent', 'page.accent', refresh), colorRow('Background', 'page.background', refresh), colorRow('Text', 'page.text', refresh),
          setrow('Font stack', 'page.font', 'text', null, refresh, true),
          srow('Logo', h('div', { class: 'row nw' }, logo, btn('Built-in', { disabled: isFixed('page.logo'), icon: 'refresh', title: 'Use the built-in mark' }, () => { W.doc.page.logo = ''; logo.value = ''; refresh(); })), 'PNG or SVG, up to 256 KiB', true, fixedTag('page.logo')))),
        h('div', null, sec('Text', null, help('{host} in the title is the visitor\'s host. Waiting lines rotate every few seconds.')), h('div', { class: 'card flush' },
          setrow('Title', 'page.title', 'text', null, refresh), setrow('Language', 'page.lang', 'text', null, refresh),
          setrow('Landing line', 'page.landing', 'text', null, refresh, true),
          setrow('Waiting lines', 'page.waiting', 'lines', 'One per line', refresh, true),
          setrow('Refused line', 'page.refused', 'text', 'Under the scattering dots', refresh, true), setrow('Seconds per line', 'page.lineSeconds', 'int', null, refresh)))),
      h('div', { class: 'previews' }, h('div', { class: 'row sb' }, h('span', { class: 'sec' }, 'Preview'), seg),
        h('div', { class: 'frame desk' }, h('div', { class: 'cap' }, icon('monitor'), 'Desktop'), deskF),
        h('div', { class: 'frame phone' }, h('div', { class: 'cap' }, icon('devices'), 'Phone'), phoneF))),
  ];
}

// ---- limits: settings lists, one per topic ----
async function limits() {
  await loadSettings();
  const msg = h('div', { class: 'msgs' });
  const grp = (title, tip, ...rows) => h('div', null, sec(title, null, tip ? help(tip) : null), h('div', { class: 'card flush' }, rows));
  return [
    head('Limits', 'How long things last and how much a visitor may ask.', btn('Save', { kind: 'primary', icon: 'check' }, () => commit(msg, 'Limits saved.'))),
    msg,
    grp('Requests', 'Durations are written like 120s, 10m, 12h or 14d. Changes apply to the next request.',
      setrow('Wait for an answer', 'limits.pendingTtl', 'text', 'How long a knock stays open'), setrow('Collect within', 'limits.collectTtl', 'text', 'After approval, the browser must collect by then'),
      setrow('Ticket lasts', 'limits.ticketTtl', 'text', 'The landing page ticket'), setrow('Refuse after denial', 'limits.denyBlock', 'text', 'How long a denied address is turned away')),
    grp('Rate limits', 'How many requests one visitor may make in a window, and how many all visitors together may make.',
      setrow('Per address', 'limits.ipLimit', 'int'), setrow('Window', 'limits.ipWindow', 'text'), setrow('Per minute (all)', 'limits.minuteLimit', 'int'), setrow('Per hour (all)', 'limits.hourLimit', 'int')),
    grp('Sessions', null, setrow('Shortest', 'limits.minSession', 'text'), setrow('Longest', 'limits.maxSession', 'text'), setrow('Open at most', 'retention.maxSessions', 'int'),
      setrow('End when unused for', 'sessions.idle', 'text', 'off, or at least 15m: a session nobody uses ends early')),
    grp('Session binding', 'A session works only where the browser knocked from. A session cookie that shows up anywhere else is a stolen one, or the browser moved: either way it can knock again from where it is. Applies at once, also to open sessions.',
      setrow('Bind every session to', 'sessions.bind', [['off', 'Nothing'], ['network', 'The network (IPv4 /24, IPv6 /64)'], ['address', 'The address (IPv6: its /64)']], 'An approval can always ask for the address by itself'),
      setrow('Also to the country', 'sessions.bindCountry', 'bool', 'Needs country_header'),
      setrow('Also to the browser', 'sessions.bindBrowser', 'bool', 'Exact User-Agent: a browser update ends the session'),
      setrow('Used from elsewhere', 'sessions.onMismatch', [['end', 'End the session'], ['refuse', 'Refuse only that request']])),
    grp('History kept', null, setrow('History for', 'retention.entriesRetention', 'text'), setrow('Entries at most', 'retention.maxEntries', 'int'),
      setrow('Requests for', 'retention.requestsRetention', 'text'), setrow('Requests at most', 'retention.maxRequests', 'int')),
    grp('Notification text', 'Placeholders: {host} {app} {code} {client} {ip} {country} {where}. Body segments are separated by " · "; empty ones are dropped.',
      setrow('Title', 'push.title', 'text', null, null, true), setrow('Body', 'push.body', 'text', null, null, true)),
  ];
}

// ---- about ----
async function about() {
  const m = has('admin') ? await api('GET', '/api/v1/meta') : null;
  const c = (t) => h('code', null, t);
  return [
    head('About', 'KnockKnockie ' + me.version),
    h('div', { class: 'card flush' }, h('dl', { class: 'kv' },
      h('dt', null, 'Server'), h('dd', null, me.serverName),
      h('dt', null, 'Version'), h('dd', null, c(me.version)),
      m ? [
        h('dt', null, 'Cookie domain'), h('dd', null, c(m.cookieDomain)),
        h('dt', null, 'App API'), h('dd', null, c(m.publicUrl || 'not set')),
        h('dt', null, 'Console'), h('dd', null, c(m.consoleUrl || 'not set')),
        h('dt', null, 'Listeners'), h('dd', null, tag('gate', '', null, 'lock'), c(m.listeners.gate), tag('api', '', null, 'webhooks'), c(m.listeners.api || 'off'), tag('console', '', null, 'overview'), c(m.listeners.admin)),
        h('dt', null, 'Push'), h('dd', null, m.features.push.length ? m.features.push.map((p) => tag(p === 'apns' ? 'APNs' : p === 'fcm' ? 'FCM' : p, 'ok', null, 'bell')) : tag('none', 'warn', null, 'bellx')),
        h('dt', null, 'Fixed'), h('dd', null, m.fixed.length ? m.fixed.map((f) => c(f)) : h('span', { class: 'muted' }, 'nothing: every setting can be changed here')),
      ] : null)),
    has('admin') && progress && W ? h('div', null, sec('Setup guide', null, h('a', { href: '/guide' }, 'Open it again')), h('div', { class: 'card flush' }, GUIDE_STEPS.map(([key, title, optional]) => {
      const d = stepsDone(progress);
      const on = key === 'signin' ? W.doc.apps.some((a) => a.shared) : key === 'cannot' ? W.doc.rules.some((r) => r.action === 'allow' && CASES.some((c) => c.title === r.name)) : !!d[key];
      return h('a', { class: 'li', href: '/guide/' + key }, h('div', { class: 'main' }, h('div', { class: 'title' }, title, optional ? h('span', { class: 'muted' }, ' (optional)') : null)),
        key === 'done' ? null : on ? tag(optional ? 'set up' : 'done', 'ok') : tag(optional ? 'not set up' : 'to do', ''));
    })), h('div', { class: 'muted' }, 'The guide stays here after setup: add a sign-in page, the cases that cannot knock, or check the proxy again whenever you like.')) : null,
  ];
}
// the steps of the setup guide, by the name the address uses (/guide/signin)
const GUIDE_STEPS = [['proxy', 'Connect your proxy'], ['phone', 'Pair your phone'], ['notify', 'Get notified'], ['access', 'Who gets in without asking'], ['signin', 'Sign-in page', true], ['cannot', 'Things that cannot knock', true], ['done', 'Try it']];

// ---- the guide's live check: what the gate would do now for a stranger asking for example URLs (the same tester as Rules) ----
const STRANGER = '192.0.2.1';
const VERDICT = { allow: ['Let in', 'ok', 'checkcircle'], challenge: ['Asks', 'warn', 'bell'], block: ['Never', 'bad', 'shieldx'], refuse: ['Refused', 'bad', 'ban'] };
function gateCheck(urls) {
  const box = h('div', { class: 'gcheck' });
  box.run = async () => {
    const rows = [];
    for (const u of urls().slice(0, 5)) {
      try {
        const r = await api('POST', '/api/v1/policy/test', { url: u.url, ip: u.ip || STRANGER });
        const v = VERDICT[r.action] || [r.action, '', 'about'];
        rows.push(h('div', { class: 'gc', 'data-key': u.url + '|' + (u.who || '') },
          tag(v[0], v[1], null, v[2]), h('code', null, u.url.replace(/^https:\/\//, '')), h('span', { class: 'muted' }, u.who || 'a stranger'),
          r.app && r.app.shared && !r.uncertain ? tag('shared', '', 'Covered by any approval', 'link') : null));
      } catch (e) { /* the check is a courtesy: the step works without it */ }
    }
    fill(box, rows.length ? h('div', { class: 'sub3' }, h('h3', null, icon('search'), ' What the gate does now'), h('div', { class: 'gcl' }, rows)) : null);
  };
  return box;
}

// tabbed: a segmented control over panes of code
function tabbed(panes, label) {
  const names = Object.keys(panes);
  const bar = h('div', { class: 'seg', role: 'group', 'aria-label': label });
  const box = h('div');
  const pick = (n) => {
    fill(bar, names.map((t) => h('button', { type: 'button', 'aria-pressed': t === n ? 'true' : 'false', onclick: () => pick(t) }, t)));
    fill(box, panes[n]);
  };
  pick(names[0]);
  return h('div', { class: 'col' }, bar, box);
}

const HOSTISH = /^(id|auth|sso|login|accounts|idp|authentik|authelia|keycloak|zitadel|pocketid)\./;

// signinStep: do the sites send people to a login page on another address? One button makes that page a shared app.
function signinStep(ctx) {
  const body = h('div', { class: 'col' });
  const msgs = h('div', { class: 'msgs' });
  let data = null; let pick = ctx.pick || null; let host = ''; let extra = '';
  const sharedApps = () => (W ? W.doc.apps.filter((a) => a.shared) : []);
  const render = async () => {
    const dis = isFixed('apps');
    const guess = (ctx.hosts().find((x) => HOSTISH.test(x)) || '');
    if (!host) host = guess;
    try { data = await api('GET', '/api/v1/setup/signin' + (host ? '?host=' + encodeURIComponent(host) : '')); } catch (e) { fill(body, note('err', failText(e))); return; }
    const bar = h('div', { class: 'seg wrap', role: 'group', 'aria-label': 'Sign-in provider' }, [...data.providers.map((p) => [p.id, p.name]), ['none', 'None']].map(([id, name]) =>
      h('button', { type: 'button', 'aria-pressed': pick === id ? 'true' : 'false', onclick: () => { pick = id; render(); } }, name)));
    const have = sharedApps();
    const haveList = have.length ? h('div', { class: 'sub3' }, h('h3', null, icon('link'), ' Comes with every approval'),
      h('div', { class: 'card flush' }, have.map((a) => h('div', { class: 'li', 'data-key': 'sh-' + a.id }, h('div', { class: 'main' }, h('div', { class: 'title' }, a.name), h('div', { class: 'meta mono' }, a.match.join('  '))),
        dis ? null : ib('trash', 'Stop sharing ' + a.name, async () => { delete a.shared; await commit(msgs, 'No longer shared.'); await ctx.refresh(); }))))) : null;
    const kids = [msgs, h('div', null, h('strong', null, 'Do your sites send people to a login page on another address?'), h('div', { class: 'muted' }, 'Authentik, Authelia, Keycloak: a visitor approved for one site must not be asked again at the sign-in page.')), bar, haveList];
    if (pick === 'none') kids.push(note('ok', 'Nothing to add. If a site does start sending people to a login page later, come back here.'));
    const p = data.providers.find((x) => x.id === pick);
    if (p) kids.push(providerDetail(p, dis));
    kids.push(ctx.checks.signin);
    morph(body, kids);
    ctx.checks.signin.run();
  };
  const providerDetail = (p, dis) => {
    const hostIn = h('input', { type: 'text', 'aria-label': 'Address of the sign-in page', placeholder: p.hint || 'auth.example.com', spellcheck: 'false', autocomplete: 'off' });
    hostIn.value = host;
    const hostF = field(null, hostIn);
    hostIn.addEventListener('change', async () => { host = hostIn.value.trim(); await render(); });
    const extraIn = p.extra ? h('input', { type: 'text', 'aria-label': p.extra.label, placeholder: p.extra.default || '', spellcheck: 'false', autocomplete: 'off' }) : null;
    if (extraIn) { extraIn.value = extra || p.extra.default || ''; extraIn.addEventListener('input', () => { extra = extraIn.value.trim(); }); if (!extra) extra = p.extra.default || ''; }
    const add = async () => {
      hostF.invalid('');
      const pat = asPattern(host = hostIn.value.trim());
      if (!pat || pat === '*') { hostF.invalid('Type the address of the sign-in page, for example ' + (p.hint || 'auth.example.com') + '.'); hostIn.focus(); return; }
      const exists = W.doc.apps.find((a) => a.match.includes(pat));
      if (exists) exists.shared = true; else W.doc.apps.push({ id: newAppId(p.name + ' sign-in'), name: p.name + ' sign-in', match: [pat], shared: true });
      await commit(msgs, 'Added. A browser that is let in anywhere is now let into ' + pat + ' too.');
      await ctx.refresh();
    };
    const paths = p.paths.map((pa) => ({ ...pa, full: pa.path.replace('{realm}', extra || '').replace('{slug}', extra || '') })).filter((pa) => !/[{}]/.test(pa.full) && !(p.extra && !extra && /\{/.test(pa.path)));
    const picks = new Map();
    const pathRows = paths.map((pa) => { const t = tog(pa.label, false, pa.full, (on) => { if (on) picks.set(pa.full, 1); else picks.delete(pa.full); }); return h('div', { class: 'li', 'data-key': 'pa-' + pa.full }, h('div', { class: 'main' }, t, h('code', { class: 'pth' }, pa.full))); });
    const addPaths = async () => {
      const chosen = [...picks.keys()].map((x) => asPattern((host || hostIn.value.trim()) + x));
      if (!host || !chosen.length || chosen.some((x) => !x)) { hostF.invalid('Type the address of the sign-in page first.'); return; }
      const rule = newRule('allow', chosen, [], p.name + ' token endpoints');
      W.doc.rules = sortRules(W.doc.rules.concat([rule]));
      await commit(msgs, 'Added. These paths are let in without asking.');
      await ctx.refresh();
    };
    const sn = tabbed({ Caddy: codeBlock(p.snippets.caddy), Traefik: codeBlock(p.snippets.traefik), nginx: codeBlock(p.snippets.nginx) }, 'Proxy');
    return h('div', { class: 'col' },
      h('div', { class: 'sub3' }, h('h3', null, icon('globe'), ' ' + p.name + ': its address'),
        h('div', { class: 'inl' }, hostF, extraIn ? field(null, extraIn, p.extra.label) : null, btn('Add the sign-in page', { kind: 'primary', disabled: dis, icon: 'plus' }, add))),
      h('ul', { class: 'facts' }, p.facts.map((f) => h('li', null, f))),
      h('div', { class: 'sub3' }, h('h3', null, icon('lock'), ' Where it goes in the proxy'), sn),
      h('div', { class: 'sub3' }, h('h3', null, icon('keys'), ' Apps and scripts that use ' + p.name + ' without a browser'),
        h('div', { class: 'muted' }, 'They cannot knock. A pass device (Devices) lets your own tools in. These exact paths can also be let in for everyone: only turn on what a client really calls. Off by default; the paths are ' + p.name + '\'s defaults, check them against its discovery document.'),
        h('div', { class: 'card flush' }, pathRows),
        h('div', { class: 'row' }, btn('Always let the chosen paths in', { disabled: dis, icon: 'checkcircle' }, addPaths), h('a', { href: '/devices' }, 'Pair a pass device'))));
  };
  body.render = render;
  body.hostValue = () => host;
  return body;
}

// The cases that cannot knock: each is one click that makes an "always" entry, which then shows in the list below and under Rules.
const CASES = [
  { id: 'apps', icon: 'devices', title: 'Phone apps or webhooks', text: 'A host (or one path) that only apps and services call.', ph: 'api.example.com/hooks', go: 'Always let in' },
  { id: 'files', icon: 'copy', title: 'Public files', text: 'Downloads and static files anyone may fetch.', ph: 'files.example.com/public', go: 'Always let in' },
  { id: 'health', icon: 'clock', title: 'Health checks', text: 'A monitor that asks for one path.', ph: 'app.example.com/healthz', go: 'Always let in' },
  { id: 'feeds', icon: 'network', title: 'Calendars and feeds', text: 'Calendar and feed readers cannot press a button. Share the path they fetch.', ph: 'cal.example.com/feed', go: 'Always let in' },
  { id: 'clients', icon: 'keys', title: 'git over https, package registries, API clients', text: 'Your own tools: pair a pass device (Devices), they send its pass and never knock. A tool you do not control: let in the exact path it calls.', ph: 'registry.example.com/v2', go: 'Allow this path', link: ['/devices', 'Pair a pass device'] },
  { id: 'pwa', icon: 'devices', title: 'An installed web app (PWA)', text: 'It works: the first visit shows the waiting page, and once you approve, the app loads. Its service worker is shown the same page as a browser. Paths it calls before anyone approved (a manifest, push endpoints) belong under phone apps.' },
];
function cannotStep(ctx) {
  const body = h('div', { class: 'col' });
  const msgs = h('div', { class: 'msgs' });
  const names = new Set(CASES.map((c) => c.title));
  const created = () => (W ? W.doc.rules.filter((r) => r.action === 'allow' && names.has(r.name)) : []);
  const render = () => {
    const dis = isFixed('rules');
    const rows = CASES.map((c) => {
      let control = null;
      if (c.go) {
        const inp = h('input', { type: 'text', placeholder: c.ph, 'aria-label': c.title + ': host or host/path', spellcheck: 'false', autocomplete: 'off' });
        const f = field(null, inp);
        const go = async () => {
          f.invalid('');
          const ps = words(inp.value).map(asPattern);
          if (!ps.length || ps.some((x) => !x || x === '*')) { f.invalid('Type a host or host/path, for example ' + c.ph.split('  ')[0] + '.'); inp.focus(); return; }
          const rule = newRule('allow', [...new Set(ps)], [], c.title);
          W.doc.rules = sortRules(W.doc.rules.concat([rule]));
          await commit(msgs, 'Added. ' + ps.join(', ') + ' is let in without asking.');
          await ctx.refresh();
        };
        inp.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') { ev.preventDefault(); go(); } });
        control = h('div', { class: 'inl' }, f, btn(c.go, { kind: 'primary', disabled: dis, icon: 'plus' }, go));
      }
      return h('div', { class: 'srow case', 'data-key': 'case-' + c.id }, h('div', { class: 'sl' }, h('b', null, icon(c.icon), c.title), h('small', null, c.text), c.link ? h('a', { href: c.link[0] }, c.link[1]) : null),
        control ? h('div', { class: 'sc wide' }, control) : null);
    });
    const made = created();
    morph(body, dis ? note('warn', 'The rules are fixed by the configuration file or the environment.') : null, msgs, h('div', { class: 'card flush' }, rows),
      made.length ? h('div', { class: 'sub3' }, h('h3', null, icon('checkcircle'), ' Added here'),
        h('div', { class: 'card flush' }, made.map((r) => h('div', { class: 'li', 'data-key': 'mr-' + r.id }, h('div', { class: 'main' }, h('div', { class: 'title' }, r.name), h('div', { class: 'meta mono' }, r.match.join('  '))),
          dis ? null : ib('trash', 'Remove', async () => { W.doc.rules = W.doc.rules.filter((x) => x.id !== r.id); await commit(msgs, 'Removed.'); await ctx.refresh(); })))),
        h('div', { class: 'muted' }, 'All entries, and the order they are checked in, are under ', h('a', { href: '/rules' }, 'Rules'), '.')) : null, ctx.checks.cannot);
    ctx.checks.cannot.run();
  };
  body.render = render;
  body.created = created;
  return body;
}

// ---- setup guide ----
async function loadProgress(poll) {
  const [status, devs] = await Promise.all([api('GET', '/api/v1/status', undefined, poll), api('GET', '/api/v1/devices', undefined, poll)]);
  await loadSettings(poll);
  progress = { status, devices: devs.devices };
  return progress;
}
function stepsDone(p) {
  const s = p.status;
  const pushOn = !!(s.push && (s.push.apns.configured || s.push.fcm.configured));
  return {
    proxy: !!s.gate.seenAt,
    phone: s.devices.approvers > 0,
    notify: pushOn && s.devices.push > 0,
    access: !!(W && W.doc.rules.some((r) => r.action === 'allow')),
  };
}
function remaining(p) { return Object.values(stepsDone(p)).filter((x) => !x).length; }

async function setupGuide() {
  const snippets = await api('GET', '/api/v1/setup/snippets');
  const steps = [];
  const list = h('ol', { class: 'steps card flush' });
  const bar = h('div', { class: 'progress', role: 'img', 'aria-label': 'Setup progress' }, [0, 1, 2, 3, 4].map(() => h('i')));
  const addStep = (key, n, title, one, body, optional) => {
    const nb = h('span', { class: 'nb' }, n);
    const status = h('span');
    const sum = h('summary', null, nb, h('div', { class: 'trunc' }, h('span', { class: 'head2' }, title), h('span', { class: 'one' }, one)), status);
    const el = h('details', { class: 'step', 'data-step': key }, sum, h('div', { class: 'bd' }, body));
    const s = { key, el, nb, status, n, optional: !!optional };
    steps.push(s);
    put(list, h('li', null, el));
    return s;
  };

  // what the gate does now for an example URL, under the steps it concerns
  const site = 'https://' + snippets.site + '/';
  const checks = {
    proxy: gateCheck(() => [{ url: site }]),
    access: gateCheck(() => [{ url: site }].concat(me.address && !me.addressShared ? [{ url: site, ip: me.address, who: 'you (' + me.address + ')' }] : [])),
    signin: gateCheck(() => (sg.hostValue() ? [{ url: 'https://' + sg.hostValue() + '/' }] : [])),
    cannot: gateCheck(() => cn.created().flatMap((r) => r.match.filter((m) => !m.includes('*')).map((m) => ({ url: 'https://' + m }))).slice(0, 5)),
  };
  let seen = [];
  const ctx = { refresh: () => refresh(), checks, hosts: () => seen };
  const sg = signinStep(ctx);
  const cn = cannotStep(ctx);

  // 1. proxy
  const proxyLive = h('div', { class: 'live' });
  const tabs = ['Caddy', 'Traefik', 'nginx'];
  const panes = { Caddy: codeBlock(snippets.caddy), Traefik: codeBlock(snippets.traefik), nginx: codeBlock(snippets.nginx) };
  const tabBar = h('div', { class: 'seg', role: 'group', 'aria-label': 'Proxy' });
  const paneBox = h('div');
  const cdnPane = h('div');
  const pick = (name) => {
    fill(tabBar, tabs.map((t) => { const b = h('button', { type: 'button', 'aria-pressed': t === name ? 'true' : 'false', onclick: () => pick(t) }, t); return b; }));
    fill(paneBox, panes[name]);
    fill(cdnPane, codeBlock(snippets.cdn[name.toLowerCase()]));
  };
  const cdn = h('details', { class: 'adv' }, h('summary', null, 'Behind a CDN (Cloudflare and similar)'), h('div', { class: 'in' },
    h('div', { class: 'muted' }, 'A CDN hides the visitor\'s address: the gate must read it from the CDN\'s header, and that is only safe when your proxy accepts traffic from the CDN alone (a firewall rule, or the CDN\'s authenticated origin pulls). A page the gate let through must also never be cached for the next visitor.'),
    h('div', { class: 'sub3' }, h('h3', null, 'The gate\'s settings'), codeBlock(snippets.cdn.env)),
    h('div', { class: 'sub3' }, h('h3', null, 'No caching of protected pages'), cdnPane),
    h('div', { class: 'muted' }, 'Without a header like that, the CDN may serve a page one approved visitor saw to a stranger. In Cloudflare you can also add a cache rule that bypasses the cache for these hostnames.')));
  pick('Caddy');
  addStep('proxy', 1, 'Connect your proxy', 'it asks the gate before every site',
    h('div', { class: 'col' }, proxyLive, tabBar, paneBox, cdn,
      h('div', { class: 'muted' }, 'The secret is read from ', h('code', null, snippets.secretVar), ' (the server\'s ', h('code', null, snippets.secretOption), '). The gate answers on ', h('code', null, snippets.gate), '; change the site and ', h('code', null, 'your-app'), '.'),
      !progress.status.gate.secretSet ? note('warn', 'No proxy secret is set: anyone who can reach the gate address could ask it questions. Set one before you go live.') : null, checks.proxy));

  // 2. phone
  const phoneLive = h('div', { class: 'live' });
  addStep('phone', 2, 'Pair your phone', 'where you say yes or no', h('div', { class: 'col' }, phoneLive, pairPanel(() => refresh(), { compact: true }), h('div', { class: 'muted' }, 'Install Knockie first, then scan the code with it.')));

  // 3. notifications
  const notifyBody = h('div');
  addStep('notify', 3, 'Get notified', 'your phone buzzes when someone knocks', notifyBody);

  // 4. access
  const accessBody = h('div');
  addStep('access', 4, 'Who gets in without asking', 'your own network, public pages', h('div', { class: 'col' }, accessBody, checks.access));
  addStep('signin', 5, 'Sign-in page', 'if your sites send people to a login page', sg, true);
  addStep('cannot', 6, 'Things that cannot knock', 'phone apps, feeds, git, health checks', cn, true);

  // 5. done
  addStep('done', 7, 'Try it', 'open a protected site in a private window', h('div', { class: 'col' },
    h('div', null, 'Open ', h('a', { href: site, target: '_blank', rel: 'noopener noreferrer' }, site), ' (or any site behind the gate) in a private window. Press the button: the knock appears on your phone and under ', h('a', { href: '/' }, 'Overview'), '.')));

  const renderPush = () => {
    const ps = progress.status.push;
    fill(notifyBody, pushPanel('apns', ps.apns, renderPush), pushPanel('fcm', ps.fcm, renderPush), testList());
  };
  const testList = () => {
    if (!progress.devices.length) return h('div', { class: 'sub3 muted' }, 'Pair a phone to send it a test notification.');
    return h('div', { class: 'sub3' }, h('h3', null, 'Test'), h('div', { class: 'list' }, progress.devices.map((d) => deviceRow(d, () => refresh(), { testOnly: true }))));
  };

  const renderAccess = () => {
    const dis = isFixed('rules');
    const box = h('div', { class: 'msgs' });
    const net = h('input', { type: 'text', 'aria-label': 'Your network', placeholder: 'your network, e.g. 198.51.100.0/24', spellcheck: 'false' });
    // a shared address (a proxy's, a container network's, a private one) is never prefilled: it may be every visitor's
    net.value = me.addressShared ? '' : (me.network || '');
    const netField = field(null, net, !me.address ? null : me.addressShared
      ? 'The console sees ' + me.address + ', which may be your proxy\'s or a container network\'s address, the same for every visitor. Type the network your own devices come from (your ISP address, or your VPN\'s), not this one.'
      : 'The console sees you at ' + me.address + '. Use a wider network only if you trust everyone on it.');
    const addNet = async () => {
      netField.invalid('');
      const v = net.value.trim();
      if (!v || !cidrLike(v)) { netField.invalid('A network looks like 198.51.100.0/24, or one address.'); net.focus(); return; }
      const made = newRule('allow', ['*'], [v], 'My network');
      if (!confirmRule(made)) return;
      W.doc.rules = sortRules(W.doc.rules.concat([made]));
      await commit(box, 'Added. Requests from ' + v + ' are let in without asking.');
      await refresh();
    };
    const hostIn = h('input', { type: 'text', placeholder: 'www.example.com or example.com/public', 'aria-label': 'A host that never asks', spellcheck: 'false' });
    const hostF = field(null, hostIn);
    const addHost = async () => {
      hostF.invalid('');
      const ps = words(hostIn.value).map(asPattern);
      if (!ps.length || ps.some((x) => !x)) { hostF.invalid('Type hosts or host/path.'); return; }
      const made = [...new Set(ps)].map((x) => newRule('allow', [x], []));
      if (!made.every(confirmRule)) return;
      W.doc.rules = sortRules(W.doc.rules.concat(made));
      await commit(box, 'Added.');
      await refresh();
    };
    const mine = W.doc.rules.filter((r) => r.action === 'allow');
    fill(accessBody, h('div', { class: 'col' },
      dis ? note('warn', 'The rules are fixed by the configuration file or the environment.') : null, box,
      h('div', { class: 'sub3' }, h('h3', null, icon('network'), ' My network'), h('div', { class: 'inl' }, netField, btn('Add my network', { kind: 'primary', disabled: dis, icon: 'plus' }, addNet))),
      h('div', { class: 'sub3' }, h('h3', null, icon('globe'), ' Hosts that never ask'), h('div', { class: 'inl' }, hostF, btn('Add', { kind: 'primary', disabled: dis, icon: 'plus' }, addHost))),
      mine.length ? h('div', { class: 'tags' }, mine.flatMap((r) => r.match.map((p) => h('span', { class: 'tag mono', title: r.from ? 'only from ' + r.from.join(', ') : null }, r.name && p === '*' ? r.name : p === '*' ? 'everything' : p)))) : null,
      h('div', { class: 'muted' }, 'Ask-always and never-let-in entries, and rules per path, are under ', h('a', { href: '/rules' }, 'Rules'), '.')));
  };

  // update only what changed, so typing and the QR code survive the polling
  const update = () => {
    const d = stepsDone(progress);
    const s = progress.status;
    let count = 0;
    for (const st of steps) {
      if (st.optional) { // never counted: a step for the sites that need it
        const on = st.key === 'signin' ? W.doc.apps.some((a) => a.shared) : cn.created().length > 0;
        fill(st.status, on ? tag('set up', 'ok') : tag('optional', ''));
        continue;
      }
      const ok = st.key === 'done' ? Object.values(d).every(Boolean) : !!d[st.key];
      if (ok && st.key !== 'done') count++;
      st.el.classList.toggle('done', ok);
      fill(st.nb, ok ? icon('check') : st.n);
      if (st.wasOk === undefined) st.wasOk = ok;
      else if (ok !== st.wasOk) {
        st.wasOk = ok;
        if (ok && st.key !== 'done') { // a step is done: its badge turns, it folds away, the next one that is not done opens
          animate(st.nb, { opacity: 0, transform: 'scale(0.6)' }, { opacity: 1, transform: 'none' }, 220, EASE);
          if (st.el.open) toggleDetails(st.el, false);
          const next = steps.find((x) => !x.optional && x.key !== 'done' && !d[x.key]);
          if (next && !next.el.open) toggleDetails(next.el, true);
        }
      }
      fill(st.status, ok ? tag('done', 'ok') : st.key === 'done' ? null : tag('to do', ''));
    }
    [...bar.children].forEach((b, i) => b.classList.toggle('on', i < count));
    if (s.gate.seenAt) {
      proxyLive.className = 'live ok';
      fill(proxyLive, icon('checkcircle'), h('span', null, 'Your proxy asked the gate ', ago(s.gate.seenAt), s.gate.host ? ' (for ' + s.gate.host + ')' : '', '. The secret matches.'));
    } else {
      proxyLive.className = 'live';
      fill(proxyLive, dot('pulse'), h('span', null, 'Waiting for your proxy to ask the gate: add the snippet, reload the proxy, open a protected site once.'));
    }
    const ap = s.devices.approvers;
    if (ap > 0) {
      phoneLive.className = 'live ok';
      fill(phoneLive, icon('checkcircle'), h('span', null, ap === 1 ? 'One phone can answer knocks: ' : ap + ' phones can answer knocks: ', progress.devices.filter((x) => x.approve).map((x) => x.name + ' (' + x.fingerprint + ')').join(', '), '.'));
    } else {
      phoneLive.className = 'live';
      fill(phoneLive, dot('pulse'), h('span', null, 'No phone is paired yet.'));
    }
  };
  const renderAll = async () => {
    renderAccess(); renderPush(); cn.render();
    checks.proxy.run(); checks.access.run();
    await sg.render();
  };
  const loadHosts = async () => {
    try {
      const st = await api('GET', '/api/v1/state', undefined, true);
      seen = [...new Set([...st.entries.map((e) => e.host), ...st.pending.map((r) => r.host), ...st.sessions.map((x) => x.host)].filter(Boolean))];
    } catch (e) { /* guesses only */ }
  };
  const refresh = async () => { try { await loadProgress(); } catch (e) { return; } await loadHosts(); update(); await renderAll(); };
  update(); renderAccess(); renderPush(); cn.render();
  loadHosts().then(() => { checks.proxy.run(); checks.access.run(); return sg.render(); });
  // done steps are one line; the first step that is not done opens
  const d0 = stepsDone(progress);
  const first = steps.find((s) => !s.optional && s.key !== 'done' && !d0[s.key]);
  for (const s of steps) s.el.open = s === first || (!first && s.key === 'done');
  timer = setInterval(async () => {
    try { const prev = JSON.stringify(stepsDone(progress)); await loadProgress(true); update(); if (JSON.stringify(stepsDone(progress)) !== prev) { renderAccess(); renderPush(); checks.proxy.run(); checks.access.run(); } } catch (e) { /* try again */ }
  }, 3000);
  return [head('Setup', 'A few steps; each one checks itself.'), h('div', null, bar, list)];
}

// pushPanel is the credentials of one provider: what is set (never the secret itself), and the form to replace or remove it.
function pushPanel(which, st, changed) {
  const isApns = which === 'apns';
  const title = isApns ? 'iPhone (APNs)' : 'Android (FCM)';
  const box = h('div', { class: 'msgs' });
  const state = !st.configured ? [dot(''), 'not set up']
    : st.fixed ? [dot('ok'), 'set by the configuration' + (isApns && st.keyId ? ' · key ' + st.keyId : '') + (!isApns && st.projectId ? ' · project ' + st.projectId : ''), h('span', { class: 'fixed' }, icon('lock'), 'fixed')]
      : [dot('ok'), 'set up' + (isApns && st.keyId ? ' · key ' + st.keyId + (st.environment ? ' · ' + st.environment : '') : '') + (!isApns && st.projectId ? ' · project ' + st.projectId : '')];
  let form = null;
  if (!st.fixed) {
    const fields = {};
    const mk = (k, label, ph) => { const i = h('input', { type: 'text', placeholder: ph || '', autocomplete: 'off', spellcheck: 'false', 'aria-label': label }); fields[k] = field(label, i); fields[k].input = i; return fields[k]; };
    const file = h('input', { type: 'file', accept: isApns ? '.p8,application/x-pem-file,text/plain' : '.json,application/json', 'aria-label': isApns ? 'APNs key file' : 'Service account file' });
    let text = '';
    const fileField = field(isApns ? 'Authentication key (.p8)' : 'Service account (.json)', file, st.configured ? 'Choosing a file replaces what is stored.' : null);
    file.addEventListener('change', () => {
      const f = file.files[0];
      if (!f) { text = ''; return; }
      if (f.size > 32 * 1024) { fileField.invalid('That file is too big to be a key.'); text = ''; return; }
      fileField.invalid('');
      const r = new FileReader();
      r.onload = () => { text = String(r.result); };
      r.readAsText(f);
    });
    const env = h('select', { 'aria-label': 'Environment' }, h('option', { value: 'production' }, 'production'), h('option', { value: 'sandbox' }, 'sandbox'));
    if (st.environment) env.value = st.environment;
    const rows = isApns
      ? [fileField, h('div', { class: 'fields' }, mk('keyId', 'Key id', 'ABC123DEFG'), mk('teamId', 'Team id', 'DEF123GHIJ'), mk('bundleId', 'Bundle id', 'com.example.knockie'), field('Environment', env))]
      : [fileField];
    if (isApns && st.configured) { fields.keyId.input.value = st.keyId || ''; fields.teamId.input.value = st.teamId || ''; fields.bundleId.input.value = st.bundleId || ''; }
    const save = async (ev) => {
      ev.preventDefault();
      fill(box);
      for (const f of Object.values(fields)) f.invalid('');
      fileField.invalid('');
      if (!text) { fileField.invalid(isApns ? 'Choose the .p8 key file from your Apple developer account.' : 'Choose the service account JSON file from your Firebase project.'); return; }
      try {
        if (isApns) await api('PUT', '/api/v1/push/apns', { key: text, keyId: fields.keyId.input.value, teamId: fields.teamId.input.value, bundleId: fields.bundleId.input.value, environment: env.value });
        else await api('PUT', '/api/v1/push/fcm', { serviceAccount: text });
        text = ''; file.value = '';
        toast(title + ' credentials saved.');
        await changed();
      } catch (e) { fail(box, e); }
    };
    form = h('form', { class: 'col', onsubmit: save }, rows, box, h('div', { class: 'row' }, btn(st.configured ? 'Replace' : 'Save', { kind: 'primary', submit: true }),
      st.configured ? btn('Remove', { kind: 'danger', icon: 'trash' }, async () => {
        if (!confirm('Remove the ' + title + ' credentials? Phones of this kind stop getting notifications.')) return;
        try { await api('DELETE', '/api/v1/push/' + which); toast('Removed.'); await changed(); } catch (e) { fail(null, e); }
      }) : null));
  }
  const tip = isApns ? 'Create a key with the APNs capability under Keys in your Apple developer account, download the .p8 file, and enter its key id, your team id and the app\'s bundle id.'
    : 'In your Firebase project: Project settings, Service accounts, Generate new private key. Choose the downloaded JSON file here.';
  return h('div', { class: 'sub3' }, h('div', { class: 'row sb' }, h('h3', { class: 'row' }, icon(isApns ? 'apple' : 'android'), title, help(tip)), h('span', { class: 'muted row' }, state)),
    form || h('div', { class: 'muted' }, 'To change this, change the configuration or the environment of the server.'));
}

// ---- start ----
// an old bookmark with a hash (#/rules) becomes the address it stands for
if (location.pathname === '/' && /^#\/[a-z]/.test(location.hash)) {
  const old = location.hash.slice(1).split('/').filter(Boolean);
  const first = old[0] === 'setup' ? 'guide' : old[0];
  history.replaceState(null, '', '/' + (first === 'overview' ? '' : [first, ...old.slice(1)].join('/')));
}
if (location.pathname === '/recover') {
  const token = location.hash.replace(/^#/, '');
  history.replaceState(null, '', '/recover'); // the token leaves the address bar and history at once
  showRecover(token);
} else if (location.pathname === '/setup') {
  const token = location.hash.replace(/^#/, '');
  history.replaceState(null, '', '/setup'); // the token leaves the address bar and history at once
  (async () => {
    try { me = await api('GET', '/ui/session', undefined, false, true); history.replaceState(null, '', '/'); route(); } catch (e) { showSetup(token); }
  })();
} else {
  route();
}
