<script setup>
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api/client'
import { appState, loadBooks, setBook } from '../state'

const router = useRouter()
const books = computed(() => appState.books)
const loading = ref(true)
const err = ref('')
const importing = ref(false)
const paths = ref('')
const recursive = ref(false)
const tokens = ref(6000)
const overlap = ref(300)
const showImport = ref(false)
const notice = ref('')
const preview = ref(null)
const previewing = ref(false)
const fileInput = ref(null)
const dirInput = ref(null)

function pathList() {
  return [...new Set(paths.value.split('\n').map((s) => s.trim()).filter(Boolean))]
}

function addPaths(list) {
  const all = pathList()
  for (const p of list || []) {
    const v = String(p).trim()
    if (v && !all.includes(v)) all.push(v)
  }
  paths.value = all.join('\n')
  preview.value = null
}

async function pick(kind) {
  notice.value = ''
  err.value = ''
  const el = kind === 'folder' ? dirInput.value : fileInput.value
  if (el) el.click()
}

async function onPicked(e) {
  const files = Array.from(e.target.files || [])
  e.target.value = ''
  if (!files.length) return
  err.value = ''
  notice.value = `正在上传 ${files.length} 个文件…`
  try {
    const form = new FormData()
    for (const f of files) form.append('files', f, f.name)
    const res = await api.uploadPick(form)
    if (!res.paths?.length) {
      notice.value = '已取消选择'
      return
    }
    addPaths(res.paths)
    notice.value = `已添加 ${res.paths.length} 个文件（请选择「递归子目录」以包含子目录文件）`
    preview.value = null
  } catch (e) {
    err.value = e.message
    notice.value = ''
  }
}

async function doPreview() {
  const list = pathList()
  if (!list.length) return
  previewing.value = true
  err.value = ''
  try {
    preview.value = await api.previewImport({ paths: list, recursive: recursive.value })
  } catch (e) {
    err.value = e.message
  } finally {
    previewing.value = false
  }
}

async function load() {
  loading.value = true
  err.value = ''
  try {
    await loadBooks(api)
  } catch (e) {
    err.value = e.message
  } finally {
    loading.value = false
  }
}

function progress(b) {
  const all = Object.values(b.chunks || {}).reduce((a, n) => a + n, 0)
  const done = b.chunks?.done || 0
  return { pct: all ? Math.round((done / all) * 100) : 0, done, all }
}

const bookQuery = ref('')
const sortBy = ref('updated')
const visibleBooks = computed(() => {
  const q = bookQuery.value.trim().toLowerCase()
  let list = books.value.filter((b) => !q || String(b.title || '').toLowerCase().includes(q))
  list = [...list]
  if (sortBy.value === 'title') list.sort((a, b) => String(a.title).localeCompare(String(b.title), 'zh-CN'))
  else if (sortBy.value === 'chars') list.sort((a, b) => (b.char_count || 0) - (a.char_count || 0))
  else if (sortBy.value === 'progress') list.sort((a, b) => progress(b).pct - progress(a).pct)
  else list.sort((a, b) => new Date(b.updated_at || b.created_at || 0) - new Date(a.updated_at || a.created_at || 0))
  return list
})

async function doImport() {
  const list = pathList()
  if (!list.length) return
  importing.value = true
  err.value = ''
  notice.value = ''
  try {
    const res = await api.importBooks({ paths: list, recursive: recursive.value, tokens: tokens.value, overlap: overlap.value })
    if (res.skipped?.length) {
      err.value = `跳过 ${res.skipped.length} 个文件：` + res.skipped.map((s) => s.path.split(/[\\/]/).pop() + '(' + s.error + ')').join('；')
    } else {
      notice.value = `成功导入 ${res.imported?.length || 0} 本`
    }
    showImport.value = false
    paths.value = ''
    preview.value = null
    await load()
  } catch (e) {
    err.value = e.message
  } finally {
    importing.value = false
  }
}

const resetting = ref(null)
async function doReset(b) {
  if (!window.confirm(`重置《${b.title}》的失败/跳过分块（共 ${(b.chunks.failed || 0) + (b.chunks.skipped || 0)} 块）为待分析？已完成的块和产物会保留。`)) return
  resetting.value = b.id
  err.value = ''
  notice.value = ''
  try {
    const d = await api.resetChunks(b.id)
    notice.value = `已重置 ${d.reset} 个分块，可重新生成任务分析`
    await load()
  } catch (e) {
    err.value = e.message
  } finally {
    resetting.value = null
  }
}

function newTask(b) {
  setBook(b.id)
  router.push({ path: '/tasks/new', query: { book: b.id } })
}

