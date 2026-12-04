<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import { api, packageURL } from '../api/client'
import { appState, loadBooks, setBook, setJob } from '../state'
import BriefView from '../components/BriefView.vue'
import { kindLabel, statusLabel } from '../labels'

const route = useRoute()
const books = computed(() => appState.books)
const bookID = computed({
  get: () => appState.bookId,
  set: (v) => setBook(v),
})
const tabs = ['brief', 'prompt', 'worldbook', 'landing', 'facts', 'json']
const active = ref('prompt')
const content = ref('')
const facts = ref([])
const factKind = ref('')
const err = ref('')
const saving = ref(false)
const msg = ref('')
const pkgDir = ref('')
const pkgs = ref([])
const pkgErr = ref('')
const rebuilding = ref(false)

const isFacts = computed(() => active.value === 'facts')
const isBrief = computed(() => active.value === 'brief')
const isWorldbook = computed(() => active.value === 'worldbook')
const isJSON = computed(() => active.value === 'json')
const selectedPkg = ref('')
const briefObj = ref(null)
const regenerating = ref(false)
const copied = ref(false)
const briefEdit = ref(false)
let regenTimer = null

function stopRegenPoll() {
  if (regenTimer) clearInterval(regenTimer)
  regenTimer = null
}

watch([bookID, active, factKind, selectedPkg], () => {
  briefEdit.value = false
  if (bookID.value) {
    loadContent()
    loadPackages()
  }
}, { immediate: false })

onMounted(async () => {
  try {
    await loadBooks(api)
    if (route.params.id) setBook(route.params.id)
    if (!bookID.value && books.value.length) setBook(books.value[0].id)
    if (route.query.tab) active.value = String(route.query.tab)
    await Promise.all([loadContent(), loadPackages()])
  } catch (e) {
    err.value = e.message
  }
})
onUnmounted(stopRegenPoll)

async function loadContent() {
  msg.value = ''
  err.value = ''
  try {
    if (isFacts.value) {
      facts.value = await api.facts(bookID.value, factKind.value || undefined)
    } else if (isJSON.value) {
      const raw = await api.packageJSON(bookID.value, selectedPkg.value || undefined)
      try { content.value = JSON.stringify(JSON.parse(raw), null, 2) } catch (_) { content.value = raw }
    } else {
      const a = await api.artifact(bookID.value, active.value)
      if (isBrief.value) briefObj.value = a.payload || null
      content.value = a.payload_text || (a.payload ? JSON.stringify(a.payload, null, 2) : '')
    }
  } catch (e) {
    content.value = ''
    err.value = e.message
  }
}

async function loadPackages() {
  if (!bookID.value) return
  pkgErr.value = ''
  try {
    const res = await api.packages(bookID.value)
    pkgDir.value = res.dir || ''
    pkgs.value = res.packages || []
    // 切换书籍后，旧的选中文件名不属于当前书，会请求到不存在的文件。
    const stillThere = pkgs.value.some(p => p.name === selectedPkg.value)
    if (!stillThere) {
      selectedPkg.value = pkgs.value.length ? (pkgs.value.find(p => p.is_latest) || pkgs.value[0]).name : ''
    }
  } catch (e) {
    pkgDir.value = ''
    pkgs.value = []
    pkgErr.value = e.message
  }
}

async function rebuild() {
  if (!bookID.value) return
  rebuilding.value = true
  err.value = ''
  msg.value = ''
  try {
    await api.rebuildPackage(bookID.value)
    msg.value = '已按当前产物重新组装 JSON'
    await loadPackages()
  } catch (e) {
    err.value = e.message
  } finally {
    rebuilding.value = false
  }
}

async function reveal() {
  if (!bookID.value) return
  err.value = ''
  try {
    await api.revealPackage(bookID.value)
  } catch (e) {
    err.value = e.message
  }
}

function fmtSize(n) {
  if (!n && n !== 0) return ''
  if (n < 1024) return n + ' B'
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB'
  return (n / 1024 / 1024).toFixed(2) + ' MB'
}

function fmtTime(s) {
  if (!s) return ''
  const d = new Date(s)
  return isNaN(d.getTime()) ? s : d.toLocaleString('zh-CN', { hour12: false })
}

async function saveBrief() {
  let parsed
  try {
    parsed = JSON.parse(content.value)
  } catch (e) {
    err.value = '设定卡 JSON 格式错误：' + e.message
    return
  }
  saving.value = true
  err.value = ''
  msg.value = ''
  try {
    await api.saveArtifact(bookID.value, 'brief', { payload: parsed })
    briefObj.value = parsed
    content.value = JSON.stringify(parsed, null, 2)
    msg.value = '设定卡已保存；可点「按当前设定卡重生成产物」'
  } catch (e) {
    err.value = e.message
  } finally {
    saving.value = false
  }
}

