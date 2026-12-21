import { redirect } from '@sveltejs/kit';

// The subtitles are a view of the Library (#257): old links keep working.
export const load = () => redirect(307, '/library?view=subtitles');
