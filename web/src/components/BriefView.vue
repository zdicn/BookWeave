<script setup>
import { computed, ref, watch } from 'vue'
import BriefNode from './BriefNode.vue'
import { humanLabel, briefToMarkdown } from './brief-utils'

const props = defineProps({
  brief: { type: Object, default: null },
  selectable: { type: Boolean, default: false },
})
const emit = defineEmits(['select-direction', 'auto-direction', 'select-role', 'auto-role', 'custom-role', 'toggle-memory', 'toggle-encyclopedia'])
const copied = ref(false)
const customDirection = ref('')
const customRole = ref('')

const directionNames = computed(() =>
  Array.isArray(props.brief?.directions)
    ? props.brief.directions.map((d) => d && d.name).filter(Boolean)
    : []
)
const recommendedDirection = computed(() => directionNames.value[0] || '')
const customSelected = computed(() => {
  const s = props.brief && props.brief.selected_direction
  return !!s && !directionNames.value.includes(s)
})
watch(
  () => props.brief,
  (b) => {
    const s = b && b.selected_direction
    customDirection.value = s && !directionNames.value.includes(s) ? s : ''
    customRole.value = (b && b.custom_role_idea) || ''
  },
  { immediate: true }
)

const sections = computed(() => {
  if (!props.brief || typeof props.brief !== 'object') return []
  const skip = ['title', 'selected_direction', 'selected_role', 'custom_role_idea', 'memory_module', 'encyclopedia_module', 'category']
  return Object.entries(props.brief)
    .filter(([key]) => !skip.includes(key))
    .map(([key, value]) => ({ key, label: humanLabel(key), value }))
})

const categoryChips = computed(() => {
  const c = props.brief?.category || {}
  const chips = []
  for (const key of ['genre', 'era', 'channel', 'narrative_mode']) {
    if (c[key]) chips.push({ label: humanLabel(key), value: String(c[key]) })
  }
  for (const key of ['subgenres', 'tropes']) {
    if (Array.isArray(c[key])) c[key].forEach((v) => chips.push({ label: humanLabel(key), value: String(v) }))
  }
  return chips
})

async function copyMarkdown() {
  const text = briefToMarkdown(props.brief)
  try {
    await navigator.clipboard.writeText(text)
  } catch (_) {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    document.execCommand('copy')
    document.body.removeChild(ta)
  }
  copied.value = true
  setTimeout(() => (copied.value = false), 1500)
}
</script>

