<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { getCampaign, type Campaign } from './api'
import { channelLabels, statusLabels } from './labels'

const props = defineProps<{ id: string }>()
const emit = defineEmits<{ loaded: [] }>()

const pollInterval = 1000

const campaign = ref<Campaign>()
const error = ref('')
let timer: ReturnType<typeof setTimeout> | undefined
let closed = false

async function load() {
  try {
    campaign.value = await getCampaign(props.id)
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
  if (closed) return
  if (campaign.value?.status === 'preparing') {
    timer = setTimeout(load, pollInterval)
  } else if (campaign.value) {
    emit('loaded')
  }
}

onMounted(load)
onUnmounted(() => {
  closed = true
  clearTimeout(timer)
})
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <article v-if="campaign">
    <p class="status">{{ statusLabels[campaign.status] }}</p>
    <blockquote>{{ campaign.request }}</blockquote>
    <p v-if="campaign.message" class="notice">{{ campaign.message }}</p>

    <section v-if="campaign.preview">
      <h2>Kitle</h2>
      <p>Bu koşulların hepsini sağlayanlar:</p>
      <ul class="rule">
        <li v-for="line in campaign.preview.description" :key="line">{{ line }}</li>
      </ul>
      <dl class="counts">
        <div><dt>Toplam kişi</dt><dd>{{ campaign.preview.audience.total }}</dd></div>
        <div><dt>SMS alacak</dt><dd>{{ campaign.preview.audience.sms }}</dd></div>
        <div><dt>E-posta alacak</dt><dd>{{ campaign.preview.audience.email }}</dd></div>
      </dl>
      <p class="muted">Seçili kanallardan hiçbirine izni olmayanlar sayılmaz.</p>
    </section>

    <section v-if="campaign.content">
      <h2>İçerik</h2>
      <div v-for="message in campaign.content.messages" :key="message.channel" class="message">
        <h3>{{ channelLabels[message.channel] }}</h3>
        <p v-if="message.subject"><strong>{{ message.subject }}</strong></p>
        <p class="body">{{ message.body }}</p>
      </div>
      <p class="muted">
        Adı kullanılamayan kişilere şöyle seslenilir: <strong>{{ campaign.content.salutation }}</strong>
      </p>
    </section>
    <p v-else-if="campaign.status === 'preparing'" class="muted">Hazırlanıyor…</p>
  </article>
</template>
