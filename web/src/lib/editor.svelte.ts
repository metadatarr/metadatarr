import { api, type Cue, type SubtitleDraftView } from '#lib/api.ts';
import { clock, plainIssue } from '#lib/review.ts';

// The subtitle editor's draft: its lines, edited here with undo and redo and
// saved to the draft after a pause. Nothing goes to Plex before write().

/** A line; file: its time in the file it comes from (none for a line added, split or joined). */
export type Row = Cue & { file?: number };
/** Lines in a row that are late (ms over 0) or early. */
type Slip = { from: number; to: number; start: number; end: number; ms: number };

const TOLERANCE = 300; // ms off that nobody notices
const MIN_RUN = 3; // lines off in a row that make a part

/** "0.8 s late" */
export const lateText = (ms: number) => `${(Math.abs(ms) / 1000).toFixed(1)} s ${ms > 0 ? 'late' : 'early'}`;
export const plain = (s: string) => s.replace(/<[^>]+>/g, '');

export const MAX_CPS = 21; // as the server's "too fast to read"
/** Characters a second of a line. */
export function readingSpeed(c: Cue): number {
	const chars = plain(c.text).split('\n').reduce((n, l) => n + [...l.trim()].length, 0);
	return (chars * 1000) / Math.max(1, c.end - c.start);
}

/** The line a moment belongs to: the one it is in (keep first), else the last one passed. */
export function lineAt(cues: Cue[], t: number, keep: number | null = null): number | null {
	if (!cues.length) return null;
	const k = keep === null ? undefined : cues[keep];
	if (k && k.start <= t && t < k.end) return keep;
	let lo = 0, hi = cues.length;
	while (lo < hi) {
		const mid = (lo + hi) >> 1;
		if (cues[mid].start <= t) lo = mid + 1;
		else hi = mid;
	}
	return Math.max(0, lo - 1);
}

/** h:mm:ss.t */
export function stamp(ms: number): string {
	const t = Math.round(ms / 100);
	const p = (n: number) => String(n).padStart(2, '0');
	return `${Math.floor(t / 36_000)}:${p(Math.floor(t / 600) % 60)}:${p(Math.floor(t / 10) % 60)}.${t % 10}`;
}
/** Reads h:mm:ss.mmm, mm:ss or seconds, in ms; null when it is not a time. */
export function parseStamp(s: string): number | null {
	const parts = s.trim().replace(',', '.').split(':');
	if (parts.length > 3 || !parts.every((x, i) => (i === parts.length - 1 ? /^\d+(\.\d+)?$/ : /^\d+$/).test(x))) return null;
	return Math.round(parts.reduce((t, x) => t * 60 + Number(x), 0) * 1000);
}

export class Editor {
	view = $state.raw<SubtitleDraftView | null>(null);
	cues = $state.raw<Row[]>([]);
	selected = $state<number | null>(null);
	error = $state('');
	busy = $state('');
	#base: string;
	#past = $state.raw<Row[][]>([]);
	#future = $state.raw<Row[][]>([]);
	#dirty = $state(false);
	#saving = $state.raw<Promise<void> | null>(null);
	#timer: ReturnType<typeof setTimeout> | undefined;

	constructor(itemKey: string, draft: string) {
		this.#base = `/api/items/${itemKey}/subtitles/drafts/${draft}`;
	}

