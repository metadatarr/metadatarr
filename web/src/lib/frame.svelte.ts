// State of the application frame: the counts of the side menu and the status
// bar (polled from /api/status), the running version and what the page lists.
import { api, type Scan } from '#lib/api.ts';

type FrameStatus = {
	running: number;
	review: number;
	spent_month: number;
	balance: number | null;
	scan: Scan | null;
	libraries: { key: string; title: string; type: 'movie' | 'show'; count: number }[];
};

const MENU_KEY = 'metadatarr.menu';
function savedCollapsed(): boolean {
	try {
		return localStorage.getItem(MENU_KEY) === 'collapsed';
	} catch {
		return false;
	}
}

export const frame = $state<{
	status: FrameStatus | null;
	failed: boolean; // the last read failed: the counts may be out of date
	version: string | null;
	openNotes: (() => void) | null; // "What's new", once the version is a release
	listed: string; // the status bar's left side
	collapsed: boolean;
	dark: boolean;
	busy: boolean; // a page's own bar replaces the phone tabs (selecting rows)
	full: boolean; // a page takes the whole window: no menu, status bar or tabs (the editor)
}>({
	status: null, failed: false, version: null, openNotes: null, listed: '', collapsed: savedCollapsed(), busy: false, full: false,
	dark: document.documentElement.dataset.theme === 'dark' // set by app.html before first paint
});

export async function refreshStatus(): Promise<void> {
	try {
		frame.status = await api<FrameStatus>('GET', '/api/status');
		frame.failed = false;
	} catch {
		frame.failed = true;
	}
}

function remember(key: string, value: string) {
	try {
		localStorage.setItem(key, value);
	} catch {
		// storage unavailable: the choice lasts for this page only
	}
}

export function toggleMenu() {
	frame.collapsed = !frame.collapsed;
	remember(MENU_KEY, frame.collapsed ? 'collapsed' : 'open');
}

export function setTheme(theme: 'dark' | 'light') {
	frame.dark = theme === 'dark';
	document.documentElement.dataset.theme = theme;
	remember('metadatarr.theme', theme);
}

// The five main destinations: the side menu, and the bottom tabs on a phone.
export const destinations = [
	{ href: '/', label: 'Overview', icon: 'overview' },
	{ href: '/library', label: 'Library', icon: 'library' },
	{ href: '/review', label: 'Review', icon: 'review' },
	{ href: '/jobs', label: 'Jobs', icon: 'jobs' },
	{ href: '/settings', label: 'Settings', icon: 'settings' }
] as const;

// The destination a page belongs to.
export function destinationOf(path: string): string {
	if (path === '/') return '/';
	if (path.startsWith('/review')) return '/review';
	if (path.startsWith('/jobs')) return '/jobs';
	if (path.startsWith('/settings')) return '/settings';
	return '/library';
}
// With jobs running, Jobs opens on them (not on the filter of the last visit).
export const destinationHref = (href: string) => (href === '/jobs' && frame.status?.running ? '/jobs?state=running' : href);
