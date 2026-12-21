<script lang="ts">
	import '../app.css';
	import { afterNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import Login from '#lib/components/Login.svelte';
	import PhoneTabs from '#lib/components/PhoneTabs.svelte';
	import ReleaseNotes from '#lib/components/ReleaseNotes.svelte';
	import ServerSelect from '#lib/components/ServerSelect.svelte';
	import SideMenu from '#lib/components/SideMenu.svelte';
	import StatusBar from '#lib/components/StatusBar.svelte';
	import { frame, refreshStatus } from '#lib/frame.svelte.ts';
	import { refreshSession, session } from '#lib/session.svelte.ts';
	import { trackHistory } from '#lib/nav.svelte.ts';

	trackHistory();

	let { children } = $props();

	const ready = $derived(!!session.me?.authenticated && !session.me.setup_required);

	$effect(() => {
		refreshSession();
	});

	// The menu's counts and the status bar: read on each page change and every 15 s.
	$effect(() => {
		if (!ready) return;
		let disposed = false;
		let timer: ReturnType<typeof setTimeout>;
		async function poll() {
			if (!document.hidden) await refreshStatus();
			if (!disposed) timer = setTimeout(poll, 15000);
		}
		poll();
		return () => {
			disposed = true;
			clearTimeout(timer);
		};
	});
	afterNavigate((nav) => {
		if (ready && nav.type !== 'enter') refreshStatus();
	});
</script>

<ReleaseNotes />
{#if ready && !session.error}
	<div class="flex h-dvh overflow-hidden">
		<a class="sr-only z-50 bg-card focus:not-sr-only focus:absolute focus:p-3" href="#main-content">Skip to content</a>
		<SideMenu />
		<div class="flex min-w-0 flex-1 flex-col">
			<main id="main-content" tabindex="-1" class="flex min-h-0 flex-1 flex-col outline-none">
				<!-- A library page reads its filters once, when it opens. -->
				{#key page.route.id === '/libraries/[key]' && page.params.key}{@render children()}{/key}
			</main>
			<StatusBar />
			<PhoneTabs />
		</div>
	</div>
{:else}
	<main id="main-content" class="px-4 pb-10">
		{#if session.error}
			<p class="mx-auto mt-16 max-w-md text-danger" role="alert">Metadatarr does not answer: {session.error}</p>
		{:else if session.me === null}
			<p class="mt-16 text-center text-muted">Loading…</p>
		{:else if !session.me.authenticated}
			<Login setupRequired={session.me.setup_required} />
		{:else}
			<ServerSelect />
		{/if}
		{#if frame.version}<p class="mt-6 text-center text-xs text-muted">Metadatarr {frame.version}</p>{/if}
	</main>
{/if}
