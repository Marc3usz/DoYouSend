<script lang="ts">
	import type { PageProps } from './$types';
	import ThreadView from './ThreadView.svelte';

	let { data }: PageProps = $props();
</script>

<!-- A fresh component per conversation: a reply typed to one person must never
     stay in the field when another conversation opens. -->
{#key data.thread.id}
	<ThreadView {data} />
{/key}
