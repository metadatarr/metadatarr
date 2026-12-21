import { redirect } from '@sveltejs/kit';

// Review is one inbox (#257): old links keep working.
export const load = ({ url }: { url: URL }) => redirect(307, `/review${url.search}`);
