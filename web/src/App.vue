<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { getConfig, listCampaigns, type ApiError, type Campaign, type CampaignSummary, type Config } from './api'
import CampaignView from './CampaignView.vue'
import { statusLabels } from './labels'
import RequestForm from './RequestForm.vue'

const config = ref<Config>()
// Undefined until the list has been read once.
const campaigns = ref<CampaignSummary[]>()
const selectedId = ref('')
const listError = ref('')
const configError = ref('')

// The open campaign is in the address, so a reload keeps it.
const readAddress = () => {
  selectedId.value = location.hash.replace(/^#\/campaigns\//, '').replace(/^#.*/, '')
}

const retryInterval = 1000
let listTimer: ReturnType<typeof setTimeout> | undefined
let configTimer: ReturnType<typeof setTimeout> | undefined
let closed = false

async function refreshList() {
  clearTimeout(listTimer)
  try {
    campaigns.value = await listCampaigns()
    listError.value = ''
  } catch (e) {
    listError.value = (e as ApiError).message
    if ((e as ApiError).temporary && !closed) listTimer = setTimeout(refreshList, retryInterval)
  }
}

async function loadConfig() {
  try {
    config.value = await getConfig()
    configError.value = ''
  } catch (e) {
    configError.value = (e as ApiError).message
    if ((e as ApiError).temporary && !closed) configTimer = setTimeout(loadConfig, retryInterval)
  }
}

function open(campaign: Campaign) {
  location.hash = `#/campaigns/${campaign.id}`
  void refreshList()
}

onMounted(() => {
  window.addEventListener('hashchange', readAddress)
  readAddress()
  void refreshList()
  void loadConfig()
})
onUnmounted(() => {
  closed = true
  clearTimeout(listTimer)
  clearTimeout(configTimer)
  window.removeEventListener('hashchange', readAddress)
})
</script>

<template>
  <header>
    <h1><a href="#/">Smart Campaign Composer</a></h1>
    <p v-if="config?.mock" class="notice">
      Mock LLM çalışıyor: API key yok, yalnızca örnek istekler tanınır.
    </p>
  </header>
  <p v-if="configError || listError" class="error" role="alert">{{ configError || listError }}</p>
  <div class="layout">
    <aside>
      <h2>Kampanyalar</h2>
      <p v-if="campaigns?.length === 0 && !listError" class="muted">Henüz kampanya yok.</p>
      <ul>
        <li v-for="c in campaigns" :key="c.id">
          <a :href="`#/campaigns/${c.id}`" :class="{ current: c.id === selectedId }">
            <span class="request">{{ c.request }}</span>
            <small>{{ statusLabels[c.status] }}</small>
          </a>
        </li>
      </ul>
    </aside>
    <main>
      <CampaignView v-if="selectedId" :key="selectedId" :id="selectedId" @loaded="refreshList" />
      <RequestForm v-else-if="config" :config="config" @created="open" />
    </main>
  </div>
</template>
