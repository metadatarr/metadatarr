// Flags for ISO 639-1 language codes: a language has no flag of its own, so
// each maps to the country most associated with it. Languages without an
// obvious country (Basque, Catalan, Esperanto…) keep their code.
const country: Record<string, string> = {
	ar: 'SA', az: 'AZ', bg: 'BG', bn: 'BD', bs: 'BA', cs: 'CZ', da: 'DK', de: 'DE', el: 'GR', en: 'GB',
	es: 'ES', et: 'EE', fa: 'IR', fi: 'FI', fr: 'FR', ga: 'IE', he: 'IL', hi: 'IN', hr: 'HR', hu: 'HU',
	hy: 'AM', id: 'ID', is: 'IS', it: 'IT', ja: 'JP', ka: 'GE', kk: 'KZ', ko: 'KR', lt: 'LT', lv: 'LV',
	mk: 'MK', ms: 'MY', nb: 'NO', nl: 'NL', nn: 'NO', no: 'NO', pl: 'PL', pt: 'PT', ro: 'RO', ru: 'RU',
	sk: 'SK', sl: 'SI', sq: 'AL', sr: 'RS', sv: 'SE', th: 'TH', tl: 'PH', tr: 'TR', uk: 'UA', ur: 'PK',
	vi: 'VN', zh: 'CN'
};

/** The flag emoji for a language code, or the code itself when there is none. */
export function flag(lang: string): string {
	const cc = country[lang];
	return cc ? String.fromCodePoint(...[...cc].map((ch) => 0x1f1a5 + ch.charCodeAt(0))) : lang;
}

const names = new Intl.DisplayNames(['en'], { type: 'language' });
/** The English name of a language code ("fr" -> "French"). */
export function langName(lang: string): string {
	try {
		return names.of(lang) ?? lang;
	} catch {
		return lang;
	}
}

const formats: Record<string, string> = { subrip: 'SRT', ssa: 'ASS', webvtt: 'VTT', mov_text: 'TX3G', hdmv_pgs_subtitle: 'PGS' };
/** A subtitle codec as its usual format name ("subrip" -> "SRT", "pgs" -> "PGS"). */
export function subFormat(codec: string): string {
	const c = codec.toLowerCase();
	return formats[c] ?? c.toUpperCase();
}
