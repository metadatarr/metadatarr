import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

// All tracks merged into the one subtitle list (#157): old links keep working,
// their tab becomes the list's filter.
const filterOf: Record<string, string> = {
	attention: 'attention', in_progress: 'in_progress', ready: 'review', missing: 'missing', desync: 'desync',
	unchecked: 'unmeasured', synced: 'synced', no_reference: 'no_reference', forced_only: 'forced_only',
	skipped_audio: 'skipped', all: 'all'
};

export const load: PageLoad = ({ url }) => {
	const qs = new URLSearchParams();
	const f = filterOf[url.searchParams.get('tab') ?? ''];
	if (f) qs.set('f', f);
	for (const k of ['library', 'q', 'audio']) {
		const v = url.searchParams.get(k);
		if (v) qs.set(k, v);
	}
	redirect(307, `/subtitles${qs.size ? `?${qs}` : ''}`);
};
