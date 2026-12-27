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

export interface Campaign extends CampaignSummary {
  message?: string
  version: number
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
export const createCampaign = (text: string) =>
  request<Campaign>('/api/campaigns', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ request: text }),
  })

/** Rejects with an Error whose message can be shown to the user. */
async function request<T>(url: string, init?: RequestInit): Promise<T> {
  let response: Response
  try {
    response = await fetch(url, init)
  } catch {
    throw new Error('Sunucuya ulaşılamadı.')
  }
  const body = await response.json().catch(() => null)
  if (!response.ok || body === null) {
    throw new Error(body?.error ?? 'Beklenmeyen bir hata oluştu.')
  }
  return body
}
