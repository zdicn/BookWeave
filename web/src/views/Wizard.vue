<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api/client'
import { appState, loadBooks, setBook, setJob, currentBook } from '../state'
import { statusLabel } from '../labels'
import BriefView from '../components/BriefView.vue'

const router = useRouter()
function charCount(b) {
  return b && b.char_count ? b.char_count : 0
}
const bookId = computed({
  get: () => appState.bookId,
  set: (v) => setBook(v),
})
const book = computed(() => currentBook())
const chunks = ref([])
const artifacts = ref([])
const brief = ref(null)
const briefText = ref('')
const packages = ref([])
const job = ref(null)
const running = ref(false)
const editing = ref(false)
const briefEdit = ref(false)
const err = ref('')
const msg = ref('')
const stageChoice = ref(['prompt', 'worldbook', 'landing', 'package'])
let pollTimer = null

const allStages = [
  { key: 'render', label: '事实渲染' },
  { key: 'brief', label: '设定卡' },
  { key: 'prompt', label: '核心提示词' },
  { key: 'worldbook', label: '世界书' },
  { key: 'landing', label: '引导页' },
  { key: 'package', label: '风月 JSON 打包' },
]

const has = (type) => {
  const a = artifacts.value
  if (!a) return false
  return Array.isArray(a) ? a.some((x) => x.type === type) : !!a[type]
}
const analyzeDone = computed(() => chunks.value.length > 0 && chunks.value.every((c) => c.status === 'done'))
const chunkPct = computed(() => {
  if (!chunks.value.length) return 0
  return Math.round((chunks.value.filter((c) => c.status === 'done').length * 100) / chunks.value.length)
})
const briefDone = computed(() => has('brief'))
const directions = computed(() => (brief.value && brief.value.directions) || [])
const roles = computed(() => (brief.value && brief.value.playable_roles) || [])
const selectedDirection = computed(() => (brief.value && brief.value.selected_direction) || '')
const selectedRole = computed(() => (brief.value && brief.value.selected_role) || '')
const choiceDone = computed(() => !!selectedDirection.value)
const productsDone = computed(() => has('prompt') && has('worldbook') && has('landing') && has('package'))
const jobStatus = computed(() => job.value && job.value.job && job.value.job.status)

function stopPoll() {
  if (pollTimer) clearInterval(pollTimer)
  pollTimer = null
}

async function refresh() {
  if (!bookId.value) return
  try {
    const [cs, arts, pkgs, briefArt] = await Promise.all([
      api.chunks(bookId.value),
      api.artifacts(bookId.value),
      api.packages(bookId.value),
      api.artifact(bookId.value, 'brief').catch(() => null),
    ])
    chunks.value = cs || []
    artifacts.value = arts || {}
    packages.value = (pkgs && pkgs.packages) || []
    if (has('brief') && briefArt && !editing.value) {
      brief.value = briefArt.payload || null
      briefText.value = JSON.stringify(brief.value, null, 2)
    } else if (!has('brief')) {
      brief.value = null
    }
    if (appState.jobId) {
      try {
        job.value = await api.job(appState.jobId)
      } catch (_) {}
    }
  } catch (e) {
    err.value = e.message
  }
}

function startPoll() {
  stopPoll()
  pollTimer = setInterval(async () => {
    if (!appState.jobId) return
    try {
      const d = await api.job(appState.jobId)
      job.value = d
      if (!['running', 'queued', 'paused'].includes(d.job.status)) {
        stopPoll()
        running.value = false
        await refresh()
        msg.value = `任务 #${d.job.id} 结束：${statusLabel(d.job.status)}`
      }
    } catch (_) {}
  }, 2500)
}

async function runStep(type, settings) {
  err.value = ''
  msg.value = ''
  try {
    const j = await api.submitJob({
      type,
      mode: 'guided',
      book_ids: [bookId.value],
      settings: settings || {},
    })
    setJob(j.id)
    running.value = true
    startPoll()
    msg.value = `任务 #${j.id} 已提交，本页会跟随进度`
  } catch (e) {
    err.value = e.message
  }
}

function toggleStage(key) {
  const i = stageChoice.value.indexOf(key)
  if (i >= 0) stageChoice.value.splice(i, 1)
  else stageChoice.value.push(key)
}

