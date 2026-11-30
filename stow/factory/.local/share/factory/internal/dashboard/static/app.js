// What htmx can't do: toasts, notifications, shortcuts, log follow, the
// drawer's open state, lane toggles and cards sliding between lanes.
// Everything else is server-rendered fragments.
'use strict'

const $ = (id) => document.getElementById(id)
const MOD = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl+'
const seen = new Map() // job id -> stage at the last poll
const needed = new Set() // ids that needed the human at the last poll
let scanned = false
let follow = false
let opened = [] // ids of <details> open before a poll swap
// What the drawer remembers: the job on show, the last tab, and one pick per tab.
const drawer = { job: '', tab: 'timeline', pick: {} }

function toast(title, text, kind = '', id = '') {
  const el = document.createElement('div')
  el.className = `alert alert-soft cursor-pointer ${kind === 'error' ? 'alert-error' : kind === 'human' ? 'alert-warning' : 'alert-info'}`
  el.role = kind ? 'alert' : 'status'
  const body = document.createElement('div')
  const b = document.createElement('b')
  b.textContent = title
  const span = document.createElement('span')
  span.className = 'block text-sm [overflow-wrap:anywhere]'
  span.textContent = text
  body.append(b, span)
  el.append(body)
  el.addEventListener('click', () => {
    el.remove()
    if (id) openJob(`/jobs/${encodeURIComponent(id)}`)
  })
  $('toasts').prepend(el)
  while ($('toasts').children.length > 5) $('toasts').lastElementChild.remove()
  setTimeout(() => el.remove(), kind === 'error' || kind === 'human' ? 15000 : 7000)
}

// A URL that names no tab opens on the last one used.
function openJob(url) {
  const u = new URL(url, location.origin)
  if (!u.searchParams.has('tab')) u.searchParams.set('tab', drawer.tab)
  htmx.ajax('GET', u.pathname + u.search, { target: '#drawer', indicator: '#drawer-spin' })
}

function setDrawer(open) {
  const ov = $('overlay')
  if (open === ov.classList.contains('open')) return
  ov.classList.toggle('open', open)
  ov.inert = !open
  if (open) {
    opener = { id: document.activeElement?.closest?.('[data-card]')?.id ?? '', job: $('drawer-root')?.dataset.drawer ?? '' }
    ov.querySelector('.sheet-close').focus()
  } else {
    // The opener may have been replaced by a poll: go by its id now, else to the job's first card.
    const back = $(opener.id) ?? document.querySelector(`[data-card][data-job="${CSS.escape(opener.job)}"]`)
    // Closing forgets the job and its picks, and keeps the last tab.
    drawer.job = ''
    drawer.pick = {}
    // Emptying the drawer stops every poll inside it.
    $('drawer').replaceChildren()
    back?.focus()
  }
}
let opener = { id: '', job: '' }

// ==== Lanes: one lane at a time opens beside Needs you; the lane cookie keeps it ====

function toggleLane(head) {
  const lane = head.closest('[data-lane]')
  const opening = lane.classList.contains('shut')
  for (const h of document.querySelectorAll('#board [data-lane-toggle]')) {
    const l = h.closest('[data-lane]')
    const open = opening && l === lane
    l.classList.toggle('shut', !open)
    h.setAttribute('aria-expanded', String(open))
  }
  const value = opening ? lane.dataset.lane : ''
  document.cookie = `lane=${value}; path=/; max-age=${opening ? 31536000 : 0}; samesite=strict`
}

// ==== Moves: a card that changed lanes slides over from where it was ====

const calm = matchMedia('(prefers-reduced-motion: reduce)')
let places = null // job id -> its lane and box, taken just before a board swap

