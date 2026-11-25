<script setup>
import { Users } from 'lucide-vue-next'

defineProps({ names: Array, username: { type: String, required: true } })
</script>

<template>
  <div class="room-viewers">
    <span class="viewer-count"><Users :size="14" aria-hidden="true"/>{{ names ? names.length + ' 人在线' : '正在获取观看名单…' }}</span>
    <ul v-if="names?.length" class="viewer-names" aria-label="在线观众">
      <li v-for="name in names" :key="name">{{ name }}<small v-if="name === username">（我）</small></li>
    </ul>
  </div>
</template>
