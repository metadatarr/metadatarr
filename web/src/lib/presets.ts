import { aiSteps, type AIPreset, type AIPresetSteps } from '#lib/api.ts';

// AI translation presets (#180): words shared by Settings, the item page, the plan and the job.

// A model's short name: "anthropic/claude-sonnet-5.5" -> "Claude Sonnet 5.5".
export function modelShort(id: string): string {
	const name = (id.split('/').pop() ?? id).replace(/:batch$/, '');
	return name.split('-').map((w) => (/^\d/.test(w) ? w : w.charAt(0).toUpperCase() + w.slice(1))).join(' ');
}

// What the third step reads again, after the translation.
const reviewLabels = {
	off: 'Nothing is read again',
	doubtful: 'Doubtful lines are fixed',
	flagged: 'Doubtful lines are fixed, and 1 line in 20 is read again',
	all: 'Every line is read again'
};

// What the review reads: off when the review step has no model.
export function reviewOf(steps: AIPresetSteps): 'off' | 'doubtful' | 'flagged' | 'all' {
	const r = steps.review;
	return !r?.model ? 'off' : (r.scope ?? 'flagged');
}

// "Claude Sonnet 5.5 for every step" or "Claude Sonnet 5.5 prepares and corrects, Claude Haiku 5.5 translates".
export function modelsLine(steps: AIPresetSteps): string {
	const on = aiSteps.filter((s) => steps[s]?.model);
	const byModel = new Map<string, string[]>();
	for (const s of on) byModel.set(steps[s]!.model, [...(byModel.get(steps[s]!.model) ?? []), s]);
	if (byModel.size === 1) return `${modelShort([...byModel.keys()][0])} for every step`;
	const verb: Record<string, string> = { prepare: 'prepares', translate: 'translates', review: 'corrects', escalate: 'finishes' };
	return [...byModel.entries()]
		.map(([m, ss]) => {
			const vs = ss.map((x) => verb[x]);
			return `${modelShort(m)} ${vs.length === 1 ? vs[0] : `${vs.slice(0, -1).join(', ')} and ${vs[vs.length - 1]}`}`;
		})
		.join(', ');
}

// "Doubtful lines are fixed, the hardest ones translated once more".
export const careLine = (p: Pick<AIPreset, 'steps'>) => `${reviewLabels[reviewOf(p.steps)]}${p.steps.escalate?.model ? ', the hardest ones translated once more' : ''}`;

// The price of a typical episode, in the preset's own mode.
export function episodeCost(p: AIPreset): number | undefined {
	if (!p.estimate) return undefined;
	return p.batch ? p.estimate.batch_cost : p.estimate.cost;
}
