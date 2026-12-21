<script lang="ts">
	import { usd } from '#lib/api.ts';
	import { frame } from '#lib/frame.svelte.ts';
	import { ago } from '#lib/time.ts';

	const st = $derived(frame.status);
	const scan = $derived(st?.scan);
</script>

<footer class="hidden h-[34px] shrink-0 items-center gap-[18px] border-t border-line bg-menu px-4 text-xs whitespace-nowrap text-muted md:flex">
	<span class="flex min-w-0 items-center gap-1.5">
		<span class="size-[7px] shrink-0 rounded-full {frame.failed ? 'bg-cherry' : 'bg-grass'}" aria-hidden="true"></span>
		<span class="truncate">{frame.failed ? 'Status unavailable, retrying' : frame.listed}</span>
	</span>
	<span class="flex-1"></span>
	{#if scan?.status === 'running'}<a href="/" class="text-run hover:underline">Scanning {scan.done} / {scan.total || '?'}</a>
	{:else if scan?.status === 'failed'}<a href="/" class="text-danger hover:underline">Last scan failed</a>
	{:else if scan?.finished_at}<span>Scan idle · {ago(scan.finished_at)}</span>{/if}
	{#if st?.running}<a href="/jobs?state=running" class="text-run hover:underline">{st.running} job{st.running === 1 ? '' : 's'} running</a>{/if}
	{#if st && st.balance !== null}<span>OpenRouter <b class="font-mono font-medium text-ink">{usd(st.balance)}</b></span>{/if}
	{#if st && (st.balance !== null || st.spent_month > 0)}<span>This month <b class="font-mono font-medium text-ink">{usd(st.spent_month)}</b></span>{/if}
</footer>
