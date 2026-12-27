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
}

export interface ChannelStats {
  channel: Channel
  pending: number
  sending: number
  sent: number
  failed: number
  skipped: number
  uncertain: number
}

export interface Stats {
  finished: boolean
  channels: ChannelStats[]
}

export interface Campaign extends CampaignSummary {
  message?: string
  /** Parts of the request that stopped the campaign. */
  unsupported: { text: string; message: string }[]
  version: number
  blockers: string[]
  preview: {
    description: string[]
    channels: Channel[]
    audience: { total: number; sms: number; email: number }
  } | null
  content: {
    salutation: string
    messages: { channel: Channel; subject?: string; body: string }[]
  } | null
}

export const getConfig = () => request<Config>('/api/config')
export const listCampaigns = () => request<CampaignSummary[]>('/api/campaigns')
export const getCampaign = (id: string) => request<Campaign>(`/api/campaigns/${encodeURIComponent(id)}`)
export const getStats = (id: string) => request<Stats>(`/api/campaigns/${encodeURIComponent(id)}/stats`)
export const createCampaign = (text: string) => post<Campaign>('/api/campaigns', { request: text })
export const approveCampaign = (id: string, version: number) =>
  post<Campaign>(`/api/campaigns/${encodeURIComponent(id)}/approve`, { version })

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

const post = <T>(url: string, body: unknown) =>
  request<T>(url, {
    method: 'POST',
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
