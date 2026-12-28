import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { Campaign, CampaignSummary, Channel, ChannelStats, Config, Content, Stats, Status } from './api'
import App from './App.vue'

// The page shows the time of the reader. This runs before the imports, which already read the zone.
vi.hoisted(() => {
  process.env.TZ = 'Europe/Istanbul'
})

const example = 'Örnek istek: %30 indirim'
const mockConfig: Config = { mock: true, examples: [example, 'Başka bir örnek'], max_request_length: 2000 }

const draft: Campaign = {
  id: 'c1',
  created_at: '2026-01-15T09:30:00Z',
  request: example,
  status: 'draft',
  unsupported: [],
  version: 1,
  can_prepare: true,
  blockers: [],
  warnings: [],
  preview: {
    description: ['Şehri İstanbul olanlar', 'Son 30 günde alışveriş yapmayanlar'],
    channels: ['sms', 'email'],
    audience: { total: 431, sms: 352, email: 367 },
  },
  content: {
    salutation: 'Değerli müşterimiz',
    messages: [
      { channel: 'sms', body: 'SMS metni', max_length: 160 },
      { channel: 'email', subject: 'E-posta konusu', body: 'E-posta metni', max_length: 80 },
    ],
  },
}
const preparing: Campaign = { ...draft, status: 'preparing', can_prepare: false, preview: null, content: null }
/** Only the content is written again, the audience stays. */
const rewriting: Campaign = { ...preparing, preview: draft.preview }
const failed: Campaign = { ...rewriting, status: 'failed', can_prepare: true, message: 'İçerik hazırlanamadı.' }
const approved: Campaign = { ...draft, status: 'approved', can_prepare: false }

/** The campaign as it is in the list. */
const inList = ({ id, created_at, request, status, preview }: Campaign): CampaignSummary =>
  ({ id, created_at, request, status, audience_total: preview?.audience.total ?? null })

const none = { pending: 0, sending: 0, sent: 0, failed: 0, skipped: 0, uncertain: 0, reasons: [], paused_seconds: 0 }
const sending: Stats = {
  finished: false,
  channels: [{ ...none, channel: 'sms', pending: 340, sent: 12 }, { ...none, channel: 'email', pending: 367 }],
}
const sent: Stats = {
  finished: true,
  channels: [{ ...none, channel: 'sms', sent: 352 }, { ...none, channel: 'email', sent: 367 }],
}

/** Answers of the fake server. A test changes only what it needs. */
let server: {
  config: Config
  campaign: Campaign
  stats: Stats
  list: () => CampaignSummary[]
  create: () => Response
  approve: () => Response | Promise<Response>
  edit: () => Response | Promise<Response>
  prepare: () => Response | Promise<Response>
  /** Whether the API is preparing the campaign. Otherwise it answers 204 to a stream. */
  live: boolean
  /** Addresses that get this answer instead. */
  broken: { [url: string]: () => Response | Promise<Response> }
}
const fetchStub = vi.fn(async (url: string, init?: RequestInit) => {
  if (server.broken[url]) return server.broken[url]()
  if (url === '/api/campaigns/c1/approve') return server.approve()
  if (url === '/api/campaigns/c1/prepare') return server.prepare()
  if (init?.method === 'POST') return server.create()
  if (init?.method === 'PATCH' && url === '/api/campaigns/c1') return server.edit()
  if (url === '/api/config') return Response.json(server.config)
  if (url === '/api/campaigns') return Response.json(server.list())
  if (url === '/api/campaigns/c1') return Response.json(server.campaign)
  if (url === '/api/campaigns/c1/stats') return Response.json(server.stats)
  return Response.json({ error: `unexpected ${url}` }, { status: 404 })
})

/** jsdom has no EventSource. A test plays the server with send. */
class FakeEventSource extends EventTarget {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 2
  readyState = FakeEventSource.CONNECTING
  constructor(readonly url: string) {
    super()
    streams.push(this)
    queueMicrotask(() => {
      if (this.readyState === FakeEventSource.CONNECTING) {
        this.readyState = server.live ? FakeEventSource.OPEN : FakeEventSource.CLOSED
      }
    })
  }
  close() {
    this.readyState = FakeEventSource.CLOSED
  }
  send(event: 'content' | 'done', data: Content | object = {}) {
    expect(this.readyState).toBe(FakeEventSource.OPEN)
    this.dispatchEvent(new MessageEvent(event, { data: JSON.stringify(data) }))
    return vi.advanceTimersByTimeAsync(0)
  }
}
/** Every stream the page has asked for. */
let streams: FakeEventSource[]
const unclosed = () => streams.filter((stream) => stream.readyState !== FakeEventSource.CLOSED)

