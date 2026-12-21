import { api, type AIJob, type AIPreset, type AudioEstimate } from '#lib/api.ts';
import { limitFor } from '#lib/subtitles.ts';

// A subtitle made from the audio (#239): what it would cost for the chosen
// track, preset and languages. One film or episode at a time.
export class AudioPlan {
	est = $state.raw<AudioEstimate | null>(null);
	presets = $state.raw<AIPreset[]>([]);
	error = $state('');
	busy = $state(false);
	stream = $state(0); // 0: the server picks the original language
	preset = $state(0);
	target = $state(true); // the subtitle in the wanted language
	spoken = $state(false); // and one in the language spoken
	#lang: string;
	#url: string;
	#last = 0;

	constructor(key: string, lang: string) {
		this.#lang = lang;
		this.#url = `/api/items/${key}/subtitles/translate`;
	}

	outputs = $derived([...(this.target ? ['target'] : []), ...(this.spoken && !this.est?.same_language ? ['audio'] : [])]);
	cost = $derived(this.est?.estimate.cost ?? 0);
	limit = $derived(limitFor(this.cost));

	async price() {
		const n = ++this.#last;
		this.busy = true;
		this.error = '';
		try {
			const q = new URLSearchParams({ source: 'audio', lang: this.#lang, audio_stream: String(this.stream), preset: String(this.preset) });
			if (this.outputs.length) q.set('outputs', this.outputs.join(','));
			const est = await api<AudioEstimate>('GET', `${this.#url}?${q}`);
			if (n !== this.#last) return;
			this.est = est;
			this.stream = est.audio.stream;
			if (est.preset) this.preset = est.preset.id;
		} catch (e) {
			if (n === this.#last) this.error = (e as Error).message;
		} finally {
			if (n === this.#last) this.busy = false;
		}
	}
	loadPresets = () => api<{ presets: AIPreset[] }>('GET', '/api/ai/presets').then((r) => (this.presets = r.presets)).catch(() => {});

	/** Starts the job, and gives it back; null when it failed. */
	async start(review: boolean): Promise<AIJob | null> {
		this.busy = true;
		this.error = '';
		try {
			return (await api<{ job: AIJob }>('POST', this.#url, {
				source: 'audio', lang: this.#lang, audio_stream: this.stream, version: this.est?.audio.version ?? 0, outputs: this.outputs, preset: this.preset,
				mode: this.est?.mode ?? 'batch', auto_write: !review
			})).job;
		} catch (e) {
			this.error = (e as Error).message;
			return null;
		} finally {
			this.busy = false;
		}
	}
}
