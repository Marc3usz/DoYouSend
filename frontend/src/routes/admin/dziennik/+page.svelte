<script lang="ts">
	import Icon from '$lib/components/Icon.svelte';
	import type { PageProps } from './$types';
	import {
		actionText,
		actorText,
		auditActionOptions,
		dateTimeText,
		detailsText,
		entityHref
	} from '../format';

	let { data }: PageProps = $props();

	const filtered = $derived(Object.values(data.filter).some((v) => v !== ''));
	// Keeps the filter when moving between pages.
	function pageHref(p: number): string {
		const q = new URLSearchParams();
		if (data.filter.action) q.set('zdarzenie', data.filter.action);
		if (data.filter.userId) q.set('kto', data.filter.userId);
		if (data.filter.from) q.set('od', data.filter.from);
		if (data.filter.to) q.set('do', data.filter.to);
		if (p > 1) q.set('strona', String(p));
		return q.size > 0 ? `?${q}` : '/admin/dziennik';
	}

	const pages = $derived(data.audit ? Math.max(1, Math.ceil(data.audit.total / data.pageSize)) : 1);
</script>

<svelte:head>
	<title>Dziennik zdarzeń — DoYouSend</title>
</svelte:head>

<a class="back" href="/admin"><Icon name="arrow-left" /> Panel administratora</a>
<div class="page-head">
	<div>
		<h1>Dziennik zdarzeń</h1>
		<p class="lead">
			Kto się logował, kto zakładał i zmieniał konta oraz kto zatwierdził i uruchomił każdą wysyłkę.
			Wpisów nie da się zmienić ani usunąć z panelu.
		</p>
	</div>
</div>

<form method="GET" class="filters" aria-label="Filtry dziennika">
	<label>
		Zdarzenie
		<select name="zdarzenie" value={data.filter.action}>
			<option value="">wszystkie</option>
			{#each auditActionOptions as o (o.value)}
				<option value={o.value}>{o.label}</option>
			{/each}
		</select>
	</label>
	{#if data.users}
		<label>
			Kto
			<select name="kto" value={data.filter.userId}>
				<option value="">wszyscy</option>
				{#each data.users as u (u.id)}
					<option value={u.id}>{u.fullName}</option>
				{/each}
			</select>
		</label>
	{/if}
	<label>
		Od
		<input type="date" name="od" value={data.filter.from} />
	</label>
	<label>
		Do
		<input type="date" name="do" value={data.filter.to} />
	</label>
	<button type="submit"><Icon name="search" /> Filtruj</button>
	{#if filtered}<a class="button ghost" href="/admin/dziennik"><Icon name="x" /> Wyczyść</a>{/if}
</form>

{#if data.failed}
	<p class="error" role="alert">
		Nie udało się wczytać dziennika. {filtered
			? 'Sprawdź, czy data „Do” nie jest wcześniejsza niż „Od”.'
			: 'Odśwież stronę.'}
	</p>
{:else if data.audit && data.audit.items.length === 0}
	<div class="empty">
		<Icon name="file-text" size={24} />
		<p>{filtered ? 'Żadne zdarzenie nie pasuje do filtrów' : 'Brak zdarzeń'}</p>
	</div>
{:else if data.audit}
	<table class="stack">
		<thead>
			<tr>
				<th scope="col">Kiedy</th>
				<th scope="col">Kto</th>
				<th scope="col">Zdarzenie</th>
				<th scope="col">Szczegóły</th>
			</tr>
		</thead>
		<tbody>
			{#each data.audit.items as entry (entry.id)}
				<tr>
					<td class="when" data-label="Kiedy">{dateTimeText(entry.createdAt)}</td>
					<td data-label="Kto">{actorText(entry)}</td>
					<td class="stack-lead event">
						{#if entityHref(entry)}
							<a href={entityHref(entry)}>{actionText(entry.action)}</a>
						{:else}
							{actionText(entry.action)}
						{/if}
					</td>
					<td class="details" data-label="Szczegóły" class:stack-hide={!detailsText(entry)}>
						{detailsText(entry)}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>

	{#if pages > 1}
		<nav class="pager" aria-label="Strony dziennika">
			{#if data.page > 1}
				<a href={pageHref(data.page - 1)}><Icon name="chevron-left" /> Nowsze</a>
			{:else}
				<span class="spacer"></span>
			{/if}
			<span>Strona {data.page} z {pages}</span>
			{#if data.page < pages}
				<a href={pageHref(data.page + 1)}>Starsze <Icon name="chevron-right" /></a>
			{:else}
				<span class="spacer"></span>
			{/if}
		</nav>
	{/if}
{/if}

<style>
	.when {
		white-space: nowrap;
		color: var(--color-text-muted);
	}
	.details {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	@media (max-width: 40rem) {
		.event {
			font-weight: 500;
		}
	}
	.pager .spacer {
		width: 6rem;
	}
</style>
