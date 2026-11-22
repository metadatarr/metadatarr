// Thin fetch wrapper for the Metadatarr API (same origin, cookie session).

export class ApiError extends Error {
	constructor(
		public status: number,
		message: string,
		public body: Record<string, unknown> = {}
	) {
		super(message);
	}
}

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
	const res = await fetch(path, {
		method,
		headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body),
		credentials: 'same-origin'
	});
	const text = await res.text();
	const data = text ? JSON.parse(text) : {};
	if (!res.ok && res.status !== 202) {
		throw new ApiError(res.status, data.error ?? `HTTP ${res.status}`, data);
	}
	return data as T;
}

export type ServerView = { id: string; name: string; url: string; version: string };

export type Me = {
	authenticated: boolean;
	setup_required: boolean;
	user?: { username: string; thumb: string };
	server?: ServerView | null;
};

export type ServerInfo = {
	id: string;
	name: string;
	version: string;
	online: boolean;
	connections: number;
};

export type Library = {
	key: string;
	title: string;
	type: 'movie' | 'show';
	language: string;
	scanned_at: string | null;
	counts: Record<string, number>;
};

export type Scan = {
	id: number;
	library_key: string;
	status: 'running' | 'completed' | 'failed' | 'cancelled';
	total: number;
	done: number;
	error?: string;
	started_at: string;
	finished_at?: string;
};
