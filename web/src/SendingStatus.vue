<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { getStats, type ApiError, type ChannelStats, type Stats } from './api'
import { channelLabels, formatNumber, formatSeconds, messageStatusLabels, type MessageStatus } from './labels'

const props = defineProps<{ id: string }>()

const pollInterval = 1000

const stats = ref<Stats>()
const error = ref('')
let timer: ReturnType<typeof setTimeout> | undefined
let closed = false

// The next question waits for the previous answer.
async function load() {
  let again: boolean
  try {
    stats.value = await getStats(props.id)
    error.value = ''
    again = !stats.value.finished
  } catch (e) {
    error.value = (e as ApiError).message
    again = (e as ApiError).temporary
  }
  if (again && !closed) timer = setTimeout(load, pollInterval)
}

const remaining = (c: ChannelStats) => c.pending + c.sending
const finished = (c: ChannelStats) => c.sent + c.failed + c.skipped + c.uncertain

const paused = computed(() => stats.value?.channels.filter((c) => c.paused_seconds > 0 && remaining(c) > 0))

/** The reasons for a status, with the count of each channel. */
function reasonsFor(status: MessageStatus) {
  // Messages are only skipped for one reason, and the label of the status names it already.
  if (status === 'skipped') return []
  const channels = stats.value!.channels
  const all = channels.flatMap((c) => c.reasons).filter((r) => r.status === status)
  const messages = new Map(all.map((r) => [r.reason, r.message]))
  return [...messages].map(([reason, message]) => ({
    reason,
    message,
    counts: channels.map((c) => c.reasons.find((r) => r.status === status && r.reason === reason)?.count ?? 0),
  }))
}

onMounted(load)
onUnmounted(() => {
  closed = true
  clearTimeout(timer)
})
</script>

<template>
  <section>
    <div class="sending-head">
      <h2>Gönderim</h2>
      <span v-if="stats" class="badge" :class="stats.finished ? 'finished' : 'sending'">
        {{ stats.finished ? 'Tamamlandı' : 'Gönderiliyor' }}
      </span>
    </div>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <template v-if="stats">
      <p v-for="c in paused" :key="c.channel" class="notice">
        {{ channelLabels[c.channel] }} gönderimi bekliyor: provider çok fazla istek aldığını bildirdi.
        <strong>{{ formatSeconds(c.paused_seconds) }}</strong> sonra devam eder.
      </p>
      <div v-for="c in stats.channels" :key="c.channel" class="progress">
        <p>
          <span>{{ channelLabels[c.channel] }}</span>
          <span>{{ formatNumber(finished(c)) }} / {{ formatNumber(finished(c) + remaining(c)) }} bitti</span>
        </p>
        <div class="bar" aria-hidden="true">
          <i
            v-for="status in ['sent', 'failed', 'skipped', 'uncertain'] as const"
            :key="status"
            :class="status"
            :style="{ flexGrow: c[status] }"
          />
          <i :style="{ flexGrow: remaining(c) }" />
        </div>
      </div>
      <table>
        <thead>
          <tr>
            <th></th>
            <th v-for="c in stats.channels" :key="c.channel" scope="col">{{ channelLabels[c.channel] }}</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="(label, status) in messageStatusLabels" :key="status">
            <tr>
              <th scope="row"><i class="dot" :class="status" />{{ label }}</th>
              <td v-for="c in stats.channels" :key="c.channel">{{ formatNumber(c[status]) }}</td>
            </tr>
            <tr v-for="r in reasonsFor(status)" :key="r.reason" class="reason">
              <th scope="row">{{ r.message }}</th>
              <td v-for="(count, i) in r.counts" :key="i">{{ formatNumber(count) }}</td>
            </tr>
          </template>
        </tbody>
      </table>
    </template>
  </section>
</template>
