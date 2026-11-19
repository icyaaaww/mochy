import '@/assets/styles/index.css'
import { createApp } from 'vue'
import { createPinia } from 'pinia'
import MotionLab from './MotionLab.vue'

const app = createApp(MotionLab)
app.use(createPinia())
app.mount('#app')
