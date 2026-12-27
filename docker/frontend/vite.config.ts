import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

export default defineConfig({
  plugins: [tailwindcss(), react()],
  envPrefix: 'REACT_APP_',
  build: { outDir: 'build' },
  server: { host: true, port: 3000, allowedHosts: true },
});
