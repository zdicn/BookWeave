<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { api } from '../api/client'
import { appState, setJob, setBook } from '../state'
import { statusLabel, jobTypeLabel, stageLabel, modeLabel, humanizeMessage } from '../labels'

const jobs = ref([])
const activeID = computed({
  get: () => appState.jobId,
  set: (v) => setJob(v),
})
const detail = ref(null)
const events = ref([])
const err = ref('')
const msg = ref('')
const retrying = ref(false)
const cleaning = ref(false)
const retryStage = ref('')
const retryForce = ref(false)
const retryStages = [
  { key: '', label: '从断点续跑（默认）' },
  { key: 'render', label: '从事实渲染开始' },
  { key: 'brief', label: '从设定卡开始' },
  { key: 'prompt', label: '从核心提示词开始' },
  { key: 'worldbook', label: '从世界书开始' },
  { key: 'landing', label: '从引导页开始' },
  { key: 'posttx', label: '从文风铁律开始' },
  { key: 'package', label: '从 JSON 打包开始' },
]
let poll = null

const j = computed(() => jobs.value.find((x) => x.id === activeID.value) || detail.value?.job)
const books = computed(() => detail.value?.books || [])
const pct = computed(() => {
  if (!j.value || !j.value.total_chunks) return 0
  return Math.min(100, Math.round((j.value.processed_chunks / j.value.total_chunks) * 100))
})
const mode = computed(() => (j.value && j.value.settings && j.value.settings.mode) || 'auto')
const canRetry = computed(() => ['interrupted', 'failed', 'done_with_errors', 'canceled', 'done'].includes(j.value?.status))
const outputs = computed(() => {
  const ev = events.value.find((e) => e.stage === 'job' && e.data && e.data.outputs && e.data.outputs.length)
  return ev ? ev.data.outputs : []
})

const productStages = [
  { key: 'brief', label: '设定卡' },
  { key: 'prompt', label: '提示词' },
  { key: 'worldbook', label: '世界书' },
  { key: 'landing', label: '引导页' },
  { key: 'posttx', label: '文风' },
  { key: 'package', label: 'JSON' },
]

const statusFilter = ref('all')
const bookFilter = ref('all')
const titleMap = computed(() => {
  const m = {}
  for (const b of appState.books || []) m[b.id] = b.title
  return m
})
function bookNames(ids) {
  return (ids || []).map((id) => titleMap.value[id] || `书 #${id}`)
}
function jobBookLabel(t) {
  const names = bookNames(t.book_ids)
  if (!names.length) return '未指定书籍'
  if (names.length === 1) return `《${names[0]}》`
  return `《${names[0]}》等 ${names.length} 本`
}
function stageSummary(t) {
  const stages = t.settings && t.settings.stages
  if (stages && stages.length) return stages.map((s) => stageLabel(s)).join(' → ')
  return t.type === 'products' ? '全部产物' : '全流程'
}
const filteredJobs = computed(() => {
  let list = jobs.value
  if (statusFilter.value === 'active') list = list.filter((t) => isActive(t.status))
  if (statusFilter.value === 'done') list = list.filter((t) => ['done', 'done_with_errors'].includes(t.status))
  if (statusFilter.value === 'failed') list = list.filter((t) => ['failed', 'interrupted', 'canceled'].includes(t.status))
  if (bookFilter.value !== 'all') {
    const id = Number(bookFilter.value)
    list = list.filter((t) => (t.book_ids || []).includes(id))
  }
  return list
})
const showAllJobs = ref(false)
function isActive(s) { return ['running', 'paused', 'queued', 'pending'].includes(s) }
function bookKey(t) { return (t.book_ids || []).slice().sort((a, b) => a - b).join(',') }
const displayJobs = computed(() => {
  const list = filteredJobs.value
  if (showAllJobs.value) return list
  // 每本书（或每组书）只保留最新一条；活跃任务全部保留。jobs 按 id 倒序。
  const seen = new Set()
  const out = []
  for (const t of list) {
    if (isActive(t.status)) { out.push(t); continue }
    const k = bookKey(t)
    if (seen.has(k)) continue
    seen.add(k)
    out.push(t)
  }
  return out
})
const hiddenHistoryCount = computed(() => filteredJobs.value.length - displayJobs.value.length)

