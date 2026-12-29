<script setup>
import { CircleAlert, Hourglass } from 'lucide-vue-next'
import { conversionLabel } from './conversion.js'
defineProps({ status: String, task: Object })
</script>

<template>
  <span v-if="status === 'processing' || status === 'failed'" class="conversion-stamp" :class="{ failed: status === 'failed' }">
    <component :is="status === 'failed' ? CircleAlert : Hourglass" :size="12" aria-hidden="true"/>
    {{ status === 'failed' ? '处理失败' : conversionLabel(task) }}
  </span>
</template>

<style scoped>
.conversion-stamp {
  display: inline-flex; align-items: center; gap: 4px; vertical-align: middle; white-space: nowrap;
  padding: 2px 6px; border: 1px dashed currentColor; background: #f4e7c9; color: #6a4a19;
  font: 600 12px/1.3 var(--display);
}
.conversion-stamp.failed { border-style: solid; background: #f4e3d3; color: var(--oxblood); }
</style>
