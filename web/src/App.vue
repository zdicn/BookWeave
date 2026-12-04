<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { streamEvents, api } from './api/client'
import { appState, loadBooks, setBook, setJob, currentBook } from './state'

const router = useRouter()
const route = useRoute()
const connected = ref(false)
const liveEvents = ref([])
let stopStream = null
const book = computed(() => currentBook())

const initialTheme = (() => {
  try { return localStorage.getItem('bookweave.theme') || 'dark' } catch (_) { return 'dark' }
})()
document.documentElement.dataset.theme = initialTheme
const theme = ref(initialTheme)
function toggleTheme() {
  theme.value = theme.value === 'dark' ? 'light' : 'dark'
  document.documentElement.dataset.theme = theme.value
  try { localStorage.setItem('bookweave.theme', theme.value) } catch (_) {}
}

onMounted(async () => {
  api.health().then(() => (connected.value = true)).catch(() => (connected.value = false))
  try {
    await loadBooks(api)
  } catch (_) {}
  stopStream = streamEvents((ev) => {
    liveEvents.value.unshift(ev)
    if (liveEvents.value.length > 50) liveEvents.value.pop()
    if (appState.followRunning) {
      if (ev.job_id) setJob(ev.job_id)
      const bid = ev.data && ev.data.book_id
      if (bid) setBook(bid)
    }
    window.dispatchEvent(new CustomEvent('bw-event', { detail: ev }))
  })
})
onUnmounted(() => stopStream && stopStream())

const nav = [
  { path: '/books', label: '书籍', icon: '📚' },
  { path: '/tasks/new', label: '新建任务', icon: '🚀' },
  { path: '/wizard', label: '人工引导', icon: '🧭' },
  { path: '/progress', label: '进度中心', icon: '📊' },
  { path: '/products', label: '产物', icon: '📄' },
  { path: '/settings', label: '设置', icon: '⚙️' },
]
</script>

<template>
  <div class="app-shell">
    <aside class="sidebar">
      <div class="brand" @click="router.push('/books')">
        <div class="brand-mark">BW</div>
        <div class="brand-text">
          <div class="brand-name">BookWeave</div>
          <div class="brand-sub">小说 → AI 对话游戏</div>
        </div>
      </div>
      <nav class="nav">
        <button v-for="n in nav" :key="n.path" class="nav-item" :title="n.label"
          :class="{ active: route.path.startsWith(n.path) }" @click="router.push(n.path)">
          <span class="nav-icon">{{ n.icon }}</span><span class="nav-label">{{ n.label }}</span>
        </button>
      </nav>
      <div class="sidebar-foot">
        <span class="dot" :class="{ online: connected }"></span>
        <span class="foot-text">{{ connected ? '服务已连接' : '服务未连接' }}</span>
      </div>
    </aside>

    <main class="main">
      <header class="topbar">
        <div class="crumb">{{ route.meta.title || 'BookWeave' }}</div>
        <div class="topbar-right">
          <label v-if="appState.books.length" class="subject-pick">
            <span>当前书</span>
            <select :value="appState.bookId" @change="setBook($event.target.value)">
              <option v-for="b in appState.books" :key="b.id" :value="b.id">{{ b.title }}</option>
            </select>
          </label>
          <label class="subject-pick follow-pick" title="运行中的任务自动切换当前书">
            <input type="checkbox" v-model="appState.followRunning" /> <span class="follow-text">跟随</span>
          </label>
          <button class="theme-toggle" :title="theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'" @click="toggleTheme">
            {{ theme === 'dark' ? '☀️' : '🌙' }}
          </button>
          <button v-if="liveEvents.length" class="badge" title="查看进度中心" @click="router.push('/progress'); liveEvents = []">{{ liveEvents.length }} 条新事件</button>
          <span class="version">v0.1 · API</span>
        </div>
      </header>
      <div class="content">
        <router-view />
      </div>
    </main>
  </div>
</template>
