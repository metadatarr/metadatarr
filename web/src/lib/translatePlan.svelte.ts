import { api, usd, type AIPreset, type TranslatePlan } from '#lib/api.ts';
import { limitFor, type Wanted } from '#lib/subtitles.ts';

// An AI translation plan (#222): the server prices it in the background, so it
// can be left and opened again. Nothing is translated before start().
export class Plan {
	data = $state.raw<TranslatePlan | null>(null);
	presets = $state.raw<AIPreset[]>([]);
	error = $state('');
	busy = $state(false);
	readPictures = $state(true); // items with picture subtitles only: AI reads them first
	#onstarted: (id: string) => void;
	#timer: ReturnType<typeof setTimeout> | undefined;
	#stopped = false;

	constructor(onstarted: (id: string) => void) {
		this.#onstarted = onstarted;
	}

	pricing = $derived(this.data?.state === 'pricing');
	starting = $derived(this.data?.state === 'starting');
	waiting = $derived(this.pricing && !!this.data?.start); // started, once priced
	over = $derived(this.data?.state === 'priced' && this.data.start?.over ? this.data.start : undefined);
	pictures = $derived(this.readPictures ? (this.data?.pgs ?? 0) : 0);
	#picturesCost = $derived(this.readPictures ? (this.data?.pgs_cost ?? 0) : 0);
	count = $derived((this.data?.groups ?? []).reduce((n, g) => n + g.n, 0) + this.pictures);
	cost = $derived((this.data?.total ?? 0) + this.#picturesCost);
	projected = $derived((this.data?.projected ?? 0) + this.#picturesCost);
	limit = $derived(limitFor(this.projected));

	startLabel = $derived.by(() => {
		if (this.pricing || !this.data) return this.data ? `Start once priced, up to ${usd(this.limit)}` : 'Counting the price…';
		return `Translate ${this.count === 1 ? 'it' : this.count}, about ${usd(this.cost)}`;
	});
	ready = $derived(!!this.data && !this.busy && !this.waiting && !this.starting && (this.pricing || this.count > 0));

	#act = async (method: 'GET' | 'POST' | 'PATCH' | 'DELETE', path: string, body?: unknown) => {
		this.busy = true;
		this.error = '';
		try {
			return await api<TranslatePlan>(method, `/api/subtitles/translate/plans${path}`, body);
		} catch (e) {
			this.error = (e as Error).message;
			return null;
		} finally {
			this.busy = false;
		}
	};
	async create(items: Wanted[]) {
		if (!this.presets.length) this.#loadPresets();
		const made = await this.#act('POST', '', { items: items.map(({ rating_key, lang }) => ({ rating_key, lang })) });
		if (made) await this.follow(made.id);
	}
	/** Reads the plan until it is priced. */
	async follow(id: string) {
		if (!this.presets.length) this.#loadPresets();
		clearTimeout(this.#timer);
		try {
			const plan = await api<TranslatePlan>('GET', `/api/subtitles/translate/plans/${id}`);
			if (this.#stopped) return;
			if (!this.data && plan.start) this.readPictures = plan.start.read_pgs;
			this.data = plan;
			if (plan.state === 'started') return this.#onstarted(plan.id);
			if (plan.state !== 'priced') this.#timer = setTimeout(() => this.follow(id), 2000);
		} catch (e) {
			this.error = (e as Error).message;
		}
	}
	#loadPresets = () => api<{ presets: AIPreset[] }>('GET', '/api/ai/presets').then((r) => (this.presets = r.presets)).catch(() => {});
	#change = async (method: 'POST' | 'PATCH', path: string, body: unknown) => {
		const id = this.data!.id;
		const plan = await this.#act(method, `/${id}${path}`, body);
		if (!plan) return;
		this.data = plan;
		await this.follow(id);
	};
	pick = (group: string, preset: number) => this.#change('PATCH', '', { preset: { [group]: preset } });
	/** Asked while it is being priced, it starts by itself when the price stays under the limit. */
	start = (reviewAll: boolean) => this.#change('POST', '/start', { review_all: reviewAll, read_pgs: this.readPictures, limit: this.pricing ? this.limit : 0 });
	cancelStart = () => this.#change('PATCH', '', { cancel_start: true });
	async discard() {
		if (!this.data) return true;
		if (!(await this.#act('DELETE', `/${this.data.id}`))) return false;
		clearTimeout(this.#timer);
		this.data = null;
		return true;
	}
	stop() {
		this.#stopped = true;
		clearTimeout(this.#timer);
	}
}
