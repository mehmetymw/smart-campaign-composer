<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { editCampaign, type ApiError, type Campaign, type CampaignEdit, type Channel, type Message } from './api'
import { channelLabels } from './labels'

const props = defineProps<{
  campaign: Campaign
  content: NonNullable<Campaign['content']>
  disabled: boolean
}>()
const emit = defineEmits<{ changed: [campaign: Campaign]; reload: []; regenerate: []; editing: [editing: boolean] }>()

const variable = '{{first_name}}'

/** The texts being typed. They belong to the version that was on the screen when typing began. */
const form = ref<{ version: number; salutation: string; messages: (Message & { subject: string })[] }>()
const saving = ref(false)
const error = ref('')

const isDraft = computed(() => props.campaign.status === 'draft')
const isSelected = (channel: Channel) => props.campaign.preview?.channels.includes(channel) ?? false

watch(() => form.value !== undefined || saving.value, (editing) => emit('editing', editing))
onBeforeUnmount(() => emit('editing', false))

function startEditing() {
  error.value = ''
  form.value = {
    version: props.campaign.version,
    salutation: props.content.salutation,
    messages: props.content.messages.map((m) => ({ ...m, subject: m.subject ?? '' })),
  }
}

function stopEditing() {
  form.value = undefined
  // After an error the campaign on the screen may be out of date.
  if (error.value) emit('reload')
  error.value = ''
}

/** Reports whether the edit was saved. */
async function save(version: number, edit: CampaignEdit) {
  saving.value = true
  error.value = ''
  try {
    emit('changed', await editCampaign(props.campaign.id, version, edit))
    return true
  } catch (e) {
    error.value = (e as ApiError).message
    return false
  } finally {
    saving.value = false
  }
}

async function saveForm() {
  const { version, salutation, messages } = form.value!
  const edit = { salutation, messages: messages.map(({ channel, subject, body }) => ({ channel, subject, body })) }
  // After an error the form stays open, so nothing that was typed is lost.
  if (await save(version, edit)) form.value = undefined
}

async function toggle(channel: Channel, event: Event) {
  const checkbox = event.target as HTMLInputElement
  const written = props.content.messages.map((m) => m.channel)
  const channels = written.filter((c) => (c === channel ? checkbox.checked : isSelected(c)))
  if (await save(props.campaign.version, { channels })) return
  checkbox.checked = isSelected(channel)
  emit('reload')
}

function regenerate() {
  if (confirm('Şu anki metinler ve elle yaptığınız değişiklikler silinecek. İçerik yeniden üretilsin mi?')) {
    emit('regenerate')
  }
}

/** Counts like the server: characters, with the salutation in place of the name. */
function length(message: Message & { subject: string }) {
  const text = message.channel === 'sms' ? message.body : message.subject
  // A function, because a string could hold patterns such as $&.
  return [...text.trim().replaceAll(variable, () => form.value!.salutation.trim())].length
}
</script>

<template>
  <section>
    <h2>İçerik</h2>
    <form v-if="form && isDraft" @submit.prevent="saveForm">
      <fieldset v-for="message in form.messages" :key="message.channel" class="message" :disabled="saving">
        <legend>{{ channelLabels[message.channel] }}</legend>
        <label v-if="message.channel === 'email'">
          Konu
          <input v-model="message.subject" type="text" />
        </label>
        <label v-else>
          Metin
          <textarea v-model="message.body" rows="3" />
        </label>
        <p :class="length(message) > message.max_length ? 'too-long' : 'muted'">
          {{ length(message) }} / {{ message.max_length }} karakter
        </p>
        <label v-if="message.channel === 'email'">
          Metin
          <textarea v-model="message.body" rows="8" />
        </label>
      </fieldset>
      <label>
        Hitap
        <input v-model="form.salutation" type="text" :disabled="saving" />
      </label>
      <p class="muted">
        <code>{{ variable }}</code> yerine kişinin adı yazılır. Adı olmayan veya adı sınıra sığmayan kişilere hitapla
        seslenilir. Karakterler de hitapla sayılır.
      </p>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <button type="submit" :disabled="saving">Kaydet</button>
      <button type="button" class="secondary" :disabled="saving" @click="stopEditing">
        {{ error ? 'Güncel halini aç' : 'Vazgeç' }}
      </button>
    </form>

    <template v-else>
      <p v-if="error && isDraft" class="error" role="alert">{{ error }}</p>
      <div
        v-for="message in content.messages"
        :key="message.channel"
        class="message"
        :class="{ off: !isSelected(message.channel) }"
      >
        <h3>{{ channelLabels[message.channel] }}</h3>
        <label v-if="isDraft" class="toggle">
          <input
            type="checkbox"
            :checked="isSelected(message.channel)"
            :disabled="disabled || saving"
            @change="toggle(message.channel, $event)"
          />
          {{ channelLabels[message.channel] }} gönder
        </label>
        <p v-if="message.subject"><strong>{{ message.subject }}</strong></p>
        <p class="body">{{ message.body }}</p>
      </div>
      <p class="muted">
        Adı kullanılamayan kişilere şöyle seslenilir: <strong>{{ content.salutation }}</strong>
      </p>
      <button v-if="isDraft" type="button" class="secondary" :disabled="disabled || saving" @click="startEditing">
        İçeriği düzenle
      </button>
      <button v-if="isDraft" type="button" class="secondary" :disabled="disabled || saving" @click="regenerate">
        Yeniden üret
      </button>
    </template>
  </section>
</template>
