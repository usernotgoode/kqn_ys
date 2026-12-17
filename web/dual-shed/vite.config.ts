import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

const proxy = { "/api": { target: "http://127.0.0.1:8001", changeOrigin: false } };

export default defineConfig({
  plugins: [vue()],
  resolve: { dedupe: ["vue"] },
  ssr: { noExternal: ["@ihmeng/touch-ui"] },
  server: {
    host: "127.0.0.1", port: 5173, strictPort: true,
    proxy,
  },
  preview: { proxy },
});
