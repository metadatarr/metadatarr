import { api, type Me } from './api.ts';

// Shared, reactive view of who is signed in.
export const session = $state<{ me: Me | null; error: string | null }>({ me: null, error: null });

export async function refreshSession(): Promise<void> {
	try {
		session.me = await api<Me>('GET', '/api/auth/me');
		session.error = null;
	} catch (e) {
		session.error = (e as Error).message;
	}
}

export async function logout(): Promise<void> {
	await api('POST', '/api/auth/logout');
	await refreshSession();
}
