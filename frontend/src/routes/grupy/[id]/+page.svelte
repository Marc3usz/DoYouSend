<script lang="ts">
	import { onMount } from 'svelte';
	import { enhance } from '$app/forms';
	import { page } from '$app/state';
	import type { SubmitFunction } from '@sveltejs/kit';
	import type { RecipientLookup } from '$lib/api/recipients';
	import Icon from '$lib/components/Icon.svelte';
	import RecipientPicker from '$lib/components/RecipientPicker.svelte';
	import { askConfirm, toast } from '$lib/components/feedback.svelte';
	import type { PageProps } from './$types';
	import GroupForm from '../GroupForm.svelte';
	import { kindLabel, peopleCount } from '../messages';
	import { issueHint, issueText, recipientTypeLabel } from '$lib/format/recipients';
	import { pageParam } from '$lib/format/text';

	let { data, form }: PageProps = $props();

	const g = $derived(data.group);
	const custom = $derived(g.kind === 'custom');
	const memberIds = $derived(new Set(data.members.map((m) => m.id)));

	// Built-in groups like "Wszyscy rodzice" can have hundreds of members: show them in pages.
	const MEMBERS_PER_PAGE = 50;
	const memberPages = $derived(Math.max(1, Math.ceil(data.members.length / MEMBERS_PER_PAGE)));
	const memberPage = $derived(
		Math.min(pageParam(page.url.searchParams.get('strona')), memberPages)
	);
	const shownMembers = $derived(
		data.members.slice((memberPage - 1) * MEMBERS_PER_PAGE, memberPage * MEMBERS_PER_PAGE)
	);
	const memberPageHref = (p: number) => (p > 1 ? `?strona=${p}` : page.url.pathname);

	// People ticked in the picker, kept across its pages and filters.
	let picked = $state<RecipientLookup[]>([]);
	const pickedIds = $derived(new Set(picked.map((r) => r.id)));

	function togglePeople(people: RecipientLookup[], selected: boolean) {
		if (selected) {
			picked = [...picked, ...people.filter((r) => !pickedIds.has(r.id))];
		} else {
			const drop = new Set(people.map((r) => r.id));
			picked = picked.filter((r) => !drop.has(r.id));
		}
	}

	// Results of a save, an add or a removal float in the corner, so the lists do not move.
	onMount(() => {
		if (page.url.searchParams.has('utworzono')) {
			toast('Grupa została utworzona. Dodaj do niej osoby poniżej');
		}
	});
	$effect(() => {
		if (!form) return;
		if (form.saved) toast('Zmiany zostały zapisane');
		else if (form.added !== undefined) toast(`Dodano do grupy: ${peopleCount(form.added)}`);
		else if (form.removed !== undefined) toast(`Usunięto z grupy: ${peopleCount(form.removed)}`);
	});

	function confirmDelete(): Promise<boolean> {
		return askConfirm({
			title: `Usunąć grupę „${g.name}”?`,
			message: `Jej członkowie (${peopleCount(g.memberCount)}) zostaną w bazie odbiorców.`,
			confirmLabel: 'Usuń grupę',
			tone: 'danger'
		});
	}

	// The form being sent; its buttons wait, so nothing goes twice.
	let pending = $state<string | null>(null);

	function guarded(key: string, ask?: () => Promise<boolean>): SubmitFunction {
		return async ({ cancel }) => {
			if (ask && !(await ask())) {
				cancel();
				return;
			}
			pending = key;
			return async ({ update }) => {
				await update();
				pending = null;
			};
		};
	}
</script>

<svelte:head>
	<title>{g.name} — DoYouSend</title>
</svelte:head>

