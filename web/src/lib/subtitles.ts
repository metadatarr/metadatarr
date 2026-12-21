import { ApiError, type SubtitleDraft, type SubtitleDraftView, type SubtitleState, type SubtitleStream } from '#lib/api.ts';
import { subFormat } from '#lib/flags.ts';

// What the subtitle screens share: starting a draft and naming a track.

/** A film or an episode to get a subtitle for. */
export type Wanted = { rating_key: string; lang: string; state: SubtitleState; label: string };

/** Where a draft starts: a file, a track already in Plex, a search result
 * ("source:id", downloaded now) or nothing, to write each line by hand. */
export type DraftFrom = { file: File } | { stream: number; plexSync?: boolean } | { candidate: string } | { blank: true };

/** Makes a draft, timed on a subtitle Plex has (reference 0: the server picks it). Nothing goes to Plex. */
export async function makeDraft(key: string, lang: string, from: DraftFrom, reference = 0): Promise<SubtitleDraftView> {
	const form = new FormData();
	form.set('lang', lang);
	if (reference) form.set('reference', String(reference));
	if ('file' in from) form.set('file', from.file);
	else if ('candidate' in from) form.set('candidate', from.candidate);
	else if ('blank' in from) form.set('blank', '1');
	else {
		form.set('stream', String(from.stream));
		if (from.plexSync) form.set('plex_sync', '1');
	}
	const res = await fetch(`/api/items/${key}/subtitles/drafts`, { method: 'POST', body: form, credentials: 'same-origin' });
	const data = await res.json().catch(() => ({}));
	if (!res.ok) throw new ApiError(res.status, data.error ?? `HTTP ${res.status}`, data);
	return data;
}

/** The files a subtitle can be read from. */
export const subtitleFiles = '.srt,.ass,.ssa,.vtt,text/plain';

/** The Plex track a draft was made from or written to, 0 for none. */
export const trackOf = (d: SubtitleDraft) => d.plex_stream_id || Number(d.source.match(/^Plex (?:sync of )?track #(\d+)$/)?.[1] ?? 0);

/** Where a draft comes from, in words. */
export const draftFrom = (d: SubtitleDraft) => (/^Plex (?:sync of )?track #\d+$/.test(d.source) ? 'Copy of a track in Plex' : d.source);

/** "External · SRT · forced" */
export const trackKind = (s: SubtitleStream) =>
	[s.kind === 'external' ? 'External' : 'In the video', s.kind === 'image' || s.timing_only ? 'pictures' : subFormat(s.codec), s.forced ? 'forced' : '', s.hearing_impaired ? 'for the deaf' : ''].filter(Boolean).join(' · ');

/** A spending limit a quarter over the estimate, in whole cents. */
export const limitFor = (cost: number) => Math.max(0.01, Math.ceil(cost * 125) / 100);
