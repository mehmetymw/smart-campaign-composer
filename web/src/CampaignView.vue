<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { approveCampaign, getCampaign, type ApiError, type Campaign } from './api'
import { channelLabels, statusLabels } from './labels'
import SendingStatus from './SendingStatus.vue'

const props = defineProps<{ id: string }>()
const emit = defineEmits<{ loaded: [] }>()

const pollInterval = 1000

const campaign = ref<Campaign>()
const error = ref('')
const approving = ref(false)
const approvalError = ref<ApiError>()
let timer: ReturnType<typeof setTimeout> | undefined
let closed = false

async function load() {
  let again = false
  try {
    campaign.value = await getCampaign(props.id)
    error.value = ''
    again = campaign.value.status === 'preparing'
  } catch (e) {
    error.value = (e as ApiError).message
    // An unknown campaign stays unknown, but a lost connection comes back.
    again = (e as ApiError).temporary
  }
  if (closed) return
  if (again) {
    timer = setTimeout(load, pollInterval)
  } else if (campaign.value) {
    emit('loaded')
  }
}

async function approve() {
  approving.value = true
  approvalError.value = undefined
  try {
    campaign.value = await approveCampaign(props.id, campaign.value!.version)
    emit('loaded')
  } catch (e) {
    approvalError.value = e as ApiError
    // The campaign may have changed, or it may have started although the answer was lost.
    await load()
  } finally {
    approving.value = false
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
    <div v-if="campaign.message" class="notice">
      <p>{{ campaign.message }}</p>
      <ul v-if="campaign.unsupported.length > 0">
        <li v-for="(part, i) in campaign.unsupported" :key="i">
          <strong>{{ part.text }}</strong>: {{ part.message }}
        </li>
      </ul>
    </div>

    <section v-if="campaign.preview">
      <h2>Kitle</h2>
      <p v-if="campaign.preview.description.length > 1">Bu koşulların hepsini sağlayanlar:</p>
      <ul class="rule">
        <li v-for="line in campaign.preview.description" :key="line">{{ line }}</li>
      </ul>
      <dl class="counts">
        <div><dt>Toplam kişi</dt><dd>{{ campaign.preview.audience.total }}</dd></div>
        <div><dt>SMS alacak</dt><dd>{{ campaign.preview.audience.sms }}</dd></div>
        <div><dt>E-posta alacak</dt><dd>{{ campaign.preview.audience.email }}</dd></div>
      </dl>
      <p>Kanal: {{ campaign.preview.channels.map((c) => channelLabels[c]).join(' ve ') }}</p>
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

    <!-- If only the answer was lost, the approval itself has worked. -->
    <p v-if="approvalError && !(approvalError.temporary && campaign.status === 'approved')" class="error" role="alert">
      {{ approvalError.message }}
    </p>
    <section v-if="campaign.status === 'draft'">
      <p v-for="blocker in campaign.blockers" :key="blocker" class="notice">{{ blocker }}</p>
      <button type="button" :disabled="approving || campaign.blockers.length > 0" @click="approve">
        Onayla ve gönder
      </button>
    </section>
    <SendingStatus v-if="campaign.status === 'approved'" :id="campaign.id" />
  </article>
</template>