<a class="back" href="/grupy"><Icon name="arrow-left" /> Grupy</a>
<div class="page-head">
	<div>
		<h1>{g.name}</h1>
		<p class="meta">
			<span class="badge">Grupa {kindLabel(g.kind)}</span>
			<span class="count">{peopleCount(g.memberCount)}</span>
		</p>
		{#if g.description}<p class="lead">{g.description}</p>{/if}
	</div>
</div>

{#if !custom}
	<p class="alert">
		Skład grupy systemowej zmienia się sam, gdy dodajesz lub edytujesz odbiorców — nie da się go
		zmienić ręcznie.
	</p>
{/if}

{#if form?.memberFailure}
	<div class="error" role="alert"><p>{form.memberFailure}</p></div>
{/if}

<h2>Członkowie</h2>
{#if data.members.length === 0}
	<div class="empty">
		<Icon name="users" size={24} />
		<p>
			{#if custom}
				Grupa nie ma jeszcze członków. Wybierz osoby w sekcji „Dodaj osoby” poniżej
			{:else}
				Grupa nie ma jeszcze członków
			{/if}
		</p>
	</div>
{:else}
	<table>
		<thead>
			<tr>
				<th>Nazwisko i imię</th>
				<th>Typ</th>
				<th>Uwagi</th>
				{#if custom}<th><span class="visually-hidden">Akcje</span></th>{/if}
			</tr>
		</thead>
		<tbody>
			{#each shownMembers as r (r.id)}
				<tr>
					<td><a class="name" href="/odbiorcy/{r.id}">{r.lastName} {r.firstName}</a></td>
					<td>{recipientTypeLabel(r.type)}</td>
					<td>
						<span class="issues">
							{#each r.issues as issue (issue.channel)}
								<span class="badge warning" title={issueHint(issue)}>{issueText(issue)}</span>
							{/each}
						</span>
					</td>
					{#if custom}
						<td class="action">
							<form method="POST" action="?/remove" use:enhance={guarded(`remove:${r.id}`)}>
								<input type="hidden" name="recipientId" value={r.id} />
								<button
									type="submit"
									class="ghost small remove"
									disabled={pending !== null}
									aria-busy={pending === `remove:${r.id}`}
									aria-label="Usuń z grupy: {r.firstName} {r.lastName}"
								>
									{#if pending === `remove:${r.id}`}
										<span class="spinner" aria-hidden="true"></span>
									{:else}
										<Icon name="x" />
									{/if}
									Usuń z grupy
								</button>
							</form>
						</td>
					{/if}
				</tr>
			{/each}
		</tbody>
	</table>
	{#if memberPages > 1}
		<nav class="pager" aria-label="Strony listy członków">
			{#if memberPage > 1}
				<a href={memberPageHref(memberPage - 1)}><Icon name="chevron-left" /> Poprzednia</a>
			{:else}
				<span class="spacer"></span>
			{/if}
			<span>Strona {memberPage} z {memberPages} ({data.members.length} osób)</span>
			{#if memberPage < memberPages}
				<a href={memberPageHref(memberPage + 1)}>Następna <Icon name="chevron-right" /></a>
			{:else}
				<span class="spacer"></span>
			{/if}
		</nav>
	{/if}
{/if}

{#if custom}
	<section class="card add-section" aria-labelledby="add-heading">
		<h2 id="add-heading">Dodaj osoby</h2>
		<p class="hint">Zaznacz osoby na liście i dodaj je jednym przyciskiem</p>
		<RecipientPicker
			initial={data.people}
			pageSize={data.pickerPageSize}
			selectedIds={pickedIds}
			lockedIds={memberIds}
			lockedLabel="(już w grupie)"
			ontoggle={togglePeople}
			caption="Osoby do dodania do grupy"
		/>
		<form
			method="POST"
			action="?/add"
			use:enhance={() => {
				pending = 'add';
				return async ({ result, update }) => {
					await update();
					pending = null;
					if (result.type === 'success') picked = [];
				};
			}}
			class="add"
		>
			{#each picked as r (r.id)}
				<input type="hidden" name="recipientId" value={r.id} />
			{/each}
			<button
				type="submit"
				class="primary"
				disabled={picked.length === 0 || pending !== null}
				aria-busy={pending === 'add'}
			>
				{#if pending === 'add'}
					<span class="spinner" aria-hidden="true"></span>
				{:else}
					<Icon name="user-plus" />
				{/if}
				Dodaj zaznaczonych{picked.length > 0 ? ` (${picked.length})` : ''}
			</button>
			<button
				type="button"
				class="ghost"
				class:hidden={picked.length === 0}
				disabled={picked.length === 0}
				onclick={() => (picked = [])}
			>
				Odznacz wszystkich
			</button>
		</form>
	</section>

	<div class="settings">
		<section class="card" aria-labelledby="edit-heading">
			<h2 id="edit-heading">Nazwa i opis</h2>
			<GroupForm
				action="?/save"
				values={form?.values ?? { name: g.name, description: g.description }}
				errors={form?.errors}
				failure={form?.failure}
				submitLabel="Zapisz zmiany"
			/>
		</section>

		<section class="card" aria-labelledby="delete-heading">
			<h2 id="delete-heading">Usuwanie</h2>
			<p class="hint">Członkowie grupy zostaną w bazie odbiorców</p>
			{#if form?.deleteFailure}
				<div class="error" role="alert"><p>{form.deleteFailure}</p></div>
			{/if}
			<form method="POST" action="?/delete" use:enhance={guarded('delete', confirmDelete)}>
				<button
					type="submit"
					class="danger"
					disabled={pending !== null}
					aria-busy={pending === 'delete'}
				>
					{#if pending === 'delete'}
						<span class="spinner" aria-hidden="true"></span>
					{:else}
						<Icon name="trash" />
					{/if}
					Usuń grupę
				</button>
			</form>
		</section>
	</div>
{/if}

<style>
	.meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2) var(--space-3);
		margin: var(--space-2) 0 0;
	}
	.count {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	h2 {
		font-size: var(--text-lg);
		margin: var(--space-5) 0 var(--space-3);
	}
	.card h2 {
		margin: 0 0 var(--space-1);
	}
	.name {
		font-weight: 500;
	}
	.issues {
		display: inline-flex;
		flex-wrap: wrap;
		gap: var(--space-1);
	}
	.action {
		text-align: right;
		vertical-align: middle;
		width: 1%;
		white-space: nowrap;
	}
	.remove:hover:not(:disabled) {
		color: var(--color-danger);
	}
	.add-section {
		margin-top: var(--space-6);
	}
	/* The add button stays in view while scrolling through a long picker. */
	.add {
		position: sticky;
		bottom: 0;
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-3);
		align-items: center;
		margin: 0 calc(-1 * var(--space-5)) calc(-1 * var(--space-5));
		padding: var(--space-3) var(--space-5);
		background: var(--color-surface);
		border-top: 1px solid var(--color-border);
		border-radius: 0 0 var(--radius-lg) var(--radius-lg);
	}
	.add .hidden {
		visibility: hidden;
	}
	.settings {
		display: grid;
		grid-template-columns: minmax(0, 3fr) minmax(16rem, 2fr);
		gap: var(--space-4);
		align-items: start;
		margin-top: var(--space-2);
	}
	@media (max-width: 56rem) {
		.settings {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	.settings .hint {
		margin-bottom: var(--space-4);
	}
</style>
