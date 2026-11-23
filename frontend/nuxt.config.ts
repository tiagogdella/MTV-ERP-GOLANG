import tailwindcss from '@tailwindcss/vite'
import Aura from '@primeuix/themes/aura'

// https://nuxt.com/docs/api/configuration/nuxt-config
export default defineNuxtConfig({
  compatibilityDate: '2025-07-15',
  devtools: { enabled: true },
  ssr: false,
  runtimeConfig: {
    public: {
      // Gravado no build (SPA estática). Produção usa o default; o compose local
      // passa NUXT_PUBLIC_API_BASE=http://localhost:8080/api/v1.
      apiBase: process.env.NUXT_PUBLIC_API_BASE || 'http://api.192.168.1.44.nip.io/api/v1',
    },
  },
  css: ['~/assets/css/main.css'],
  vite: {
    plugins: [tailwindcss()],
  },
  modules: ['@primevue/nuxt-module', '@pinia/nuxt'],
  primevue: {
    options: {
      theme: {
        preset: Aura,
        options: { darkModeSelector: '.app-dark' },
      },
    },
  },
})
