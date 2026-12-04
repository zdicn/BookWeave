<script setup>
import { ref, watch, onMounted } from 'vue'
import { api } from '../api/client'

const profiles = ref([])
const err = ref('')
const msg = ref('')
const testing = ref(false)
const form = ref({ id: null, name: '', base_url: 'https://api.deepseek.com/v1', api_key: '', model: 'deepseek-chat', priority: 0, enabled: true, retry_count: 3, params: { temperature: 0.3, max_tokens: 131072 } })
const showForm = ref(false)
const testResult = ref(null)
const models = ref([])
const loadingModels = ref(false)
const modelHint = ref('')
const manualModel = ref(false)
let fetchTimer = null

async function load() {
  try {
    profiles.value = await api.profiles()
  } catch (e) {
    err.value = e.message
  }
}

function edit(p) {
  if (p.id < 0) {
    err.value = '本地 config.local.json 里的 Profile 为只读，请在文件中修改'
    return
  }
  form.value = {
    id: p.id < 0 ? null : p.id,
    name: p.name, base_url: p.base_url, api_key: '', model: p.model,
    priority: p.priority || 0, enabled: p.enabled, retry_count: p.retry_count || 3,
    params: { ...(p.params || {}) },
  }
  showForm.value = true
  msg.value = ''
  testResult.value = null
  models.value = []
  modelHint.value = ''
  manualModel.value = true
  fetchModels() // 编辑时用已保存的 Key 自动拉取
}

function reset() {
  form.value = { id: null, name: '', base_url: 'https://api.deepseek.com/v1', api_key: '', model: 'deepseek-chat', priority: 0, enabled: true, retry_count: 3, params: { temperature: 0.3, max_tokens: 131072 } }
  showForm.value = true
  msg.value = ''
  testResult.value = null
  models.value = []
  modelHint.value = '填入 API Key 后自动获取模型，并从接口返回的列表中选择。'
  manualModel.value = true
}

function scheduleFetch() {
  clearTimeout(fetchTimer)
  fetchTimer = setTimeout(fetchModels, 600)
}

async function fetchModels() {
  clearTimeout(fetchTimer)
  if (!form.value.base_url) return
  if (!form.value.api_key && !form.value.id) return
  loadingModels.value = true
  modelHint.value = ''
  try {
    const res = await api.profileModels({
      id: form.value.id,
      base_url: form.value.base_url,
      api_key: form.value.api_key,
    })
    models.value = res.models || []
    // 新建默认选第一个；编辑时保留已有模型，除非它不在列表里。
    if (!form.value.model || (!form.value.id && models.value.length) || (form.value.id && !models.value.includes(form.value.model))) {
      form.value.model = res.default || models.value[0] || form.value.model
    }
    manualModel.value = false
    modelHint.value = `已自动获取 ${models.value.length} 个模型，从列表中选择（当前 ${form.value.model}）`
  } catch (e) {
    models.value = []
    manualModel.value = true
    modelHint.value = `自动获取失败：${e.message}。可手动填写模型名。`
  } finally {
    loadingModels.value = false
  }
}

function useList() {
  manualModel.value = false
  if (models.value.length && !models.value.includes(form.value.model)) {
    form.value.model = models.value[0]
  }
}

function toggleManual() {
  if (manualModel.value) useList()
  else manualModel.value = true
}

watch(() => form.value.base_url, scheduleFetch)
watch(() => form.value.api_key, scheduleFetch)

async function save() {
  err.value = ''
  msg.value = ''
  try {
    const payload = { ...form.value }
    delete payload.id
    if (form.value.id) await api.updateProfile(form.value.id, payload)
    else await api.addProfile(payload)
    msg.value = '已保存'
    showForm.value = false
    await load()
  } catch (e) {
    err.value = e.message
  }
}

async function test() {
  testing.value = true
  err.value = ''
  testResult.value = null
  try {
    testResult.value = await api.testProfile({ id: form.value.id, base_url: form.value.base_url, api_key: form.value.api_key, model: form.value.model })
  } catch (e) {
    err.value = e.message
  } finally {
    testing.value = false
  }
}

async function remove(id) {
  if (id < 0) {
    err.value = '本地 config.local.json 里的 Profile 需在文件中修改'
    return
  }
  try {
    await api.deleteProfile(id)
    await load()
  } catch (e) {
    err.value = e.message
  }
}

