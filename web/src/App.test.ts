import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { Campaign, Channel, Config, Stats } from './api'
import App from './App.vue'

const example = 'Örnek istek: %30 indirim'
const mockConfig: Config = { mock: true, examples: [example, 'Başka bir örnek'], max_request_length: 2000 }

const draft: Campaign = {
  id: 'c1',
  created_at: '2026-01-15T09:30:00Z',
  request: example,
  status: 'draft',
  unsupported: [],
  version: 1,
  blockers: [],
  preview: {
    description: ['Şehri İstanbul olanlar', 'Son 30 günde alışveriş yapmayanlar'],
    channels: ['sms', 'email'],
    audience: { total: 431, sms: 352, email: 367 },
  },
  content: {
    salutation: 'Değerli müşterimiz',
    messages: [
      { channel: 'sms', body: 'SMS metni' },
      { channel: 'email', subject: 'E-posta konusu', body: 'E-posta metni' },
    ],
  },
}
const preparing: Campaign = { ...draft, status: 'preparing', preview: null, content: null }
const approved: Campaign = { ...draft, status: 'approved' }

const none = { pending: 0, sending: 0, sent: 0, failed: 0, skipped: 0, uncertain: 0 }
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
  list: () => Campaign[]
  create: () => Response
  approve: () => Response
  /** Addresses that get this answer instead. */
  broken: { [url: string]: () => Response }
}
const fetchStub = vi.fn(async (url: string, init?: RequestInit) => {
  if (server.broken[url]) return server.broken[url]()
  if (url === '/api/campaigns/c1/approve') return server.approve()
  if (init?.method === 'POST') return server.create()
  if (url === '/api/config') return Response.json(server.config)
  if (url === '/api/campaigns') return Response.json(server.list())
  if (url === '/api/campaigns/c1') return Response.json(server.campaign)
  if (url === '/api/campaigns/c1/stats') return Response.json(server.stats)
  return Response.json({ error: `unexpected ${url}` }, { status: 404 })
})

enableAutoUnmount(afterEach)
beforeEach(() => {
  server = {
    config: mockConfig,
    campaign: draft,
    stats: sending,
    list: () => [],
    create: () => Response.json(preparing, { status: 201 }),
    approve: () => Response.json((server.campaign = approved)),
    broken: {},
  }
  fetchStub.mockClear()
  vi.stubGlobal('fetch', fetchStub)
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

const requests = (url: string) => fetchStub.mock.calls.filter(([called]) => called === url)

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
  const reads = () => requests('/api/campaigns/c1').length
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
  server.list = () => [listReads++ === 0 ? preparing : draft]
  const page = await open('#/campaigns/c1')
  expect(page.find('main').text()).toContain('Taslak')
  expect(page.find('aside').text()).toContain('Taslak')
})

test('keeps the config error when the list arrives later', async () => {
  vi.stubGlobal('fetch', async (url: string) => {
    if (url === '/api/config') return Response.json({ error: 'Ayarlar okunamadı.' }, { status: 500 })
    await new Promise((resolve) => setTimeout(resolve, 100))
    return Response.json([draft])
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
    content: { salutation: html, messages: [{ channel: 'email', subject: html, body: html }] },
  }
  const page = await open('#/campaigns/c1')
  expect(page.text().split(html)).toHaveLength(4) // salutation, subject and body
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
  await page.find('main button').trigger('click')
  await vi.advanceTimersByTimeAsync(0)

  const approvals = requests('/api/campaigns/c1/approve')
  expect(approvals).toHaveLength(1)
  expect(approvals[0]![1]!.method).toBe('POST')
  expect(JSON.parse(approvals[0]![1]!.body as string)).toEqual({ version: 3 })
  expect(cells(page)).toEqual(expect.arrayContaining(['340', '12', '367']))
  expect(page.find('main button').exists()).toBe(false)
})

// ONY-3
test('a refused approval shows the reason and the new counts, which can be approved', async () => {
  const page = await open('#/campaigns/c1')
  server.campaign = { ...draft, version: 2, preview: { ...draft.preview!, audience: { total: 430, sms: 351, email: 366 } } }
  server.approve = () => Response.json({ error: 'Kişi sayıları değişti.' }, { status: 409 })
  await page.find('main button').trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  for (const part of ['Kişi sayıları değişti.', '430', '351', '366']) expect(page.text()).toContain(part)

  await page.find('main button').trigger('click')
  const bodies = requests('/api/campaigns/c1/approve').map(([, init]) => JSON.parse(init!.body as string))
  expect(bodies).toEqual([{ version: 1 }, { version: 2 }])
})

test('shows the sending counts when the campaign started but the answer was lost', async () => {
  const page = await open('#/campaigns/c1')
  server.approve = () => {
    server.campaign = approved
    throw new TypeError('Failed to fetch')
  }
  await page.find('main button').trigger('click')
  await vi.advanceTimersByTimeAsync(0)
  expect(cells(page)).toContain('340')
  expect(page.find('[role=alert]').exists()).toBe(false)
})

// ONY-6
test('a blocked draft shows why it cannot be approved', async () => {
  server.campaign = { ...draft, blockers: ['Mesaj alacak kimse yok.'] }
  const page = await open('#/campaigns/c1')
  expect(page.text()).toContain('Mesaj alacak kimse yok.')
  expect(page.find('main button').attributes()).toHaveProperty('disabled')
})

test.each(['preparing', 'stopped', 'failed', 'approved'] as const)('no approve button when %s', async (status) => {
  server.campaign = { ...draft, status }
  const page = await open('#/campaigns/c1')
  expect(page.find('main').text()).toContain(draft.request)
  expect(page.find('main button').exists()).toBe(false)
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
  server.list = () => [draft]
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

/** Texts of the table cells with the sending counts. */
function cells(page: Awaited<ReturnType<typeof open>>) {
  return page.findAll('td').map((cell) => cell.text())
}
