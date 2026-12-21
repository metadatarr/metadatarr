import { redirect } from '@sveltejs/kit';
import { libraryHref } from '#lib/library.ts';
import type { PageLoad } from './$types';

// A library is a filter of the Library list (#257): old links keep working.
export const load: PageLoad = ({ params, url }) => redirect(307, libraryHref(params.key, url.searchParams.get('failing') ?? ''));
