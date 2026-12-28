<script setup lang="ts">
import type { Message } from './api'
import { channelLabels } from './labels'

defineProps<{ message: Message }>()
</script>

<template>
  <div class="message">
    <h3>{{ channelLabels[message.channel] }}</h3>
    <slot />
    <div v-if="message.subject || message.body" class="text" :class="message.channel">
      <p v-if="message.subject" class="subject">{{ message.subject }}</p>
      <p class="body">{{ message.body }}</p>
    </div>
  </div>
</template>
