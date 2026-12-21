import { api } from '#lib/api.ts';

// The AI checks score from which a subtitle is written to Plex with no review
// (setting subtitle_ai_checks_min). The server owns the value: screens read it
// here instead of printing a fixed number.
export const checksMin = $state({ value: 85 });

let loading: Promise<void> | undefined;

export function loadChecksMin(force = false): Promise<void> {
	if (!loading || force) {
		loading = api<{ checks_min: number }>('GET', '/api/subtitles/check')
			.then((r) => {
				if (r.checks_min > 0) checksMin.value = r.checks_min;
			})
			.catch(() => {
				loading = undefined;
			});
	}
	return loading;
}
