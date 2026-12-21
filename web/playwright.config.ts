import { defineConfig } from '@playwright/test';

const baseURL = 'http://127.0.0.1:4173';

export default defineConfig({
	testDir: './test',
	forbidOnly: !!process.env.CI,
	use: {
		baseURL,
		serviceWorkers: 'block',
		launchOptions: { executablePath: process.env.CHROMIUM_PATH }
	},
	projects: [
		{ name: 'desktop', use: { viewport: { width: 1280, height: 800 } } },
		{ name: 'phone', use: { viewport: { width: 320, height: 844 }, isMobile: true, hasTouch: true } }
	],
	webServer: {
		command: 'npm run preview -- --host 127.0.0.1 --port 4173 --strictPort --bypass-lock',
		url: baseURL
	}
});
