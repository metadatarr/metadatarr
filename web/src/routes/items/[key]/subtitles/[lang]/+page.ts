import { redirect } from '@sveltejs/kit';
import { subtitlesHref } from '#lib/api.ts';
import type { PageLoad } from './$types';

// The editor of one draft; without one, the item's Subtitles tab.
export const load: PageLoad = ({ params, url }) => {
	if (!url.searchParams.get('draft')) redirect(307, subtitlesHref(params.key, params.lang));
};