function openProducts(b) {
  setBook(b.id)
  router.push('/products/' + b.id)
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h1 class="page-title">书籍库</h1>
        <p class="page-sub">导入小说（单本 / 多本 / 目录），系统自动识别章节并规划分块。</p>
      </div>
      <button class="btn primary" @click="showImport = !showImport">+ 导入书籍</button>
    </div>

    <div v-if="err" class="alert err">{{ err }}</div>

    <div v-if="showImport" class="card">
      <h3 class="card-title">导入小说</h3>
      <input ref="fileInput" type="file" multiple accept=".txt,.md" style="display:none" @change="onPicked" />
      <input ref="dirInput" type="file" webkitdirectory directory style="display:none" @change="onPicked" />
      <div style="display:flex; gap:8px; flex-wrap:wrap; margin-bottom:10px">
        <button class="btn primary" @click="pick('files')">📄 选择文件</button>
        <button class="btn primary" @click="pick('folder')">📁 选择目录</button>
        <button class="btn" :disabled="!paths.trim()" @click="doPreview">{{ previewing ? '预览中…' : '预览待导入文件' }}</button>
        <button class="btn" :disabled="!paths.trim()" @click="paths = ''; preview = null">清空</button>
      </div>
      <label class="field">
        <span>已选文件（每行一个；也可手动输入本机路径，系统会自动去重）</span>
        <textarea v-model="paths" rows="4" placeholder="点击上方按钮从本机选择文件/目录，或手动粘贴路径，每行一个"></textarea>
      </label>
      <div v-if="notice" class="alert ok">{{ notice }}</div>
      <div v-if="preview" class="hint" style="margin:8px 0; padding:8px 10px; background:var(--panel-2); border:1px solid var(--border); border-radius:8px">
        <b>预览：将导入 {{ preview.count }} 个文件</b>
        <div v-if="preview.count" style="max-height:110px; overflow:auto; margin-top:6px">
          <div v-for="f in preview.files" :key="f" style="white-space:nowrap; overflow:hidden; text-overflow:ellipsis">{{ f }}</div>
        </div>
        <div v-else>未找到 txt/md 文件，请检查路径或切换扫描方式。</div>
      </div>
      <div class="grid cols-3">
        <label class="field"><span>目标 tokens / 块</span><input type="number" v-model.number="tokens" /></label>
        <label class="field"><span>重叠 tokens</span><input type="number" v-model.number="overlap" /></label>
        <label class="field"><span>扫描方式</span><select v-model="recursive" @change="preview = null"><option :value="false">仅目录顶层</option><option :value="true">递归子目录</option></select></label>
      </div>
      <div style="display:flex; gap:8px; justify-content:flex-end">
        <button class="btn" @click="showImport = false">取消</button>
        <button class="btn primary" :disabled="importing || !pathList().length" @click="doImport">{{ importing ? '导入中…' : '开始导入' }}</button>
      </div>
    </div>

    <div class="card">
      <div v-if="!loading && books.length" style="display:flex; gap:8px; flex-wrap:wrap; align-items:center; margin-bottom:12px">
        <input v-model="bookQuery" type="search" placeholder="搜索书名" style="flex:1; min-width:160px" />
        <select v-model="sortBy" style="width:auto; min-width:120px">
          <option value="updated">最近更新</option>
          <option value="title">书名</option>
          <option value="chars">字数</option>
          <option value="progress">进度</option>
        </select>
        <span class="hint">{{ visibleBooks.length }} / {{ books.length }} 本</span>
      </div>
      <div v-if="loading" class="empty">加载中…</div>
      <div v-else-if="!books.length" class="empty">
        <div class="empty-icon">📚</div>
        <div>还没有书籍。点击右上角「导入书籍」开始。</div>
      </div>
      <div v-else>
        <div v-for="b in visibleBooks" :key="b.id" class="book-row">
          <div class="book-icon">📖</div>
          <div class="book-main">
            <div class="book-name">{{ b.title }} <span class="tag">#{{ b.id }}</span></div>
            <div class="book-meta">
              {{ (b.char_count / 10000).toFixed(1) }} 万字 · {{ b.chunk_count }} 块 ·
              事实 {{ Object.values(b.facts || {}).reduce((a, n) => a + n, 0) }} 条 ·
              <span v-for="a in b.artifacts" :key="a" class="tag">{{ a }}</span>
            </div>
            <div class="progress-track"><div class="progress-fill" :style="{ width: progress(b).pct + '%' }"></div></div>
            <div class="hint">{{ progress(b).done }}/{{ progress(b).all }} 块已分析（{{ progress(b).pct }}%）</div>
            <div class="hint" style="margin-top:3px; max-width:520px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap" :title="b.file_path">{{ b.file_path }}</div>
          </div>
          <div class="book-actions">
            <button v-if="b.chunks && (b.chunks.failed || b.chunks.skipped)" class="btn sm" :disabled="resetting === b.id" @click="doReset(b)">
              {{ resetting === b.id ? '重置中…' : '重置失败分块' }}
            </button>
            <button class="btn sm" @click="openProducts(b)">查看产物</button>
            <button class="btn sm primary" @click="newTask(b)">生成任务</button>
          </div>
        </div>
        <div v-if="!visibleBooks.length" class="empty">没有匹配的书名。</div>
      </div>
    </div>
  </div>
</template>