async function selectDirection(d) {
  const name = typeof d === 'string' ? d : d.name
  if (!briefObj.value || !name) return
  briefObj.value.selected_direction = name
  content.value = JSON.stringify(briefObj.value, null, 2)
  await saveBrief()
}

async function autoDirection() {
  if (!briefObj.value) return
  briefObj.value.selected_direction = ''
  content.value = JSON.stringify(briefObj.value, null, 2)
  await saveBrief()
}

async function selectRole(name) {
  if (!briefObj.value || !name) return
  briefObj.value.selected_role = name
  content.value = JSON.stringify(briefObj.value, null, 2)
  await saveBrief()
}

async function autoRole() {
  if (!briefObj.value) return
  briefObj.value.selected_role = ''
  briefObj.value.custom_role_idea = ''
  content.value = JSON.stringify(briefObj.value, null, 2)
  await saveBrief()
}

async function customRole(idea) {
  if (!briefObj.value || !idea) return
  briefObj.value.selected_role = '玩家自定义'
  briefObj.value.custom_role_idea = idea
  content.value = JSON.stringify(briefObj.value, null, 2)
  await saveBrief()
}

async function toggleMemory(enabled) {
  if (!briefObj.value) return
  briefObj.value.memory_module = !!enabled
  content.value = JSON.stringify(briefObj.value, null, 2)
  await saveBrief()
}

async function toggleEncyclopedia(enabled) {
  if (!briefObj.value) return
  briefObj.value.encyclopedia_module = !!enabled
  content.value = JSON.stringify(briefObj.value, null, 2)
  await saveBrief()
}

async function regenerate() {
  if (!bookID.value) return
  regenerating.value = true
  err.value = ''
  msg.value = ''
  try {
    const job = await api.regenerateProducts(bookID.value)
    setJob(job.id)
    msg.value = `已提交重生成任务 #${job.id}，完成后自动刷新`
    stopRegenPoll()
    regenTimer = setInterval(async () => {
      try {
        const d = await api.job(job.id)
        if (!['running', 'queued', 'paused'].includes(d.job.status)) {
          stopRegenPoll()
          regenerating.value = false
          msg.value = `重生成结束：${statusLabel(d.job.status)}`
          await Promise.all([loadContent(), loadPackages()])
        }
      } catch (_) {}
    }, 2500)
  } catch (e) {
    err.value = e.message
    regenerating.value = false
  }
}

async function save() {
  if (isFacts.value) return
  if (isBrief.value) return saveBrief()
  if (isWorldbook.value) {
    let parsed
    try {
      parsed = JSON.parse(content.value)
    } catch (e) {
      err.value = '世界书 JSON 格式错误：' + e.message
      return
    }
    if (!Array.isArray(parsed.entries)) {
      err.value = '世界书 JSON 必须包含 entries 数组'
      return
    }
    saving.value = true
    err.value = ''
    msg.value = ''
    try {
      await api.saveArtifact(bookID.value, 'worldbook', { payload: parsed })
      msg.value = '世界书已保存；打包 JSON 会按此版本生成'
    } catch (e) {
      err.value = e.message
    } finally {
      saving.value = false
    }
    return
  }
  saving.value = true
  err.value = ''
  msg.value = ''
  try {
    await api.saveArtifact(bookID.value, active.value, { payload_text: content.value })
    msg.value = '已保存（重新生成产物时可能被覆盖）'
  } catch (e) {
    err.value = e.message
  } finally {
    saving.value = false
  }
}

