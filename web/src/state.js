import { reactive, watch } from 'vue'

function readStored() {
  try {
    return JSON.parse(localStorage.getItem('bookweave.state') || '{}')
  } catch (_) {
    return {}
  }
}

const stored = readStored()

// One shared "subject" across every page: which book and which job the UI is
// currently looking at. Running jobs update it automatically; the top bar can
// override it manually.
export const appState = reactive({
  bookId: stored.bookId ? Number(stored.bookId) : null,
  jobId: stored.jobId ? Number(stored.jobId) : null,
  books: [],
  followRunning: stored.followRunning !== false,
})

watch(
  () => [appState.bookId, appState.jobId, appState.followRunning],
  () => {
    try {
      localStorage.setItem(
        'bookweave.state',
        JSON.stringify({
          bookId: appState.bookId,
          jobId: appState.jobId,
          followRunning: appState.followRunning,
        }),
      )
    } catch (_) {}
  },
)

export function setBook(id) {
  if (id != null && id !== '') appState.bookId = Number(id)
}

export function setJob(id) {
  if (id != null && id !== '') appState.jobId = Number(id)
}

export function currentBook() {
  return appState.books.find((b) => b.id === appState.bookId) || null
}

export async function loadBooks(api) {
  appState.books = (await api.books()) || []
  if (appState.bookId && !appState.books.some((b) => b.id === appState.bookId)) {
    appState.bookId = appState.books.length ? appState.books[0].id : null
  }
  if (!appState.bookId && appState.books.length) appState.bookId = appState.books[0].id
  return appState.books
}
