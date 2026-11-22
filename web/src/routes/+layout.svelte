<script lang="ts">
	import '../app.css';
	let { children } = $props();
</script>

<div class="min-h-screen">
	<header class="border-b border-slate-800 px-6 py-4">
		<span class="text-lg font-semibold tracking-tight">Metadatarr</span>
	</header>
	<main class="mx-auto max-w-5xl px-6 py-10">
		{@render children()}
	</main>
</div>