async function copyContent() {
  if (!content.value) return
  try {
    await navigator.clipboard.writeText(content.value)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch (e) {
    err.value = '复制失败：' + e.message
  }
}

function previewLanding() {
  if (active.value !== 'landing' || !content.value) return
  const blob = new Blob([content.value], { type: 'text/html' })
  window.open(URL.createObjectURL(blob), '_blank')
}
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h1 class="page-title">产物中心</h1>
        <p class="page-sub">查看并编辑设定卡、核心提示词、世界书、引导页与事实库。</p>
      </div>
      <div style="display:flex; gap:8px; align-items:center">
        <select v-model.number="bookID" style="width:auto; min-width:160px">
          <option v-for="b in books" :key="b.id" :value="b.id">{{ b.title }}</option>
        </select>
        <button v-if="bookID" class="btn" :disabled="rebuilding" @click="rebuild">{{ rebuilding ? '组装中…' : '重新组装 JSON' }}</button>
        <a v-if="bookID" class="btn primary" :href="packageURL(bookID)" target="_blank">下载最新 JSON</a>
      </div>
    </div>

    <div v-if="err" class="alert err">{{ err }}</div>
    <div v-if="msg" class="alert ok">{{ msg }}</div>

    <div v-if="bookID" class="card">
      <h3 class="card-title">风月 JSON <span class="hint">{{ pkgs.length }} 个版本</span></h3>
      <div class="hint">保存位置：{{ pkgDir || '尚未生成' }}</div>
      <div v-if="pkgErr" class="hint" style="color:var(--err)">{{ pkgErr }}</div>
      <div style="display:flex; gap:8px; margin-top:10px">
        <button class="btn" :disabled="!pkgDir" @click="reveal">打开文件夹</button>
        <button class="btn" @click="loadPackages">刷新列表</button>
      </div>
      <div v-if="pkgs.length" style="margin-top:12px">
        <div v-for="p in pkgs" :key="p.name" class="fact-item" style="display:flex; align-items:center; gap:12px">
          <div style="flex:1; min-width:0">
            <div class="fact-key">{{ p.name }} <span v-if="p.is_latest" class="tag done">最新</span></div>
            <div class="hint">{{ fmtTime(p.modified) }} · {{ fmtSize(p.size) }}</div>
          </div>
          <a class="btn sm" :href="packageURL(bookID, p.name)" target="_blank">下载</a>
        </div>
      </div>
      <div v-else class="empty" style="margin-top:12px">还没有生成 JSON。任务完成后会自动生成，或点上方「重新组装 JSON」。</div>
    </div>

    <div class="card">
      <div class="tabs">
        <button v-for="t in tabs" :key="t" class="tab" :class="{ active: active === t }" @click="active = t">
          {{ ({ brief: '设定卡', prompt: '核心提示词', worldbook: '世界书', landing: '引导页', facts: '事实库', json: 'JSON' })[t] }}
        </button>
      </div>

      <div v-if="isJSON" style="margin-bottom:12px; display:flex; gap:8px; align-items:center">
        <span class="hint">版本：</span>
        <select v-model="selectedPkg" style="width:auto; min-width:220px">
          <option v-for="p in pkgs" :key="p.name" :value="p.name">{{ p.name }}{{ p.is_latest ? '（最新）' : '' }}</option>
        </select>
        <span class="hint">只读预览；下载请用上方按钮。</span>
      </div>

      <div v-if="isFacts" style="margin-bottom:12px; display:flex; gap:8px; align-items:center">
        <span class="hint">筛选：</span>
        <select v-model="factKind" style="width:auto">
          <option value="">全部</option>
          <option value="character">人物</option>
          <option value="relation">关系</option>
          <option value="event">事件</option>
          <option value="setting">设定</option>
          <option value="special">特殊设定</option>
        </select>
        <span class="hint">{{ facts.length }} 条</span>
      </div>

      <div v-if="isFacts">
        <div v-if="!facts.length" class="hint">暂无事实。</div>
        <div v-for="f in facts" :key="f.id" class="fact-item">
          <div class="fact-key">{{ f.canonical_key }} <span class="tag">{{ kindLabel(f.kind) }}</span> <span class="hint">置信度 {{ f.confidence }}</span></div>
          <div class="fact-payload">{{ JSON.stringify(f.payload, null, 2) }}</div>
        </div>
      </div>

      <div v-else>
        <div v-if="!content" class="empty">该产物尚未生成。</div>
        <template v-else>
          <template v-if="isBrief">
            <BriefView v-if="!briefEdit" :brief="briefObj" selectable
              @select-direction="selectDirection" @auto-direction="autoDirection"
              @select-role="selectRole" @auto-role="autoRole" @custom-role="customRole"
              @toggle-memory="toggleMemory" @toggle-encyclopedia="toggleEncyclopedia" />
            <textarea v-else v-model="content" class="pre" style="width:100%; min-height:480px"></textarea>
          </template>
          <template v-else>
            <div v-if="isWorldbook" class="hint" style="margin-bottom:8px">世界书为结构化 JSON，可直接编辑；保存后按此内容重新打包。必须保留 entries 数组。</div>
            <textarea v-model="content" class="pre" :readonly="isJSON" style="width:100%; min-height:480px"></textarea>
          </template>
          <div style="display:flex; gap:8px; justify-content:flex-end; margin-top:12px; flex-wrap:wrap">
            <button v-if="!isBrief" class="btn" @click="copyContent">{{ copied ? '已复制' : '复制内容' }}</button>
            <button v-if="active === 'landing'" class="btn" @click="previewLanding">预览引导页</button>
            <button v-if="isBrief" class="btn" @click="briefEdit = !briefEdit">{{ briefEdit ? '完成编辑' : '编辑 JSON' }}</button>
            <button v-if="isBrief" class="btn" :disabled="regenerating" @click="regenerate">{{ regenerating ? '生成中…' : '按当前设定卡重生成产物' }}</button>
            <button v-if="(!isBrief || briefEdit) && !isJSON" class="btn primary" :disabled="saving" @click="save">{{ saving ? '保存中…' : (isBrief ? '保存设定卡' : '保存修改') }}</button>
          </div>
        </template>
      </div>
    </div>
  </div>
</template>
