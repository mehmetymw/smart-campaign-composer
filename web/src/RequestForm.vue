<script setup lang="ts">
import { ref } from 'vue'
import { createCampaign, type Campaign, type Config } from './api'

defineProps<{ config: Config }>()
const emit = defineEmits<{ created: [campaign: Campaign] }>()

const text = ref('')
const error = ref('')
const sending = ref(false)

async function submit() {
  sending.value = true
  error.value = ''
  try {
    emit('created', await createCampaign(text.value))
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <form @submit.prevent="submit">
    <h2><label for="request">Kampanya isteği</label></h2>
    <textarea
      id="request"
      v-model="text"
      rows="5"
      :maxlength="config.max_request_length"
      placeholder="Kime, hangi kanaldan, ne göndermek istediğinizi yazın."
    />
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <button type="submit" :disabled="sending || text.trim() === ''">Kampanyayı hazırla</button>

    <template v-if="config.examples.length > 0">
      <h3>Örnek istekler</h3>
      <button v-for="example in config.examples" :key="example" type="button" class="example" @click="text = example">
        {{ example }}
      </button>
    </template>
  </form>
</template>
