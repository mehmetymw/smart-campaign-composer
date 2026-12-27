<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { getStats, type ApiError, type Stats } from './api'
import { channelLabels, messageStatusLabels } from './labels'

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

onMounted(load)
onUnmounted(() => {
  closed = true
  clearTimeout(timer)
})
</script>

<template>
  <section>
    <h2>Gönderim</h2>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <template v-if="stats">
      <p>{{ stats.finished ? 'Tamamlandı.' : 'Gönderiliyor…' }}</p>
      <table>
        <thead>
          <tr>
            <th></th>
            <th v-for="c in stats.channels" :key="c.channel" scope="col">{{ channelLabels[c.channel] }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(label, status) in messageStatusLabels" :key="status">
            <th scope="row">{{ label }}</th>
            <td v-for="c in stats.channels" :key="c.channel">{{ c[status] }}</td>
          </tr>
        </tbody>
      </table>
    </template>
  </section>
</template>