async function saveBrief(patch) {
  let parsed
  try {
    parsed = JSON.parse(briefText.value)
  } catch (e) {
    err.value = '设定卡 JSON 格式错误：' + e.message
    return false
  }
  if (patch) Object.assign(parsed, patch)
  try {
    await api.saveArtifact(bookId.value, 'brief', { payload: parsed })
    brief.value = parsed
    briefText.value = JSON.stringify(parsed, null, 2)
    editing.value = false
    msg.value = '设定卡已保存'
    return true
  } catch (e) {
    err.value = e.message
    return false
  }
}

async function chooseDirection(name) {
  if (!name) return
  await saveBrief({ selected_direction: name })
}

async function autoDirection() {
  await saveBrief({ selected_direction: '' })
}

async function chooseRole(name) {
  if (!name) return
  await saveBrief({ selected_role: name })
}

async function autoRole() {
  await saveBrief({ selected_role: '', custom_role_idea: '' })
}

async function customRole(idea) {
  if (!idea) return
  await saveBrief({ selected_role: '玩家自定义', custom_role_idea: idea })
}

async function toggleMemory(enabled) {
  await saveBrief({ memory_module: !!enabled })
}

async function toggleEncyclopedia(enabled) {
  await saveBrief({ encyclopedia_module: !!enabled })
}

async function retry() {
  if (!appState.jobId) return
  try {
    const next = await api.retryJob(appState.jobId)
    setJob(next.id)
    msg.value = `续跑任务 #${next.id} 已提交`
    startPoll()
  } catch (e) {
    err.value = e.message
  }
}

