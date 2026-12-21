import { api, type Scan } from '#lib/api.ts';

// Follows the latest scan and starts new ones. onfinished runs whenever the latest
// scan is known to be over (on start and when a running one completes).
export class Scans {
	scan = $state<Scan | null>(null);
	error = $state('');
	stale = $state(false); // the status can't be read: its last value stays
	updated = $state('');
	reading = $state(false);
	#starting = $state(false);
	#onfinished: () => Promise<void>;
	#stopped = false;
	#retries = 0;
	#timer: ReturnType<typeof setTimeout> | undefined;

	running = $derived(this.scan?.status === 'running');
	blocked = $derived(this.running || this.#starting || this.reading || this.stale);

	constructor(onfinished: () => Promise<void>) {
		this.#onfinished = onfinished;
	}

	// Retry status reads only. A lost POST response may still mean Plex is scanning.
	poll = async () => {
		if (this.#stopped || this.reading) return;
		clearTimeout(this.#timer);
		this.reading = true;
		try {
			this.scan = (await api<{ scan: Scan | null }>('GET', '/api/scans/latest')).scan;
			if (this.#stopped) return;
			if (this.running) this.#timer = setTimeout(this.poll, 1000);
			else await this.#onfinished();
			this.stale = false;
			this.#retries = 0;
			this.updated = new Date().toLocaleTimeString();
		} catch {
			this.stale = true;
			if (!this.#stopped) this.#timer = setTimeout(this.poll, Math.min(30_000, 2000 * 2 ** this.#retries++));
		} finally {
			this.reading = false;
		}
	};

	// One library, or all of them.
	async start(libraryKey = '') {
		if (this.blocked) return;
		this.#starting = true;
		this.error = '';
		try {
			this.scan = (await api<{ scan: Scan }>('POST', '/api/scans', { library_key: libraryKey })).scan;
			this.updated = new Date().toLocaleTimeString();
		} catch (e) {
			this.error = (e as Error).message;
		} finally {
			if (!this.#stopped) this.#timer = setTimeout(() => {
				this.#starting = false;
				this.poll();
			}, 500);
		}
	}

	stop() {
		this.#stopped = true;
		clearTimeout(this.#timer);
	}
}
