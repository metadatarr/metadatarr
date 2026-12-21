<script lang="ts">
	import ServerList from '#lib/components/ServerList.svelte';
</script>

<div class="mx-auto max-w-xl pt-12">
	<h1 class="text-3xl">Choose your Plex server</h1>
	<p class="mt-2 mb-6 text-muted">Only the servers your account owns are listed. Your account becomes the admin of this Metadatarr, and the fastest way to reach the server is chosen for you.</p>
	<ServerList />
</div>
