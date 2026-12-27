import type { Channel, ChannelStats, Status } from './api'

export const statusLabels: Record<Status, string> = {
  preparing: 'Hazırlanıyor',
  stopped: 'Durdu',
  failed: 'Başarısız',
  draft: 'Taslak',
  approved: 'Onaylandı',
}

export const channelLabels: Record<Channel, string> = { sms: 'SMS', email: 'E-posta' }

export const messageStatusLabels: Record<Exclude<keyof ChannelStats, 'channel'>, string> = {
  pending: 'Sırada',
  sending: 'Gönderiliyor',
  sent: 'Gönderildi',
  failed: 'Başarısız',
  skipped: 'İzin olmadığı için atlandı',
  uncertain: 'Sonucu belirsiz',
}
