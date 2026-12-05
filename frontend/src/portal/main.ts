import { createApp } from 'vue'
import { createPinia } from 'pinia'
import naive from 'naive-ui'
import App from './App.vue'
import router from './router'
import '@/shared/styles.css'

const app = createApp(App)
const pinia = createPinia()
app.use(pinia)
app.use(router)
app.use(naive)

window.addEventListener('xnode:unauthorized', () => {
  const current = router.currentRoute.value
  if (current.name !== 'portal-login') {
    router.replace({ path: '/portal/login', query: { redirect: current.fullPath } })
  }
})

app.mount('#app')
