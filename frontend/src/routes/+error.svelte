<script lang="ts">
	import { page } from '$app/state';
	import Icon from '$lib/components/Icon.svelte';

	const titles: Record<number, string> = {
		403: 'Brak dostępu',
		404: 'Nie ma takiej strony',
		500: 'Coś poszło nie tak',
		502: 'Serwer nie odpowiada',
		503: 'Serwer nie odpowiada'
	};

	const status = $derived(page.status);
	const title = $derived(titles[status] ?? (status >= 500 ? 'Coś poszło nie tak' : 'Błąd'));
	// Our own load functions throw Polish messages; SvelteKit's defaults are English.
	const message = $derived(
		status === 404 && page.error?.message === 'Not Found'
			? 'Adres jest błędny albo strona została usunięta.'
			: status >= 500 && (!page.error?.message || page.error.message === 'Internal Error')
				? 'Spróbuj odświeżyć stronę za chwilę.'
				: (page.error?.message ?? '')
	);
</script>

<svelte:head>
	<title>{title} — DoYouSend</title>
</svelte:head>

<section class="card">
	<span class="mark" aria-hidden="true">
		<Icon name={status === 403 ? 'lock' : status === 404 ? 'search' : 'alert-triangle'} size={20} />
	</span>
	<p class="code">Błąd {status}</p>
	<h1>{title}</h1>
	{#if message}<p class="message">{message}</p>{/if}
	<p class="links">
		<a href="/" class="button primary">Strona główna</a>
		<button type="button" onclick={() => history.back()}><Icon name="arrow-left" /> Wróć</button>
		{#if status >= 500}
			<button type="button" onclick={() => location.reload()}
				><Icon name="refresh" /> Odśwież</button
			>
		{/if}
	</p>
</section>

<style>
	section {
		max-width: 32rem;
		margin: var(--space-6) auto;
		padding: var(--space-6);
	}
	.mark {
		display: grid;
		place-items: center;
		width: 2.5rem;
		height: 2.5rem;
		margin-bottom: var(--space-4);
		border-radius: 50%;
		background: var(--color-surface-muted);
		border: 1px solid var(--color-border);
		color: var(--color-text-muted);
	}
	.code {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		font-variant-numeric: tabular-nums;
		margin: 0 0 var(--space-1);
	}
	h1 {
		margin-bottom: var(--space-2);
	}
	.message {
		color: var(--color-text-muted);
	}
	.links {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin: var(--space-5) 0 0;
	}
</style>
