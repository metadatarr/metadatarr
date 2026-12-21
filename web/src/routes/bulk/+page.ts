import { redirect } from '@sveltejs/kit';

// A batch action is checked in the Review inbox (#257): old links keep working.
export const load = () => redirect(307, '/review/batch');