<template>
  <div v-if="brief" class="brief-view">
    <div class="brief-hero">
      <div>
        <h3 class="brief-title">{{ brief.title || '故事设定卡' }}</h3>
        <div class="brief-hero-meta">
          <span v-if="brief.selected_direction" class="tag done">方向 · {{ brief.selected_direction }}</span>
          <span v-if="brief.selected_role" class="tag done">扮演 · {{ brief.selected_role }}</span>
          <span v-if="brief.memory_module" class="tag done">记忆模块 · 已开启</span>
          <span v-if="brief.encyclopedia_module" class="tag done">小百科 · 已开启</span>
          <span class="hint">字段 {{ Object.keys(brief).length }} 项</span>
        </div>
      </div>
      <button class="btn sm" @click="copyMarkdown">{{ copied ? '已复制' : '复制 Markdown' }}</button>
    </div>

    <div v-if="selectable" class="brief-modules">
      <div class="brief-module-info">
        <b>📖 记忆模块（豆记 v3.3+ 时间增强版）</b>
        <div class="hint">开启后在核心提示词末尾追加短期/永久记忆表，每回合输出；关闭则完全不生成。默认关闭。</div>
      </div>
      <label class="check">
        <input type="checkbox" :checked="!!brief.memory_module"
          @change="emit('toggle-memory', $event.target.checked)" />
        <span>启用</span>
      </label>
    </div>

    <div v-if="selectable" class="brief-modules">
      <div class="brief-module-info">
        <b>📚 小百科（可选）</b>
        <div class="hint">开启后在核心提示词末尾追加每回合百科词条规则（100 字左右、CSS 美化）；关闭则提示词不含该模块。默认关闭。</div>
      </div>
      <label class="check">
        <input type="checkbox" :checked="!!brief.encyclopedia_module"
          @change="emit('toggle-encyclopedia', $event.target.checked)" />
        <span>启用</span>
      </label>
    </div>

    <div v-if="brief.category" class="brief-section">
      <h4 class="brief-section-title">类型判定</h4>
      <div class="brief-chips">
        <span v-for="(c, i) in categoryChips" :key="i" class="brief-chip"><b>{{ c.label }}</b> {{ c.value }}</span>
      </div>
      <div v-if="brief.category.classification_basis" class="brief-prose">
        <b>判定依据</b>{{ brief.category.classification_basis }}
      </div>
      <div v-if="brief.category.style_implication" class="brief-prose">
        <b>风格坐标</b>{{ brief.category.style_implication }}
      </div>
    </div>

    <div v-for="s in sections" :key="s.key" class="brief-section">
      <h4 class="brief-section-title">{{ s.label }}</h4>

      <div v-if="s.key === 'directions' && Array.isArray(s.value)" class="brief-cards">
        <div v-for="d in s.value" :key="d.name" class="brief-card"
          :class="{ selected: brief.selected_direction === d.name }">
          <div class="brief-card-head">
            <b>{{ d.name }}</b>
            <button v-if="selectable" class="btn sm"
              :class="brief.selected_direction === d.name ? 'primary' : ''"
              @click="emit('select-direction', d.name)">
              {{ brief.selected_direction === d.name ? '已选' : '选它' }}
            </button>
          </div>
          <div class="brief-prose">{{ d.description }}</div>
        </div>
        <div v-if="selectable" class="brief-card brief-card-custom"
          :class="{ selected: customSelected || !brief.selected_direction }">
          <div class="brief-card-head">
            <b>我的想法 / AI 推荐</b>
            <span v-if="recommendedDirection" class="tag">推荐：{{ recommendedDirection }}</span>
          </div>
          <div class="brief-prose">写下你想要的方向；留空则由 AI 自动采用推荐项。</div>
          <textarea v-model="customDirection" class="brief-custom-input" rows="3"
            placeholder="例如：以寒儒仕途为主线，强化官场博弈与身份反差"></textarea>
          <div class="brief-card-actions">
            <button class="btn sm primary" :disabled="!customDirection.trim()"
              @click="emit('select-direction', customDirection.trim())">用我的想法</button>
            <button class="btn sm" @click="customDirection = ''; emit('auto-direction')">交给 AI 推荐</button>
          </div>
        </div>
      </div>

      <div v-else-if="s.key === 'playable_roles' && Array.isArray(s.value)" class="brief-cards">
        <div v-for="r in s.value" :key="r.name" class="brief-card"
          :class="{ selected: brief.selected_role === r.name }">
          <div class="brief-card-head">
            <b>{{ r.name }}</b>
            <button v-if="selectable" class="btn sm"
              :class="brief.selected_role === r.name ? 'primary' : ''"
              @click="emit('select-role', r.name)">
              {{ brief.selected_role === r.name ? '已选' : '选它' }}
            </button>
          </div>
          <div class="brief-prose">{{ r.identity || r.description || r.background }}</div>
        </div>
        <div v-if="selectable" class="brief-card" :class="{ selected: brief.selected_role === '玩家自定义' }">
          <div class="brief-card-head">
            <b>玩家自定义</b>
            <button class="btn sm" :class="brief.selected_role === '玩家自定义' ? 'primary' : ''"
              @click="emit('select-role', '玩家自定义')">
              {{ brief.selected_role === '玩家自定义' ? '已选' : '选它' }}
            </button>
          </div>
          <div class="brief-prose">写下你想扮演的角色设定；留空则按主角自动选择，或点按钮进入引导页自填。</div>
          <textarea v-model="customRole" class="brief-custom-input" rows="3"
            placeholder="例如：葫芦庙旁新迁的寒门书生，因受甄士隐接济而卷入甄家兴衰"></textarea>
          <div class="brief-card-actions">
            <button class="btn sm primary" :disabled="!customRole.trim()"
              @click="emit('custom-role', customRole.trim())">用我的设定</button>
            <button class="btn sm" @click="emit('select-role', '玩家自定义')">仅选自定义</button>
            <button class="btn sm" @click="customRole = ''; emit('auto-role')">交给 AI 推荐</button>
          </div>
        </div>
      </div>

      <BriefNode v-else :value="s.value" />
    </div>
  </div>
  <div v-else class="empty">设定卡尚未生成</div>
</template>
