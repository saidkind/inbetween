<script setup>
import { ref, watch } from 'vue'

const props = defineProps({ name: String, src: String })
const failed = ref(false)
watch(() => props.src, () => { failed.value = false })
</script>

<template>
  <span class="avatar" aria-hidden="true">
    <img v-if="src && !failed" :src="src" alt="" @error="failed = true">
    <template v-else>{{ Array.from(name || '？')[0].toUpperCase() }}</template>
  </span>
</template>
