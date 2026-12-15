<script lang="ts" module>
	// One step of a job (#157, storyboard 10e): done, running now, or still to come.
	export type JobStep = { label: string; note: string; state: 'done' | 'running' | 'waiting' | 'failed' | 'slow' }; // slow: waiting on a provider (#199)
</script>

<script lang="ts">
	// The steps of a job's kind, as boxes: the plan sheet lists the same ones.
	let { steps }: { steps: JobStep[] } = $props();
	const fill: Record<JobStep['state'], string> = { done: 'bg-grass', running: 'bg-sky', waiting: 'bg-paper', failed: 'bg-cherry', slow: 'bg-sun' };
</script>

<ol class="mt-4 grid gap-2 sm:auto-cols-fr sm:grid-flow-col" aria-label="Steps">
	{#each steps as s, i (i)}
		<li class="rounded-xl border-[3px] border-line px-3 py-2 {fill[s.state]}" aria-current={s.state === 'running' || s.state === 'slow' ? 'step' : undefined}>
			<b class="block">{i + 1} {s.label}</b>
			<span class="text-sm">{s.note}</span>
		</li>
	{/each}
</ol>
