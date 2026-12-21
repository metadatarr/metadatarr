// The jobs as rows (#157, storyboard 10d): one per job, never per file. A job started
// from an item page is a batch of 1.
import { usd, type AIJob, type AIJobList, type TranslatePlan } from '#lib/api.ts';
import { listLine } from '#lib/calls.ts';

export type JobKind = 'bulk' | 'translate' | 'find_subtitles' | 'ai_check' | 'import_subtitles';
export type JobState = 'running' | 'waiting' | 'done' | 'failed';
export type JobRow = {
	key: string;
	kind: JobKind;
	lab: boolean;
	id: string; // "#12", or "—" for the Find subtitles run and the metadata batch
	title: string;
	items: number;
	step: string;
	progress: string;
	share: number | null; // how much of a running job is done, 0 to 1
	state: JobState;
	label: string; // the state as shown: "Uploaded", "In review"…
	href: string;
	cost: number | null;
	updated: string;
	until?: string;
	failed: number[]; // failed AI jobs, which can be retried
	estimated?: boolean; // the cost is a plan's estimate, not spent
	calls?: { text: string; warn: boolean } | null; // where its OpenRouter requests are (#199)
};

const stepNames: Record<string, string> = { prepare: 'Plan', translate: 'Translate', review: 'Translate · review', escalate: 'Translate · second look', ready: '✦ AI checks' };
// The AI translations: jobs started together from one plan are one row.
function translationRows(jobs: AIJob[]): JobRow[] {
	const groups = new Map<string, AIJob[]>();
	for (const j of jobs) {
		const k = j.batch ? `b:${j.batch}` : `j:${j.id}`;
		groups.set(k, [...(groups.get(k) ?? []), j]);
	}
	return [...groups.entries()].map(([key, js]) => {
		js = js.toSorted((a, b) => a.id - b.id);
		const running = js.filter((j) => j.state === 'running');
		const failed = js.filter((j) => j.state === 'failed');
		const uploaded = js.filter((j) => j.outcome === 'uploaded').length;
		const review = js.filter((j) => j.outcome === 'in_review').length;
		const n = js.length;
		let st: JobState, label: string, step: string, progress: string;
		if (running.length) {
			st = 'running';
			label = 'Running';
			const j = running[0];
			step = stepNames[j.step] ?? j.step;
			progress = n > 1 ? `${n - running.length} of ${n}` : j.step_total > 1 ? `${j.step_done} of ${j.step_total} requests` : '';
		} else {
			step = 'done';
			const parts = [uploaded && `${uploaded} uploaded`, review && `${review} in review`, failed.length && `${failed.length} failed`].filter(Boolean);
			progress = parts.join(' · ');
			if (n === 1 && js[0].checks_score !== undefined) progress += ` · AI checks ${js[0].checks_score}`;
			if (n === 1 && failed.length) progress = js[0].error || 'failed';
			if (review) [st, label] = ['waiting', 'In review'];
			else if (failed.length) [st, label] = ['failed', 'Failed'];
			else if (js.every((j) => j.state === 'cancelled')) [st, label] = ['done', 'Cancelled'];
			else if (uploaded) [st, label] = ['done', 'Uploaded'];
			else [st, label] = ['done', js[0].kind === 'subtitle_lab' ? 'Done' : 'Discarded'];
		}
		const href = n > 1 ? `/jobs/batch/${js[0].batch}` : `/jobs/${js[0].id}`;
		return {
			key, kind: 'translate', lab: js[0].kind === 'subtitle_lab', id: `#${js[0].id}`,
			title: n > 1 ? `${summary(js.map((j) => j.title || j.rating_key))} · ${n} items` : js[0].title || js[0].rating_key,
			items: n, step, progress, share: n > 1 ? (n - running.length) / n : js[0].step_total ? js[0].step_done / js[0].step_total : null, state: st, label, href,
			cost: js.reduce((c, j) => c + j.cost, 0), updated: js.map((j) => j.updated_at).toSorted().at(-1)!,
			failed: failed.map((j) => j.id),
			calls: listLine(js.map((j) => j.calls), running.length > 0, js[0].created_at, js.map((j) => j.updated_at).toSorted().at(-1)!)
		} satisfies JobRow;
	});
}
// "Show S01E02", "Show S01E05" → "Show"; else the first title and how many more.
function summary(titles: string[]): string {
	const shows = new Set(titles.map((t) => t.replace(/\s+(?:[—-]\s+)?S\d+E\d+.*$/, '')));
	return shows.size === 1 ? [...shows][0] : `${titles[0]} and ${titles.length - 1} more`;
}
// The plans not started (#222, storyboard 18c): the "Plan" step of an ✦ AI translation, priced by the server.
function planRows(plans: TranslatePlan[]): JobRow[] {
	return plans.map((p) => {
		const running = p.state === 'pricing' || p.state === 'starting';
		const titles = [...new Set(p.groups.map((g) => g.title))];
		const unit = p.groups.length && p.groups.every((g) => g.type === 'show') ? 'episodes' : 'items';
		return {
			key: `plan:${p.id}`, kind: 'translate', lab: false, id: 'Plan',
			title: `${titles.length ? (titles.length === 1 ? titles[0] : `${titles[0]} and ${titles.length - 1} more`) : '✦ AI translation'} · ${p.items} ${unit}`,
			items: p.items, step: p.state === 'starting' ? 'Starting' : 'Plan',
			progress: p.state === 'pricing' ? `${p.priced} / ${p.items} priced` : p.state === 'starting' ? 'making the jobs' : p.start?.over ? `Priced · over your ${usd(p.start.limit)} limit` : `Priced · ${p.items} ${unit}`,
			share: p.items ? p.priced / p.items : null, state: running ? 'running' : 'waiting', label: running ? 'Running' : 'Waiting for you', href: `/jobs/batch/${p.id}`,
			cost: p.total, estimated: true, updated: p.priced_at || p.created_at, failed: []
		} satisfies JobRow;
	});
}
/** One row per job, the last updated first. */
export function jobRows(data: AIJobList): JobRow[] {
	const others: JobRow[] = data.others.map((o) => ({
		key: o.kind + o.href, kind: o.kind, lab: false, id: '—', title: o.title.replace(/^(Find subtitles|✦ AI check|Import subtitles) · /, ''), items: o.items,
		step: o.state === 'running' ? (o.kind === 'bulk' ? (o.step.startsWith('applying') ? 'Write to Plex' : 'Prepare') : o.kind === 'ai_check' ? 'Measure · ✦ AI reads' : o.kind === 'import_subtitles' ? 'Upload to Plex' : 'Search & re-time') : o.waiting ? 'Your review' : 'done',
		progress: o.step, share: o.total ? o.done / o.total : null, state: o.state === 'running' ? 'running' : o.waiting ? 'waiting' : 'done',
		label: o.state === 'running' ? (o.until ? 'Paused' : 'Running') : o.waiting ? 'Waiting for you' : 'Done',
		href: o.href, cost: null, updated: o.updated_at, until: o.until, failed: []
	}));
	return [...others, ...planRows(data.plans ?? []), ...translationRows(data.jobs)].toSorted((a, b) => b.updated.localeCompare(a.updated));
}
export const jobKinds: { key: JobKind | ''; label: string }[] = [
	{ key: '', label: 'All' },
	{ key: 'bulk', label: 'Metadata batch' },
	{ key: 'translate', label: '✦ AI translation' },
	{ key: 'find_subtitles', label: 'Find subtitles' },
	{ key: 'ai_check', label: '✦ AI check' },
	{ key: 'import_subtitles', label: 'Import subtitles' }
];
