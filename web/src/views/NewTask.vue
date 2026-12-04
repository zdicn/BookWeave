<script setup>
import { ref, computed, watch, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { api } from '../api/client'
import { appState, loadBooks, setBook, setJob } from '../state'
import { statusLabel } from '../labels'

const router = useRouter()
const route = useRoute()
const books = computed(() => appState.books)
const profiles = ref([])
const selected = ref([])
const mode = ref('auto')
const taskType = ref('run')
const profileIDs = ref([])
const stages = ref([])
const force = ref(false)
const memoryModule = ref(false)
const encyclopediaModule = ref(false)
const err = ref('')
const submitting = ref(false)
const query = ref('')
const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  return q ? books.value.filter((b) => String(b.title || '').toLowerCase().includes(q)) : books.value
})

function selectAll() {
  selected.value = filtered.value.map((b) => b.id)
}

function clearSelection() {
  selected.value = []
}

const allStages = [
  { key: 'render', label: '事实渲染' },
  { key: 'brief', label: '设定卡' },
  { key: 'prompt', label: '核心提示词' },
  { key: 'worldbook', label: '世界书' },
  { key: 'landing', label: '引导页' },
  { key: 'posttx', label: '文风铁律' },
  { key: 'package', label: '风月 JSON 打包' },
]

const totalChunks = computed(() =>
  books.value.filter((b) => selected.value.includes(b.id)).reduce((a, b) => a + (b.chunk_count || 0), 0),
)

async function load() {
  try {
    const [bs, ps] = await Promise.all([loadBooks(api), api.profiles()])
    profiles.value = ps
    const wanted = route.query.book ? [Number(route.query.book)] : appState.bookId ? [appState.bookId] : []
    selected.value = wanted.length ? wanted : bs.length ? [bs[0].id] : []
    if (selected.value.length === 1) setBook(selected.value[0])
  } catch (e) {
    err.value = e.message
  }
}

watch(selected, (v) => {
  if (v.length === 1) setBook(v[0])
})

function toggle(id) {
  const i = selected.value.indexOf(id)
  if (i >= 0) selected.value.splice(i, 1)
  else selected.value.push(id)
}

function toggleStage(key) {
  const i = stages.value.indexOf(key)
  if (i >= 0) stages.value.splice(i, 1)
  else stages.value.push(key)
}

