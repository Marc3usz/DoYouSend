<script lang="ts">
	import Icon from '$lib/components/Icon.svelte';
	import type { PageProps } from './$types';
	import RecipientForm from '../RecipientForm.svelte';
	import { emptyValues } from '../form';

	let { form }: PageProps = $props();
</script>

<svelte:head>
	<title>Nowy odbiorca — DoYouSend</title>
</svelte:head>

<a class="back" href="/odbiorcy"><Icon name="arrow-left" /> Odbiorcy</a>
<div class="page-head">
	<div>
		<h1>Nowy odbiorca</h1>
		<p class="lead">Rodzic albo uczeń. Wiele osób naraz wczytasz szybciej z pliku</p>
	</div>
	<div class="actions">
		<a class="button" href="/odbiorcy/import"><Icon name="upload" /> Import z pliku</a>
	</div>
</div>

<div class="card">
	<RecipientForm
		values={form?.values ?? emptyValues()}
		errors={form?.errors}
		failure={form?.failure}
		submitLabel="Dodaj odbiorcę"
	/>
</div>

<style>
	.card {
		max-width: 44rem;
	}
</style>
