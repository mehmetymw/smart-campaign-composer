<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { approveCampaign, followContent, getCampaign, prepareCampaign, type ApiError, type Campaign, type Content } from './api'
import CampaignContent from './CampaignContent.vue'
import { channelLabels, formatNumber, statusLabels } from './labels'
import MessagePreview from './MessagePreview.vue'
import SendingStatus from './SendingStatus.vue'

const props = defineProps<{ id: string }>()
const emit = defineEmits<{ loaded: [] }>()

const pollInterval = 1000

const campaign = ref<Campaign>()
const error = ref('')
/** The content as far as it is written. */
const live = ref<Content>()
/** An approval or a new preparation is being sent. */
const busy = ref(false)
const actionError = ref<ApiError>()
// While a change is being typed or saved, the campaign on the screen is not what would be approved.
const editing = ref(false)
const acceptedWarnings = ref<string[]>([])
const canApprove = computed(() => {
  const { blockers, warnings } = campaign.value!
  return (
    !busy.value &&
    !editing.value &&
    blockers.length === 0 &&
    warnings.every((warning) => acceptedWarnings.value.includes(warning.id))
  )
})
// A warning is accepted for the version on the screen only.
watch(() => campaign.value?.version, () => (acceptedWarnings.value = []))
let timer: ReturnType<typeof setTimeout> | undefined
let stream: EventSource | undefined
let loads = 0
let closed = false

async function load() {
  clearTimeout(timer)
  const current = ++loads
  let again = false
  try {
    const loaded = await getCampaign(props.id)
    if (closed || current !== loads) return
    // Then only the answer was lost, and the action itself has worked.
    if (actionError.value?.temporary && ['approved', 'preparing'].includes(loaded.status)) actionError.value = undefined
    campaign.value = loaded
    error.value = ''
    again = loaded.status === 'preparing'
    if (again) follow()
    else unfollow()
  } catch (e) {
    if (closed || current !== loads) return
    error.value = (e as ApiError).message
    // An unknown campaign stays unknown, but a lost connection comes back.
    again = (e as ApiError).temporary
  }
  if (again) {
    timer = setTimeout(load, pollInterval)
  } else if (campaign.value) {
    emit('loaded')
  }
}

/** Without a stream, for example after a restart of the API, each load tries to connect again. */
function follow() {
  if (stream && stream.readyState !== EventSource.CLOSED) return
  stream = followContent(props.id, (content) => (live.value = content), load)
}

function unfollow() {
  stream?.close()
  stream = undefined
  live.value = undefined
}

/** Shows the answer to a change. A load that began before it is out of date. */
function replace(updated: Campaign) {
  loads++
  clearTimeout(timer)
  error.value = ''
  campaign.value = updated
}

async function act(action: () => Promise<Campaign>) {
  busy.value = true
  actionError.value = undefined
  try {
    replace(await action())
    emit('loaded')
  } catch (e) {
    actionError.value = e as ApiError
  }
  // After an error the campaign may have changed, or the action may have worked although the answer was lost.
  if (actionError.value || campaign.value!.status === 'preparing') await load()
  busy.value = false
}

const approve = () => act(() => approveCampaign(props.id, campaign.value!.version, acceptedWarnings.value))
const prepare = () => act(() => prepareCampaign(props.id, campaign.value!.version))

function changed(updated: Campaign) {
  replace(updated)
  actionError.value = undefined
}

onMounted(load)
onUnmounted(() => {
  closed = true
  clearTimeout(timer)
  unfollow()
})
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <article v-if="campaign">
    <p class="status"><span class="badge" :class="campaign.status">{{ statusLabels[campaign.status] }}</span></p>
    <blockquote>{{ campaign.request }}</blockquote>
    <div v-if="campaign.message" class="notice">
      <p>{{ campaign.message }}</p>
      <ul v-if="campaign.unsupported.length > 0">
        <li v-for="(part, i) in campaign.unsupported" :key="i">
          <strong>{{ part.text }}</strong>: {{ part.message }}
        </li>
      </ul>
    </div>
    <button v-if="campaign.status === 'failed' && campaign.can_prepare" type="button" :disabled="busy" @click="prepare">
      Yeniden dene
    </button>

    <section v-if="campaign.preview">
      <h2>Kitle</h2>
      <p v-if="campaign.preview.description.length > 1">Bu koşulların hepsini sağlayanlar:</p>
      <ul class="rule">
        <li v-for="line in campaign.preview.description" :key="line">{{ line }}</li>
      </ul>
      <dl class="counts">
        <div><dt>Toplam kişi</dt><dd>{{ formatNumber(campaign.preview.audience.total) }}</dd></div>
        <div><dt>SMS alacak</dt><dd>{{ formatNumber(campaign.preview.audience.sms) }}</dd></div>
        <div><dt>E-posta alacak</dt><dd>{{ formatNumber(campaign.preview.audience.email) }}</dd></div>
      </dl>
      <p>Kanal: {{ campaign.preview.channels.map((c) => channelLabels[c]).join(' ve ') || 'seçili değil' }}</p>
      <p class="muted">Seçili kanallardan hiçbirine izni olmayanlar sayılmaz.</p>
    </section>

    <CampaignContent
      v-if="campaign.content"
      :campaign="campaign"
      :content="campaign.content"
      :disabled="busy"
      @changed="changed"
      @reload="load"
      @regenerate="prepare"
      @editing="editing = $event"
    />
    <section v-else-if="campaign.status === 'preparing'">
      <p class="muted">Hazırlanıyor…</p>
      <div class="previews">
        <MessagePreview v-for="message in live?.messages" :key="message.channel" :message="message" />
      </div>
    </section>

    <p v-if="actionError" class="error" role="alert">{{ actionError.message }}</p>
    <section v-if="campaign.status === 'draft'">
      <p v-for="blocker in campaign.blockers" :key="blocker" class="notice">{{ blocker }}</p>
      <label v-for="warning in campaign.warnings" :key="warning.id" class="notice warning">
        <input v-model="acceptedWarnings" type="checkbox" :value="warning.id" :disabled="busy || editing" />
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
