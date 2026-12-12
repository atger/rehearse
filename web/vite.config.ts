import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// In development, `npm run dev` serves the UI on :5173 and forwards API calls
// to the Go server on :8080. `npm run build` writes static files to dist/,
// which `make web` copies into the Go binary.
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: { "/api": "http://127.0.0.1:8080" },
  },
});
