import { expect, test as base } from '@playwright/test';
import type { AIJob, BulkJob, ItemDetail, Library, ListItem, Scan } from '../src/lib/api';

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
					case '/api/jobs': return route.fulfill({ json: { jobs: [], others: [], plans: [], running: 0, spent_month: 0, balance: null } });
					case '/api/status': return route.fulfill({ json: { running: 0, review: 0, spent_month: 0, balance: null, scan: null, libraries: [] } });
					case '/api/auth/me': return route.fulfill({ json: { authenticated: true, setup_required: false } });
					case '/api/hardlinks': return route.fulfill({ json: { active: false, checking: false, folders: [], unlinked: 0 } });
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

const item = (x: Partial<ListItem>): ListItem => ({
	rating_key: '1', library_key: '7', type: 'movie', title: 'Film', year: 2000, scanned_at: '2026-01-02T00:00:00Z',
	added_at: 0, updated_at: 0, link: 'linked', score: 50, failing: [], ...x
});

test('first visit prompts the owner to sign in', async ({ page }) => {
	await page.route('/api/auth/me', (r) => r.fulfill({ json: { authenticated: false, setup_required: true } }));
	await page.goto('/');
	await expect(page.getByRole('button', { name: 'Sign in with Plex' })).toBeEnabled();
	await expect(page.getByRole('navigation')).toHaveCount(0);
});

