// "2 min ago", "3 h ago", "5 d ago".
export function ago(ts: string, now = Date.now()): string {
	const min = Math.floor((now - new Date(ts).getTime()) / 60_000);
	if (min < 1) return 'just now';
	if (min < 60) return `${min} min ago`;
	if (min < 48 * 60) return `${Math.floor(min / 60)} h ago`;
	return `${Math.floor(min / 1440)} d ago`;
}