enableAutoUnmount(afterEach)
beforeEach(() => {
  server = {
    config: mockConfig,
    campaign: draft,
    stats: sending,
    list: () => [],
    create: () => Response.json(preparing, { status: 201 }),
    approve: () => Response.json((server.campaign = approved)),
    edit: () => Response.json(server.campaign),
    prepare: () => Response.json((server.campaign = rewriting), { status: 202 }),
    live: true,
    broken: {},
  }
  streams = []
  fetchStub.mockClear()
  vi.stubGlobal('fetch', fetchStub)
  vi.stubGlobal('EventSource', FakeEventSource)
  vi.stubGlobal('confirm', vi.fn(() => true))
  vi.useFakeTimers()
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

/** Opens the page at a hash address and waits for the first answers. */
async function open(hash: string) {
  window.history.replaceState(null, '', hash)
  const page = mount(App)
  await vi.advanceTimersByTimeAsync(0)
  return page
}
type Page = Awaited<ReturnType<typeof open>>

const requests = (url: string) => fetchStub.mock.calls.filter(([called]) => called === url)
const sentBodies = (method: string, url: string) =>
  requests(url).filter(([, init]) => init?.method === method).map(([, init]) => JSON.parse(init!.body as string))
const approvals = () => sentBodies('POST', '/api/campaigns/c1/approve')
const edits = () => sentBodies('PATCH', '/api/campaigns/c1')
const preparations = () => sentBodies('POST', '/api/campaigns/c1/prepare')
/** How often the campaign was read. */
const reads = () => requests('/api/campaigns/c1').filter(([, init]) => !init?.method).length

const button = (page: Page, text: string) => page.findAll('main button').find((b) => b.text() === text)!
const approveButton = (page: Page) => button(page, 'Onayla ve gönder')
const isDisabled = (control: { element: Element }) => control.element.matches(':disabled')

async function submitExample() {
  const page = await open('#/')
  await page.findAll('button').find((button) => button.text() === example)!.trigger('click')
  await page.find('form').trigger('submit')
  await vi.advanceTimersByTimeAsync(0)
  return page
}

test('submitting a clicked example sends its text', async () => {
  await submitExample()
  const posts = fetchStub.mock.calls.filter(([, init]) => init?.method === 'POST')
  expect(posts).toHaveLength(1)
  expect(posts[0]![0]).toBe('/api/campaigns')
  expect(JSON.parse(posts[0]![1]!.body as string)).toEqual({ request: example })
})

test('shows the error message of the server', async () => {
  server.create = () => Response.json({ error: 'İstek çok uzun.' }, { status: 400 })
  const page = await submitExample()
  expect(page.text()).toContain('İstek çok uzun.')
})

test('shows description, counts and content of a draft', async () => {
  const text = (await open('#/campaigns/c1')).text()
  const expected = [
    ...draft.preview!.description,
    '431', '352', '367',
    'SMS metni', 'E-posta konusu', 'E-posta metni', 'Değerli müşterimiz',
  ]
  for (const part of expected) expect(text).toContain(part)
})

test('keeps asking while preparing and stops afterwards', async () => {
  server.campaign = preparing
  const page = await open('#/campaigns/c1')
  await vi.advanceTimersByTimeAsync(10_000)
  expect(reads()).toBeGreaterThan(2)
  expect(page.text()).not.toContain('SMS metni')

  server.campaign = draft
  await vi.advanceTimersByTimeAsync(10_000)
  expect(page.text()).toContain('SMS metni')
  const readsWhenDone = reads()
  await vi.advanceTimersByTimeAsync(60_000)
  expect(reads()).toBe(readsWhenDone)
})

test('list shows the final status when preparation ended before the first read', async () => {
  let listReads = 0
  server.list = () => [inList(listReads++ === 0 ? preparing : draft)]
  const page = await open('#/campaigns/c1')
  expect(page.find('main').text()).toContain('Taslak')
  expect(page.find('aside').text()).toContain('Taslak')
})

test('list shows when a campaign was written and how many people it reaches', async () => {
  const people = { c1: 4500, c2: 0, c3: null }
  server.list = () => Object.entries(people).map(([id, audience_total]) => ({ ...inList(draft), id, audience_total }))
  const page = await open('#/')
  const details = page.findAll('aside li').map((item) => item.findAll('small').map((detail) => detail.text()))
  // 09:30 in UTC.
  expect(details).toEqual([['15 Oca 12:30', '4.500 kişi'], ['15 Oca 12:30', '0 kişi'], ['15 Oca 12:30']])
})

test.each<[Status, string]>([
  ['preparing', 'Hazırlanıyor'], ['stopped', 'Durdu'], ['failed', 'Başarısız'], ['draft', 'Taslak'], ['approved', 'Onaylandı'],
])('the label of a campaign that is %s has its text and color', async (status, label) => {
  server.campaign = { ...draft, status }
  server.list = () => [inList(server.campaign)]
  const page = await open('#/campaigns/c1')
  for (const part of ['aside', 'main .status']) {
    const badge = page.find(`${part} .badge`)
    expect(badge.text()).toBe(label)
    expect(badge.classes()).toContain(status)
  }
})

test.each(['#/', '#/campaigns/c1'])('at %s the list notices that another campaign is ready, and then stops asking', async (hash) => {
  const other: Campaign = { ...preparing, id: 'c2' }
  server.list = () => [inList(draft), inList(other)]
  const page = await open(hash)
  const labels = () => page.findAll('aside .badge').map((badge) => badge.text())
  expect(labels()).toEqual(['Taslak', 'Hazırlanıyor'])

  // Right after a read, so the next one has to come within the 2 seconds.
  Object.assign(other, { status: 'stopped' })
  await vi.advanceTimersByTimeAsync(2_000)
  expect(labels()).toEqual(['Taslak', 'Durdu'])
  const readsWhenDone = requests('/api/campaigns').length
  await vi.advanceTimersByTimeAsync(60_000)
  expect(requests('/api/campaigns')).toHaveLength(readsWhenDone)
})

test('the way back to the list is only there with an open campaign', async () => {
  const page = await open('#/campaigns/c1')
  const back = () => page.findAll('a').find((link) => link.text() === '‹ Kampanyalar')
  expect(back()!.attributes('href')).toBe('#/')

  window.history.replaceState(null, '', back()!.attributes('href'))
  window.dispatchEvent(new HashChangeEvent('hashchange'))
  await vi.advanceTimersByTimeAsync(0)
  expect(back()).toBeUndefined()
  expect(page.find('main article').exists()).toBe(false)
  expect(page.find('main form').exists()).toBe(true)
})

test('keeps the config error when the list arrives later', async () => {
  vi.stubGlobal('fetch', async (url: string) => {
    if (url === '/api/config') return Response.json({ error: 'Ayarlar okunamadı.' }, { status: 500 })
    await new Promise((resolve) => setTimeout(resolve, 100))
    return Response.json([inList(draft)])
  })
  const page = await open('#/')
  await vi.advanceTimersByTimeAsync(100)
  expect(page.find('aside').text()).toContain(draft.request) // the list has arrived
  expect(page.text()).toContain('Ayarlar okunamadı.')
})

// LLM-4
test('shows HTML from the LLM as text', async () => {
  const html = '<img src="x" onerror="alert(1)">'
  server.campaign = {
    ...draft,
    content: { salutation: html, messages: [{ channel: 'email', subject: html, body: html, max_length: 80 }] },
  }
  const page = await open('#/campaigns/c1')
  expect(page.text().split(html)).toHaveLength(4) // salutation, subject and body
  expect(page.find('img').exists()).toBe(false)

  await button(page, 'İçeriği düzenle').trigger('click')
  for (const label of ['Konu', 'Metin', 'Hitap']) expect(field(page, label).element.value).toBe(html)
  expect(page.find('img').exists()).toBe(false)
})

// KIT-6, LLM-4
test('a stopped campaign shows every unsupported part with its explanation, as text', async () => {
  const html = '<img src="x" onerror="alert(1)">'
  const unsupported = [
    { text: '30 yaşından küçük', message: 'Bu kriter desteklenmiyor.' },
    { text: html, message: 'Bu kanal desteklenmiyor.' },
  ]
  server.campaign = { ...preparing, status: 'stopped', message: 'İstek karşılanamıyor.', unsupported }
  const page = await open('#/campaigns/c1')
  const text = page.find('main').text()
  expect(text).toContain('İstek karşılanamıyor.')
  for (const part of unsupported) {
    expect(text).toContain(part.text)
    expect(text).toContain(part.message)
  }
  expect(page.find('img').exists()).toBe(false)
  expect(page.find('main button').exists()).toBe(false)
})

// KIT-7
test('a campaign without an audience shows why it stopped', async () => {
  server.campaign = { ...preparing, status: 'stopped', message: 'Kampanyanın kime gideceği yazmıyor.' }
  expect((await open('#/campaigns/c1')).find('main').text()).toContain('Kampanyanın kime gideceği yazmıyor.')
})

// KAN-1
test.each<{ channels: Channel[]; shown: string[]; hidden: string[] }>([
  { channels: ['sms'], shown: ['SMS'], hidden: ['E-posta'] },
  { channels: ['email'], shown: ['E-posta'], hidden: ['SMS'] },
  { channels: ['sms', 'email'], shown: ['SMS', 'E-posta'], hidden: [] },
])('shows the selected channels: $channels', async ({ channels, shown, hidden }) => {
  server.campaign = { ...draft, preview: { ...draft.preview!, channels } }
  const page = await open('#/campaigns/c1')
  const line = page.findAll('main p').map((p) => p.text()).find((text) => text.startsWith('Kanal'))
  for (const label of shown) expect(line).toContain(label)
  for (const label of hidden) expect(line).not.toContain(label)
})

// LLM-2
test.each([true, false])('mock notice when mock is %s', async (mock) => {
  server.config = { ...mockConfig, mock }
  const page = await open('#/')
  expect(page.text().includes('Mock LLM')).toBe(mock)
})

// ONY-2
test('approving sends the shown version and then shows the sending counts', async () => {
  server.campaign = { ...draft, version: 3 }
  const page = await open('#/campaigns/c1')
  await approveButton(page).trigger('click')
  await vi.advanceTimersByTimeAsync(0)

  expect(approvals()).toEqual([{ version: 3, accepted_warnings: [] }])
  expect(cells(page)).toEqual(expect.arrayContaining(['340', '12', '367']))
  expect(page.find('main button').exists()).toBe(false)
})

// ONY-3
test('a refused approval shows the reason and the new counts, which can be approved', async () => {
  const page = await open('#/campaigns/c1')
  server.campaign = { ...draft, version: 2, preview: { ...draft.preview!, audience: { total: 430, sms: 351, email: 366 } } }
  server.approve = () => Response.json({ error: 'Kişi sayıları değişti.' }, { status: 409 })
  await approveButton(page).trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  for (const part of ['Kişi sayıları değişti.', '430', '351', '366']) expect(page.text()).toContain(part)

  await approveButton(page).trigger('click')
  expect(approvals()).toEqual([
    { version: 1, accepted_warnings: [] },
    { version: 2, accepted_warnings: [] },
  ])
})

test('shows the sending counts when the campaign started but the answer was lost', async () => {
  const page = await open('#/campaigns/c1')
  server.approve = () => {
    server.campaign = approved
    throw new TypeError('Failed to fetch')
  }
  await approveButton(page).trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(cells(page)).toContain('340')
  expect(page.find('[role=alert]').exists()).toBe(false)
})

// ONY-6
test('a blocked draft shows why it cannot be approved', async () => {
  server.campaign = { ...draft, blockers: ['Mesaj alacak kimse yok.'] }
  const page = await open('#/campaigns/c1')
  expect(page.text()).toContain('Mesaj alacak kimse yok.')
  expect(isDisabled(approveButton(page))).toBe(true)
})

test.each(['preparing', 'stopped', 'failed', 'approved'] as const)('no approving or editing when %s', async (status) => {
  server.campaign = { ...draft, status, can_prepare: false }
  const page = await open('#/campaigns/c1')
  expect(page.find('main').text()).toContain(draft.request)
  expect(page.find('main button').exists()).toBe(false)
  expect(page.find('main input').exists()).toBe(false)
})

test('sending counts are refreshed until everything is finished', async () => {
  server.campaign = approved
  const page = await open('#/campaigns/c1')
  expect(cells(page)).toContain('340')

  server.stats = sent
  await vi.advanceTimersByTimeAsync(10_000)
  expect(cells(page)).toEqual(expect.arrayContaining(['352', '367']))
  expect(cells(page)).not.toContain('340')

  const readsWhenDone = requests('/api/campaigns/c1/stats').length
  await vi.advanceTimersByTimeAsync(60_000)
  expect(requests('/api/campaigns/c1/stats')).toHaveLength(readsWhenDone)
})

// TKP-3
test('a change of the counts is on the screen within 2 seconds', async () => {
  server.campaign = approved
  const page = await open('#/campaigns/c1')
  for (const pending of [339, 338, 337]) {
    server.stats = withSMS({ pending })
    await vi.advanceTimersByTimeAsync(2_000)
    expect(cells(page)).toContain(String(pending))
  }
})

test('shows how many messages of each channel are done, whatever their result', async () => {
  server.campaign = approved
  server.stats = {
    finished: false,
    channels: [
      { ...none, channel: 'sms', pending: 2500, sending: 20, sent: 1000, failed: 300, skipped: 100, uncertain: 80 },
      { ...none, channel: 'email', sent: 7 },
    ],
  }
  const text = (await open('#/campaigns/c1')).find('main').text()
  expect(text).toContain('1.480 / 4.000 bitti')
  expect(text).toContain('7 / 7 bitti')
})

// TKP-2, TKP-6, LLM-4
test('reasons are below failed and uncertain, each with the count of its channel, as text', async () => {
  const html = '<img src="x" onerror="alert(1)">'
  server.campaign = approved
  server.stats = {
    finished: true,
    channels: [
      {
        ...none, channel: 'sms', sent: 1, failed: 5, skipped: 6, uncertain: 7,
        reasons: [
          { status: 'failed', reason: 'rejected', message: html, count: 2 },
          { status: 'failed', reason: 'expired', message: 'Süre doldu', count: 3 },
          { status: 'skipped', reason: 'no_consent', message: 'İzin yok', count: 6 },
          { status: 'uncertain', reason: 'expired', message: 'Süre doldu', count: 7 },
        ],
      },
      {
        ...none, channel: 'email', failed: 4, uncertain: 8,
        reasons: [
          { status: 'failed', reason: 'expired', message: 'Süre doldu', count: 4 },
          { status: 'uncertain', reason: 'no_consent', message: 'İzin yok', count: 8 },
        ],
      },
    ],
  }
  const page = await open('#/campaigns/c1')
  expect(rowsBelow(page, 'Başarısız')).toEqual([[html, '2', '0'], ['Süre doldu', '3', '4']])
  expect(rowsBelow(page, 'Sonucu belirsiz')).toEqual([['Süre doldu', '7', '0'], ['İzin yok', '0', '8']])
  expect(page.findAll('tbody tr')).toHaveLength(6 + 4) // one for each status, no other reasons
  expect(page.find('main img').exists()).toBe(false)
})

// GON-8, K-044
test.each<{ name: string; sms: Partial<ChannelStats>; shown?: string }>([
  { name: 'seconds', sms: { pending: 5, paused_seconds: 45 }, shown: '45 sn' },
  { name: 'minutes', sms: { pending: 5, paused_seconds: 125 }, shown: '2 dk 5 sn' },
  { name: 'only messages that a worker has taken are left', sms: { pending: 0, sending: 1, paused_seconds: 3 }, shown: '3 sn' },
  { name: 'there is no pause', sms: { pending: 5 } },
  { name: 'nothing is left to send', sms: { pending: 0, sent: 5, paused_seconds: 45 } },
])('remaining time of a pause when $name', async ({ sms, shown }) => {
  server.campaign = approved
  server.stats = withSMS(sms)
  const page = await open('#/campaigns/c1')
  const notices = page.findAll('main .notice').map((notice) => notice.text())
  expect(notices).toHaveLength(shown ? 1 : 0)
  if (shown) {
    expect(notices[0]).toContain('SMS gönderimi bekliyor')
    expect(notices[0]).toContain(shown)
    expect(notices[0]).not.toMatch(/durdu/i) // that is the status of another kind of campaign
  }
})

test('the remaining time goes down, and the box is gone after the pause', async () => {
  server.campaign = approved
  server.stats = withSMS({ paused_seconds: 60 + 9 })
  const page = await open('#/campaigns/c1')
  expect(page.find('main .notice').text()).toContain('1 dk 9 sn')
  server.stats = withSMS({ paused_seconds: 7 })
  await vi.advanceTimersByTimeAsync(2_000)
  expect(page.find('main .notice').text()).toContain('7 sn')
  server.stats = withSMS({ paused_seconds: 0 })
  await vi.advanceTimersByTimeAsync(2_000)
  expect(page.find('main .notice').exists()).toBe(false)
})

const parts = [
  { part: 'campaign', url: '/api/campaigns/c1', shown: 'SMS metni' },
  { part: 'sending counts', url: '/api/campaigns/c1/stats', shown: '340' },
]
const failures = [
  { failure: 'the API cannot be reached', answer: () => { throw new TypeError('Failed to fetch') } },
  { failure: 'the web server answers 502', answer: () => new Response('<h1>Bad Gateway</h1>', { status: 502 }) },
]
test.each(parts.flatMap((part) => failures.map((failure) => ({ ...part, ...failure }))))(
  '$part: recovers when $failure at first',
  async ({ url, shown, answer }) => {
    server.campaign = approved
    server.broken = { [url]: answer }
    const page = await open('#/campaigns/c1')
    await vi.advanceTimersByTimeAsync(10_000)
    expect(page.find('main [role=alert]').exists()).toBe(true)
    expect(page.find('main').text()).not.toContain(shown)

    server.broken = {}
    await vi.advanceTimersByTimeAsync(10_000)
    expect(page.find('main').text()).toContain(shown)
    expect(page.find('main [role=alert]').exists()).toBe(false)
  },
)

test.each(failures)('the whole page recovers when $failure at first', async ({ answer }) => {
  server.list = () => [inList(draft)]
  server.broken = { '/api/config': answer, '/api/campaigns': answer, '/api/campaigns/c1': answer }
  const page = await open('#/campaigns/c1')
  await vi.advanceTimersByTimeAsync(10_000)
  expect(page.find('[role=alert]').exists()).toBe(true)

  server.broken = {}
  await vi.advanceTimersByTimeAsync(10_000)
  expect(page.find('main').text()).toContain('SMS metni')
  expect(page.find('aside').text()).toContain(draft.request)
  expect(page.text()).toContain('Mock LLM')
  expect(page.find('[role=alert]').exists()).toBe(false)
})

test('says that there are no campaigns only after reading an empty list', async () => {
  server.broken = { '/api/campaigns': failures[0]!.answer }
  const page = await open('#/')
  expect(page.find('[role=alert]').exists()).toBe(true)
  expect(page.text()).not.toContain('Henüz kampanya yok')

  server.broken = {}
  await vi.advanceTimersByTimeAsync(10_000)
  expect(page.find('aside').text()).toContain('Henüz kampanya yok')
})

test.each(parts)('$part: stops asking when the campaign is not found', async ({ url }) => {
  server.campaign = approved
  server.broken = { [url]: () => Response.json({ error: 'Kampanya bulunamadı.' }, { status: 404 }) }
  const page = await open('#/campaigns/c1')
  await vi.advanceTimersByTimeAsync(60_000)
  expect(page.text()).toContain('Kampanya bulunamadı.')
  expect(requests(url)).toHaveLength(1)
})

// ICR-5, ICR-10, ONY-2
test('saving sends the typed texts, shows the saved campaign and lets its version be approved', async () => {
  const page = await openForm()
  await field(page, 'Metin', 'SMS').setValue('Yeni SMS')
  await field(page, 'Konu').setValue('Yeni konu')
  await field(page, 'Metin', 'E-posta').setValue('Yeni e-posta')
  await field(page, 'Hitap').setValue('Sevgili dostumuz')
  // Different from what was typed, to see that the answer is shown.
  server.campaign = withTexts({ version: 2 }, 'Kayıtlı SMS', 'Kayıtlı hitap')
  await save(page)

  expect(edits()).toEqual([{
    version: 1,
    salutation: 'Sevgili dostumuz',
    messages: [
      { channel: 'sms', subject: '', body: 'Yeni SMS' },
      { channel: 'email', subject: 'Yeni konu', body: 'Yeni e-posta' },
    ],
  }])
  expect(page.find('main form').exists()).toBe(false)
  for (const text of ['Kayıtlı SMS', 'Kayıtlı hitap']) expect(page.find('main').text()).toContain(text)

  await approveButton(page).trigger('click')
  expect(approvals()).toEqual([{ version: 2, accepted_warnings: [] }])
})

test('cancelling discards what was typed', async () => {
  const page = await openForm()
  await field(page, 'Metin', 'SMS').setValue('Vazgeçilen metin')
  await button(page, 'Vazgeç').trigger('click')
  expect(page.find('main').text()).toContain('SMS metni')
  expect(page.find('main').text()).not.toContain('Vazgeçilen metin')
  expect(isDisabled(approveButton(page))).toBe(false)

  await button(page, 'İçeriği düzenle').trigger('click')
  expect(field(page, 'Metin', 'SMS').element.value).toBe('SMS metni')
  expect(edits()).toEqual([])
})

// ICR-10, ICR-12
test('an invalid text is saved, shows what to correct and can be edited again', async () => {
  const blocker = 'SMS metni 11 karakter kısaltılmalı.'
  const long = 'a'.repeat(171)
  const page = await openForm()
  await field(page, 'Metin', 'SMS').setValue(long)
  server.campaign = withTexts({ version: 2, blockers: [blocker] }, long)
  await save(page)
  expect(page.find('main').text()).toContain(blocker)
  expect(isDisabled(approveButton(page))).toBe(true)

  await button(page, 'İçeriği düzenle').trigger('click')
  expect(field(page, 'Metin', 'SMS').element.value).toBe(long)
})

// ICR-1, ICR-2, ICR-4: the same count as on the server, or the marketer shortens the text in vain.
test.each([
  { name: 'plain text', channel: 'SMS', text: 'ğüşİıöç', salutation: 'Dostum', count: '7 / 160' },
  { name: 'the salutation for every variable', channel: 'SMS', text: '{{first_name}}, {{first_name}}!', salutation: 'Dostum', count: '15 / 160' },
  { name: 'an emoji as one character', channel: 'SMS', text: '🎉🎉', salutation: 'Dostum', count: '2 / 160' },
  { name: 'dollar signs in the salutation', channel: 'SMS', text: '{{first_name}}', salutation: 'A$$', count: '3 / 160' },
  { name: 'the subject of an e-mail', channel: 'E-posta', text: '{{first_name}} 🎉', salutation: 'Dostum', count: '8 / 80' },
])('counts $name', async ({ channel, text, salutation, count }) => {
  const page = await openForm()
  await field(page, channel === 'SMS' ? 'Metin' : 'Konu', channel).setValue(text)
  await field(page, 'Hitap').setValue(salutation)
  expect(counter(page, channel).text()).toBe(`${count} karakter`)
})

// ICR-1, ICR-12
test.each([
  { channel: 'SMS', label: 'Metin', limit: 160 },
  { channel: 'E-posta', label: 'Konu', limit: 80 },
])('marks a too long text for $channel before it is saved', async ({ channel, label, limit }) => {
  const page = await openForm()
  await field(page, label, channel).setValue('a'.repeat(limit))
  expect(counter(page, channel).classes()).not.toContain('too-long')
  await field(page, label, channel).setValue('a'.repeat(limit + 1))
  expect(counter(page, channel).classes()).toContain('too-long')
  expect(edits()).toEqual([])
})

// K-035: editing in two tabs
test('a save refused because of another tab keeps the typed text until the current version is opened', async () => {
  const page = await openForm()
  await field(page, 'Metin', 'SMS').setValue('Benim metnim')
  server.campaign = withTexts({ version: 2 }, 'Diğer sekmenin metni')
  server.edit = () => Response.json({ error: 'Kampanya siz bakarken değişti.' }, { status: 409 })
  await save(page)
  expect(page.find('main [role=alert]').text()).toBe('Kampanya siz bakarken değişti.')
  expect(field(page, 'Metin', 'SMS').element.value).toBe('Benim metnim')
  expect(isDisabled(approveButton(page))).toBe(true)

  await page.find('main form button[type=button]').trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(page.find('main').text()).toContain('Diğer sekmenin metni')
  expect(page.find('main [role=alert]').exists()).toBe(false)
  await approveButton(page).trigger('click')
  expect(approvals()).toEqual([{ version: 2, accepted_warnings: [] }])
})

// K-035: after a lost connection the page reads the campaign again, also under an open form.
test('a save has the version on which typing began, although a newer one was read meanwhile', async () => {
  const page = await open('#/campaigns/c1')
  server.approve = failures[0]!.answer
  server.broken = { '/api/campaigns/c1': failures[0]!.answer }
  await approveButton(page).trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  await button(page, 'İçeriği düzenle').trigger('click')
  await field(page, 'Metin', 'SMS').setValue('Benim metnim')

  server.broken = {}
  server.campaign = withTexts({ version: 2 }, 'Diğer sekmenin metni')
  const readsBefore = requests('/api/campaigns/c1').length
  await vi.advanceTimersByTimeAsync(10_000)
  expect(requests('/api/campaigns/c1').length).toBeGreaterThan(readsBefore)
  expect(field(page, 'Metin', 'SMS').element.value).toBe('Benim metnim')
  await save(page)
  expect(edits().map((edit) => edit.version)).toEqual([1])
})

test.each(failures)('a save can be repeated when $failure at first', async ({ answer }) => {
  const page = await openForm()
  await field(page, 'Metin', 'SMS').setValue('Benim metnim')
  server.edit = answer
  await save(page)
  expect(page.find('main [role=alert]').exists()).toBe(true)
  expect(field(page, 'Metin', 'SMS').element.value).toBe('Benim metnim')

  server.edit = () => Response.json(withTexts({ version: 2 }, 'Benim metnim'))
  await save(page)
  expect(edits()).toHaveLength(2)
  expect(edits()[1]).toEqual(edits()[0])
  expect(page.find('main form').exists()).toBe(false)
  expect(page.find('main [role=alert]').exists()).toBe(false)
})

// ONY-2
test('nothing can be approved while a change is typed or saved', async () => {
  const page = await openForm()
  expect(isDisabled(approveButton(page))).toBe(true)

  let answer!: (response: Response) => void
  server.edit = () => new Promise((resolve) => (answer = resolve))
  await save(page)
  expect(isDisabled(approveButton(page))).toBe(true)
  // Whatever is typed or sent now would be lost.
  for (const control of [field(page, 'Metin', 'SMS'), field(page, 'Hitap'), button(page, 'Kaydet')]) {
    expect(isDisabled(control)).toBe(true)
  }
  answer(Response.json({ ...draft, version: 2 }))
  await vi.advanceTimersByTimeAsync(0)
  expect(isDisabled(approveButton(page))).toBe(false)

  await toggle(page, 'SMS', false)
  expect(isDisabled(approveButton(page))).toBe(true)
  expect(isDisabled(channelBox(page, 'E-posta'))).toBe(true)
})

test.each(['Onayla ve gönder', 'Yeniden üret'])('nothing can be changed while "%s" is sent', async (action) => {
  const page = await open('#/campaigns/c1')
  server.approve = server.prepare = () => new Promise(() => {})
  await button(page, action).trigger('click')
  expect([...approvals(), ...preparations()]).toHaveLength(1)
  for (const name of ['Onayla ve gönder', 'İçeriği düzenle', 'Yeniden üret']) {
    expect(isDisabled(button(page, name))).toBe(true)
  }
  expect(isDisabled(channelBox(page, 'SMS'))).toBe(true)
})

// KAN-2, KIT-9
test('a channel can be turned off and on again', async () => {
  const page = await open('#/campaigns/c1')
  const audience = { total: 367, sms: 0, email: 367 }
  server.campaign = { ...draft, version: 2, preview: { ...draft.preview!, channels: ['email'], audience } }
  await toggle(page, 'SMS', false)
  expect(edits()).toEqual([{ version: 1, channels: ['email'] }])
  expect(page.findAll('dd').map((count) => count.text())).toEqual(['367', '0', '367'])
  expect(channelBox(page, 'SMS').element.checked).toBe(false)

  server.campaign = { ...draft, version: 3 }
  await toggle(page, 'SMS', true)
  expect(edits()[1]).toEqual({ version: 2, channels: ['sms', 'email'] })
  expect(page.findAll('dd').map((count) => count.text())).toEqual(['431', '352', '367'])
  expect(channelBox(page, 'SMS').element.checked).toBe(true)
})

// KAN-2, ONY-6
test('only the written channel is offered, and turning it off blocks the approval', async () => {
  const smsOnly = { ...draft.content!, messages: [draft.content!.messages[0]!] }
  server.campaign = { ...draft, content: smsOnly, preview: { ...draft.preview!, channels: ['sms'] } }
  const page = await open('#/campaigns/c1')
  expect(page.findAll('main input[type=checkbox]')).toHaveLength(1)

  server.campaign = {
    ...server.campaign, version: 2, blockers: ['Hiç kanal seçili değil.'], preview: { ...draft.preview!, channels: [] },
  }
  await toggle(page, 'SMS', false)
  expect(edits()).toEqual([{ version: 1, channels: [] }])
  expect(page.find('main').text()).toContain('Hiç kanal seçili değil.')
  expect(isDisabled(approveButton(page))).toBe(true)
})

test.each<{ name: string; current: Campaign; answer: () => Response }>([
  { name: 'the API cannot be reached', current: draft, answer: failures[0]!.answer },
  {
    name: 'another tab has turned off the other channel',
    current: { ...draft, version: 2, preview: { ...draft.preview!, channels: ['sms'] } },
    answer: () => Response.json({ error: 'Kampanya siz bakarken değişti.' }, { status: 409 }),
  },
])('a channel stays as it is on the server when $name', async ({ current, answer }) => {
  const page = await open('#/campaigns/c1')
  server.campaign = current
  server.edit = answer
  await toggle(page, 'SMS', false)
  expect(page.find('main [role=alert]').exists()).toBe(true)
  expect(channelBox(page, 'SMS').element.checked).toBe(true)
  expect(channelBox(page, 'E-posta').element.checked).toBe(current.preview!.channels.includes('email'))

  await toggle(page, 'SMS', false)
  expect(edits()[1].version).toBe(current.version)
})

test('the error of a failed change is gone when the campaign has started', async () => {
  const page = await open('#/campaigns/c1')
  server.edit = failures[0]!.answer
  await toggle(page, 'SMS', false)
  await approveButton(page).trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(cells(page)).toContain('340')
  expect(page.find('main [role=alert]').exists()).toBe(false)
})

const warnings = [
  { id: 'changed_percentage:sms', message: 'SMS: Mesajdaki oran istektekinden farklı.' },
  { id: 'changed_percentage:email', message: 'E-posta: Mesajdaki oran istektekinden farklı.' },
]

// ICR-7, ICR-8, K-037
test('every warning has to be accepted on its own before approving', async () => {
  server.campaign = { ...draft, warnings }
  const page = await open('#/campaigns/c1')
  expect(isDisabled(approveButton(page))).toBe(true)
  await box(page, warnings[0]!.message).setValue(true)
  expect(isDisabled(approveButton(page))).toBe(true)
  await box(page, warnings[1]!.message).setValue(true)
  expect(isDisabled(approveButton(page))).toBe(false)
  await box(page, warnings[0]!.message).setValue(false)
  expect(isDisabled(approveButton(page))).toBe(true)

  await box(page, warnings[0]!.message).setValue(true)
  await approveButton(page).trigger('click')
  expect(approvals()).toHaveLength(1)
  expect(new Set(approvals()[0].accepted_warnings)).toEqual(new Set(warnings.map((w) => w.id)))
})

// ONY-2, K-037: the same warning may be about another percentage now.
test.each<{ change: string; act: (page: Page) => Promise<void> }>([
  { change: 'a refused approval', act: (page) => approveButton(page).trigger('click') },
  { change: 'an edit', act: (page) => toggle(page, 'E-posta', false) },
])('a warning has to be accepted again after $change brings a new version', async ({ act }) => {
  server.campaign = { ...draft, warnings: [warnings[0]!] }
  const page = await open('#/campaigns/c1')
  await box(page, warnings[0]!.message).setValue(true)
  server.campaign = { ...server.campaign, version: 2 }
  server.approve = () => Response.json({ error: 'Kişi sayıları değişti.' }, { status: 409 })
  await act(page)
  await vi.advanceTimersByTimeAsync(0)
  expect(box(page, warnings[0]!.message).element.checked).toBe(false)
  expect(isDisabled(approveButton(page))).toBe(true)
})

// ICR-9, LLM-4
test('each live text replaces the one before, as text, and nothing can be approved or edited', async () => {
  server.campaign = rewriting
  const page = await open('#/campaigns/c1')
  expect(streams.map((stream) => stream.url)).toEqual(['/api/campaigns/c1/stream'])
  // Opened in the middle: the first event has everything written so far.
  const html = 'Merhaba <img src="x" onerror="alert(1)">'
  for (const text of ['Merhaba', html]) {
    await streams[0]!.send('content', smsSoFar(text))
    expect(shownTexts(page)).toEqual([text])
  }
  expect(page.find('img').exists()).toBe(false)
  expect(page.find('main button').exists()).toBe(false)
  expect(page.find('main input').exists()).toBe(false)

  // A correction starts with an empty content.
  await streams[0]!.send('content', { salutation: '', messages: [] })
  expect(shownTexts(page)).toEqual([])
})

// ICR-9
test('the draft is read as soon as its content is done', async () => {
  server.list = () => [inList(server.campaign)]
  server.campaign = preparing
  const page = await open('#/campaigns/c1')
  await streams[0]!.send('content', smsSoFar('Yarım'))
  const readsBefore = reads()

  server.campaign = draft
  await streams[0]!.send('done')
  expect(reads()).toBe(readsBefore + 1)
  expect(shownTexts(page)).toEqual(['SMS metni', 'E-posta metni'])
  expect(isDisabled(approveButton(page))).toBe(false)
  expect(page.find('aside').text()).toContain('Taslak')
  expect(unclosed()).toEqual([])

  await vi.advanceTimersByTimeAsync(60_000)
  expect(reads()).toBe(readsBefore + 1)
  expect(streams).toHaveLength(1)
})

test('the stream is closed when polling sees the end first', async () => {
  server.campaign = preparing
  const page = await open('#/campaigns/c1')
  server.campaign = draft
  await vi.advanceTimersByTimeAsync(10_000)
  expect(shownTexts(page)).toContain('SMS metni')
  expect(unclosed()).toEqual([])
})

test.each(['the content is written', 'the campaign is read'])('leaving while %s ends the stream and the polling', async (moment) => {
  server.campaign = preparing
  const answers = moment === 'the campaign is read' ? holdReads() : []
  await open('#/campaigns/c1')
  expect(unclosed()).toHaveLength(answers.length > 0 ? 0 : 1)

  window.history.replaceState(null, '', '#/')
  window.dispatchEvent(new HashChangeEvent('hashchange'))
  await vi.advanceTimersByTimeAsync(0)
  for (const answer of answers) await answer(preparing)
  const readsBefore = reads()
  await vi.advanceTimersByTimeAsync(10_000)
  expect(unclosed()).toEqual([])
  expect(reads()).toBe(readsBefore)
})

// LLM-7, K-044: after a restart the API has no text, until the campaign is prepared again.
test('a refused stream is tried again once per poll, a working one is kept', async () => {
  server.campaign = preparing
  server.live = false
  const page = await open('#/campaigns/c1')
  await vi.advanceTimersByTimeAsync(10_000)
  expect(streams.length).toBeGreaterThan(2)
  expect(streams.length).toBeLessThanOrEqual(11)
  expect(reads()).toBeLessThanOrEqual(11)

  server.live = true
  await vi.advanceTimersByTimeAsync(1_000)
  expect(unclosed()).toHaveLength(1)
  await unclosed()[0]!.send('content', smsSoFar('Merhaba'))
  expect(shownTexts(page)).toEqual(['Merhaba'])

  const opened = streams.length
  await vi.advanceTimersByTimeAsync(5_000)
  // The browser connects again by itself after a lost connection.
  unclosed()[0]!.readyState = FakeEventSource.CONNECTING
  await vi.advanceTimersByTimeAsync(5_000)
  expect(streams).toHaveLength(opened)
})

test('one stream and one polling loop remain when the next preparation follows at once', async () => {
  server.campaign = preparing
  await open('#/campaigns/c1')
  for (let i = 0; i < 3; i++) {
    await unclosed()[0]!.send('done')
    expect(unclosed()).toHaveLength(1)
  }
  const readsBefore = reads()
  await vi.advanceTimersByTimeAsync(10_000)
  expect(reads() - readsBefore).toBeLessThanOrEqual(10)
  expect(streams).toHaveLength(4)
})

test('an old answer to a poll does not bring the preparation back', async () => {
  server.campaign = preparing
  const page = await open('#/campaigns/c1')
  const answers = holdReads()
  await vi.advanceTimersByTimeAsync(1_000)
  await streams[0]!.send('done')
  expect(answers).toHaveLength(2)

  await answers[1]!(draft)
  await answers[0]!(preparing)
  expect(shownTexts(page)).toContain('SMS metni')
  expect(unclosed()).toEqual([])
})

// After a lost connection a draft is polled too.
test.each<{ change: string; act: (page: Page) => Promise<void>; shown: string }>([
  { change: 'approval', act: (page) => approveButton(page).trigger('click'), shown: 'Gönderim' },
  {
    change: 'edit',
    act: async (page) => {
      server.edit = () => Response.json(withTexts({ version: 2 }, 'Yeni SMS'))
      await button(page, 'İçeriği düzenle').trigger('click')
      await save(page)
    },
    shown: 'Yeni SMS',
  },
])('an old answer to a poll does not undo an $change on the screen', async ({ act, shown }) => {
  const page = await openWithoutConnection()
  const answers = holdReads()
  await vi.advanceTimersByTimeAsync(1_000)
  expect(answers).toHaveLength(1)
  server.broken = {}

  await act(page)
  await vi.advanceTimersByTimeAsync(0)
  expect(page.find('main').text()).toContain(shown)
  await answers[0]!(draft)
  expect(page.find('main').text()).toContain(shown)
})

// LLM-7. That it is not offered without can_prepare is tested with the other statuses.
test('a failed campaign can be tried again and shows the live text', async () => {
  server.campaign = { ...failed, version: 4 }
  const page = await open('#/campaigns/c1')
  expect(page.find('main').text()).toContain(failed.message)
  expect(streams).toEqual([])

  await button(page, 'Yeniden dene').trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(preparations()).toEqual([{ version: 4 }])
  expect(button(page, 'Yeniden dene')).toBeUndefined()
  await unclosed()[0]!.send('content', smsSoFar('Merhaba'))
  expect(shownTexts(page)).toEqual(['Merhaba'])
})

// ICR-10
test('the content is written again only after a yes', async () => {
  server.campaign = { ...draft, version: 3 }
  const page = await open('#/campaigns/c1')
  expect(button(page, 'Yeniden dene')).toBeUndefined()
  vi.mocked(confirm).mockReturnValueOnce(false)
  await button(page, 'Yeniden üret').trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(confirm).toHaveBeenCalledTimes(1)
  expect(preparations()).toEqual([])
  expect(shownTexts(page)).toContain('SMS metni')

  await button(page, 'Yeniden üret').trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(confirm).toHaveBeenCalledTimes(2)
  expect(preparations()).toEqual([{ version: 3 }])
  expect(shownTexts(page)).toEqual([])
  await unclosed()[0]!.send('content', smsSoFar('Merhaba'))
  expect(shownTexts(page)).toEqual(['Merhaba'])
})

test('the content cannot be written again while the form is open', async () => {
  const page = await openForm()
  expect(button(page, 'Yeniden üret')).toBeUndefined()
  await button(page, 'Vazgeç').trigger('click')
  expect(button(page, 'Yeniden üret')).toBeDefined()
})

// K-035
test.each<{ name: string; answer: () => Response; message: string }>([
  {
    name: 'another tab has changed the campaign',
    answer: () => Response.json({ error: 'Kampanya siz bakarken değişti.' }, { status: 409 }),
    message: 'Kampanya siz bakarken değişti.',
  },
  { name: 'the API cannot be reached', answer: failures[0]!.answer, message: 'Sunucuya ulaşılamadı.' },
])('shows the error and the current campaign, which can be written again, when $name', async ({ answer, message }) => {
  const page = await open('#/campaigns/c1')
  const prepare = server.prepare
  server.prepare = answer
  server.campaign = withTexts({ version: 2 }, 'Diğer sekmenin metni')
  await button(page, 'Yeniden üret').trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(page.find('main [role=alert]').text()).toBe(message)
  expect(shownTexts(page)).toContain('Diğer sekmenin metni')

  server.prepare = prepare
  await button(page, 'Yeniden üret').trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(preparations()).toEqual([{ version: 1 }, { version: 2 }])
  expect(page.find('main [role=alert]').exists()).toBe(false)
})

test('shows no error when the preparation started but the answer was lost, also when it is done', async () => {
  const page = await open('#/campaigns/c1')
  server.prepare = () => {
    server.campaign = rewriting
    throw new TypeError('Failed to fetch')
  }
  await button(page, 'Yeniden üret').trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(unclosed()).toHaveLength(1)
  expect(page.find('main [role=alert]').exists()).toBe(false)

  server.campaign = { ...draft, version: 2 }
  await unclosed()[0]!.send('done')
  expect(shownTexts(page)).toContain('SMS metni')
  expect(page.find('main [role=alert]').exists()).toBe(false)
})

test('a new draft can be approved after another tab had it written again under an open form', async () => {
  const page = await openWithoutConnection()
  await button(page, 'İçeriği düzenle').trigger('click')
  server.broken = {}
  server.campaign = rewriting
  await vi.advanceTimersByTimeAsync(1_000)
  expect(page.find('main form').exists()).toBe(false)

  server.campaign = { ...draft, version: 2 }
  await unclosed()[0]!.send('done')
  expect(isDisabled(approveButton(page))).toBe(false)
})

/** The draft with another SMS text and salutation. */
function withTexts(changes: Partial<Campaign>, sms: string, salutation = draft.content!.salutation): Campaign {
  const [first, ...others] = draft.content!.messages
  return { ...draft, ...changes, content: { salutation, messages: [{ ...first!, body: sms }, ...others] } }
}

async function openForm() {
  const page = await open('#/campaigns/c1')
  await button(page, 'İçeriği düzenle').trigger('click')
  return page
}

async function save(page: Page) {
  await page.find('main form').trigger('submit')
  await vi.advanceTimersByTimeAsync(0)
}

async function toggle(page: Page, channel: string, on: boolean) {
  await channelBox(page, channel).setValue(on)
  await vi.advanceTimersByTimeAsync(0)
}

/** The part of the form for a channel, or the whole form. */
const formPart = (page: Page, channel?: string) =>
  channel ? page.findAll('fieldset').find((part) => part.find('legend').text() === channel)! : page.find('main form')

const field = (page: Page, label: string, channel?: string) =>
  formPart(page, channel).findAll('label').find((l) => l.text().startsWith(label))!
    .find<HTMLInputElement | HTMLTextAreaElement>('input, textarea')

const counter = (page: Page, channel: string) =>
  formPart(page, channel).findAll('p').find((p) => p.text().includes('karakter'))!

/** The checkbox with this text next to it. */
const box = (page: Page, text: string) =>
  page.findAll('main label').find((label) => label.text().includes(text))!.find<HTMLInputElement>('input[type=checkbox]')
const channelBox = (page: Page, channel: string) => box(page, `${channel} gönder`)

/** An SMS as far as it is written. */
const smsSoFar = (body: string): Content => ({ salutation: '', messages: [{ channel: 'sms', body, max_length: 160 }] })
const shownTexts = (page: Page) => page.findAll('main .body').map((text) => text.text())

/** Lets the next reads of the campaign wait. Each returned function answers one of them. */
function holdReads() {
  const answers: ((campaign: Campaign) => Promise<unknown>)[] = []
  server.broken['/api/campaigns/c1'] = () =>
    new Promise((resolve) => {
      answers.push((campaign) => {
        resolve(Response.json(campaign))
        return vi.advanceTimersByTimeAsync(0)
      })
    })
  return answers
}

/** Opens the draft and loses the connection, so the page keeps reading the campaign. */
async function openWithoutConnection() {
  const page = await open('#/campaigns/c1')
  const approve = server.approve
  server.approve = failures[0]!.answer
  server.broken['/api/campaigns/c1'] = failures[0]!.answer
  await approveButton(page).trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  server.approve = approve
  return page
}

/** The running campaign with other numbers for SMS. */
function withSMS(changes: Partial<ChannelStats>): Stats {
  const [sms, email] = sending.channels
  return { finished: false, channels: [{ ...sms!, ...changes }, email!] }
}

/** The reasons in the table below the row of a status. */
function rowsBelow(page: Page, status: string) {
  const labels = ['Sırada', 'Gönderiliyor', 'Gönderildi', 'Başarısız', 'İzin olmadığı için atlandı', 'Sonucu belirsiz']
  const rows = page.findAll('tbody tr').map((row) => row.findAll('th, td').map((cell) => cell.text()))
  const below = rows.slice(rows.findIndex(([label]) => label === status) + 1)
  const end = below.findIndex(([label]) => labels.includes(label!))
  return end < 0 ? below : below.slice(0, end)
}

/** Texts of the table cells with the sending counts. */
function cells(page: Page) {
  return page.findAll('td').map((cell) => cell.text())
}
