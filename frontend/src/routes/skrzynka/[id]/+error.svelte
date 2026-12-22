<!-- A conversation that cannot be shown; the list beside it stays. -->
<script lang="ts">
	import { page } from '$app/state';
	import Icon from '$lib/components/Icon.svelte';
	import { listHref } from '../actions';
</script>

<svelte:head>
	<title>Skrzynka — DoYouSend</title>
</svelte:head>

<div class="empty" role="alert">
	<Icon name="alert-triangle" size={24} />
	<p>{page.error?.message ?? 'Nie udało się wczytać rozmowy.'}</p>
	<a class="button" href={listHref()}>Wróć do skrzynki</a>
</div>
