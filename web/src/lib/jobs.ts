// The jobs as rows (#157, #257): one per job, however many items it has.
import { usd, type AIJob, type AIJobList, type OtherJob, type TranslatePlan } from '#lib/api.ts';
import { listLine } from '#lib/calls.ts';
import type { Tone } from '#lib/library.ts';

export type JobKind = 'translate' | 'audio' | 'find_subtitles' | 'ai_check' | 'bulk' | 'import_subtitles' | 'lab';
export type JobState = 'running' | 'waiting' | 'done' | 'failed';
export type JobRow = {
	key: string;
	kind: JobKind;
	title: string;
	state: JobState;
	tone: Tone;
	label: string; // the state in words: "Translating 3/9", "In Plex"…
	note: string; // more about it: why it failed, how many are done
	act?: { label: string; href: string }; // what it waits for
	retry: number[]; // its failed translations, which can be tried again
	href: string;
	view: string; // what JobView shows of it, '' when it has a page of its own
	share: number | null; // how much of a running job is done, 0 to 1
	updated: string;
};

export const jobKinds: { value: JobKind; label: string }[] = [
	{ value: 'translate', label: 'AI translation' },
	{ value: 'find_subtitles', label: 'Find subtitles' },
	{ value: 'ai_check', label: 'AI check' },
	{ value: 'bulk', label: 'Many items at once' },
	{ value: 'audio', label: 'From the audio' },
	{ value: 'import_subtitles', label: 'Import' },
	{ value: 'lab', label: 'Translation test' }
];
export const jobStates: { value: JobState; label: string; tone: Tone }[] = [
	{ value: 'running', label: 'Running', tone: 'run' },
	{ value: 'waiting', label: 'Waiting for you', tone: 'wait' },
	{ value: 'done', label: 'Done', tone: 'ok' },
	{ value: 'failed', label: 'Failed', tone: 'danger' }
];
export const kindName = (kind: JobKind) => jobKinds.find((k) => k.value === kind)!.label;
export const kindOf = (j: AIJob): JobKind => (j.kind === 'subtitle_lab' ? 'lab' : j.audio ? 'audio' : 'translate');

const doing: Record<string, string> = {
	listen: 'Listening', correct: 'Correcting', prepare: 'Learning the names', translate: 'Translating', review: 'Fixing lines', escalate: 'Second look', ready: 'Checking the lines'
};
/** A message of the server as a sentence. */
export const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
type Status = { state: JobState; tone: Tone; label: string };
/** Where one translation is, in words. */
export function statusOf(j: AIJob): Status {
	if (j.state === 'running') return { state: 'running', tone: 'run', label: `${doing[j.step] ?? j.step}${j.step_total > 1 && j.step !== 'ready' ? ` ${j.step_done}/${j.step_total}${j.step === 'listen' ? ' min' : ''}` : ''}` };
	if (j.state === 'failed') return { state: 'failed', tone: 'danger', label: /balance|credits/.test(j.error) ? 'Balance too low' : 'Failed' };
	if (j.state === 'cancelled') return { state: 'done', tone: 'neutral', label: 'Cancelled' };
	if (j.outcome === 'in_review') return { state: 'waiting', tone: 'wait', label: 'Waiting for you' };
	if (j.outcome === 'discarded') return { state: 'done', tone: 'neutral', label: 'Rejected' };
	return { state: 'done', tone: 'ok', label: j.outcome === 'uploaded' ? 'In Plex' : 'Done' };
}

