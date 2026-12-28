import type { Channel, Status } from './api'

export const statusLabels: Record<Status, string> = {
  preparing: 'Hazırlanıyor',
  stopped: 'Durdu',
  failed: 'Başarısız',
  draft: 'Taslak',
  approved: 'Onaylandı',
}

export const channelLabels: Record<Channel, string> = { sms: 'SMS', email: 'E-posta' }

export const messageStatusLabels = {
  pending: 'Sırada',
  sending: 'Gönderiliyor',
  sent: 'Gönderildi',
  failed: 'Başarısız',
  skipped: 'İzin olmadığı için atlandı',
  uncertain: 'Sonucu belirsiz',
}
export type MessageStatus = keyof typeof messageStatusLabels

export const formatNumber = (n: number) => n.toLocaleString('tr-TR')

const dateFormat = new Intl.DateTimeFormat('tr-TR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
export const formatDate = (date: string) => dateFormat.format(new Date(date))

export const formatSeconds = (seconds: number) =>
  seconds < 60 ? `${seconds} sn` : `${Math.floor(seconds / 60)} dk ${seconds % 60} sn`