async function load() {
  try {
    jobs.value = (await api.jobs()) || []
    if (!activeID.value && jobs.value.length) activeID.value = jobs.value[0].id
    if (activeID.value) await loadDetail()
  } catch (e) {
    err.value = e.message
  }
}

async function loadDetail() {
  try {
    const d = await api.job(activeID.value)
    detail.value = d
    events.value = (d.events || []).slice().reverse()
    const runningBook = d.books && d.books.find((b) => b.book_id === d.job.current_book_id)
    if (runningBook && ['running', 'paused'].includes(d.job.status)) setBook(runningBook.book_id)
  } catch (e) {
    err.value = e.message
  }
}

async function control(action) {
  if (!activeID.value) return
  err.value = ''
  msg.value = ''
  try {
    await api[action](activeID.value)
    await load()
  } catch (e) {
    err.value = e.message
  }
}

async function doRetry(bookIDs, fromStage) {
  if (!activeID.value) return
  retrying.value = true
  err.value = ''
  msg.value = ''
  try {
    const payload = {}
    if (bookIDs && bookIDs.length) payload.book_ids = bookIDs
    if (fromStage) payload.from_stage = fromStage
    if (retryForce.value) payload.force = true
    const next = await api.retryJob(activeID.value, payload)
    setJob(next.id)
    msg.value = `续跑任务 #${next.id} 已提交`
    await load()
  } catch (e) {
    err.value = e.message
  } finally {
    retrying.value = false
  }
}

function onEvent(e) {
  const ev = e.detail
  if (!activeID.value || ev.job_id !== activeID.value) return
  events.value.unshift({
    id: ev.seq, ts: ev.ts, level: ev.level, stage: ev.stage, message: ev.message, data: ev.data,
  })
  if (events.value.length > 300) events.value.pop()
  if (['book', 'package', 'job'].includes(ev.stage)) load()
}

function fmt(ts) {
  if (!ts) return ''
  const d = new Date(ts)
  return d.toLocaleTimeString('zh-CN', { hour12: false })
}
function fmtDate(ts) {
  if (!ts) return ''
  const d = new Date(ts)
  return `${d.getMonth() + 1}/${d.getDate()} ${d.toLocaleTimeString('zh-CN', { hour12: false })}`
}

async function cleanHistory() {
  if (!window.confirm('清理所有已结束（完成/失败/取消）的历史任务记录？进行中的任务不受影响，已生成的产物和书籍数据会保留。')) return
  cleaning.value = true
  err.value = ''
  msg.value = ''
  try {
    const d = await api.cleanJobs()
    msg.value = `已清理 ${d.removed || 0} 条历史任务`
    await load()
  } catch (e) {
    err.value = e.message
  } finally {
    cleaning.value = false
  }
}

function statusClass(s) {
  if (s === 'done' || s === 'done_with_errors') return 'done'
  if (s === 'failed' || s === 'interrupted') return 'failed'
  if (s === 'running' || s === 'paused' || s === 'processing') return 'running'
  return 'pending'
}

