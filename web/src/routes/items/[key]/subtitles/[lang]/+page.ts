import { redirect } from '@sveltejs/kit';
import { subtitlesHref } from '#lib/api.ts';
import type { PageLoad } from './$types';

// The studio moved into the item page's Subtitles tab (#157): old links keep working.
export const load: PageLoad = ({ params, url }) => {
	redirect(307, subtitlesHref(params.key, params.lang, url.searchParams.get('draft') ?? undefined));
};
