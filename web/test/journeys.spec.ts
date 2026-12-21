import { expect, test as base } from '@playwright/test';
import type { BulkJob, Library, Scan } from '../src/lib/api';

// Only local assets go to the preview server. Each journey adds its own API
// handlers after this one so unplanned requests (including writes) fail the test.
const test = base.extend({
	page: async ({ page, baseURL }, use) => {
		const errors: string[] = [];
		page.on('pageerror', (error) => errors.push(error.message));
		await page.route('**/*', (route) => {
			const req = route.request();
			const url = new URL(req.url());
			if (url.origin === baseURL && req.method() === 'GET') {
				switch (url.pathname) {
					case '/api/version': return route.fulfill({ json: { version: 'dev' } });
					case '/api/status': return route.fulfill({ json: { running: 0, review: 0, spent_month: 0, balance: null, scan: null, libraries: [] } });
					case '/api/auth/me': return route.fulfill({ json: { authenticated: true, setup_required: false } });
				}
				if (!url.pathname.startsWith('/api/')) return route.continue();
			}
			errors.push(`Unexpected ${req.method()} ${req.url()}`);
			return route.abort();
		});
		await use(page);
		expect(errors).toEqual([]);
	}
});

test('first visit prompts the owner to sign in', async ({ page }) => {
	await page.route('/api/auth/me', (r) => r.fulfill({ json: { authenticated: false, setup_required: true } }));
	await page.goto('/');
	await expect(page.getByRole('button', { name: 'Sign in with Plex' })).toBeEnabled();
	await expect(page.getByRole('navigation')).toHaveCount(0);
});

