// The state of a job's OpenRouter calls (#199, storyboard 16): types of the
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

export const sumCounts = (cs: (CallCounts | undefined)[]): CallCounts & { requests: number } =>
	cs.reduce<CallCounts & { requests: number }>(
		(a, c) => {
			if (!c) return a;
			a.waiting += c.waiting;
			a.sending += c.sending;
			a.in_batch += c.in_batch;
			a.done += c.done;
			a.failed += c.failed;
			a.retried += c.retried;
			a.requests += (c as CallSummary).requests ?? 0;
			return a;
		},
		{ waiting: 0, sending: 0, in_batch: 0, done: 0, failed: 0, retried: 0, requests: 0 }
	);

// slowest is the open batch waiting longest without an answer, if slow.
export function slowest(open: OpenBatch[]): OpenBatch | undefined {
	return open.filter((b) => b.slow).toSorted((a, b) => a.progress_at.localeCompare(b.progress_at))[0];
}

// listLine is the Jobs list line of a job's calls (storyboard 16d); warn when a
// provider is slow.
export function listLine(sums: (CallSummary | undefined)[], running: boolean, started: string, ended: string): { text: string; warn: boolean } | null {
	const c = sumCounts(sums);
	if (!c.requests) return running ? null : { text: 'No OpenRouter call', warn: false };
	const open = new Map<string, OpenBatch>();
	for (const s of sums) for (const b of s?.open ?? []) open.set(b.id, b);
	const now = new Date().toISOString();
	const slow = slowest([...open.values()]);
	const answered = `${c.done.toLocaleString()} of ${c.requests.toLocaleString()} answered`;
	if (slow) return { text: `⚠ Waiting on ${slow.provider || 'the provider'} for ${duration(slow.progress_at, now)} · ${answered}`, warn: true };
	if (!running) {
		const all = c.done === c.requests - c.retried;
		return { text: `${c.requests.toLocaleString()} requests · ${all ? 'all answered' : answered} · ${duration(started, ended)}`, warn: false };
	}
	const parts: string[] = [];
	if (c.in_batch) {
		const providers = [...new Set([...open.values()].map((b) => b.provider).filter(Boolean))];
		parts.push(`${c.in_batch.toLocaleString()} request${c.in_batch === 1 ? '' : 's'} in ${open.size || 1} batch${open.size > 1 ? 'es' : ''}${providers.length === 1 ? ` at ${providers[0]}` : ''}`);
	}
	if (c.sending) parts.push(`${c.sending} sending now`);
	if (c.waiting) parts.push(`${c.waiting.toLocaleString()} waiting`);
	parts.push(answered);
	return { text: `OpenRouter: ${parts.join(' · ')}`, warn: false };
}