	canUndo = $derived(this.#past.length > 0);
	canRedo = $derived(this.#future.length > 0);
	unsaved = $derived(this.#dirty || !!this.#saving);
	reference = $derived(this.view?.draft.reference ?? []);
	/** Every line is typed by hand: an empty one is still to write, not a mistake. */
	byHand = $derived(this.view?.draft.source === 'Written by hand');
	written = $derived(this.cues.filter((c) => c.text.trim()).length);
	get href() {
		return `${this.#base}/file`;
	}

	// ---- What the server says of each line, while it still matches the lines here
	#report = $derived(this.view?.analysis.cues.length === this.cues.length ? this.view.analysis.cues : null);
	measured = $derived(!!this.#report);
	/** The other subtitle's line said at the same moment. */
	refOf = (i: number): Cue | undefined => this.reference[this.#report?.[i]?.match ?? -1];
	/** How late each line is, 0 when it is on time. */
	late = $derived(this.cues.map((c, i) => {
		const off = c.start - (this.refOf(i)?.start ?? c.start);
		return Math.abs(off) > TOLERANCE ? off : 0;
	}));
	/** What is wrong with each line besides its time. */
	issues = $derived(this.cues.map((_, i) => (this.#report?.[i].issues ?? []).filter((x) => !(this.byHand && x === 'empty')).map(plainIssue)));
	toCheck = $derived(this.cues.flatMap((_, i) => (this.late[i] || this.issues[i].length ? [i] : [])));

	slips = $derived.by<Slip[]>(() => {
		const out: Slip[] = [];
		let run: number[] = [];
		const close = () => {
			if (run.length >= MIN_RUN) {
				const offs = run.map((i) => this.late[i]).toSorted((a, b) => a - b);
				const [from, to] = [run[0], run.at(-1)!];
				out.push({ from, to, start: this.cues[from].start, end: this.cues[to].end, ms: Math.round(offs[Math.floor(offs.length / 2)] / 10) * 10 });
			}
			run = [];
		};
		for (let i = 0; i < this.cues.length; i++) {
			if (!this.refOf(i)) continue;
			if (run.length && Math.sign(this.late[run[0]]) !== Math.sign(this.late[i])) close();
			if (this.late[i]) run.push(i);
		}
		close();
		return out;
	});
	/** The part to fix: the one the selected line is in or before, else the first. */
	slip = $derived(this.slips.find((s) => s.to >= (this.selected ?? 0)) ?? this.slips[0]);
	/** The timing of the whole film in a sentence. */
	say = $derived.by<{ tone: 'ok' | 'warn' | 'neutral'; what: string; more: string }>(() => {
		const { slip, slips, view } = this;
		if (view?.length) {
			const { ok, last_end, film } = view.length;
			return { tone: ok ? 'ok' : 'warn', what: ok ? 'Its length fits the video.' : 'Its length does not fit the video.', more: `The last line ends at ${clock(last_end)}${film ? ` of ${clock(film)}` : ''}. There is no other subtitle to compare it with.` };
		}
		if (!this.measured) return { tone: 'neutral', what: 'Measuring…', more: '' };
		if (slip) {
			const where = `from ${clock(slip.start)} to ${clock(slip.end)}`;
			return slips.length === 1 ? { tone: 'warn', what: `One part is ${lateText(slip.ms)}, ${where}.`, more: 'The rest is on time.' } : { tone: 'warn', what: `${slips.length} parts are not on time.`, more: `This one is ${lateText(slip.ms)}, ${where}.` };
		}
		return this.#report!.some((r) => r.match >= 0) ? { tone: 'ok', what: 'Every part is on time.', more: '' } : { tone: 'warn', what: 'No line fits the other subtitle.', more: '' };
	});

	// ---- Reading and saving
	async run(doing: string, what: () => Promise<unknown>): Promise<boolean> {
		this.busy = doing;
		this.error = '';
		try {
			await this.flush();
			if (this.#dirty) return false; // not saved, flush() said why
			await what();
			return true;
		} catch (e) {
			this.error = (e as Error).message;
			return false;
		} finally {
			this.busy = '';
		}
	}
	#show(v: SubtitleDraftView) {
		// Line i of the draft is line i of the file while there are as many.
		const raw = v.draft.raw.length === v.draft.cues.length ? v.draft.raw : [];
		this.view = v;
		this.cues = v.draft.cues.map((c, i) => ({ ...c, file: raw[i]?.start }));
		this.#past = [];
		this.#future = [];
		if (this.selected !== null) this.selected = Math.min(this.selected, this.cues.length - 1);
	}
	open = () => this.run('Loading…', async () => this.#show(await api<SubtitleDraftView>('GET', this.#base)));
	align = (reference: number) => this.run('Lining it up…', async () => this.#show(await api<SubtitleDraftView>('POST', `${this.#base}/align`, { reference_id: reference })));
	/** AI compares some lines with the other subtitle: is it the right film? */
	match = () => this.run('AI is reading some lines…', async () => this.#show(await api<SubtitleDraftView>('POST', `${this.#base}/match`)));
	write = (options: { forced: boolean; hearing_impaired: boolean; select: boolean; override: boolean }) => this.run('Writing to Plex…', () => api('POST', `${this.#base}/save`, options));

	flush = async (): Promise<void> => {
		clearTimeout(this.#timer);
		if (this.#saving) await this.#saving;
		if (!this.#dirty || !this.view) return;
		this.#dirty = false;
		const cues = this.cues.map(({ start, end, text }) => ({ start, end, text }));
		this.#saving = api<SubtitleDraftView>('PATCH', this.#base, { cues })
			.then((v) => void (this.view = { ...v, draft: { ...v.draft, cues } })) // the lines edited meanwhile stay
			.catch((e) => {
				this.error = `Could not save the change: ${(e as Error).message}`;
				this.#dirty = true;
			})
			.finally(() => (this.#saving = null));
		await this.#saving;
	};

	// ---- Changes
	#set(next: Row[]) {
		this.cues = next;
		this.#dirty = true;
		clearTimeout(this.#timer);
		this.#timer = setTimeout(this.flush, 700);
	}
	/** Puts the lines in order; the one to keep selected may have moved. */
	#commit(next: Row[], select?: Row) {
		this.#past = [...this.#past.slice(-199), this.cues];
		this.#future = [];
		this.#set(next.toSorted((a, b) => a.start - b.start));
		if (select) this.selected = this.cues.indexOf(select);
	}
	#step(back: boolean) {
		const next = (back ? this.#past : this.#future).at(-1);
		if (!next) return;
		if (back) [this.#past, this.#future] = [this.#past.slice(0, -1), [...this.#future, this.cues]];
		else [this.#past, this.#future] = [[...this.#past, this.cues], this.#future.slice(0, -1)];
		this.#set(next);
		if (this.selected !== null && this.selected >= next.length) this.selected = next.length - 1;
	}
	undo = () => this.#step(true);
	redo = () => this.#step(false);

	change(i: number, part: Partial<Cue>) {
		const row = { ...this.cues[i], ...part };
		if (row.start === this.cues[i].start && row.end === this.cues[i].end && row.text === this.cues[i].text) return;
		this.#commit(this.cues.with(i, row), this.selected === i ? row : undefined);
	}
	/** Moves lines from one to another by ms, never before the start of the film. */
	shift(from: number, to: number, ms: number) {
		const by = Math.max(ms, -this.cues[from].start);
		const moved = this.cues.map((c, i) => (i >= from && i <= to ? { ...c, start: c.start + by, end: c.end + by } : c));
		this.#commit(moved, this.selected === null ? undefined : moved[this.selected]);
	}
	fix(slips: Slip[]) {
		const moved = this.cues.map((c, i) => {
			const s = slips.find((x) => i >= x.from && i <= x.to);
			return s ? { ...c, start: Math.max(0, c.start - s.ms), end: Math.max(0, c.end - s.ms) } : c;
		});
		this.#commit(moved, this.selected === null ? undefined : moved[this.selected]);
	}
	/** Puts the start or the end of a line at a moment; a start past the end takes it along. */
	setEdge(i: number, edge: 'start' | 'end', at: number) {
		const { start, end } = this.cues[i];
		const t = Math.max(0, Math.round(at / 10) * 10);
		if (edge === 'start') this.change(i, { start: t, end: t > end - 100 ? t + (end - start) : end });
		else this.change(i, { end: Math.max(100, t), start: Math.min(start, Math.max(0, t - 100)) });
	}
	/** Moves some lines together; returns them as they are now. */
	shiftRows(rows: Set<Row>, ms: number): Set<Row> {
		if (!rows.size) return rows;
		const by = Math.max(ms, -Math.min(...this.cues.filter((c) => rows.has(c)).map((c) => c.start)));
		if (!by) return rows;
		const moved = new Set<Row>();
		const keep = this.selected === null ? undefined : this.cues[this.selected];
		let now = keep;
		const next = this.cues.map((c) => {
			if (!rows.has(c)) return c;
			const row = { ...c, start: c.start + by, end: c.end + by };
			moved.add(row);
			if (c === keep) now = row;
			return row;
		});
		this.#commit(next, now);
		return moved;
	}
	removeRows(rows: Set<Row>) {
		const first = this.cues.findIndex((c) => rows.has(c));
		if (first < 0) return;
		this.#commit(this.cues.filter((c) => !rows.has(c)));
		this.selected = this.cues.length ? Math.min(first, this.cues.length - 1) : null;
	}
	/** Lines in a row become one. */
	joinRows(rows: Set<Row>) {
		const some = this.cues.filter((c) => rows.has(c));
		if (some.length < 2) return;
		const one = { start: some[0].start, end: Math.max(...some.map((c) => c.end)), text: some.map((c) => c.text).join('\n') };
		this.#commit(this.cues.toSpliced(this.cues.indexOf(some[0]), some.length, one), one);
	}
	/** New texts for some lines, as one change. */
	rewrite(texts: Map<number, string>) {
		if (!texts.size) return;
		const next = this.cues.map((c, i) => (texts.has(i) ? { ...c, text: texts.get(i)! } : c));
		this.#commit(next, this.selected === null ? undefined : next[this.selected]);
	}
	/** Two halves, at a line break when there is one; at a moment inside the line, else its middle. */
	split(i: number, at?: number) {
		const { start, end, text } = this.cues[i];
		const by = text.includes('\n') ? '\n' : ' ';
		const parts = text.split(by);
		const half = Math.ceil(parts.length / 2);
		const mid = at !== undefined && at > start + 100 && at < end - 100 ? at : Math.round((start + end) / 2);
		const first = { start, end: mid, text: parts.slice(0, half).join(by) };
		this.#commit(this.cues.toSpliced(i, 1, first, { start: mid, end, text: parts.slice(half).join(by) }), first);
	}
	join(i: number) {
		const [a, b] = [this.cues[i], this.cues[i + 1]];
		const both = { start: a.start, end: Math.max(a.end, b.end), text: `${a.text}\n${b.text}` };
		this.#commit(this.cues.toSpliced(i, 2, both), both);
	}
	add(i: number) {
		const start = this.cues[i].end + 100;
		const line = { start, end: start + 1500, text: '' };
		this.#commit(this.cues.toSpliced(i + 1, 0, line), line);
	}
	remove(i: number) {
		this.#commit(this.cues.toSpliced(i, 1));
		this.selected = this.cues.length ? Math.min(i, this.cues.length - 1) : null;
	}
	/** Back to the lines and times of the file. One undo brings the edits back. */
	original() {
		this.#commit(this.view!.draft.raw.map((c) => ({ ...c, file: c.start })));
	}
}
