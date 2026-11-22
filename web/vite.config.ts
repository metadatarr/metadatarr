import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vite';

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			// Single-page app: the Go server falls back to index.html for unknown routes.
			adapter: adapter({ fallback: 'index.html' })
		})
	],
	server: {
		// During `npm run dev`, forward API calls to the Go backend.
		proxy: { '/api': 'http://localhost:8787' }
	}
});
