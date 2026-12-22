// The sound wave of the timeline (#294), drawn from the audio the player already
// loads: each stretch is decoded in the browser. No server work, no other stream.

const BUCKET = 50; // ms

/** The MP3 frames of an appended segment: an MP4 fragment keeps them in mdat. */
function framesOf(data: Uint8Array): Uint8Array | null {
	const view = new DataView(data.buffer, data.byteOffset, data.byteLength);
	const type = (at: number) => String.fromCharCode(...data.subarray(at + 4, at + 8));
	if (data.length < 8 || !['ftyp', 'styp', 'moof', 'moov'].includes(type(0))) return data;
	const parts: Uint8Array[] = [];
	for (let at = 0; at + 8 <= data.length; ) {
		const size = view.getUint32(at);
		if (size < 8) break;
		if (type(at) === 'mdat') parts.push(data.subarray(at + 8, at + size));
		at += size;
	}
	if (!parts.length) return null;
	const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
	parts.reduce((at, p) => (out.set(p, at), at + p.length), 0);
	return out;
}

export class Wave {
	/** Goes up when more of the wave is known. */
	version = $state(0);
	#peaks = new Map<number, number>();
	#ctx: OfflineAudioContext | null = null;

	async add(at: number, data: Uint8Array) {
		const frames = framesOf(data);
		if (!frames) return;
		try {
			this.#ctx ??= new OfflineAudioContext(1, 1, 22050);
			const audio = await this.#ctx.decodeAudioData(frames.slice().buffer);
			const sound = audio.getChannelData(0);
			const per = (audio.sampleRate * BUCKET) / 1000;
			const first = Math.round((at * 1000) / BUCKET);
			for (let k = 0; k * per < sound.length; k++) {
				let max = 0;
				for (let i = Math.floor(k * per); i < Math.min(sound.length, (k + 1) * per); i += 4) max = Math.max(max, Math.abs(sound[i]));
				this.#peaks.set(first + k, max);
			}
			this.version++;
		} catch {
			// not decodable here: that stretch has no wave
		}
	}

	/** The loudest moment of a stretch; undefined when not loaded. */
	level(from: number, to: number): number | undefined {
		let max: number | undefined;
		for (let k = Math.floor(from / BUCKET); k <= Math.floor((to - 1) / BUCKET); k++) {
			const v = this.#peaks.get(k);
			if (v !== undefined) max = Math.max(max ?? 0, v);
		}
		return max;
	}
}