// Each card's lane and box: its own, or its lane's head when the lane is shut.
function placesNow() {
  const m = new Map()
  for (const el of document.querySelectorAll('#board [data-card]')) {
    const lane = el.closest('[data-lane]')
    const box = (el.offsetParent ? el : lane?.querySelector('.lane-head'))?.getBoundingClientRect()
    m.set(el.dataset.job, { lane: lane?.dataset.lane, box })
  }
  return m
}

// Runs right after the swap, before the page paints. A card that lands in a
// shut lane lights up the lane's head instead.
function slide() {
  const was = places
  places = null
  if (!was || calm.matches) return
  for (const el of document.querySelectorAll('#board [data-card]')) {
    const from = was.get(el.dataset.job)
    const lane = el.closest('[data-lane]')
    if (!from?.box || !lane || from.lane === lane.dataset.lane) continue
    if (!el.offsetParent) {
      const info = getComputedStyle(document.documentElement).getPropertyValue('--color-info').trim()
      lane.querySelector('.lane-head').animate([{ boxShadow: `inset 0 0 0 2px ${info}` }, { boxShadow: 'inset 0 0 0 2px transparent' }], { duration: 1200, easing: 'ease-out' })
      continue
    }
    const to = el.getBoundingClientRect()
    el.animate([{ transform: `translate(${from.box.left - to.left}px, ${from.box.top - to.top}px)` }, { transform: 'none' }], { duration: 450, easing: 'cubic-bezier(.2, .8, .2, 1)' })
  }
}

htmx.on('htmx:afterSwap', slide)

// ==== Polls: toasts on stage changes, notifications, the sync dot ====

function scan() {
  for (const el of document.querySelectorAll('#board [data-job]')) {
    const id = el.dataset.job
    const stage = el.dataset.stage
    const needs = el.dataset.needs === '1'
    const was = seen.get(id)
    // A job first seen discarded is old news.
    if (scanned && !was) {
      if (stage !== 'discarded') toast(`New job ${id}`, el.getAttribute('aria-label') ?? '', '', id)
    } else if (scanned && was !== stage) {
      if (needs) toast(`${id} needs you`, el.dataset.title, 'human', id)
      else toast(id, `${id}: ${was} → ${stage}`, '', id)
    }
    if (scanned && needs && !needed.has(id)) notify(id, el.dataset.title)
    seen.set(id, stage)
    if (needs) needed.add(id)
    else needed.delete(id)
  }
  scanned = true
}

function notify(id, text) {
  if (!('Notification' in window) || Notification.permission !== 'granted') return
  const n = new Notification(`${id} needs you`, { body: text, tag: `factory-${id}` })
  n.onclick = () => {
    window.focus()
    openJob(`/jobs/${encodeURIComponent(id)}`)
  }
}

// The page's root says what the new-job card's notifications line shows, so a poll swap keeps it.
function syncNotifyButton() {
  document.documentElement.dataset.notify = 'Notification' in window ? Notification.permission : 'none'
}

function applyMod(root) {
  for (const el of root.querySelectorAll('.mod')) el.textContent = MOD.replace('+', '')
}

htmx.on('htmx:afterRequest', (e) => {
  if (e.detail.requestConfig?.path?.split('?')[0] !== '/board' || e.detail.requestConfig.verb !== 'get') return
  const ok = e.detail.successful
  $('sync-dot').className = `status ${ok ? 'status-success' : 'status-error'}`
  $('sync-text').textContent = ok ? 'Live' : 'Reconnecting…'
  $('sync').title = ok ? 'Live: the board updates every 2 s' : 'Reconnecting…'
  $('sync').classList.toggle('text-error', !ok)
})

// The drawer's poll marks the item the reader has picked; a tab button asks for the one its tab had.
htmx.on('htmx:configRequest', (e) => {
  const elt = e.detail.elt
  let pick = ''
  if (elt.id === 'drawer-poll') pick = document.querySelector('#drawer-list .pick[aria-current="true"]')?.dataset.pick
  else if (elt.matches('[role="tab"]')) pick = drawer.pick[elt.id.replace(/^tab-/, '')]
  if (pick) e.detail.parameters.pick = pick
})

