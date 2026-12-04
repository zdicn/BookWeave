import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Books from './views/Books.vue'
import NewTask from './views/NewTask.vue'
import ProgressCenter from './views/ProgressCenter.vue'
import Products from './views/Products.vue'
import Wizard from './views/Wizard.vue'
import Settings from './views/Settings.vue'
import './style.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/books' },
    { path: '/books', component: Books, meta: { title: '书籍' } },
    { path: '/tasks/new', component: NewTask, meta: { title: '新建任务' } },
    { path: '/wizard', component: Wizard, meta: { title: '人工引导' } },
    { path: '/progress', component: ProgressCenter, meta: { title: '进度中心' } },
    { path: '/products/:id?', component: Products, meta: { title: '产物' } },
    { path: '/settings', component: Settings, meta: { title: '设置' } },
  ],
})

createApp(App).use(router).mount('#app')
