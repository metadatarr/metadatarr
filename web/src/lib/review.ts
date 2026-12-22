import { isAISource, type BulkJob, type SubtitleDraftView, type SubtitleFix, type SubtitleRow } from '#lib/api.ts';
import type { Moment } from '#lib/components/ClipDialog.svelte';
import { langName } from '#lib/flags.ts';

// What the Review inbox shows of a result, in plain words.

/** What an AI job knows of the draft it made (GET …/drafts/{id}/ai). */
export type AIReview = {
	job_id: number;
	cost: number;
	models: Record<string, string>;
	bible: string;
	flags: { cue: number; issues: string[] }[];
	corrections: { cue: number; step: string; before: string; after: string; why: string }[];
	lyrics: number;
	// A subtitle made from the audio (#239): what was heard, and what the correction made of it.
	audio?: {
		heard: { cue: number; heard: string; corrected: string; why: string }[];
		dropped: { start: number; end: number; text: string }[];
		listen_model: string;
		timing: number;
		lang: string;
	};
};

export type Line = {
	t: number; // ms
	from: string; // the lines it is compared with
	text: string;
	cue: number; // -1: the subtitle has no line here
	several: boolean; // several lines shown as one: edited in the editor
	why: string;
	kind: '' | 'check' | 'fixed' | 'ok';
	fix?: SubtitleFix;
};

const words: Record<string, string> = {
	// A found file, against the subtitle it is timed on.
	overlap: 'Overlaps the line before', short: 'Too short on screen', long: 'Too long on screen', lines: 'More than 2 lines',
	chars: 'A line is too long', speed: 'Too fast to read', unmatched: 'Nothing is said at this time', missing: 'No line here',
	meaning: 'May not say the same thing', empty: 'Empty',
	// An AI translation.
	untranslated: 'Not translated', 'line over 42 characters': 'A line is too long', 'more than 2 lines': 'More than 2 lines',
	'unbalanced <i> tags': 'Broken italics'
};
export function plainIssue(issue: string): string {
	if (issue.startsWith('reading speed')) return 'Too fast to read';
	const term = issue.match(/^glossary: (.+) → (.+)$/);
	if (term) return `“${term[1]}” is “${term[2]}” elsewhere`;
	return words[issue] ?? issue;
}
const reasons = (issues: string[]) => issues.map(plainIssue).join('. ');

export const clock = (ms: number) => new Date(Math.max(0, ms)).toISOString().slice(11, 19);
const flat = (s: string) => s.replace(/\n/g, ' / ');

function fixWords(f: SubtitleFix): string {
	const why = f.why ? ` ${f.why}` : '';
	switch (f.kind) {
		case 'retime': return `Moved to when it is said.${why}`;
		case 'add': return `Written by AI: there was no line here.${why}`;
		case 'rewrite': return `It was “${flat(f.before[0]?.text ?? '')}”.${why}`;
		case 'ok': return f.why || 'AI finds it right';
		default: return f.why || 'AI could not fix it';
	}
}

function rowLine(view: SubtitleDraftView, r: SubtitleRow, fixes: Map<number, SubtitleFix>): Line {
	const { reference, cues } = view.draft;
	const fix = r.fix ? fixes.get(r.fix) : undefined;
	const fixed = fix && ['retime', 'add', 'rewrite'].includes(fix.kind);
	return {
		t: r.start, from: r.refs.map((j) => reference[j].text).join('\n'), text: r.cues.map((i) => cues[i].text).join('\n'),
		cue: r.cues[0] ?? -1, several: r.cues.length > 1, fix,
		why: [fix ? fixWords(fix) : '', fix?.kind === 'ok' ? '' : reasons(r.issues)].filter(Boolean).join(' '),
		kind: fixed ? 'fixed' : fix?.kind === 'ok' ? 'ok' : r.doubt ? 'check' : ''
	};
}

/** Every line of the draft beside the subtitle it was made from or timed on. */
export function linesOf(view: SubtitleDraftView, ai: AIReview | null): Line[] {
	const { reference, cues } = view.draft;
	const made = isAISource(view.draft.source);
	if (!made && view.rows) {
		const fixes = new Map((view.draft.ai_fixes ?? []).map((f) => [f.id, f]));
		return view.rows.map((r) => rowLine(view, r, fixes));
	}
	const report = view.analysis.cues.length === cues.length ? view.analysis.cues : null;
	const flags = new Map(ai?.flags.map((f) => [f.cue, f.issues]) ?? []);
	const fixes = new Map(ai?.corrections.map((c) => [c.cue, c]) ?? []);
	return cues.map((c, i): Line => {
		const issues = made ? (flags.get(i) ?? []) : (report?.[i].issues.filter((x) => x !== 'empty') ?? []);
		const fix = fixes.get(i);
		const check = issues.length > 0 || (!made && view.draft.ai_mismatches.includes(c.text));
		return {
			t: c.start, from: reference[report ? report[i].match : made ? i : -1]?.text ?? '', text: c.text, cue: i, several: false,
			why: check ? reasons(issues) || words.meaning : fix ? `It was “${flat(fix.before)}”.${fix.why ? ` ${fix.why}` : ''}` : '',
			kind: check ? 'check' : fix ? 'fixed' : ''
		};
	});
}

