import { aiSteps, type AIPreset, type AIPresetSteps } from '#lib/api.ts';

// AI translation presets (#180): words shared by Settings, the item page, the plan and the job.

// A model's short name: "anthropic/claude-sonnet-5.5" -> "Claude Sonnet 5.5".
export function modelShort(id: string): string {
	const name = (id.split('/').pop() ?? id).replace(/:batch$/, '');
	return name.split('-').map((w) => (/^\d/.test(w) ? w : w.charAt(0).toUpperCase() + w.slice(1))).join(' ');
}

export const reviewLabels: Record<string, string> = {
	off: 'no review',
	doubtful: 'review doubtful lines',
	flagged: 'review flagged lines and 1 in 20',
	all: 'review every line'
};

// What the review reads: off when the review step has no model.
export function reviewOf(steps: AIPresetSteps): 'off' | 'doubtful' | 'flagged' | 'all' {
	const r = steps.review;
	return !r?.model ? 'off' : (r.scope ?? 'flagged');
}

// "Claude Sonnet 5.5 for every step" or "Claude Sonnet 5.5 prepares and reviews, Claude Haiku 5.5 translates".
export function modelsLine(steps: AIPresetSteps): string {
	const on = aiSteps.filter((s) => steps[s]?.model);
	const byModel = new Map<string, string[]>();
	for (const s of on) byModel.set(steps[s]!.model, [...(byModel.get(steps[s]!.model) ?? []), s]);
	if (byModel.size === 1) return `${modelShort([...byModel.keys()][0])} for every step`;
	const verb: Record<string, string> = { prepare: 'prepares', translate: 'translates', review: 'reviews', escalate: 'escalates' };
	return [...byModel.entries()]
		.map(([m, ss]) => {
			const vs = ss.map((x) => verb[x]);
			return `${modelShort(m)} ${vs.length === 1 ? vs[0] : `${vs.slice(0, -1).join(', ')} and ${vs[vs.length - 1]}`}`;
		})
		.join(', ');
}

// "review every line · escalate on" (the plan's and the cards' second line).
export function presetLine(p: Pick<AIPreset, 'steps'>): string {
	return `${reviewLabels[reviewOf(p.steps)]} · escalate ${p.steps.escalate?.model ? 'on' : 'off'}`;
}

export function reasoningLine(steps: AIPresetSteps): string {
	const r = aiSteps.filter((s) => steps[s]?.model).map((s) => steps[s]!.reasoning || 'default');
	return new Set(r).size === 1 ? `reasoning ${r[0]}` : `reasoning ${r.join(' / ')}`;
}

// The price of a typical episode, in the preset's own mode.
export function episodeCost(p: AIPreset): number | undefined {
	if (!p.estimate) return undefined;
	return p.batch ? p.estimate.batch_cost : p.estimate.cost;
}

// A colour per preset, by its place in the list (the storyboard's blue, yellow, purple, …).
const tints = ['bg-run-soft', 'bg-warn-soft', 'bg-danger-soft', 'bg-ok-soft'];
export function presetTint(presets: AIPreset[], id: number): string {
	const i = presets.findIndex((p) => p.id === id);
	return tints[(i < 0 ? 0 : i) % tints.length];
}
