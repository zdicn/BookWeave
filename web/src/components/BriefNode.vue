<script setup>
import { humanLabel, isScalar, displayScalar } from './brief-utils'

defineProps({
  value: { default: null },
  depth: { type: Number, default: 0 },
})
</script>

<template>
  <div class="brief-node" :class="`brief-depth-${Math.min(depth, 3)}`">
    <div v-if="isScalar(value)" class="brief-scalar" :class="{ 'brief-long': String(displayScalar(value)).length > 140 }">
      {{ displayScalar(value) }}
    </div>

    <div v-else-if="Array.isArray(value)" class="brief-array">
      <div v-if="!value.length" class="brief-muted">（空）</div>
      <div v-for="(item, i) in value" :key="i" class="brief-array-item">
        <span v-if="isScalar(item)" class="brief-chip">{{ displayScalar(item) }}</span>
        <div v-else class="brief-object-card">
          <div v-for="(v, k) in item" :key="k" class="brief-field">
            <div class="brief-field-key">{{ humanLabel(k) }}</div>
            <BriefNode :value="v" :depth="depth + 1" />
          </div>
        </div>
      </div>
    </div>

    <div v-else-if="value && typeof value === 'object'" class="brief-object">
      <div v-for="(v, k) in value" :key="k" class="brief-field">
        <div class="brief-field-key">{{ humanLabel(k) }}</div>
        <BriefNode :value="v" :depth="depth + 1" />
      </div>
    </div>

    <div v-else class="brief-muted">（空）</div>
  </div>
</template>
