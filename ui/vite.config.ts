import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:47891',
      '/ws': {
        target: 'ws://127.0.0.1:47891',
        ws: true,
      },
      '/download-agent': 'http://127.0.0.1:47891',
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
});
