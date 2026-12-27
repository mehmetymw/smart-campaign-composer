import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { Campaign, Config } from './api'
import App from './App.vue'

const example = 'Örnek istek: %30 indirim'
const mockConfig: Config = { mock: true, examples: [example, 'Başka bir örnek'], max_request_length: 2000 }

const draft: Campaign = {
  id: 'c1',
  created_at: '2026-01-15T09:30:00Z',
  request: example,
  status: 'draft',
  version: 1,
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

/** Answers of the fake server. A test changes only what it needs. */
let server: { config: Config; campaign: Campaign; list: () => Campaign[]; create: () => Response }
const fetchStub = vi.fn(async (url: string, init?: RequestInit) => {
  if (init?.method === 'POST') return server.create()
  if (url === '/api/config') return Response.json(server.config)
  if (url === '/api/campaigns') return Response.json(server.list())
  if (url === '/api/campaigns/c1') return Response.json(server.campaign)
  return Response.json({ error: `unexpected ${url}` }, { status: 404 })
})

enableAutoUnmount(afterEach)
beforeEach(() => {
  server = {
    config: mockConfig,
    campaign: draft,
    list: () => [],
    create: () => Response.json(preparing, { status: 201 }),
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
  const reads = () => fetchStub.mock.calls.filter(([url]) => url === '/api/campaigns/c1').length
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

// LLM-2
test.each([true, false])('mock notice when mock is %s', async (mock) => {
  server.config = { ...mockConfig, mock }
  const page = await open('#/')
  expect(page.text().includes('Mock LLM')).toBe(mock)
})