async function submit() {
  if (!selected.value.length) {
    err.value = '请至少选择一本书'
    return
  }
  err.value = ''
  if (mode.value === 'guided') {
    setBook(selected.value[0])
    router.push({ path: '/wizard', query: { book: selected.value[0] } })
    return
  }
  submitting.value = true
  try {
    const job = await api.submitJob({
      type: taskType.value,
      mode: 'auto',
      book_ids: selected.value,
      profile_ids: profileIDs.value,
      settings: {
        stages: stages.value.length ? stages.value : undefined,
        force: force.value || undefined,
        memory_module: memoryModule.value,
        encyclopedia_module: encyclopediaModule.value,
      },
    })
    setJob(job.id)
    router.push({ path: '/progress', query: { job: job.id } })
  } catch (e) {
    err.value = e.message
  } finally {
    submitting.value = false
  }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h1 class="page-title">新建任务</h1>
        <p class="page-sub">选择运行方式：批量无人值守一次跑完，或人工引导逐步确认。</p>
      </div>
    </div>

    <div v-if="err" class="alert err">{{ err }}</div>

    <div class="grid cols-2">
      <div class="card">
        <h3 class="card-title">1. 选择书籍 <span class="hint">共 {{ totalChunks }} 块</span></h3>
        <div v-if="!books.length" class="hint">没有书籍，请先导入。</div>
        <template v-else>
          <div style="display:flex; gap:8px; flex-wrap:wrap; margin-bottom:8px">
            <input v-model="query" type="search" placeholder="搜索书名" style="flex:1; min-width:140px" />
            <button class="btn sm" @click="selectAll">全选</button>
            <button class="btn sm" @click="clearSelection">清空</button>
          </div>
          <div class="hint" style="margin-bottom:6px">已选 {{ selected.length }} / {{ books.length }} 本<span v-if="query"> · 匹配 {{ filtered.length }} 本</span></div>
          <label v-for="b in filtered" :key="b.id" class="check" style="padding: 6px 0; border-bottom: 1px solid var(--border)">
            <input type="checkbox" :checked="selected.includes(b.id)" @change="toggle(b.id)" />
            <span style="flex:1">{{ b.title }} <span class="hint">· {{ b.chunk_count }} 块</span></span>
            <span class="tag" :class="b.status === 'done' ? 'done' : ''">{{ statusLabel(b.status || 'pending') }}</span>
          </label>
          <div v-if="!filtered.length" class="hint">没有匹配的书名。</div>
        </template>
      </div>

      <div>
        <div class="card">
          <h3 class="card-title">2. 运行模式</h3>
          <label class="check"><input type="radio" name="mode" value="auto" v-model="mode" /><span><b>🚀 批量无人值守</b> — 逐本自动跑完分析 → 设定卡 → 提示词/世界书/引导页 → JSON；自动选第一个创作方向与主要视角角色；失败块自动熔断，不影响下一本</span></label>
          <label class="check"><input type="radio" name="mode" value="guided" v-model="mode" /><span><b>🧭 人工引导</b> — 分阶段执行，每步可查看/编辑设定卡、选择创作方向与玩家扮演角色，再继续下一步</span></label>
        </div>

        <div v-if="mode === 'auto'" class="card">
          <h3 class="card-title">3. 任务类型</h3>
          <label class="check"><input type="radio" name="tt" value="run" v-model="taskType" /><span><b>全流程</b> — 逐块提取 + 全部产物 + 风月 JSON</span></label>
          <label class="check"><input type="radio" name="tt" value="analyze" v-model="taskType" /><span><b>仅分析</b> — 只做逐块提取与摘要（断点续跑）</span></label>
          <label class="check"><input type="radio" name="tt" value="products" v-model="taskType" /><span><b>仅生成产物</b> — 从已有摘要生成提示词/世界书/引导页/JSON</span></label>
          <div class="hint" style="margin-top:10px">可选阶段（不勾＝全部）：</div>
          <div style="display:flex; flex-wrap:wrap; gap:10px; margin-top:6px">
            <label v-for="s in allStages" :key="s.key" class="check"><input type="checkbox" :checked="stages.includes(s.key)" @change="toggleStage(s.key)" /> {{ s.label }}</label>
          </div>
          <label class="check" style="margin-top:8px"><input type="checkbox" v-model="force" /> 强制重生成（覆盖已有产物，忽略断点）</label>
          <label class="check" style="margin-top:8px"><input type="checkbox" v-model="memoryModule" /> 核心提示词启用记忆模块（豆记 v3.3+，每回合输出短期/永久记忆表）</label>
          <label class="check" style="margin-top:8px"><input type="checkbox" v-model="encyclopediaModule" /> 核心提示词启用小百科（每回合末尾输出 100 字左右、CSS 美化的百科词条）</label>
        </div>

        <div v-else class="card">
          <h3 class="card-title">3. 人工引导说明</h3>
          <div class="hint">进入向导后按 5 步推进：选书 → 分析全书 → 生成设定卡 → 选方向/玩家扮演角色 → 生成产物并打包。每步都可查看产物、暂停或单独重跑。</div>
        </div>

        <div class="card">
          <h3 class="card-title">4. LLM Profile（BYOK）</h3>
          <div v-if="!profiles.length" class="hint">未配置。可在「设置」里添加，或沿用本地 config.local.json。</div>
          <label v-for="p in profiles" :key="p.id" class="check">
            <input type="checkbox" :value="p.id" v-model="profileIDs" />
            <span>{{ p.name }} · {{ p.model }} <span class="hint">({{ p.base_url }})</span></span>
          </label>
          <div class="hint" style="margin-top:8px">不勾选则按优先级自动使用全部启用的 Profile，失败自动切换。</div>
        </div>

        <div class="card">
          <button class="btn primary" style="width:100%" :disabled="submitting" @click="submit">
            {{ submitting ? '提交中…' : mode === 'guided' ? '进入人工引导' : '提交批量任务' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
