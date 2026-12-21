// The state of a job's OpenRouter calls (#199): types of the
// API's "calls" fields and how they read.

export type CallCounts = { waiting: number; sending: number; in_batch: number; done: number; failed: number; retried: number };
export type StepCalls = CallCounts & {
	step: 'listen' | 'correct' | 'prepare' | 'translate' | 'review' | 'escalate';
	model?: string;
	how: 'direct' | 'batch' | 'reused' | 'off' | '';
	started_at?: string;
	ended_at?: string;
};
export type BatchCalls = {
	id: string;
	model: string;
	state: string;
	provider: string;
	requests: number;
	cost: number;
	submitted_at: string;
	finished_at: string;
	mine: number;
	done: number;
	failed: number;
	checked_at?: string;
	progress_at: string;
	expires_at?: string;
	slow?: boolean;
};
export type InFlight = { job_id: number; step: string; chunk: number; attempt: number; sent_at: string; retry?: string };
export type JobCalls = CallCounts & {
	requests: number;
	steps: StepCalls[];
	batches: BatchCalls[];
	in_flight: InFlight[];
	started_at: string;
	ended_at?: string;
	last_answer_at?: string;
	now: string;
};
export type OpenBatch = { id: string; provider: string; progress_at: string; slow?: boolean };
export type CallSummary = CallCounts & { requests: number; last_answer_at?: string; open?: OpenBatch[] };

const ms = (at?: string) => (at ? new Date(at).getTime() : NaN);

// duration: "18 s", "12 min", "1 h 04 min".
export function duration(from?: string, to?: string): string {
	const s = Math.max(0, Math.round((ms(to) - ms(from)) / 1000));
	if (!Number.isFinite(s)) return '';
	if (s < 60) return `${s} s`;
	if (s < 3600) return `${Math.floor(s / 60)} min${s < 600 && s % 60 ? ` ${s % 60} s` : ''}`;
	return `${Math.floor(s / 3600)} h ${String(Math.floor((s % 3600) / 60)).padStart(2, '0')} min`;
}

// clock: "14:39:56" (seconds left out with short).
export function clock(at?: string, short = false): string {
	if (!at) return '';
	return new Date(at).toLocaleTimeString([], short ? { hour: '2-digit', minute: '2-digit' } : { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

// day: "14:41", "tomorrow 14:41" or a date, from now.
export function day(at: string | undefined, now: string): string {
	if (!at) return '';
	const d = new Date(at), n = new Date(now);
	const days = Math.round((new Date(d.toDateString()).getTime() - new Date(n.toDateString()).getTime()) / 86400000);
	return days === 0 ? clock(at, true) : days === 1 ? `tomorrow ${clock(at, true)}` : d.toLocaleString([], { dateStyle: 'short', timeStyle: 'short' });
}

/** One line on a running job's calls: what waits, or which provider is slow. */
export function listLine(sums: (CallSummary | undefined)[]): string {
	const open = new Map(sums.flatMap((c) => c?.open ?? []).map((b) => [b.id, b]));
	const slow = [...open.values()].filter((b) => b.slow).toSorted((a, b) => a.progress_at.localeCompare(b.progress_at))[0];
	if (slow) return `Waiting for ${slow.provider || 'the AI provider'} for ${duration(slow.progress_at, new Date().toISOString())}`;
	const [requests, done] = [sums.reduce((n, c) => n + (c?.requests ?? 0), 0), sums.reduce((n, c) => n + (c?.done ?? 0), 0)];
	return requests ? `${done.toLocaleString()} of ${requests.toLocaleString()} parts are back` : '';
}

// The steps of an AI job, in plain words.
export const stepNames: Record<StepCalls['step'], string> = {
	listen: 'Listen to the audio', correct: 'Correct what was heard', prepare: 'Learn the names and tone', translate: 'Translate', review: 'Fix doubtful lines', escalate: 'Look again at the hardest lines'
};
