import type { Channel, Status } from './api'

export const statusLabels: Record<Status, string> = {
  preparing: 'Hazırlanıyor',
  stopped: 'Durdu',
  failed: 'Başarısız',
  draft: 'Taslak',
  approved: 'Onaylandı',
}

export const channelLabels: Record<Channel, string> = { sms: 'SMS', email: 'E-posta' }