// The AI translations: jobs started together from one plan are one row.
function translationRows(jobs: AIJob[]): JobRow[] {
	const groups = new Map<string, AIJob[]>();
	for (const j of jobs) {
		const k = j.batch ? `b:${j.batch}` : `j:${j.id}`;
		groups.set(k, [...(groups.get(k) ?? []), j]);
	}
	return [...groups.entries()].map(([key, group]) => {
		const js = group.toSorted((a, b) => a.id - b.id);
		const count = (s: JobState) => js.filter((j) => statusOf(j).state === s).length;
		const [n, running, waiting, failed] = [js.length, count('running'), count('waiting'), count('failed')];
		const inPlex = js.filter((j) => j.outcome === 'uploaded').length;
		const one = n === 1 ? js[0] : null;
		const many = (): Status => {
			if (running) return { state: 'running', tone: 'run', label: `Translating ${n - running}/${n}` };
			if (waiting) return { state: 'waiting', tone: 'wait', label: `${waiting} wait${waiting === 1 ? 's' : ''} for you` };
			if (failed) return { state: 'failed', tone: 'danger', label: `${failed} failed` };
			return { state: 'done', tone: inPlex ? 'ok' : 'neutral', label: inPlex ? 'In Plex' : statusOf(js[0]).label };
		};
		const status = one ? statusOf(one) : many();
		const updated = js.map((j) => j.updated_at).toSorted().at(-1)!;
		const calls = running ? listLine(js.map((j) => j.calls)) : null;
		const view = one ? String(one.id) : `batch/${js[0].batch}`;
		return {
			key, ...status, kind: kindOf(js[0]),
			title: one ? one.title || one.rating_key : `${summary(js.map((j) => j.title || j.rating_key))}, ${n} items`,
			note: calls ?? (one?.state === 'failed' ? capital(one.error) : (failed || waiting) && inPlex ? `${inPlex} in Plex` : ''),
			act: status.state === 'waiting' ? { label: one ? 'Check it' : 'Check them', href: one ? `/review?draft=${encodeURIComponent(one.draft_id)}` : '/review' } : undefined,
			retry: js.filter((j) => j.state === 'failed').map((j) => j.id),
			href: `/jobs/${view}`, view, updated,
			share: one ? (one.step_total ? one.step_done / one.step_total : null) : (n - running) / n
		};
	});
}
// "Show S01E02", "Show S01E05": "Show"; else the first title and how many more.
function summary(titles: string[]): string {
	const shows = new Set(titles.map((t) => t.replace(/\s+(?:[—-]\s+)?S\d+E\d+.*$/, '')));
	return shows.size === 1 ? [...shows][0] : `${titles[0]} and ${titles.length - 1} more`;
}
// The plans not started (#222): priced by the server, they wait for the user's yes.
function planRow(p: TranslatePlan): JobRow {
	const titles = [...new Set(p.groups.map((g) => g.title))];
	const status: Status = p.state === 'pricing' ? { state: 'running', tone: 'run', label: `Counting the price ${p.priced}/${p.items}` }
		: p.state === 'starting' ? { state: 'running', tone: 'run', label: 'Starting' } : { state: 'waiting', tone: 'wait', label: 'Not started' };
	return {
		key: `plan:${p.id}`, ...status, kind: 'translate', title: `${titles.length ? titles[0] : 'AI translation'}${titles.length > 1 ? ` and ${titles.length - 1} more` : ''}, ${p.items} item${p.items === 1 ? '' : 's'}`,
		note: p.state !== 'priced' ? '' : p.start?.over ? `It costs ${usd(p.start.over)}, over your limit of ${usd(p.start.limit)}` : `It costs ${usd(p.total)}`,
		act: status.state === 'waiting' ? { label: 'Start it…', href: `/jobs/batch/${p.id}` } : undefined,
		retry: [], href: `/jobs/batch/${p.id}`, view: `batch/${p.id}`, share: p.items ? p.priced / p.items : null, updated: p.priced_at || p.created_at
	};
}
// The other background work: one of each kind at a time, and the last imports.
const views: Partial<Record<OtherJob['kind'], string>> = { find_subtitles: 'find', ai_check: 'check' };
function otherRow(o: OtherJob): JobRow {
	const verb = { find_subtitles: 'Searching', ai_check: 'Checking', import_subtitles: 'Uploading', bulk: o.step.startsWith('applying') ? 'Writing' : 'Looking' }[o.kind];
	const status: Status = o.state === 'running' ? (o.until ? { state: 'running', tone: 'neutral', label: 'Paused' } : { state: 'running', tone: 'run', label: `${verb} ${o.done}/${o.total}` })
		: o.waiting ? { state: 'waiting', tone: 'wait', label: 'Waiting for you' } : { state: 'done', tone: 'ok', label: 'Done' };
	return {
		key: o.kind + o.href, ...status, kind: o.kind, title: o.title,
		note: o.until ? `The downloads of the day are used. It goes on at ${new Date(o.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}` : o.state === 'running' ? '' : capital(o.step),
		act: o.waiting ? { label: 'Check them', href: o.kind === 'bulk' ? o.href : '/review' } : undefined,
		retry: [], href: o.href, view: views[o.kind] ?? '', share: o.total ? o.done / o.total : null, updated: o.updated_at
	};
}
/** One row per job, the last updated first. */
export const jobRows = (data: AIJobList): JobRow[] =>
	[...data.others.map(otherRow), ...(data.plans ?? []).map(planRow), ...translationRows(data.jobs)].toSorted((a, b) => b.updated.localeCompare(a.updated));