onMounted(load)
</script>

<template>
  <div>
    <div class="page-head">
      <div>
        <h1 class="page-title">设置 · BYOK 模型</h1>
        <p class="page-sub">填入你自己的 OpenAI 兼容接口。多个 Profile 按优先级排序，失败自动切换。密钥只保存在本地。</p>
      </div>
      <button class="btn primary" @click="reset">+ 添加 Profile</button>
    </div>

    <div v-if="err" class="alert err">{{ err }}</div>
    <div v-if="msg" class="alert ok">{{ msg }}</div>

    <div v-if="showForm" class="card">
      <h3 class="card-title">{{ form.id ? '编辑 Profile' : '新建 Profile' }}</h3>
      <div class="grid cols-2">
        <label class="field"><span>名称</span><input type="text" v-model="form.name" placeholder="deepseek-main" /></label>
        <label class="field">
          <span>
            模型
            <button type="button" class="btn sm" :disabled="loadingModels" @click="fetchModels">{{ loadingModels ? '获取中…' : '自动获取' }}</button>
            <button v-if="models.length" type="button" class="btn sm" @click="toggleManual">
              {{ manualModel ? '列表选择' : '手动输入' }}
            </button>
          </span>
          <select v-if="models.length && !manualModel" v-model="form.model">
            <option v-for="m in models" :key="m" :value="m">{{ m }}</option>
          </select>
          <input v-else type="text" v-model="form.model" placeholder="填 Key 后自动获取；或手动填写模型名" />
        </label>
      </div>
      <label class="field"><span>Base URL（OpenAI 兼容）</span><input type="text" v-model="form.base_url" /></label>
      <label class="field"><span>API Key {{ form.id ? '（留空表示不修改）' : '' }}</span><input type="password" v-model="form.api_key" /></label>
      <div v-if="modelHint" class="hint" style="margin: 4px 0 12px">{{ modelHint }}</div>
      <div class="grid cols-3">
        <label class="field"><span>优先级（越大越优先）</span><input type="number" v-model.number="form.priority" /></label>
        <label class="field"><span>重试次数</span><input type="number" v-model.number="form.retry_count" /></label>
        <label class="field"><span>状态</span><select v-model="form.enabled"><option :value="true">启用</option><option :value="false">禁用</option></select></label>
      </div>
      <div class="hint" style="margin: 4px 0 12px">params 使用默认值即可：temperature {{ form.params.temperature }}、max_tokens {{ form.params.max_tokens }}。</div>
      <div style="display:flex; gap:8px; justify-content:flex-end">
        <button class="btn" :disabled="testing" @click="test">{{ testing ? '测试中…' : '测试连接' }}</button>
        <button class="btn" @click="showForm = false">取消</button>
        <button class="btn primary" @click="save">保存</button>
      </div>
      <div v-if="testResult" class="alert ok" style="margin-top:12px">连接成功 · {{ testResult.model }} · 回复：{{ testResult.content }} · tokens {{ testResult.tokens }}</div>
    </div>

    <div class="card">
      <h3 class="card-title">已配置 Profile <span class="hint">{{ profiles.length }} 个</span></h3>
      <table>
        <thead><tr><th>名称</th><th>接口</th><th>模型</th><th>密钥</th><th>优先级</th><th>状态</th><th></th></tr></thead>
        <tbody>
          <tr v-for="p in profiles" :key="p.id">
            <td>{{ p.name }}</td>
            <td class="hint">{{ p.base_url }}</td>
            <td>{{ p.model }}</td>
            <td class="hint">{{ p.api_key }}</td>
            <td>{{ p.priority }}</td>
            <td><span class="tag" :class="p.enabled ? 'done' : ''">{{ p.enabled ? '启用' : '禁用' }}</span></td>
            <td style="white-space:nowrap">
              <button class="btn sm" :disabled="p.id < 0" :title="p.id < 0 ? '本地配置只读，请在 config.local.json 中修改' : ''" @click="edit(p)">编辑</button>
              <button class="btn sm danger" @click="remove(p.id)">删除</button>
              <span v-if="p.id < 0" class="hint">本地文件</span>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="!profiles.length" class="empty">未配置 Profile。点击右上角添加，或沿用本地 config.local.json。</div>
    </div>
  </div>
</template>