// A POST that got no answer at all: the dashboard is gone.
htmx.on('htmx:sendError', (e) => {
  const d = e.detail
  if (d.requestConfig?.verb !== 'post') return
  const m = /^\/jobs\/([^/]+)\/([^/]+)$/.exec(d.pathInfo?.requestPath ?? d.requestConfig.path)
  if (m) toast('Not done', `${m[2]} ${decodeURIComponent(m[1])}: can't reach the dashboard`, 'error')
})

htmx.on('htmx:beforeSwap', (e) => {
  const d = e.detail
  const path = d.pathInfo.requestPath
  // A poll, a toggle or an action's answer: remember where the cards were.
  if (d.shouldSwap && d.target?.id === 'board') places = placesNow()
  opened = [...document.querySelectorAll('details[open][id]')].map((el) => el.id)
  // A refused action: the body is the server's message.
  if (d.requestConfig.verb === 'post' && d.xhr.status >= 400) {
    toast('Not done', d.xhr.responseText.trim() || `HTTP ${d.xhr.status}`, 'error')
    return
  }
  // A job deleted under an open drawer: show the answer in the drawer.
  if (d.xhr.status === 404 && /^\/jobs\/[^/]+$/.test(path) && d.requestConfig.verb === 'get') {
    Object.assign(d, { shouldSwap: true, isError: false, target: $('drawer'), swapOverride: 'innerHTML', selectOverride: '#drawer-root' })
    return
  }
  // A sent note is gone from the box, which hx-preserve keeps across the swap.
  if (/\/feedback$/.test(path) && d.xhr.status === 200) d.requestConfig.elt.querySelector('textarea').value = ''
  // A started job closes its dialog, empty for the next one.
  if (path === '/jobs' && d.xhr.status === 200) {
    $('new-feature').value = ''
    $('new-dialog').close()
  }
  // Logs follow the end unless the reader scrolled up; a new pick starts at the end.
  const view = d.target.closest?.('#view') ?? (d.target.id === 'view' ? d.target : null)
  if (view?.dataset.tab === 'logs') follow = d.target.id === 'view' || view.scrollHeight - view.scrollTop - view.clientHeight < 40
})

// Scrolls the side list (sideways on a phone) to the picked item.
function revealPick(side) {
  const cur = side.querySelector('[aria-current="true"]')
  if (!cur) return
  const s = side.getBoundingClientRect()
  const c = cur.getBoundingClientRect()
  if (c.right > s.right || c.left < s.left) side.scrollLeft += c.left - s.left - 8
  if (c.bottom > s.bottom || c.top < s.top) side.scrollTop += c.top - s.top - 8
}

// Reads the job, tab and pick off a fresh drawer. A different job starts with no picks.
function syncDrawer(root) {
  const job = root.querySelector('#drawer-root')?.dataset.drawer ?? ''
  if (job !== drawer.job) drawer.pick = {}
  drawer.job = job
  drawer.tab = root.querySelector('[role="tab"][aria-selected="true"]')?.id.replace(/^tab-/, '') ?? drawer.tab
  const pick = root.querySelector('#drawer-list [aria-current="true"]')?.dataset.pick
  if (pick) drawer.pick[drawer.tab] = pick
}

htmx.on('htmx:afterSettle', (e) => {
  scan()
  applyMod(document)
  for (const id of opened) $(id)?.setAttribute('open', '')
  opened = []
  const t = e.detail.target
  if (t?.id === 'drawer' && t.querySelector('#drawer-root')) {
    setDrawer(true)
    syncDrawer(t)
    const side = t.querySelector('nav#drawer-list')
    if (side) revealPick(side)
    follow = t.querySelector('#view')?.dataset.tab === 'logs'
    if (e.detail.requestConfig?.elt?.matches?.('[role="tab"]')) t.querySelector('[role="tab"][aria-selected="true"]')?.focus()
  }
  if (follow) {
    follow = false
    const view = $('view')
    if (view) view.scrollTop = view.scrollHeight
  }
})

