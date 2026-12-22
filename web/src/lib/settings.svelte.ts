import { api, type Setting } from '#lib/api.ts';

// The server's settings, read when a Settings page opens and after each save.
const state = $state<{ list: Setting[] | null; error: string }>({ list: null, error: '' });

export const settings = {
	get ready() {
		return state.list !== null;
	},
	get error() {
		return state.error;
	},
	get: (key: string) => state.list?.find((s) => s.key === key),
	async load() {
		try {
			state.list = (await api<{ settings: Setting[] }>('GET', '/api/settings')).settings;
			state.error = '';
		} catch (e) {
			state.error = (e as Error).message;
		}
	},
	/** null puts a setting back to its default. */
	async save(changes: Record<string, string | null>) {
		state.list = (await api<{ settings: Setting[] }>('PUT', '/api/settings', changes)).settings;
	}
};

export const sections = [
	{ href: '/settings/connections', label: 'Connections', about: 'Plex, TMDB, subtitles, webhook' },
	{ href: '/settings/ai', label: 'AI', about: 'Models, presets, web search, lab' },
	{ href: '/settings/subtitles', label: 'Subtitles', about: 'Score to write, timing limit' },
	{ href: '/settings/checks', label: 'Checks and artwork', about: 'What is checked, sizes, languages' },
	{ href: '/settings/system', label: 'Account and system', about: 'Theme, log level, version' }
] as const;

// "Find a setting…": what each one is called here, and other words for it. The
// part after # is the id of its row.
const index: { label: string; words?: string; href: string }[] = [
	{ label: 'Plex server', words: 'change', href: '/settings/connections#plex' },
	{ label: 'TMDB', words: 'token key artwork text', href: '/settings/connections#tmdb' },
	{ label: 'fanart.tv', words: 'key logos personal', href: '/settings/connections#fanart' },
	{ label: 'OpenSubtitles.com', words: 'key username password download source', href: '/settings/connections#opensubtitles' },
	{ label: 'OpenRouter', words: 'ai key balance endpoint address gateway', href: '/settings/connections#openrouter' },
	{ label: 'Media files', words: 'hard link torrent volumes folders disk docker', href: '/settings/connections#media' },
	{ label: 'Plex webhook', words: 'address secret rescan', href: '/settings/connections#webhook' },
	{ label: 'Model that translates texts', words: 'ai translation title summary', href: '/settings/ai#ai_model_translate' },
	{ label: 'Model that writes from the web', words: 'ai description', href: '/settings/ai#ai_model_web' },
	{ label: 'Model that writes without a source', words: 'ai draft', href: '/settings/ai#ai_model_draft' },
	{ label: 'Model that makes logos', words: 'ai image', href: '/settings/ai#ai_model_logo' },
	{ label: 'Model that reads picture subtitles', words: 'ai pgs image', href: '/settings/ai#ai_model_image_text' },
	{ label: 'Model that checks subtitles', words: 'ai score', href: '/settings/ai#ai_model_subtitle' },
	{ label: 'Web search', words: 'ai results', href: '/settings/ai#ai_web_search' },
	{ label: 'Translation presets', words: 'ai subtitle models batch price whisper audio', href: '/settings/presets' },
	{ label: 'Translation lab', words: 'ai compare mix', href: '/settings/lab' },
	{ label: 'Score to write to Plex', words: 'subtitle review minimum 85 ai checks', href: '/settings/subtitles#subtitle_ai_checks_min' },
	{ label: 'Skip videos already in your language', words: 'subtitle audio', href: '/settings/subtitles#subtitle_skip_audio' },
	{ label: 'In sync from', words: 'subtitle sync limit threshold', href: '/settings/subtitles#subtitle_sync_threshold' },
	{ label: 'Languages the timing comes from', words: 'subtitle reference', href: '/settings/subtitles#subtitle_reference_langs' },
	{ label: 'Language of each library', words: 'target french', href: '/settings/checks#languages' },
	{ label: 'Checks', words: 'weight health score enable size', href: '/settings/checks#checks' },
	{ label: 'Artwork languages', words: 'poster background logo square', href: '/settings/checks#artwork' },
	{ label: 'Theme', words: 'dark light', href: '/settings/system#theme' },
	{ label: 'Log level', words: 'debug', href: '/settings/system#log_level' },
	{ label: "What's new", words: 'version release notes', href: '/settings/system#version' },
	{ label: 'Sign out', words: 'account plex', href: '/settings/system#account' }
];

export function findSettings(query: string) {
	const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
	return words.length ? index.filter((x) => words.every((w) => `${x.label} ${x.words ?? ''}`.toLowerCase().includes(w))).slice(0, 8) : [];
}