onMounted(() => {
  load()
  poll = setInterval(load, 4000)
  window.addEventListener('bw-event', onEvent)
})
onUnmounted(() => {
  clearInterval(poll)
  window.removeEventListener('bw-event', onEvent)
})
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h1 class="page-title">进度中心</h1>
        <p class="page-sub">整体进度 + 每本书进度；支持从断点续跑、单书重跑、从指定阶段继续。</p>
      </div>
    </div>

    <div v-if="err" class="alert err">{{ err }}</div>
    <div v-if="msg" class="alert ok">{{ msg }}</div>

    <div class="grid" style="grid-template-columns: 1fr; align-items: start">
      <div class="card">
        <div style="display:flex; justify-content:space-between; align-items:center; gap:10px; flex-wrap:wrap">
          <h3 class="card-title" style="margin:0">任务队列 <span class="hint">{{ displayJobs.length }}/{{ jobs.length }}</span></h3>
          <div style="display:flex; gap:8px; flex-wrap:wrap; align-items:center">
            <select v-model="statusFilter" style="width:auto; min-width:100px">
              <option value="all">全部状态</option>
              <option value="active">进行中</option>
              <option value="done">已完成</option>
              <option value="failed">失败/取消</option>
            </select>
            <select v-model="bookFilter" style="width:auto; min-width:120px">
              <option value="all">全部书籍</option>
              <option v-for="b in appState.books" :key="b.id" :value="b.id">{{ b.title }}</option>
            </select>
          </div>
        </div>
        <div style="display:flex; gap:12px; align-items:center; flex-wrap:wrap; margin-top:8px">
          <label class="check" style="margin:0"><input type="checkbox" v-model="showAllJobs" /> 显示全部历史（当前折叠 {{ hiddenHistoryCount }} 条旧任务）</label>
          <button v-if="hiddenHistoryCount > 0 || statusFilter === 'done' || statusFilter === 'failed'" class="btn sm danger" :disabled="cleaning" @click="cleanHistory">
            {{ cleaning ? '清理中…' : '清理已结束的历史任务' }}
          </button>
        </div>
        <div v-if="!jobs.length" class="hint">暂无任务。</div>
        <div v-else-if="!displayJobs.length" class="hint">当前筛选下无任务。</div>
        <div style="display:flex; gap:10px; flex-wrap:wrap; margin-top:10px">
          <div v-for="t in displayJobs" :key="t.id" class="card" style="padding:10px 14px; min-width:240px; cursor:pointer; margin:0"
            :style="{ borderColor: activeID === t.id ? 'var(--accent)' : 'var(--border)', borderLeft: '3px solid ' + (t.status === 'done' ? 'var(--ok, #2e7d32)' : t.status === 'done_with_errors' ? 'var(--warn, #ed6c02)' : ['failed','interrupted','canceled'].includes(t.status) ? 'var(--err)' : 'var(--accent)') }"
            @click="activeID = t.id; loadDetail()">
            <div style="font-weight:600; margin-bottom:4px">
              #{{ t.id }} · {{ jobTypeLabel(t.type) }}
              <span class="tag" :class="statusClass(t.status)">{{ statusLabel(t.status) }}</span>
            </div>
            <div class="job-book" :title="bookNames(t.book_ids).join('、')">{{ jobBookLabel(t) }}</div>
            <div class="hint">{{ stageSummary(t) }} · {{ modeLabel((t.settings && t.settings.mode) || 'auto') }}</div>
            <div class="hint">{{ t.processed_chunks }}/{{ t.total_chunks }} 块 · {{ fmtDate(t.created_at) }}</div>
          </div>
        </div>
      </div>

      <div v-if="j">
        <div class="card">
          <h3 class="card-title">
            <span>任务 #{{ activeID }} · {{ jobTypeLabel(j.type) }}</span>
            <span class="tag">{{ modeLabel(mode) }}</span>
            <span class="tag" :class="statusClass(j.status)">{{ statusLabel(j.status) }}</span>
          </h3>
          <div class="progress-track" style="height:10px"><div class="progress-fill" :style="{ width: pct + '%' }"></div></div>
          <div class="hint" style="margin-top:6px">
            整体：{{ j.processed_chunks }} / {{ j.total_chunks }} 块（{{ pct }}%）
            <span v-if="j.current_book_id"> · 当前书籍 #{{ j.current_book_id }}</span>
          </div>
          <div style="display:flex; gap:8px; margin-top:14px; flex-wrap:wrap">
            <button class="btn sm" :disabled="!['running','queued'].includes(j.status)" @click="control('pause')">暂停</button>
            <button class="btn sm" :disabled="j.status !== 'paused'" @click="control('resume')">继续</button>
            <button class="btn sm danger" :disabled="['done','done_with_errors','canceled'].includes(j.status)" @click="control('cancel')">取消</button>
            <button class="btn sm" :disabled="!canRetry || retrying" @click="doRetry()">{{ retrying ? '提交中…' : '续跑整批' }}</button>
            <select v-model="retryStage" style="width:auto; min-width:150px" :disabled="!canRetry || retrying">
              <option v-for="s in retryStages" :key="s.key" :value="s.key">{{ s.label }}</option>
            </select>
            <button class="btn sm" :disabled="!canRetry || retrying" @click="doRetry(null, retryStage)">从该阶段续跑</button>
            <label class="check" style="margin:0"><input type="checkbox" v-model="retryForce" /> 强制重生成</label>
          </div>
          <div v-if="j.status === 'interrupted'" class="hint" style="margin-top:8px">服务重启导致中断：已完成的块与产物会保留，续跑只补未完成部分。</div>
        </div>

        <div class="card">
          <h3 class="card-title">各本书进度 <span class="hint">{{ books.length }} 本</span></h3>
          <div v-if="!books.length" class="hint">暂无分书数据。</div>
          <div v-for="b in books" :key="b.book_id" class="card" style="margin:0 0 10px; padding:12px 14px"
            :style="{ borderColor: j.current_book_id === b.book_id ? 'var(--accent)' : 'var(--border)' }">
            <div style="display:flex; gap:8px; align-items:center; flex-wrap:wrap">
              <b>{{ b.title }}</b>
              <span class="tag" :class="statusClass(b.status)">{{ statusLabel(b.status) }}</span>
              <span v-if="j.current_book_id === b.book_id" class="tag">运行中</span>
              <span class="hint">{{ b.done_chunks }}/{{ b.total_chunks }} 块 · {{ b.chunk_pct }}%<span v-if="b.failed_chunks"> · 失败 {{ b.failed_chunks }}</span></span>
            </div>
            <div class="progress-track" style="height:6px; margin-top:8px"><div class="progress-fill" :style="{ width: b.chunk_pct + '%' }"></div></div>
            <div style="display:flex; gap:6px; flex-wrap:wrap; margin-top:10px">
              <span v-for="s in productStages" :key="s.key" class="tag" :class="b.products[s.key] ? 'done' : ''">
                {{ b.products[s.key] ? '✓' : '○' }} {{ s.label }}
              </span>
            </div>
            <div v-if="b.package_path" class="hint" style="margin-top:8px; word-break:break-all">JSON：{{ b.package_path }}</div>
            <div style="display:flex; gap:8px; margin-top:10px">
              <button class="btn sm" :disabled="!canRetry || retrying" @click="doRetry([b.book_id])">重跑此书</button>
              <button class="btn sm" @click="setBook(b.book_id); $router.push('/products/' + b.book_id)">查看产物</button>
              <button v-if="b.package_path" class="btn sm" @click="api.revealPackage(b.book_id)">打开文件夹</button>
            </div>
          </div>
        </div>

        <div v-if="outputs.length" class="card">
          <h3 class="card-title">本次产物</h3>
          <div v-for="o in outputs" :key="o.book_id" class="fact-item">
            <div class="fact-key">{{ o.title }}</div>
            <div class="hint" style="word-break:break-all">{{ o.path }}</div>
          </div>
        </div>

        <div class="card">
          <h3 class="card-title">事件时间线 <span class="hint">{{ events.length }} 条</span></h3>
          <div class="timeline">
            <div v-if="!events.length" class="hint">等待事件…</div>
            <div v-for="(e, i) in events" :key="e.id || i" class="event" :class="e.level">
              <span class="event-time">{{ fmt(e.ts) }}</span>
              <span class="event-stage">{{ stageLabel(e.stage) }}</span>
              <span class="event-msg">{{ humanizeMessage(e.message) }}</span>
            </div>
          </div>
        </div>
      </div>
      <div v-else class="card empty">选择一个任务查看进度</div>
    </div>
  </div>
</template>
