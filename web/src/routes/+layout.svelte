<script lang="ts">
	import '../app.css';
	import { page } from '$app/state';
	import Login from '#lib/components/Login.svelte';
	import Mascot from '#lib/components/Mascot.svelte';
	import ReleaseNotes from '#lib/components/ReleaseNotes.svelte';
	import ServerSelect from '#lib/components/ServerSelect.svelte';
	import { api } from '#lib/api.ts';
	import { logout, refreshSession, session } from '#lib/session.svelte.ts';
	import { trackHistory } from '#lib/nav.svelte.ts';

	trackHistory();

	let { children } = $props();

	// app.html sets data-theme before first paint (saved choice, else the system setting).
	let dark = $state(document.documentElement.dataset.theme === 'dark');
	function toggleTheme() {
		dark = !dark;
		const theme = dark ? 'dark' : 'light';
		document.documentElement.dataset.theme = theme;
		try {
			localStorage.setItem('metadatarr.theme', theme);
		} catch {
			// storage unavailable: the choice lasts for this page only
		}
	}

	const nav = [
		{ href: '/', label: 'Libraries' },
		{ href: '/logos', label: 'Missing logos' },
		{ href: '/subtitles', label: 'Subtitles' },
		{ href: '/jobs', label: 'Jobs' },
		{ href: '/settings', label: 'Settings' }
	];
	// Library and item pages live under "Libraries"; an item's studio under "Subtitles".
	const studio = $derived(/^\/items\/[^/]+\/subtitles\//.test(page.url.pathname));
	const active = (href: string) =>
		href === '/'
			? !studio && !['/logos', '/subtitles', '/jobs', '/settings'].some((p) => page.url.pathname.startsWith(p))
			: page.url.pathname.startsWith(href) || (href === '/subtitles' && studio);

	let navEl = $state<HTMLElement>();
	// Keep the active item visible when the nav scrolls sideways (mobile).
	$effect(() => {
		page.url.pathname;
		navEl?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest', inline: 'center' });
	});

	$effect(() => {
		refreshSession();
	});

	// The Jobs badge (#40): AI translations still running, polled while signed in.
	let running = $state(0);
	$effect(() => {
		if (!session.me?.authenticated || session.me.setup_required) return;
		const poll = () => api<{ running: number }>('GET', '/api/jobs/active').then((r) => (running = r.running)).catch(() => {});
		poll();
		const t = setInterval(poll, 15000);
		return () => clearInterval(t);
	});
</script>

<div class="min-h-screen">
	<!-- Below 1024 px the nav takes its own row under the logo and the controls, and scrolls sideways. -->
	<header class="flex flex-wrap items-center gap-x-3 gap-y-2 border-b-3 border-line bg-sun px-4 text-on-fill py-3 sm:gap-x-6 sm:px-6">
		<a href="/" class="flex items-center gap-2 text-xl font-semibold sm:text-2xl">
			<Mascot class="h-8 w-8 sm:h-10 sm:w-10" />
			Metadatarr
		</a>
		{#if session.me?.authenticated && !session.me.setup_required}
			<nav bind:this={navEl} class="nav-scroll order-last -mx-1 flex w-full flex-nowrap gap-1 overflow-x-auto px-1 text-sm font-medium whitespace-nowrap lg:order-none lg:mx-0 lg:w-auto lg:overflow-visible lg:px-0">
				{#each nav as n (n.href)}
					<!-- With jobs running, Jobs opens on them (not on the filter remembered from the last visit). -->
					<a href={n.href === '/jobs' && running ? '/jobs?state=running' : n.href} aria-current={active(n.href) ? 'page' : undefined}
						class="shrink-0 rounded-full border-2 px-3 py-1 {active(n.href)
							? 'border-line bg-card text-ink'
							: 'border-transparent hover:border-line'}">{n.label}{#if n.href === '/jobs' && running}
							<span class="ml-1 rounded-full bg-cherry px-1.5 text-xs text-on-fill" aria-label="{running} running">{running}</span>{/if}</a>
				{/each}
			</nav>
		{/if}
		<div class="ml-auto flex items-center gap-2 text-sm whitespace-nowrap sm:gap-3">
			<ReleaseNotes />
			<button class="btn-sticker bg-card px-2 py-0.5 text-ink" onclick={toggleTheme}
				aria-label={dark ? 'Switch to light paper' : 'Switch to dark paper'} title={dark ? 'Light paper' : 'Dark paper'}>
				{dark ? '☀' : '☾'}
			</button>
		{#if session.me?.authenticated}
				{#if session.me.user?.thumb}
					<img src={session.me.user.thumb} alt="" class="h-7 w-7 rounded-full" />
				{/if}
				<span class="hidden sm:inline">{session.me.user?.username}</span>
				<button class="font-medium hover:underline" onclick={logout}>Sign out</button>
		{/if}
		</div>
	</header>
	<!-- The library matrix and the subtitle studio get the full width so their columns fit. -->
	<main class="mx-auto {['/libraries/[key]', '/subtitles', '/subtitles/review', '/jobs'].includes(page.route.id ?? '') || (page.route.id === '/items/[key]' && page.url.searchParams.get('tab') === 'subtitles') ? 'max-w-screen-2xl' : 'max-w-5xl'} px-4 py-8 sm:px-6 sm:py-10">
		{#if session.error}
			<p class="text-danger">Backend unreachable: {session.error}</p>
		{:else if session.me === null}
			<p class="text-muted">Loading…</p>
		{:else if !session.me.authenticated}
			<Login setupRequired={session.me.setup_required} />
		{:else if session.me.setup_required}
			<ServerSelect />
		{:else}
			{@render children()}
		{/if}
	</main>
</div>

<style>
	.nav-scroll {
		scrollbar-width: none;
	}
	.nav-scroll::-webkit-scrollbar {
		display: none;
	}
</style>