// ==== Clicks ====

document.addEventListener('click', (e) => {
  if (e.target.closest('[data-close]')) return setDrawer(false)
  if (e.target.closest('[data-close-dialog]')) return e.target.closest('dialog').close()
  const head = e.target.closest('[data-lane-toggle]')
  if (head) return toggleLane(head)
  const dlg = e.target.closest('[data-dialog]')
  if (dlg) return $(dlg.dataset.dialog).showModal()
  const pick = e.target.closest('.pick')
  if (pick && !pick.disabled) {
    for (const p of pick.closest('nav').querySelectorAll('.pick')) p.setAttribute('aria-current', String(p === pick))
    if (pick.dataset.pick) drawer.pick[drawer.tab] = pick.dataset.pick
  }
  // A click on a card opens its job, unless it hit a control or ended a text selection.
  const card = e.target.closest('[data-card]')
  if (card && !e.target.closest('button, a, textarea, input, label, summary, details') && !String(getSelection())) openJob(card.dataset.open)
})
// The button sits in the polled board, so its listener is the document's.
document.addEventListener('click', async (e) => {
  if (!e.target.closest('#notify-btn')) return
  await Notification.requestPermission()
  syncNotifyButton()
})

// ==== Keys ====

const focusedCard = () => document.activeElement?.closest?.('[data-card]') ?? null

function moveFocus(step) {
  const cards = [...document.querySelectorAll('[data-card]')].filter((c) => c.offsetParent !== null)
  if (!cards.length) return
  const at = cards.indexOf(focusedCard())
  const next = cards[at < 0 ? (step > 0 ? 0 : cards.length - 1) : Math.min(cards.length - 1, Math.max(0, at + step))]
  next.focus()
  next.scrollIntoView({ block: 'nearest' })
}

document.addEventListener('keydown', (e) => {
  if (e.target.matches?.('textarea') && e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
    e.preventDefault()
    return e.target.form.requestSubmit()
  }
  if (e.metaKey || e.ctrlKey || e.altKey) return
  if (e.target.matches?.('[role="tab"]') && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
    const tabs = [...e.target.parentElement.querySelectorAll('[role="tab"]')]
    tabs.at((tabs.indexOf(e.target) + (e.key === 'ArrowRight' ? 1 : -1)) % tabs.length).click()
    return e.preventDefault()
  }
  if (document.querySelector('dialog[open]')) return // a dialog handles its own keys, Esc included
  if (e.key === 'Escape' && $('overlay').classList.contains('open')) {
    e.preventDefault()
    return setDrawer(false)
  }
  if ($('overlay').classList.contains('open') || e.target.closest?.('input, textarea, select, [contenteditable]')) return
  const card = focusedCard()
  const id = card?.dataset.job
  switch (e.key) {
    case 'j':
    case 'k':
      moveFocus(e.key === 'j' ? 1 : -1)
      break
    case 'Enter':
      if (!card || e.target !== card) return
      openJob(card.dataset.open)
      break
    case 'a': {
      if (!id) return
      const btn = document.querySelector(`#t-${CSS.escape(id)} [data-action="approve"]`)
      if (btn) btn.click()
      else toast('Nothing to approve', `${id} is in ${card.dataset.stage}`)
      break
    }
    case 'f': {
      if (!id) return
      const box = $(`t-fb-${id}`)
      box?.closest('details')?.setAttribute('open', '')
      if (box) box.focus()
      else toast('No feedback to send here', `${id} isn't waiting for your review`)
      break
    }
    case 'n':
      $('new-dialog').showModal()
      break
    case '?':
      $('help').showModal()
      break
    default:
      return
  }
  e.preventDefault()
})

applyMod(document)
syncNotifyButton()
scan()
