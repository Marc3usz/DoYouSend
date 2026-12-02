<script lang="ts">
	import { onMount } from 'svelte';
	import { enhance } from '$app/forms';
	import { page } from '$app/state';
	import Icon from '$lib/components/Icon.svelte';
	import { askConfirm, toast } from '$lib/components/feedback.svelte';
	import type { PageProps } from './$types';
	import RecipientForm from '../RecipientForm.svelte';
	import { valuesOf } from '../form';
	import { issueHint, issueText, recipientTypeLabel } from '../messages';

	let { data, form }: PageProps = $props();

	const r = $derived(data.recipient);
	const groupCount = $derived(r.groupIds?.length ?? 0);
	let deleting = $state(false);
	// The values of a rejected save stay on screen; otherwise the stored data.
	const values = $derived(form?.values ?? valuesOf(r));
	const allGroup = $derived(r.type === 'student' ? 'uczniów' : 'rodziców');

	// Confirmations float in the corner, so the form below does not move.
	onMount(() => {
		if (page.url.searchParams.has('dodano')) toast('Odbiorca został dodany');
	});
	$effect(() => {
		if (form?.saved === true) toast('Zmiany zostały zapisane');
	});

	function confirmDelete(): Promise<boolean> {
		const groups = groupCount > 0 ? ` Zostanie też wypisana z grup własnych (${groupCount}).` : '';
		return askConfirm({
			title: `Usunąć odbiorcę ${r.firstName} ${r.lastName}?`,
			message: `Tej operacji nie da się cofnąć.${groups}`,
			confirmLabel: 'Usuń odbiorcę',
			tone: 'danger'
		});
	}
</script>

<svelte:head>
	<title>{r.firstName} {r.lastName} — DoYouSend</title>
</svelte:head>

<a class="back" href="/odbiorcy"><Icon name="arrow-left" /> Odbiorcy</a>
<div class="page-head">
	<div>
		<h1>{r.firstName} {r.lastName}</h1>
		<p class="meta">
			<span class="badge">{recipientTypeLabel(r.type)}</span>
			{#if r.classes.length > 0}<span class="badge">klasa {r.classes.join(', ')}</span>{/if}
			{#if r.contactPreference}<span class="badge info"
					>woli {r.contactPreference === 'email' ? 'e-mail' : 'SMS'}</span
				>{/if}
		</p>
	</div>
</div>

{#if r.issues.length > 0}
	<div class="alert-warning">
		<ul class="issues">
			{#each r.issues as issue (issue.channel)}
				<li><strong>{issueText(issue)}.</strong> {issueHint(issue)}</li>
			{/each}
		</ul>
	</div>
{/if}

<div class="layout">
	<section class="card" aria-labelledby="data-heading">
		<h2 id="data-heading">Dane</h2>
		<RecipientForm
			{values}
			errors={form?.errors}
			failure={form?.failure}
			action="?/save"
			submitLabel="Zapisz zmiany"
		/>
	</section>

	<div class="side">
		<section class="card" aria-labelledby="groups-heading">
			<h2 id="groups-heading">Grupy</h2>
			{#if data.groups === null}
				<p class="muted">
					Nie udało się wczytać nazw grup{#if groupCount > 0}
						(grupy własne: {groupCount}){/if}.
				</p>
			{:else if data.groups.length === 0}
				<p class="muted">
					Tylko grupa wszystkich {allGroup}. Nie należy do żadnej grupy własnej ani klasowej.
				</p>
			{:else}
				<ul class="groups">
					{#each data.groups as g (g.id)}
						<li>
							<Icon name="layers" />
							<a href="/grupy/{g.id}">{g.name}</a>
							{#if g.kind === 'system'}<span class="badge">klasowa</span>{/if}
						</li>
					{/each}
				</ul>
				<p class="hint">Oraz grupa wszystkich {allGroup}.</p>
			{/if}
		</section>

		<section class="card danger-zone" aria-labelledby="delete-heading">
			<h2 id="delete-heading">Usuwanie</h2>
			<p class="hint">
				Nie da się usunąć osoby, do której poszła już jakaś wiadomość — historia wysyłek musi to
				pokazywać.
			</p>
			{#if form?.deleteFailure}
				<div class="error" role="alert"><p>{form.deleteFailure}</p></div>
			{/if}
			<form
				method="POST"
				action="?/delete"
				use:enhance={async ({ cancel }) => {
					if (!(await confirmDelete())) {
						cancel();
						return;
					}
					deleting = true;
					return async ({ update }) => {
						await update();
						deleting = false;
					};
				}}
			>
				<button type="submit" class="danger" disabled={deleting} aria-busy={deleting}>
					{#if deleting}<span class="spinner" aria-hidden="true"></span>{:else}<Icon
							name="trash"
						/>{/if}
					Usuń odbiorcę
				</button>
			</form>
		</section>
	</div>
</div>

<style>
	.meta {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin: var(--space-2) 0 0;
	}
	.issues {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.layout {
		display: grid;
		grid-template-columns: minmax(0, 3fr) minmax(16rem, 2fr);
		gap: var(--space-5);
		align-items: start;
	}
	@media (max-width: 56rem) {
		.layout {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	.layout h2 {
		font-size: var(--text-lg);
		margin: 0 0 var(--space-4);
	}
	.side .card:last-child {
		margin-bottom: 0;
	}
	.groups {
		list-style: none;
		padding: 0;
		margin: 0 0 var(--space-3);
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.groups li {
		display: flex;
		align-items: center;
		gap: var(--space-2);
	}
	.groups li > :global(svg) {
		color: var(--color-text-faint);
	}
	.side p:last-child {
		margin-bottom: 0;
	}
	.danger-zone .hint {
		margin-bottom: var(--space-4);
	}
</style>
