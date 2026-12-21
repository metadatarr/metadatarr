import { redirect } from '@sveltejs/kit';

// The list of sections is the phone's: a computer shows it beside the first one.
export const load = () => {
	if (matchMedia('(width >= 48rem)').matches) redirect(307, '/settings/connections');
};
