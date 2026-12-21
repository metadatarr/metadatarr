<script lang="ts" module>
	/** One step of a job: done, running now, still to come, not needed, or stopped. */
	export type JobStep = { label: string; note: string; state: 'done' | 'running' | 'todo' | 'off' | 'slow' | 'wait' | 'failed'; cost?: string };
</script>

<script lang="ts">
	let { steps }: { steps: JobStep[] } = $props();
	const dot: Record<JobStep['state'], string> = {
		done: 'bg-grass', running: 'bg-sky', todo: 'border-2 border-muted', off: 'border-2 border-line', slow: 'bg-sun', wait: 'bg-wait', failed: 'bg-cherry'
	};
</script>

<ol class="divide-y divide-line border-y border-line" aria-label="Steps">
	{#each steps as s (s.label)}
		<li class="flex gap-3 py-2" aria-current={s.state === 'running' || s.state === 'slow' ? 'step' : undefined}>
			<span class="mt-1.5 size-2.5 shrink-0 rounded-full {dot[s.state]}" aria-hidden="true"></span>
			<div class="min-w-0 flex-1"><b class="font-semibold {s.state === 'off' ? 'text-muted' : ''}">{s.label}</b><span class="block text-sm text-muted">{s.note}</span></div>
			{#if s.cost}<span class="font-mono text-sm text-muted">{s.cost}</span>{/if}
		</li>
	{/each}
</ol>