/** The moments to watch: the start, up to 3 doubtful lines, the middle and the end. */
export function momentsOf(view: SubtitleDraftView, lines: Line[]): Moment[] {
	const cues = view.draft.cues;
	if (!cues.length) return [];
	const note = (i: number) => [`Line ${i + 1}`, lines.find((l) => l.cue === i)?.why].filter(Boolean).join(': ');
	const bad = lines.filter((l) => l.kind === 'check' && l.cue >= 0).map((l) => l.cue);
	const step = bad.length / 3;
	const some = Array.from({ length: Math.min(3, bad.length) }, (_, k) => bad[Math.floor(k * step + step / 2)]);
	const mid = Math.floor(cues.length / 2), end = cues.length - 1;
	const all = [
		{ at: cues[0].start, label: 'Start', note: note(0) },
		...some.map((i) => ({ at: cues[i].start, label: `Line ${i + 1}, to check`, note: note(i) })),
		{ at: cues[mid].start, label: 'Middle', note: note(mid) },
		{ at: cues[end].start, label: 'End', note: note(end) }
	].sort((a, b) => a.at - b.at);
	return all.reduce<Moment[]>((kept, m) => (kept.some((x) => Math.abs(x.at - m.at) < 30_000) ? kept : [...kept, m]), []);
}

/** What the AI settled before translating: who is who, how they talk to each other, terms. */
export function notesOf(ai: AIReview | null): { label: string; values: string[] }[] {
	type Notes = {
		characters?: { name: string; gender?: string; note?: string }[];
		address?: { from: string; to: string; form: string }[];
		glossary?: { source: string; target: string }[];
		tone?: string;
		notes?: string[];
	};
	let n: Notes;
	try {
		n = JSON.parse(ai?.bible || '{}');
	} catch {
		return [];
	}
	return [
		{ label: 'Tone', values: n.tone ? [n.tone] : [] },
		{ label: 'Who is who', values: (n.characters ?? []).map((c) => [c.name, c.gender, c.note].filter(Boolean).join(', ')) },
		{ label: 'How they talk to each other', values: (n.address ?? []).map((a) => `${a.from} to ${a.to}: “${a.form}”`) },
		{ label: 'Names and terms', values: (n.glossary ?? []).map((g) => `${g.source} → ${g.target}`) },
		{ label: 'Notes', values: n.notes ?? [] }
	].filter((x) => x.values.length);
}

// ---- Many items at once (#59)
const batchWords: Record<BulkJob['action'], { title: string; one: string; many: string }> = {
	logo: { title: 'Add missing logos', one: 'logo', many: 'logos' },
	poster: { title: 'Add posters', one: 'poster', many: 'posters' },
	background: { title: 'Add backgrounds', one: 'background', many: 'backgrounds' },
	match: { title: 'Confirm TMDB matches', one: 'match', many: 'matches' },
	ai_text: { title: 'Translate texts', one: 'text', many: 'texts' },
	fix_texts: { title: 'Texts', one: 'text', many: 'texts' }
};
export function batchName(job: BulkJob): { title: string; one: string; many: string } {
	const lang = job.items.find((it) => it.lang)?.lang;
	if (job.action === 'fix_texts') return { ...batchWords.fix_texts, title: lang ? `${langName(lang)} texts` : 'Texts' };
	if (job.action !== 'ai_text' || !job.field) return batchWords[job.action];
	const many = { summary: 'summaries', tagline: 'taglines', title: 'titles' }[job.field];
	return { title: `Translate ${many}`, one: job.field, many };
}
/** A row's name in its job: the item, and the text when an item has several. */
export const rowId = (it: { rating_key: string; field?: string }) => (it.field ? `${it.rating_key}/${it.field}` : it.rating_key);
export const countOf = (n: number, name: { one: string; many: string }) => `${n} ${n === 1 ? name.one : name.many}`;

/** Why a change starts unticked. */
export const doubtText = (lang: string | undefined, doubt: string | undefined): string =>
	doubt === 'language' ? `In ${langName(lang ?? '')}` : doubt === 'small' ? 'Too small' : doubt === 'title' ? 'Another title' : doubt === 'year' ? 'Another year' : '';

// ---- Many items at once: which rows are ticked, kept while a row is changed on its own page.
const TICKS = 'metadatarr.batch';

export function keptTicks(id: number): Record<string, boolean> {
	try {
		const kept = JSON.parse(sessionStorage.getItem(TICKS) ?? 'null');
		return kept?.id === id ? kept.ticks : {};
	} catch {
		return {};
	}
}

/** Remembers one tick of a batch, and returns them all. */
export function keepTick(id: number, key: string, on: boolean): Record<string, boolean> {
	const ticks = { ...keptTicks(id), [key]: on };
	try {
		sessionStorage.setItem(TICKS, JSON.stringify({ id, ticks }));
	} catch {
		// storage unavailable: the ticks last as long as the page
	}
	return ticks;
}
