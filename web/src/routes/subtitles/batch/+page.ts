import { redirect } from '@sveltejs/kit';

// An old address: the search is one of the jobs (#257).
export const load = () => redirect(307, '/jobs/find');
