<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { approveCampaign, getCampaign, type ApiError, type Campaign } from './api'
import CampaignContent from './CampaignContent.vue'
import { channelLabels, statusLabels } from './labels'
import SendingStatus from './SendingStatus.vue'

const props = defineProps<{ id: string }>()
const emit = defineEmits<{ loaded: [] }>()

const pollInterval = 1000

const campaign = ref<Campaign>()
const error = ref('')
const approving = ref(false)
const approvalError = ref<ApiError>()
// While a change is being typed or saved, the campaign on the screen is not what would be approved.
const editing = ref(false)
const acceptedWarnings = ref<string[]>([])
const canApprove = computed(() => {
  const { blockers, warnings } = campaign.value!
  return (
    !approving.value &&
    !editing.value &&
    blockers.length === 0 &&
    warnings.every((warning) => acceptedWarnings.value.includes(warning.id))
  )
})
// A warning is accepted for the version on the screen only.
watch(() => campaign.value?.version, () => (acceptedWarnings.value = []))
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
    campaign.value = await approveCampaign(props.id, campaign.value!.version, acceptedWarnings.value)
    emit('loaded')
  } catch (e) {
    approvalError.value = e as ApiError
    // The campaign may have changed, or it may have started although the answer was lost.
    await load()
  } finally {
    approving.value = false
  }
}

function changed(updated: Campaign) {
  campaign.value = updated
  approvalError.value = undefined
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
      <p>Kanal: {{ campaign.preview.channels.map((c) => channelLabels[c]).join(' ve ') || 'seçili değil' }}</p>
      <p class="muted">Seçili kanallardan hiçbirine izni olmayanlar sayılmaz.</p>
    </section>

    <CampaignContent
      v-if="campaign.content"
      :campaign="campaign"
      :content="campaign.content"
      :disabled="approving"
      @changed="changed"
      @reload="load"
      @editing="editing = $event"
    />
    <p v-else-if="campaign.status === 'preparing'" class="muted">Hazırlanıyor…</p>

    <!-- If only the answer was lost, the approval itself has worked. -->
    <p v-if="approvalError && !(approvalError.temporary && campaign.status === 'approved')" class="error" role="alert">
      {{ approvalError.message }}
    </p>
    <section v-if="campaign.status === 'draft'">
      <p v-for="blocker in campaign.blockers" :key="blocker" class="notice">{{ blocker }}</p>
      <label v-for="warning in campaign.warnings" :key="warning.id" class="notice warning">
        <input v-model="acceptedWarnings" type="checkbox" :value="warning.id" :disabled="approving || editing" />
        <span>{{ warning.message }} <strong>Kontrol ettim, kabul ediyorum.</strong></span>
      </label>
      <p v-if="editing" class="muted">Onaylamak için önce düzenlemeyi bitirin.</p>
      <button type="button" :disabled="!canApprove" @click="approve">
        Onayla ve gönder
      </button>
    </section>
    <SendingStatus v-if="campaign.status === 'approved'" :id="campaign.id" />
  </article>
</template>