test('scan an empty library, then navigate to settings', async ({ page }) => {
	const library: Library = {
		key: '7', title: 'Family films', type: 'movie', language: 'en',
		scanned_at: '2026-01-02T00:00:00Z', counts: { movie: 2 }
	};
	let scan: Scan | null = null;
	const starts: unknown[] = [];
	await page.route('/api/scans/latest', (r) => r.fulfill({ json: { scan } }));
	await page.route('/api/scans', (r) => {
		expect(r.request().method()).toBe('POST');
		starts.push(r.request().postDataJSON());
		scan = {
			id: 1, library_key: '', status: 'running', phase: 'plex',
			done: 1, total: 2, started_at: '2026-01-01T23:59:00Z'
		};
		return r.fulfill({ status: 202, json: { scan } });
	});
	await page.route('/api/libraries', (r) =>
		r.fulfill({ json: { libraries: scan?.status === 'completed' ? [library] : [] } }));
	await page.route('/api/logos?*', (r) => r.fulfill({ json: {
		counts: { in_language: 0, other_language: 0, none_on_tmdb: 0, not_linked: 0 }
	} }));
	await page.route('/api/settings', (r) => r.fulfill({ json: { settings: [] } }));
	await page.route('/api/checks', (r) => r.fulfill({ json: { checks: [] } }));
	await page.route('/api/webhooks/plex', (r) => r.fulfill({ json: { path: '/test' } }));

	await page.goto('/');
	await expect(page.getByText('No library scanned yet', { exact: false })).toBeVisible();
	const start = page.getByRole('button', { name: 'Scan all' });
	await start.click();
	await expect(start).toBeDisabled();
	await expect(page.getByText('1 / 2', { exact: true })).toBeVisible();

	// Keep the response running until the UI has rendered progress, independent of CPU speed.
	Object.assign(scan!, { status: 'completed', done: 2 });
	await expect(page.getByRole('link', { name: library.title })).toHaveAttribute('href', '/libraries/7');
	await expect(start).toBeEnabled();
	expect(starts).toEqual([{ library_key: '' }]);

	const settings = page.getByRole('link', { name: 'Settings', exact: true });
	await settings.click();
	await expect(settings).toHaveAttribute('aria-current', 'page');
	await expect(page.getByRole('heading', { name: 'Settings', exact: true })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Save token' })).toBeDisabled();
});

test('bulk review only submits checked rows after confirmation', async ({ page }) => {
	const job: BulkJob = {
		id: 42, action: 'match', state: 'ready', cost: 0,
		items: [
			{ rating_key: '101', title: 'North', status: 'ready' },
			{ rating_key: '102', title: 'South', status: 'ready' }
		]
	};
	const writes: unknown[] = [];
	await page.route('/api/bulk', (r) => r.fulfill({ json: { job } }));
	await page.route('/api/bulk/apply', (r) => {
		expect(r.request().method()).toBe('POST');
		writes.push(r.request().postDataJSON());
		job.state = 'done';
		job.items[0].status = 'applied';
		return r.fulfill({ json: { job } });
	});
	await page.goto('/bulk');
	await page.getByRole('checkbox', { name: 'Apply South' }).uncheck();
	const review = page.getByRole('button', { name: 'Write 1 change to Plex' });
	await review.click();
	const dialog = page.getByRole('dialog', { name: 'Write 1 change to Plex?' });
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(dialog).toBeHidden();
	expect(writes).toEqual([]);

	await review.click();
	await dialog.getByRole('button', { name: 'Write to Plex' }).click();
	await expect(page.getByText('✓ Applied', { exact: true })).toBeVisible();
	expect(writes).toEqual([{ id: 42, keys: ['101'] }]);
});

test('settings preserve unrelated drafts and recover from a failed save', async ({ page }) => {
	const updates: unknown[] = [];
	await page.route('/api/settings', (r) => {
		if (r.request().method() === 'PUT') {
			updates.push(r.request().postDataJSON());
			if (updates.length === 2) return r.fulfill({ status: 503, json: { error: 'Try again' } });
		}
		return r.fulfill({ json: { settings: [{ key: 'log_level', value: updates.length ? 'debug' : 'info' }] } });
	});
	await page.route('/api/checks', (r) => r.fulfill({ json: { checks: [] } }));
	await page.route('/api/webhooks/plex', (r) => r.fulfill({ json: { path: '/test' } }));
	await page.goto('/settings');
	const nav = page.getByRole('navigation', { name: 'Main', exact: true });
	await expect(nav.getByRole('link')).toHaveCount(5);
	for (const link of await nav.getByRole('link').all()) await expect(link).toBeInViewport({ ratio: 0.99 });
	const token = page.locator('#tmdb-token');
	await token.fill('synthetic-draft');
	await page.getByRole('link', { name: 'Administration' }).click();
	await page.locator('#log-level').selectOption('debug');
	await page.locator('section').filter({ has: page.locator('#log-level') })
		.getByRole('button', { name: 'Save', exact: true }).click();
	await expect(page.getByText('Log level saved.')).toBeVisible();
	await expect(token).toHaveValue('synthetic-draft');
	const save = page.getByRole('button', { name: 'Save token' });
	await save.click();
	await expect(page.getByRole('alert')).toContainText('Try again');
	await expect(token).toHaveValue('synthetic-draft');
	await save.click();
	await expect(token).toHaveValue('');
	await expect(page.getByText('TMDB token saved.')).toBeVisible();
	expect(updates).toEqual([{ log_level: 'debug' }, { tmdb_token: 'synthetic-draft' }, { tmdb_token: 'synthetic-draft' }]);
});

test('a failed scan poll keeps progress and recovers without another start', async ({ page }) => {
	let reads = 0;
	await page.route('/api/scans/latest', (r) => {
		reads++;
		if (reads === 2) return r.fulfill({ status: 503, json: { error: 'Unavailable' } });
		return r.fulfill({ json: { scan: {
			status: 'running', phase: 'plex', done: reads === 1 ? 1 : 2, total: 3
		} } });
	});
	await page.goto('/');
	await expect(page.getByText('1 / 3', { exact: true })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Refresh status' })).toBeVisible();
	await expect(page.getByText('1 / 3', { exact: true })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Scan all' })).toBeDisabled();
	await expect(page.getByText('2 / 3', { exact: true })).toBeVisible({ timeout: 10000 });
	await expect(page.getByRole('button', { name: 'Refresh status' })).toHaveCount(0);
});

test('a long list keeps its place on Back, inside the frame', async ({ page }) => {
	const library: Library = { key: '7', title: 'Family films', type: 'movie', language: 'en', scanned_at: '2026-01-02T00:00:00Z', counts: { movie: 60 } };
	await page.route('/api/status', (r) => r.fulfill({ json: {
		running: 2, review: 3, spent_month: 0.5, balance: 7.5, scan: null, libraries: [{ key: '7', title: library.title, type: 'movie', count: 60 }]
	} }));
	await page.route('/api/libraries', (r) => r.fulfill({ json: { libraries: [library] } }));
	await page.route('/api/libraries/7/summary', (r) => r.fulfill({ json: { summary: {
		library_language: 'en', target_language: '', effective_language: 'en', links: {}, average_score: 50, scored: 60, failing: {}, types: {}
	} } }));
	await page.route('/api/checks', (r) => r.fulfill({ json: { checks: [] } }));
	await page.route('/api/items?*', async (r) => {
		await new Promise((done) => setTimeout(done, 200)); // slower than the page itself
		return r.fulfill({ json: { total: 60, items: Array.from({ length: 60 }, (_, i) => ({
			rating_key: String(i), type: 'movie', title: `Film ${i}`, year: 2000, library_key: '7', scanned_at: '', score: 50, failing: [], results: {},
			link: { status: 'pending', source: '' }
		})) } });
	});
	await page.route('/api/items/*/image/**', (r) => r.fulfill({ status: 404, body: '' }));
	await page.route('/api/jobs*', (r) => r.fulfill({ json: { jobs: [], others: [], plans: [], running: 2, spent_month: 0.5, balance: 7.5 } }));

	await page.goto('/libraries/7');
	const nav = page.getByRole('navigation', { name: 'Main', exact: true });
	await expect(nav.getByRole('link', { name: /Review/ })).toContainText('3');
	await expect(page.getByText('Film 59').filter({ visible: true })).toBeVisible();
	const scroller = page.locator('[data-scroll]');
	await scroller.evaluate((e) => e.scrollTo(0, 900));
	await nav.getByRole('link', { name: /Jobs/ }).click();
	await expect(page.getByRole('heading', { name: 'Jobs', exact: true })).toBeVisible();
	expect(await scroller.evaluate((e) => e.scrollTop)).toBe(0);
	await page.goBack();
	await expect(page.getByText('Film 59').filter({ visible: true })).toBeVisible();
	await expect.poll(() => scroller.evaluate((e) => e.scrollTop)).toBe(900);
	// The frame never scrolls sideways.
	expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
});
