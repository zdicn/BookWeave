const BASE = ''

async function request(path, options = {}) {
  const resp = await fetch(BASE + path, {
    headers: { 'Content-Type': 'application/json', ...(options.headers || {}) },
    ...options,
  })
  if (!resp.ok) {
    let msg = `${resp.status} ${resp.statusText}`
    try {
      const body = await resp.json()
      msg = body.error || msg
    } catch (_) {}
    throw new Error(msg)
  }
  const ct = resp.headers.get('content-type') || ''
  if (ct.includes('application/json')) return resp.json()
  return resp.text()
}

export const api = {
  health: () => request('/api/health'),
  books: () => request('/api/books'),
  book: (id) => request(`/api/books/${id}`),
  chunks: (id) => request(`/api/books/${id}/chunks`),
  resetChunks: (id) => request(`/api/books/${id}/reset-chunks`, { method: 'POST' }),
  facts: (id, kind) => request(`/api/books/${id}/facts${kind ? '?kind=' + kind : ''}`),
  artifacts: (id) => request(`/api/books/${id}/artifacts`),
  artifact: (id, type) => request(`/api/books/${id}/artifacts/${type}`),
  saveArtifact: (id, type, patch) => request(`/api/books/${id}/artifacts/${type}`, { method: 'PUT', body: JSON.stringify(patch) }),
  digest: (id) => request(`/api/books/${id}/digest`),
  packages: (id) => request(`/api/books/${id}/packages`),
  packageJSON: async (id, name) => {
    const url = `/api/books/${id}/package${name ? '?name=' + encodeURIComponent(name) : ''}`
    const resp = await fetch(BASE + url)
    if (!resp.ok) {
      let msg = `${resp.status} ${resp.statusText}`
      try { msg = (await resp.json()).error || msg } catch (_) {}
      throw new Error(msg)
    }
    return resp.text()
  },
  rebuildPackage: (id) => request(`/api/books/${id}/package/rebuild`, { method: 'POST' }),
  revealPackage: (id) => request(`/api/books/${id}/package/reveal`, { method: 'POST' }),
  regenerateProducts: (id) => request(`/api/books/${id}/regenerate-products`, { method: 'POST' }),
  importBooks: (payload) => request('/api/books/import', { method: 'POST', body: JSON.stringify(payload) }),
  previewImport: (payload) => request('/api/books/preview', { method: 'POST', body: JSON.stringify(payload) }),
  pick: (kind) => request('/api/pick', { method: 'POST', body: JSON.stringify({ kind }) }),
  uploadPick: async (form) => {
    const resp = await fetch(BASE + '/api/pick/upload', { method: 'POST', body: form })
    if (!resp.ok) {
      let msg = `${resp.status} ${resp.statusText}`
      try { msg = (await resp.json()).error || msg } catch (_) {}
      throw new Error(msg)
    }
    return resp.json()
  },
  jobs: () => request('/api/jobs'),
  cleanJobs: () => request('/api/jobs/clean', { method: 'POST' }),
  job: (id) => request(`/api/jobs/${id}`),
  events: (id, after = 0) => request(`/api/jobs/${id}/events?after=${after}`),
  submitJob: (payload) => request('/api/jobs', { method: 'POST', body: JSON.stringify(payload) }),
  retryJob: (id, payload = {}) => request(`/api/jobs/${id}/retry`, { method: 'POST', body: JSON.stringify(payload) }),
  pause: (id) => request(`/api/jobs/${id}/pause`, { method: 'POST' }),
  resume: (id) => request(`/api/jobs/${id}/resume`, { method: 'POST' }),
  cancel: (id) => request(`/api/jobs/${id}/cancel`, { method: 'POST' }),
  profiles: () => request('/api/profiles'),
  addProfile: (p) => request('/api/profiles', { method: 'POST', body: JSON.stringify(p) }),
  updateProfile: (id, p) => request(`/api/profiles/${id}`, { method: 'PUT', body: JSON.stringify(p) }),
  deleteProfile: (id) => request(`/api/profiles/${id}`, { method: 'DELETE' }),
  profileModels: (p) => request('/api/profiles/models', { method: 'POST', body: JSON.stringify(p) }),
  testProfile: (p) => request('/api/profiles/test', { method: 'POST', body: JSON.stringify(p) }),
  settings: () => request('/api/settings'),
  saveSettings: (s) => request('/api/settings', { method: 'PUT', body: JSON.stringify(s) }),
}

export function streamEvents(onEvent) {
  const source = new EventSource('/api/events')
  source.addEventListener('progress', (e) => {
    try { onEvent(JSON.parse(e.data)) } catch (_) {}
  })
  return () => source.close()
}

export function packageURL(id, name) {
  return `/api/books/${id}/package${name ? '?name=' + encodeURIComponent(name) : ''}`
}
