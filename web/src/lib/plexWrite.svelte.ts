// One change to Plex: asked first, sent, then the item as Plex has it now.
import { api, type ItemDetail } from '#lib/api.ts';

type Ask = { title: string; text?: string; action: string };

export class PlexWrite {
	asked = $state.raw<(Ask & { answer: (ok: boolean) => void }) | null>(null);
	busy = $state(false);
	error = $state('');

	/** The updated item, or null when it was cancelled or refused (then error says why). */
	async write(method: 'PUT' | 'PATCH', path: string, body: unknown, ask: Ask): Promise<ItemDetail | null> {
		this.error = '';
		const ok = await new Promise<boolean>((answer) => (this.asked = { ...ask, answer }));
		this.asked = null;
		if (!ok) return null;
		this.busy = true;
		try {
			return (await api<{ item: ItemDetail }>(method, path, body)).item;
		} catch (e) {
			this.error = (e as Error).message;
			return null;
		} finally {
			this.busy = false;
		}
	}
}