watch(bookId, () => {
  stopPoll()
  running.value = false
  briefEdit.value = false
  refresh()
})
onMounted(async () => {
  try {
    await loadBooks(api)
  } catch (_) {}
  await refresh()
})
onUnmounted(stopPoll)
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h1 class="page-title">人工引导</h1>
        <p class="page-sub">逐步推进：每完成一步都可查看、修改、选择，再进入下一步。</p>
      </div>
      <div style="display:flex; gap:8px; align-items:center">
        <select :value="bookId" @change="setBook($event.target.value)" style="width:auto; min-width:180px">
          <option v-for="b in appState.books" :key="b.id" :value="b.id">{{ b.title }}</option>
        </select>
        <button class="btn" @click="refresh">刷新状态</button>
        <button class="btn" @click="router.push('/progress')">进度中心</button>
        <button class="btn primary" @click="router.push('/products/' + bookId)">产物中心</button>
      </div>
    </div>

    <div v-if="err" class="alert err">{{ err }}</div>
    <div v-if="msg" class="alert ok">{{ msg }}</div>
    <div v-if="running" class="alert">任务 #{{ appState.jobId }} 正在执行 · 状态 {{ jobStatus || 'queued' }} · <button class="btn sm" @click="retry">续跑当前任务</button></div>

    <div v-if="!bookId" class="card empty">请先选择一本书</div>

    <template v-else>
      <div class="card">
        <h3 class="card-title">步骤 1 · 选定书籍 <span class="tag done">✓</span></h3>
        <div>{{ book ? book.title : '未找到书籍' }} <span class="hint">· {{ chunks.length }} 块 · {{ charCount(book) }} 字</span></div>
      </div>

      <div class="card">
        <h3 class="card-title">
          步骤 2 · 分析全书
          <span class="tag" :class="analyzeDone ? 'done' : ''">{{ analyzeDone ? '✓ 完成' : chunkPct + '%' }}</span>
        </h3>
        <div class="progress-track"><div class="progress-fill" :style="{ width: chunkPct + '%' }"></div></div>
        <div class="hint" style="margin-top:8px">逐块提取人物、关系、事件、世界观与特殊设定，结构化落库。已完成块不会重复分析。</div>
        <div style="margin-top:10px; display:flex; gap:8px">
          <button class="btn primary" :disabled="running || analyzeDone" @click="runStep('analyze')">{{ analyzeDone ? '已完成' : '开始分析' }}</button>
          <button v-if="analyzeDone" class="btn" @click="runStep('analyze')">补跑失败块</button>
        </div>
      </div>

      <div class="card">
        <h3 class="card-title">
          步骤 3 · 生成设定卡
          <span class="tag" :class="briefDone ? 'done' : ''">{{ briefDone ? '✓ 完成' : '待生成' }}</span>
        </h3>
        <div class="hint">基于全书逐块提取的结构化事实判定主题分类，再生成主角、可扮演角色、冲突、世界观与玩法设定。分类决定行文与台词风格，生成后可在下一步直接编辑。</div>
        <div v-if="brief && brief.category && brief.category.genre" class="hint" style="margin-top:8px; padding:8px 10px; background:var(--panel-2); border:1px solid var(--border); border-radius:8px">
          <b>主题分类：</b>{{ brief.category.genre }}
          <span v-if="brief.category.subgenres && brief.category.subgenres.length"> · {{ brief.category.subgenres.join('、') }}</span>
          <span v-if="brief.category.era"> · {{ brief.category.era }}</span>
          <span v-if="brief.category.channel"> · {{ brief.category.channel }}</span>
          <span v-if="brief.category.narrative_mode"> · {{ brief.category.narrative_mode }}</span>
          <div v-if="brief.category.style_implication" style="margin-top:4px">风格坐标：{{ brief.category.style_implication }}</div>
        </div>
        <div style="margin-top:10px; display:flex; gap:8px">
          <button class="btn primary" :disabled="running || !analyzeDone" @click="runStep('products', { stages: ['render', 'brief'], force: briefDone })">
            {{ briefDone ? '重新生成设定卡' : '生成设定卡' }}
          </button>
          <button v-if="briefDone" class="btn" @click="router.push('/products/' + bookId + '?tab=brief')">在产物中心编辑</button>
        </div>
      </div>

      <div class="card">
        <h3 class="card-title">
          步骤 4 · 选创作方向与玩家扮演角色
          <span class="tag" :class="choiceDone ? 'done' : ''">{{ choiceDone ? '✓ 已选' : '留空自动选推荐' }}</span>
        </h3>
        <template v-if="briefDone">
          <BriefView v-if="!briefEdit" :brief="brief" selectable
            @select-direction="chooseDirection" @auto-direction="autoDirection"
            @select-role="chooseRole" @auto-role="autoRole" @custom-role="customRole"
            @toggle-memory="toggleMemory" @toggle-encyclopedia="toggleEncyclopedia" />
          <template v-else>
            <div class="hint" style="margin-bottom:6px">设定卡 JSON（可直接修改，保存后下一步按此生成）</div>
            <textarea v-model="briefText" class="pre" style="width:100%; min-height:300px" @focus="editing = true" @blur="editing = false"></textarea>
          </template>
          <div style="margin-top:10px; display:flex; gap:8px; justify-content:flex-end">
            <button class="btn" @click="briefEdit = !briefEdit">{{ briefEdit ? '完成编辑' : '编辑 JSON' }}</button>
            <button v-if="briefEdit" class="btn primary" @click="saveBrief()">保存设定卡</button>
          </div>
        </template>
        <div v-else class="hint">请先完成步骤 3。</div>
      </div>

      <div class="card">
        <h3 class="card-title">
          步骤 5 · 生成产物并打包
          <span class="tag" :class="productsDone ? 'done' : ''">{{ productsDone ? '✓ 完成' : '待生成' }}</span>
        </h3>
        <div class="hint" style="margin-bottom:8px">选择本次要执行的阶段（不勾＝全部）：</div>
        <div style="display:flex; flex-wrap:wrap; gap:10px; margin-bottom:12px">
          <label v-for="s in allStages" :key="s.key" class="check">
            <input type="checkbox" :checked="stageChoice.includes(s.key)" @change="toggleStage(s.key)" /> {{ s.label }}
          </label>
        </div>
        <div style="display:flex; gap:8px; flex-wrap:wrap">
          <button class="btn primary" :disabled="running || !briefDone || !stageChoice.length" @click="runStep('products', { stages: stageChoice, force: true })">
            生成选中产物（按当前设定覆盖）
          </button>
          <button class="btn" :disabled="running || !briefDone" @click="runStep('products', { stages: ['package'], force: true })">仅重新打包 JSON</button>
        </div>
        <div v-if="packages.length" style="margin-top:12px">
          <div class="hint">已生成 {{ packages.length }} 个 JSON：{{ packages[0].name }}</div>
          <a class="btn sm" :href="'/api/books/' + bookId + '/package'" target="_blank">下载最新 JSON</a>
        </div>
      </div>
    </template>
  </div>
</template>
