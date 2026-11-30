import { defineConfig } from 'vite';
import vue from '@vitejs/plugin-vue';
import routes from './routes.json' with { type: 'json' };

const defBackendUrl = 'http://127.0.0.1:8080';

export default defineConfig({
  plugins: [vue()],
  server: {
    proxy: { [routes.api.prefix]: { target: process.env.DPICH_WEB_BACKEND_URL || defBackendUrl, ws: true } },
  },
});