test('scan an empty library, then navigate to settings', async ({ page }) => {
	const library: Library = {
		key: '7', title: 'Family films', type: 'movie', language: 'en', target_language: '', effective_language: 'en',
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
	await page.route('/api/items', (r) => r.fulfill({ json: { items: [] } }));
	await page.route('/api/subtitles', (r) => r.fulfill({ json: { items: [], threshold: 80, measuring: [] } }));
	await page.route('/api/subtitles/check', (r) => r.fulfill({ json: { checks_min: 85 } }));
	await page.route('/api/ai/presets', (r) => r.fulfill({ json: { presets: [] } }));
	await page.route('/api/settings', (r) => r.fulfill({ json: { settings: [] } }));
	await page.route('/api/checks', (r) => r.fulfill({ json: { checks: [] } }));
	await page.route('/api/webhooks/plex', (r) => r.fulfill({ json: { path: '/test' } }));

	await page.goto('/');
	await expect(page.getByText('No library read yet')).toBeVisible();
	const start = page.getByRole('button', { name: 'Scan all libraries' });
	await start.click();
	await expect(start).toBeDisabled();
	await expect(page.getByText('1 / 2', { exact: true })).toBeVisible();

	// Keep the response running until the UI has rendered progress, independent of CPU speed.
	Object.assign(scan!, { status: 'completed', done: 2 });
	await expect(page.getByRole('main').getByRole('link', { name: library.title })).toHaveAttribute('href', '/library?view=all&library=7');
	await expect(start).toBeEnabled();
	expect(starts).toEqual([{ library_key: '' }]);

	const settings = page.getByRole('link', { name: 'Settings', exact: true });
	await settings.click();
	await expect(settings).toHaveAttribute('aria-current', 'page');
	await expect(page.getByRole('heading', { name: 'Settings', exact: true })).toBeVisible();
});

test('many logos at once: doubtful ones start unticked, only ticked ones are written', async ({ page }) => {
	const job: BulkJob = {
		id: 42, action: 'logo', state: 'ready', cost: 0,
		items: [
			{ rating_key: '101', title: 'North', status: 'ready', lang: 'fr' },
			{ rating_key: '102', title: 'South', status: 'ready', lang: 'fr' },
			{ rating_key: '103', title: 'East', status: 'ready', lang: 'en', doubt: 'language' },
			{ rating_key: '104', title: 'West', status: 'skipped', reason: 'no logo found' }
		]
	};
	const writes: unknown[] = [];
	await page.route('/api/bulk', (r) => r.fulfill({ json: { job } }));
	await page.route('/api/bulk/apply', (r) => {
		writes.push(r.request().postDataJSON());
		job.state = 'done';
		job.items[0].status = 'applied';
		return r.fulfill({ json: { job } });
	});
	await page.goto('/bulk');
	await expect(page).toHaveURL('/review/batch');
	await expect(page.getByRole('checkbox', { name: 'East' })).not.toBeChecked();
	await page.getByRole('checkbox', { name: 'South' }).uncheck();
	await page.reload(); // the ticks are kept
	await page.getByRole('button', { name: 'Write 1 logo to Plex' }).click();
	await expect(page.getByRole('heading', { name: '1 logo written to Plex' })).toBeVisible();
	expect(writes).toEqual([{ id: 42, keys: ['101'] }]);
});

test('Review: correct a doubtful line, write the subtitle, then the next one opens', async ({ page, isMobile }) => {
	const row = (key: string, title: string) => ({
		rating_key: key, type: 'movie', title, year: 2000, library_key: '7', library_title: 'Films', lang: 'fr', has_lang: false,
		audio: ['en'], embedded: ['en'], external: [], source: '', scanned_at: '', check: null, state: 'ready',
		work: { kind: 'download', status: 'ready', draft_id: `d${key}`, score: 98, ai_score: -1, created_at: `2026-01-0${key}T00:00:00Z` }
	});
	const calls: string[] = [];
	const cue = (text: string) => ({ start: 1000, end: 2000, text });
	let text = 'Bonjour bonjour';
	const draft = () => ({
		draft: { id: 'd1', source: 'upload', reference_id: 0, reference: [cue('Hello')], raw: [cue(text)], cues: [cue(text)], ai_mismatches: [], ai_score: -1 },
		analysis: { score: 98, cues: [] }, fit_label: '+0.0 s', threshold: 80, poor: false,
		rows: [{ start: 1000, end: 2000, refs: [0], cues: [0], issues: text === 'Salut' ? [] : ['speed'], doubt: text !== 'Salut' }]
	});
	await page.route('/api/bulk', (r) => r.fulfill({ json: { job: null } }));
	await page.route('/api/subtitles/check', (r) => r.fulfill({ json: { checks_min: 85 } }));
	await page.route('/api/subtitles', (r) => r.fulfill({ json: { items: [row('2', 'South'), row('1', 'North')] } }));
	await page.route('/api/subtitles/batch', (r) => r.fulfill({ json: { batch: { items: [] } } }));
	await page.route('/api/items/**', (r) => {
		const path = new URL(r.request().url()).pathname, method = r.request().method();
		if (path.includes('/image/')) return r.fulfill({ status: 404 });
		if (path.endsWith('/fix')) return r.fulfill({ json: { offered: false } });
		if (path.endsWith('/subtitles')) return r.fulfill({ json: { streams: [], versions: [] } });
		if (method !== 'GET' && !path.endsWith('/clip')) calls.push(`${method} ${path}`);
		if (method === 'PATCH') text = r.request().postDataJSON().cues[0].text;
		return r.fulfill({ json: draft() });
	});
	await page.goto('/subtitles/review');
	if (isMobile) await page.getByRole('link', { name: /North/ }).click(); // a phone shows the list first
	await expect(page.getByRole('heading', { name: /North/ })).toBeVisible(); // the oldest first
	await expect(page.getByText('1 line looks doubtful.')).toBeVisible();
	// "Watch" opens the editor on that line, and Back returns to the same place.
	await page.route('/api/ai/status', (r) => r.fulfill({ json: { configured: false } }));
	await page.getByRole('tab', { name: 'All lines 1' }).click();
	await page.getByRole('button', { name: 'Watch 00:00:01' }).click();
	await expect(page).toHaveURL(/\/items\/1\/subtitles\/fr\?draft=d1&line=0/);
	await expect(page.getByRole('heading', { name: /French subtitle/ })).toBeVisible();
	await page.getByRole('link', { name: /^Back to/ }).click();
	await expect(page.getByRole('tab', { name: 'All lines 1' })).toHaveAttribute('aria-selected', 'true');
	await page.getByLabel('French line at 00:00:01').fill('Salut');
	await page.getByRole('button', { name: 'Write to Plex' }).click();
	await expect(page.getByRole('heading', { name: /South/ })).toBeVisible();
	await expect(page.getByText('North: written to Plex.')).toBeVisible();
	expect(calls).toEqual(['PATCH /api/items/1/subtitles/drafts/d1', 'POST /api/items/1/subtitles/drafts/d1/save']);
});

test('Settings: find one, save it by itself, set up a service and recover from a failed save', async ({ page }) => {
	const updates: unknown[] = [];
	const saved = new Set<string>();
	await page.route('/api/settings', (r) => {
		if (r.request().method() === 'PUT') {
			const change = r.request().postDataJSON();
			updates.push(change);
			if (updates.length === 2) return r.fulfill({ status: 503, json: { error: 'Try again' } });
			for (const k of Object.keys(change)) saved.add(k);
		}
		return r.fulfill({ json: { settings: [
			{ key: 'log_level', value: saved.has('log_level') ? 'debug' : 'info' },
			{ key: 'tmdb_token', secret: true, value: null, is_set: saved.has('tmdb_token'), source: saved.has('tmdb_token') ? 'db' : 'default' }
		] } });
	});
	await page.route('/api/tmdb/test', (r) => r.fulfill({ json: { ok: true } }));
	await page.route('/api/webhooks/plex', (r) => r.fulfill({ json: { path: '/test', queued: 0 } }));
	await page.route('/api/checks', (r) => r.fulfill({ json: { checks: [] } }));
	await page.route('/api/ai/presets', (r) => r.fulfill({ json: { presets: [] } }));
	await page.goto('/settings');
	const nav = page.getByRole('navigation', { name: 'Main', exact: true });
	await expect(nav.getByRole('link')).toHaveCount(5);
	for (const link of await nav.getByRole('link').all()) await expect(link).toBeInViewport({ ratio: 0.99 });

	// A choice saves by itself.
	await page.getByRole('searchbox', { name: 'Find a setting' }).fill('debug');
	await page.getByRole('link', { name: 'Log level', exact: true }).click();
	await expect(page).toHaveURL('/settings/system#log_level');
	await page.getByRole('combobox', { name: 'Log level' }).selectOption('debug');
	await expect(page.getByText('Saved', { exact: true })).toBeVisible();

	// What was typed stays when the save fails, and while another service is open.
	await page.goto('/settings/connections');
	await page.getByRole('button', { name: 'Set up TMDB' }).click();
	const token = page.getByLabel('API Read Access Token');
	await token.fill('synthetic-draft');
	await page.getByRole('button', { name: 'Set up fanart.tv' }).click();
	await page.getByRole('button', { name: 'Set up TMDB' }).click();
	await expect(token).toHaveValue('synthetic-draft');
	const save = page.getByRole('button', { name: 'Save', exact: true });
	await save.click();
	await expect(page.getByRole('alert')).toContainText('Try again');
	await expect(token).toHaveValue('synthetic-draft');
	await save.click();
	await expect(token).toHaveCount(0); // it works: the form closes
	await expect(page.locator('#tmdb').getByText('Connected')).toBeVisible();
	expect(updates).toEqual([{ log_level: 'debug' }, { tmdb_token: 'synthetic-draft' }, { tmdb_token: 'synthetic-draft' }]);
	expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
});

test('Translation presets: change a model, and Back returns to the list', async ({ page }) => {
	const step = (model: string) => ({ model, reasoning: '' });
	const preset = { id: 1, name: 'Balanced', is_default: true, batch: false, used_by: [], steps: { prepare: step('a/one'), translate: step('a/one'), review: step(''), escalate: step('') } };
	let put: typeof preset | undefined;
	await page.route('/api/settings', (r) => r.fulfill({ json: { settings: [] } }));
	await page.route('/api/subtitles/check', (r) => r.fulfill({ json: { checks_min: 85 } }));
	await page.route('/api/ai/presets', (r) => r.fulfill({ json: { presets: [preset] } }));
	await page.route('/api/ai/presets/1', (r) => ((put = r.request().postDataJSON()), r.fulfill({ json: {} })));
	await page.route('/api/ai/listen-models', (r) => r.fulfill({ json: { models: [] } }));
	const model = (id: string, name: string) => ({ id, name, pricing: { prompt: '0.000001', completion: '0.000002' } });
	await page.route('/api/ai/models?case=subtitle_translate', (r) => r.fulfill({ json: { models: [model('a/one', 'Model One'), model('b/two', 'Model Two')] } }));
	await page.goto('/settings/presets');
	await page.getByRole('button', { name: 'Edit Balanced' }).click();
	await expect(page.getByRole('textbox', { name: 'Name' })).toHaveValue('Balanced');
	await page.goBack();
	await page.getByRole('button', { name: 'Edit Balanced' }).click();
	await page.getByRole('button', { name: /^Translate, model/ }).click();
	const list = page.getByRole('dialog');
	await list.getByRole('searchbox').fill('two');
	await list.getByRole('button', { name: /Model Two/ }).click();
	await page.getByRole('button', { name: 'Save the preset' }).click();
	await expect(page.getByText('Balanced is saved.')).toBeVisible();
	expect(put?.steps).toMatchObject({ prepare: { model: 'a/one' }, translate: { model: 'b/two' }, review: { model: '' }, escalate: { model: '' } });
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
	await expect(page.getByRole('button', { name: 'Scan all libraries' })).toBeDisabled();
	await expect(page.getByText('2 / 3', { exact: true })).toBeVisible({ timeout: 10000 });
	await expect(page.getByRole('button', { name: 'Refresh status' })).toHaveCount(0);
});

test('Jobs: filter, open one beside the list, try the failed one again', async ({ page, isMobile }) => {
	const at = (m: number) => `2026-01-02T10:0${m}:00Z`;
	const job = (id: number, title: string, x: Partial<AIJob>): Partial<AIJob> => ({
		id, title, rating_key: String(id), lang: 'fr', kind: 'subtitle_translation', mode: 'now', state: 'ready', step: 'ready', steps: { translate: { model: 'm/fast', reasoning: 'none' } },
		estimate: 0.004, cost: 0.001, error: '', draft_id: `d${id}`, created_at: at(0), updated_at: at(id), step_done: 0, step_total: 0, flags: null, corrections: null, log: [{ at: at(1), msg: 'translate: 9 requests' }], ...x
	});
	const jobs = [
		job(1, 'Alpha', { state: 'running', step: 'translate', step_done: 3, step_total: 9 }), job(2, 'Beta', { outcome: 'in_review' }),
		job(3, 'Gamma', { state: 'failed', step: 'translate', error: 'the balance is too low', draft_id: '' }), job(4, 'Delta', { outcome: 'uploaded', written_by: 'ai_checks', ai_score: 91 })
	];
	const retried: unknown[] = [];
	await page.route('/api/jobs', (r) => r.fulfill({ json: { jobs, others: [], plans: [], running: 1, spent_month: 0.5, balance: 7.5 } }));
	await page.route('/api/jobs/3', (r) => r.fulfill({ json: { job: jobs[2], requests: [], batches: [], prefix: '' } }));
	await page.route('/api/subtitles/check', (r) => r.fulfill({ json: { checks_min: 85 } }));
	await page.route('/api/jobs/3/retry', (r) => {
		retried.push(r.request().method());
		return r.fulfill({ json: { job: jobs[2] } });
	});
	await page.goto('/jobs');
	const rows = page.locator('[data-scroll]').getByRole('listitem');
	await expect(rows).toHaveCount(4);
	await expect(rows.filter({ hasText: 'Alpha' })).toContainText('Translating 3/9');
	await expect(rows.filter({ hasText: 'Beta' })).toContainText('Waiting for you');
	await expect(rows.filter({ hasText: 'Delta' })).toContainText('In Plex');
	if (isMobile) await page.getByRole('button', { name: /^State/ }).click();
	else await page.setViewportSize({ width: 1440, height: 900 });
	await page.getByRole('checkbox', { name: /^Failed/ }).check();
	await expect(rows).toHaveCount(1);
	await expect(page).toHaveURL(/state=failed/);
	if (isMobile) await page.keyboard.press('Escape');
	await page.getByRole('link', { name: 'Gamma' }).click();
	await expect(page).toHaveURL(isMobile ? /\/jobs\/3$/ : /job=3/);
	await expect(page.getByText('The balance is too low').filter({ visible: true }).last()).toBeVisible();
	await expect(page.getByRole('list', { name: 'Steps' }).getByRole('listitem').filter({ hasText: 'Translate' })).toContainText('It stopped here');
	expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
	expect(retried).toEqual([]);
	await (isMobile ? page : page.getByRole('complementary', { name: 'Details' })).getByRole('button', { name: 'Try again' }).click();
	await expect.poll(() => retried).toEqual(['POST']);
	if (isMobile) return;
	await page.goto('/jobs?state=');
	await page.getByRole('button', { name: 'Clear finished' }).click();
	await expect(rows).toHaveCount(2);
	await page.getByRole('button', { name: 'Show them' }).click();
	await expect(rows).toHaveCount(4);
});

test('a long list keeps its place on Back, inside the frame', async ({ page }) => {
	const library: Library = { key: '7', title: 'Family films', type: 'movie', language: 'en', target_language: '', effective_language: 'en', scanned_at: '2026-01-02T00:00:00Z', counts: { movie: 60 } };
	await page.route('/api/status', (r) => r.fulfill({ json: {
		running: 2, review: 3, spent_month: 0.5, balance: 7.5, scan: null, libraries: [{ key: '7', title: library.title, type: 'movie', count: 60 }]
	} }));
	await page.route('/api/libraries', (r) => r.fulfill({ json: { libraries: [library] } }));
	await page.route('/api/checks', (r) => r.fulfill({ json: { checks: [] } }));
	await page.route('/api/items', async (r) => {
		await new Promise((done) => setTimeout(done, 200)); // slower than the page itself
		return r.fulfill({ json: { items: Array.from({ length: 60 }, (_, i) => item({ rating_key: String(i), title: `Film ${i}` })) } });
	});
	await page.route('/api/subtitles', (r) => r.fulfill({ json: { items: [], threshold: 80, measuring: [] } }));
	await page.route('/api/subtitles/check', (r) => r.fulfill({ json: { checks_min: 85 } }));
	await page.route('/api/items/*/image/**', (r) => r.fulfill({ status: 404, body: '' }));
	await page.route('/api/jobs*', (r) => r.fulfill({ json: { jobs: [], others: [], plans: [], running: 2, spent_month: 0.5, balance: 7.5 } }));

	await page.goto('/library?view=all&library=7');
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

test.describe('the Library', () => {
	const now = Math.floor(Date.now() / 1000);
	const items = [
		item({ rating_key: '1', title: 'North', added_at: now - 3600, failing: ['has_logo'], logo: 'in_language' }),
		item({ rating_key: '2', title: 'South', added_at: now - 7200 }),
		item({ rating_key: '3', title: 'East', added_at: now - 90 * 86400, failing: ['has_logo'], link: 'unmatched', logo: 'not_linked' }),
		item({ rating_key: '10', type: 'show', title: 'Harbour', added_at: now - 5000 }),
		item({ rating_key: '11', type: 'season', title: 'Season 1', parent_key: '10', season_index: 1, added_at: now - 5000 }),
		item({ rating_key: '12', type: 'episode', title: 'Pilot', parent_key: '11', season_index: 1, episode_index: 1, added_at: now - 5000 }),
		item({ rating_key: '13', type: 'episode', title: 'Storm', parent_key: '11', season_index: 1, episode_index: 2, added_at: now - 5000 })
	];
	const sub = (rating_key: string, state: string, x = {}) => ({
		rating_key, type: 'movie', title: '', year: 0, library_key: '7', library_title: 'All', lang: 'en', has_lang: state !== 'missing',
		audio: ['de'], embedded: [], external: [], scanned_at: '', state, ...x
	});
	const episode = { type: 'episode', show_key: '10', show_title: 'Harbour', season_key: '11', season: 1 };
	const rows = [sub('1', 'missing'), sub('2', 'synced'), sub('3', 'desync'), sub('12', 'missing', { ...episode, episode: 1 }), sub('13', 'synced', { ...episode, episode: 2 })];
	const library: Library = { key: '7', title: 'All', type: 'movie', language: 'en', target_language: '', effective_language: 'en', scanned_at: '', counts: {} };

	test.beforeEach(async ({ page }) => {
		await page.route('/api/items', (r) => r.fulfill({ json: { items } }));
		await page.route('/api/subtitles', (r) => r.fulfill({ json: { items: rows, threshold: 80, measuring: [] } }));
		await page.route('/api/subtitles/check', (r) => r.fulfill({ json: { checks_min: 85 } }));
		await page.route('/api/libraries', (r) => r.fulfill({ json: { libraries: [library] } }));
		await page.route('/api/checks', (r) => r.fulfill({ json: { checks: [] } }));
		await page.route('/api/items/*/image/**', (r) => r.fulfill({ status: 404, body: '' }));
	});

	test('views and filters count what they show, and the buttons what they act on', async ({ page }) => {
		await page.setViewportSize({ width: 1440, height: 900 });
		await page.goto('/library');
		const filters = page.getByRole('complementary', { name: 'Filters' });
		await expect(filters.getByRole('button', { name: 'New this week 4' })).toBeVisible();
		await expect(page.getByRole('row')).toHaveCount(4); // the heading, two films, the season's new episodes
		await expect(page.getByRole('row', { name: /Harbour/ })).toContainText('S1 · 2 new episodes');
		await page.getByRole('button', { name: /Show the episodes of Harbour/ }).click();
		await expect(page.getByRole('row', { name: /Pilot/ })).toContainText('No subtitle');

		await page.getByRole('checkbox', { name: 'Select every row' }).check();
		const bar = page.getByRole('toolbar', { name: 'Selected items' });
		await expect(bar).toContainText('4 selected');
		await expect(bar.getByRole('button', { name: 'Get subtitles for 2…' })).toBeVisible();
		await expect(bar.getByRole('button', { name: 'Add 1 logo…' })).toBeVisible();

		await filters.getByRole('button', { name: 'Subtitles to fix 3' }).click();
		await expect(bar).toBeHidden();
		await filters.getByRole('checkbox', { name: /No subtitle 2/ }).uncheck();
		await expect(page.getByRole('row')).toHaveCount(2);
		await expect(page.getByRole('row', { name: /East/ })).toContainText('Out of sync');
		await page.reload(); // the filters are in the address
		await expect(page.getByRole('row')).toHaveCount(2);

		await page.goto('/logos'); // a former list
		await expect(page).toHaveURL(/\/library\?view=logos/);
		await expect(page.getByRole('row', { name: /North/ })).toBeVisible();
		await page.getByRole('searchbox', { name: 'Search' }).fill('eas');
		await expect(page.getByRole('row')).toHaveCount(2);
	});

	test('Get subtitles for several: what it does and costs, checked first unless told otherwise', async ({ page, isMobile }) => {
		test.skip(isMobile, 'one screen size is enough');
		const sent: unknown[] = [];
		await page.route('/api/ai/status', (r) => r.fulfill({ json: { configured: true, web_search: false, models: { subtitle: 'm' } } }));
		await page.route('/api/subtitles/batch', (r) => {
			if (r.request().method() === 'POST') sent.push(r.request().postDataJSON());
			return r.fulfill({ json: { batch: { state: 'running' }, items: [] } });
		});
		await page.goto('/library?view=subtitles');
		await page.getByRole('checkbox', { name: 'Select every row' }).check();
		await page.getByRole('button', { name: 'Get subtitles for 3…' }).click();
		const ask = page.getByRole('dialog', { name: 'Get English subtitles' });
		await expect(ask.getByRole('radio', { name: /Find an existing one/ })).toBeChecked();
		await expect(ask.getByRole('radio', { name: /Make it from the audio/ })).toBeDisabled();
		await expect(ask.getByRole('radio', { name: /Let me check them/ })).toBeChecked();
		await ask.getByRole('radio', { name: /Write good ones to Plex for me/ }).check();
		expect(sent).toEqual([]);
		await ask.getByRole('button', { name: 'Find 3 subtitles' }).click();
		await expect(page).toHaveURL(/\/jobs\/find/);
		await expect(page.getByText('Searching 0/0')).toBeVisible();
		expect(sent).toEqual([{ keys: expect.arrayContaining(['1', '3', '12']), source: 'plex', mode: 'ai_checks', ai_fix: true }]);
	});

	test('the Overview says what to do and opens it ready', async ({ page }) => {
		await page.setViewportSize({ width: 1440, height: 900 });
		await page.route('/api/scans/latest', (r) => r.fulfill({ json: { scan: null } }));
		await page.goto('/');
		const next = page.getByRole('region', { name: 'What to do next' });
		await expect(next.getByRole('listitem')).toHaveCount(3); // nothing waits for a review
		await expect(next.getByRole('listitem').filter({ hasText: 'Get good English subtitles' })).toContainText('2 have none, 1 appears too early or too late');
		await expect(next.getByRole('link', { name: 'See logos' })).toHaveAttribute('href', /logo=in_language%2Cother_language/);
		await expect(page.getByRole('region', { name: 'New this week' })).toContainText('4 added, 2 miss something');
		await page.getByRole('link', { name: 'Fix these 2…' }).click();
		await expect(page.getByRole('toolbar', { name: 'Selected items' })).toContainText('2 selected');
	});

	test('a phone filters in a sheet and selects by tapping', async ({ page }) => {
		await page.setViewportSize({ width: 360, height: 740 });
		await page.goto('/library');
		await page.getByRole('button', { name: 'New this week' }).click();
		const sheet = page.getByRole('dialog', { name: 'Filters' });
		await sheet.getByRole('button', { name: 'Missing logo 2' }).click();
		await expect(sheet).toBeHidden();
		await page.getByRole('button', { name: 'Select', exact: true }).click();
		await page.getByText('North').click();
		await expect(page.getByRole('heading', { name: '1 selected' })).toBeVisible();
		await expect(page.getByRole('button', { name: 'Add 1 logo…' })).toBeInViewport();
		await page.getByRole('button', { name: 'Cancel' }).click();
		await expect(page.getByRole('navigation', { name: 'Main', exact: true })).toBeVisible();
		expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
	});
});

test.describe('the item page', () => {
	const image = (type: string, file_path: string, lang: string, width: number, height: number) => ({ type, file_path, lang, width, height, vote: 5 });
	const film: ItemDetail = {
		rating_key: '1', library_key: '7', library_title: 'All', type: 'movie', title: 'North', original_title: '', sort_title: '', summary: '', tagline: 'Up',
		year: 2000, originally_available: '', content_rating: '', studio: '', season_index: 0, episode_index: 0, genres: [], guids: [], images: [],
		has_poster: true, has_background: true, has_logo: false, logo_preview: false, has_square_art: true, image_sizes: {}, resolution: {},
		audio_languages: [], subtitle_languages: [], target_language: '', scanned_at: '2026-01-02T00:00:00Z', link: { status: 'linked', source: 'auto', id: 5 },
		tmdb: {
			kind: 'movie', id: 5, season_number: 0, url: '', title: 'North', original_title: 'North', original_language: 'en', year: 2000, languages: ['en'],
			target: { lang: 'en', region: '', title: 'North', overview: 'A cold film.', tagline: '' },
			images: { poster: [], backdrop: [], logo: [image('logo', '/a.png', 'en', 1200, 400), image('logo', '/b.png', 'de', 300, 100)] },
			image_counts: { poster: 0, backdrop: 0, logo: 2 }, fetched_at: ''
		},
		fanart: null, plex_logos: [], score: 60, checks: []
	};
	let sent: unknown[];

	test.beforeEach(async ({ page }) => {
		sent = [];
		await page.route('/api/items', (r) => r.fulfill({ json: { items: [] } }));
		await page.route('/api/subtitles', (r) => r.fulfill({ json: { items: [], threshold: 80, measuring: [] } }));
		await page.route('/api/subtitles/check', (r) => r.fulfill({ json: { checks_min: 85 } }));
		await page.route('/api/libraries', (r) => r.fulfill({ json: { libraries: [] } }));
		let now = film;
		await page.route('https://image.tmdb.org/**', (r) => r.fulfill({ status: 404, body: '' }));
		await page.route('/api/items/*/image/**', (r) => r.fulfill({ status: 404, body: '' }));
		await page.route('/api/items/1/file', (r) => r.fulfill({ json: { files: ['North.mkv'], duration_ms: 5_400_000 } }));
		await page.route('/api/items/1/ai/logos', (r) => r.fulfill({ json: { logos: [] } }));
		await page.route('/api/ai/status', (r) => r.fulfill({ json: { configured: false, web_search: false, models: {} } }));
		await page.route('/api/settings', (r) => r.fulfill({ json: { settings: [] } }));
		await page.route('/api/items/1', (r) => {
			if (r.request().method() === 'PATCH') {
				sent.push(r.request().postDataJSON());
				now = { ...now, summary: 'A cold film.' };
			}
			return r.fulfill({ json: { item: now } });
		});
		await page.route('/api/items/1/artwork', (r) => {
			sent.push(r.request().postDataJSON());
			now = { ...now, has_logo: true };
			return r.fulfill({ json: { item: now } });
		});
	});

	test('a text is saved after a confirmation, and not lost by leaving', async ({ page }) => {
		await page.setViewportSize({ width: 1440, height: 900 });
		await page.goto('/items/1');
		await expect(page.getByText('North.mkv')).toBeVisible();
		await page.getByRole('button', { name: 'Fix the text' }).click();
		await page.getByRole('button', { name: 'Use it' }).first().click();
		await expect(page.getByLabel('Summary', { exact: true })).toHaveValue('A cold film.');

		await page.getByRole('navigation', { name: 'Main', exact: true }).getByRole('link', { name: 'Overview' }).click();
		await page.getByRole('dialog', { name: 'Leave without saving?' }).getByRole('button', { name: 'Stay here' }).click();
		await expect(page.getByLabel('Summary', { exact: true })).toHaveValue('A cold film.');

		await page.getByRole('button', { name: 'Save to Plex' }).click();
		const ask = page.getByRole('dialog', { name: 'Save 1 change to Plex?' });
		expect(sent).toEqual([]);
		await ask.getByRole('button', { name: 'Save to Plex' }).click();
		await expect(page.getByRole('region', { name: 'Changes to save' })).toBeHidden();
		expect(sent).toEqual([{ fields: { summary: 'A cold film.' } }]);
	});

	test('a logo is chosen on a phone, then the item shows it', async ({ page }) => {
		await page.setViewportSize({ width: 360, height: 740 });
		await page.goto('/items/1?tab=images');
		await page.getByRole('link', { name: 'See all 2…' }).click();
		await expect(page.getByRole('heading', { name: 'Choose a logo' })).toBeVisible();
		await page.getByRole('button', { name: /German/ }).click();
		await page.getByRole('button', { name: 'Use this logo' }).click();
		const ask = page.getByRole('dialog', { name: 'Use this logo in Plex?' });
		await expect(ask).toContainText('German, 300 × 100, from TMDB');
		await ask.getByRole('button', { name: 'Use this logo' }).click();
		await expect(page).toHaveURL(/\/items\/1\?tab=images/);
		expect(sent).toEqual([{ kind: 'logo', file_path: '/b.png' }]);
		await expect(page.getByText('The logo is missing', { exact: false })).toBeHidden();
		expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
	});

	test('a late subtitle: the tab says so, and one button opens it lined up, where a late part is fixed and written', async ({ page, isMobile }) => {
		const track = (id: number, language: string) => ({ id, language, codec: 'srt', kind: 'external', title: '', readable: true, forced: false, hearing_impaired: false, selected: language === 'fr', part_id: 1 });
		// Eight lines, the last four 0.8 s late.
		const lines = [...Array(8).keys()].map((i) => ({ start: 5000 * i + 1000, end: 5000 * i + 3000, text: `Ligne ${i + 1}` }));
		const cues = lines.map((c, i) => (i < 4 ? c : { ...c, start: c.start + 800, end: c.end + 800 }));
		const draft = {
			draft: { id: 'd1', source: 'Plex track #2', reference_id: 1, reference: lines.map((c, i) => ({ ...c, text: `Line ${i + 1}` })), raw: cues, cues, ai_mismatches: [] },
			analysis: { score: 98, coverage: 1, matched: 8, cues: lines.map((_, match) => ({ match, issues: [] })), issues: {}, ref_matched: lines.map(() => true) }, fit_label: '-2.4 s', threshold: 80, poor: false
		};
		const edits: { cues: typeof lines }[] = [];
		const written: unknown[] = [];
		const made: string[] = [];
		await page.route('/api/items/1/history', (r) => r.fulfill({ json: { events: [] } }));
		await page.route('/api/items/1/clip**', (r) => r.fulfill({ status: 404, json: { error: 'no video here' } }));
		await page.route('/api/items/1/clip/**', (r) => r.fulfill({ status: 404, json: { error: 'no video here' } }));
		await page.route('/api/items/1/ignore', (r) => r.fulfill({ json: {} }));
		await page.route('/api/ai/presets', (r) => r.fulfill({ json: { presets: [] } }));
		await page.route('/api/items/1/ai-preset', (r) => r.fulfill({ status: 404, json: { error: 'none' } }));
		await page.route('/api/items/1/subtitles?lang=fr', (r) => r.fulfill({ json: { streams: [track(1, 'en'), track(2, 'fr')], drafts: [], files: [], versions: [], reference_id: 1, threshold: 80, validated: 0 } }));
		await page.route('/api/items/1/subtitles/scores?**', (r) => r.fulfill({ json: { reference_id: 1, scores: { 2: 41 }, drift: { 2: { aligned: 98, points: [{ at: 0, late: 0 }, { at: 5_000_000, late: 2400 }] } } } }));
		await page.route('/api/items/1/subtitles/drafts', (r) => {
			made.push(r.request().method());
			return r.fulfill({ json: draft });
		});
		await page.route('/api/items/1/subtitles/drafts/d1', (r) => {
			if (r.request().method() === 'PATCH') edits.push(r.request().postDataJSON());
			return r.fulfill({ json: draft });
		});
		await page.route('/api/items/1/subtitles/drafts/d1/save', (r) => {
			written.push(r.request().postDataJSON());
			return r.fulfill({ json: draft });
		});
		await page.route('/api/subtitles', (r) => r.fulfill({ json: { items: [], threshold: 80 } }));
		await page.goto('/items/1?tab=subtitles&lang=fr');
		await expect(page.getByRole('heading', { name: 'French appears up to 2.4 s late' })).toBeVisible();
		await expect(page.getByRole('heading', { name: 'How late the French track is, over the film' })).toBeVisible();
		expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
		expect(made).toEqual([]);
		await page.getByRole('button', { name: 'Fix the timing' }).click();
		await expect(page).toHaveURL(/\/items\/1\/subtitles\/fr\?draft=d1/);
		await expect(page.getByRole('heading', { name: /French subtitle/ })).toBeVisible();
		expect(made).toEqual(['POST']);

		await expect(page.getByText('One part is 0.8 s late, from 00:00:21 to 00:00:38.').filter({ visible: true })).toBeVisible();
		// A tap on a line goes there and opens no keyboard; "Edit text" does.
		await page.getByRole('list').getByRole('button', { name: /Ligne 2/ }).click();
		await expect(page.getByRole('textbox', { name: 'French text' })).toHaveCount(0);
		await page.getByRole('button', { name: 'Edit text' }).click();
		await page.getByRole('textbox', { name: 'French text' }).fill('Ligne deux');
		if (isMobile) await page.getByRole('button', { name: 'Done' }).click();
		else await page.getByRole('textbox', { name: 'French text' }).press('Enter');
		await expect(page.getByRole('textbox', { name: 'French text' })).toHaveCount(0);
		await page.getByRole('button', { name: 'Fix this part' }).filter({ visible: true }).click();
		await expect(page.getByText('Every part is on time.').filter({ visible: true })).toBeVisible();
		// A name is replaced everywhere at once, and one undo brings it back.
		await page.getByRole('button', { name: 'Find and replace' }).click();
		await page.getByRole('button', { name: 'Replace…' }).click();
		const box = page.getByRole('dialog', { name: 'Find and replace' });
		await box.getByLabel('Find in the French lines').fill('Ligne');
		await box.getByLabel('Replace with').fill('Phrase');
		await box.getByRole('button', { name: 'Replace 8' }).click();
		await expect(page.getByRole('list').getByRole('button', { name: /Phrase 1/ })).toBeVisible();
		await page.getByRole('button', { name: 'Undo' }).click();
		await expect(page.getByRole('list').getByRole('button', { name: /Ligne 1/ })).toBeVisible();
		// Several lines move together, in one change.
		// The keyboard alone: the next line, its end at the playhead, back again.
		if (!isMobile) {
			await page.getByRole('list').getByRole('button', { name: /Ligne deux/ }).click();
			await page.locator('body').press('j');
			await expect(page.getByRole('list').locator('[aria-current="true"]')).toContainText('Ligne 3');
			await page.locator('body').press('ArrowRight');
			await page.locator('body').press('[');
			await expect(page.locator('input#starts')).toHaveValue('0:00:11.1');
			await page.locator('body').press('Control+z');
			await page.locator('body').press('Enter');
			await expect(page.getByRole('textbox', { name: 'French text' })).toBeFocused();
			await page.getByRole('textbox', { name: 'French text' }).press('Escape');
			// Typing, then a click on a line below: the words are kept, and it goes there.
			await page.locator('body').press('Enter');
			await page.getByRole('textbox', { name: 'French text' }).fill('Ligne trois');
			await page.getByRole('list').getByRole('button', { name: /Ligne 6/ }).click();
			await expect(page.getByRole('textbox', { name: 'French text' })).toHaveCount(0);
			await expect(page.getByRole('list').locator('[aria-current="true"]')).toContainText('Ligne 6');
			await page.getByRole('button', { name: 'Undo' }).click();
		}
		await page.getByRole('button', { name: 'Select', exact: true }).click();
		await page.getByRole('button', { name: 'From here to the end' }).click();
		await page.getByRole('button', { name: '1 s later', exact: true }).click();
		await page.getByRole('button', { name: 'Done' }).click();
		await page.getByRole('button', { name: 'Undo' }).click();
		expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
		await page.getByRole('button', { name: isMobile ? 'Write…' : 'Write to Plex…' }).click();
		const ask = page.getByRole('dialog', { name: 'Write this subtitle to Plex?' });
		await expect(ask.getByRole('checkbox', { name: 'Plex plays this one from now on' })).toBeChecked();
		expect(edits.at(-1)?.cues).toEqual(lines.map((c, i) => (i === 1 ? { ...c, text: 'Ligne deux' } : c)));
		expect(written).toEqual([]);
		await ask.getByRole('button', { name: 'Write to Plex' }).click();
		await expect(page).toHaveURL(/tab=subtitles&lang=fr/);
		expect(written).toEqual([{ select: true, forced: false, hearing_impaired: false, override: false }]);
	});
});
