export type Status = 'preparing' | 'stopped' | 'failed' | 'draft' | 'approved'
export type Channel = 'sms' | 'email'

export interface Config {
  mock: boolean
  examples: string[]
  max_request_length: number
}

export interface CampaignSummary {
  id: string
  created_at: string
  request: string
  status: Status
  /** Null until the rule is ready. */
  audience_total: number | null
}

export interface ChannelStats {
  channel: Channel
  pending: number
  sending: number
  sent: number
  failed: number
  skipped: number
  uncertain: number
  /** Why messages have ended with a status other than sent. */
  reasons: { status: 'failed' | 'skipped' | 'uncertain'; reason: string; message: string; count: number }[]
  /** How long the channel still waits because the provider has asked for it, or 0. */
  paused_seconds: number
}

export interface Stats {
  finished: boolean
  channels: ChannelStats[]
}

export interface Campaign extends Omit<CampaignSummary, 'audience_total'> {
  message?: string
  /** Parts of the request that stopped the campaign. */
  unsupported: { text: string; message: string }[]
  version: number
  /** Whether the content can be written again, or the preparation retried after a failure. */
  can_prepare: boolean
  blockers: string[]
  /** Each one has to be accepted by its id to approve this version. */
  warnings: { id: string; message: string }[]
  preview: {
    description: string[]
    channels: Channel[]
    audience: { total: number; sms: number; email: number }
  } | null
  content: Content | null
}

export interface Content {
  salutation: string
  messages: Message[]
}

export interface Message {
  channel: Channel
  subject?: string
  body: string
  /** Limit in characters for the body of an SMS and the subject of an e-mail. */
  max_length: number
}

/** What is left out stays as it is. */
export interface CampaignEdit {
  salutation?: string
  messages?: { channel: Channel; subject: string; body: string }[]
  channels?: Channel[]
}

export const getConfig = () => request<Config>('/api/config')
export const listCampaigns = () => request<CampaignSummary[]>('/api/campaigns')
export const getCampaign = (id: string) => request<Campaign>(`/api/campaigns/${encodeURIComponent(id)}`)
export const getStats = (id: string) => request<Stats>(`/api/campaigns/${encodeURIComponent(id)}/stats`)
export const createCampaign = (text: string) => post<Campaign>('/api/campaigns', { request: text })
export const approveCampaign = (id: string, version: number, acceptedWarnings: string[]) =>
  post<Campaign>(`/api/campaigns/${encodeURIComponent(id)}/approve`, { version, accepted_warnings: acceptedWarnings })
export const editCampaign = (id: string, version: number, edit: CampaignEdit) =>
  send<Campaign>('PATCH', `/api/campaigns/${encodeURIComponent(id)}`, { version, ...edit })

/** Writes the content again. The rule stays if it was valid. */
export const prepareCampaign = (id: string, version: number) =>
  post<Campaign>(`/api/campaigns/${encodeURIComponent(id)}/prepare`, { version })

/**
 * Follows the content while it is written. Each call of onContent replaces the text before.
 * The browser connects again by itself, except when the server says there is nothing to follow.
 */
export function followContent(id: string, onContent: (content: Content) => void, onDone: () => void) {
  const stream = new EventSource(`/api/campaigns/${encodeURIComponent(id)}/stream`)
  stream.addEventListener('content', (event) => onContent(JSON.parse(event.data)))
  stream.addEventListener('done', () => {
    stream.close()
    onDone()
  })
  return stream
}

/** The message can be shown to the user. */
export class ApiError extends Error {
  constructor(
    message: string,
    /** Whether the same request may work later: the server was unreachable or broken. */
    readonly temporary: boolean,
  ) {
    super(message)
  }
}

const post = <T>(url: string, body: unknown) => send<T>('POST', url, body)

const send = <T>(method: string, url: string, body: unknown) =>
  request<T>(url, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })

/** Rejects with an ApiError. */
async function request<T>(url: string, init?: RequestInit): Promise<T> {
  let response: Response
  try {
    response = await fetch(url, init)
  } catch {
    throw new ApiError('Sunucuya ulaşılamadı.', true)
  }
  const body = await response.json().catch(() => null)
  if (!response.ok || body === null) {
    const temporary = response.ok || response.status >= 500
    throw new ApiError(body?.error ?? 'Beklenmeyen bir hata oluştu.', temporary)
  }
  return body
}
