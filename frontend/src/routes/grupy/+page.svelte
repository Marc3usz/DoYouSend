<script lang="ts">
	import { page } from '$app/state';
	import Icon from '$lib/components/Icon.svelte';
	import type { PageProps } from './$types';
	import GroupForm from './GroupForm.svelte';
	import { kindLabel, peopleCount } from './messages';
	import { groupSections } from '$lib/format/groups';

	let { data, form }: PageProps = $props();

	const deleted = $derived(page.url.searchParams.has('usunieto'));
	const sections = $derived(groupSections(data.groups));
</script>

<svelte:head>
	<title>Grupy — DoYouSend</title>
</svelte:head>

<div class="page-head">
	<div>
		<h1>Grupy odbiorców</h1>
		<p class="lead">
			Grupy systemowe i klasowe wynikają z danych odbiorców i zmieniają się same. Grupy własne
			układasz ręcznie. Ta sama osoba w kilku wybranych grupach dostanie wiadomość tylko raz.
		</p>
	</div>
	<div class="actions">
		<a class="button primary" href="#nowa-grupa"><Icon name="plus" /> Nowa grupa własna</a>
	</div>
</div>

{#if deleted}
	<p class="notice" role="status">
		Grupa została usunięta. Jej członkowie zostali w bazie odbiorców.
	</p>
{/if}

{#if data.failure}
	<div class="error" role="alert"><p>{data.failure}</p></div>
{:else}
	<h2>Wszyscy</h2>
	<table class="stack">
		<thead>
			<tr><th>Nazwa</th><th>Rodzaj</th><th class="num">Członkowie</th><th>Opis</th></tr>
		</thead>
		<tbody>
			{#each sections.builtIn as g (g.id)}
				<tr>
					<td><a class="name" href="/grupy/{g.id}">{g.name}</a></td>
					<td data-label="Rodzaj"><span class="badge">{kindLabel(g.kind)}</span></td>
					<td class="num" data-label="Członkowie">{peopleCount(g.memberCount)}</td>
					<td class="desc" data-label="Opis" class:stack-hide={!g.description}>{g.description}</td>
				</tr>
			{/each}
		</tbody>
	</table>

	<h2>Klasy</h2>
	{#if sections.classes.length === 0}
		<div class="empty">
			<Icon name="layers" size={24} />
			<p>
				Nikt nie ma jeszcze przypisanej klasy. Wpisz klasę w danych ucznia albo rodzica (albo dodaj
				kolumnę „klasa” w pliku importu), a grupy „Uczniowie klasy …” i „Rodzice uczniów klasy …”
				pojawią się tu same.
			</p>
		</div>
	{:else}
		<table>
			<thead>
				<tr><th>Klasa</th><th>Uczniowie</th><th>Rodzice uczniów</th></tr>
			</thead>
			<tbody>
				{#each sections.classes as row (row.className)}
					<tr>
						<th scope="row">{row.className}</th>
						<td>
							{#if row.students}
								<a href="/grupy/{row.students.id}">{peopleCount(row.students.memberCount)}</a>
							{:else}<span class="muted">—</span>{/if}
						</td>
						<td>
							{#if row.parents}
								<a href="/grupy/{row.parents.id}">{peopleCount(row.parents.memberCount)}</a>
							{:else}<span class="muted">—</span>{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	{/if}

	<h2>Grupy własne</h2>
	{#if sections.custom.length === 0}
		<div class="empty">
			<Icon name="layers" size={24} />
			<p>Nie ma jeszcze grup własnych, np. „Rada rodziców” albo „Wycieczka do Krakowa”</p>
		</div>
	{:else}
		<table class="stack">
			<thead>
				<tr><th>Nazwa</th><th class="num">Członkowie</th><th>Opis</th></tr>
			</thead>
			<tbody>
				{#each sections.custom as g (g.id)}
					<tr>
						<td><a class="name" href="/grupy/{g.id}">{g.name}</a></td>
						<td class="num" data-label="Członkowie">{peopleCount(g.memberCount)}</td>
						<td class="desc" data-label="Opis" class:stack-hide={!g.description}>
							{#if g.description}{g.description}{:else}<span class="muted">—</span>{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	{/if}

	<section id="nowa-grupa" class="card new" aria-labelledby="new-heading">
		<h2 id="new-heading">Nowa grupa własna</h2>
		<p class="hint">Po utworzeniu dodasz do niej osoby z listy odbiorców</p>
		<GroupForm
			action="?/create"
			values={form?.values ?? { name: '', description: '' }}
			errors={form?.errors}
			failure={form?.failure}
			submitLabel="Utwórz grupę"
		/>
	</section>
{/if}

<style>
	h2 {
		font-size: var(--text-lg);
		margin: var(--space-6) 0 var(--space-3);
	}
	.page-head + h2,
	.notice + h2 {
		margin-top: 0;
	}
	.name {
		font-weight: 500;
	}
	.num {
		text-align: right;
		white-space: nowrap;
	}
	.desc {
		color: var(--color-text-muted);
	}
	@media (max-width: 40rem) {
		.num {
			text-align: left;
		}
	}
	.new {
		margin-top: var(--space-6);
		max-width: 44rem;
		scroll-margin-top: calc(var(--header-height) + var(--space-4));
	}
	.new h2 {
		margin: 0 0 var(--space-1);
	}
	.new:target {
		border-color: var(--color-primary-border);
	}
</style>
