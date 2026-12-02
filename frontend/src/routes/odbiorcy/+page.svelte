<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { navigating, page as pageState } from '$app/state';
	import type { PageProps } from './$types';
	import HealthPanel from './HealthPanel.svelte';
	import Icon from '$lib/components/Icon.svelte';
	import { listHref, pageCount, parseListParams, ariaSort, sortHref } from './list';
	import type { RecipientSortField } from '$lib/api/recipients';
	import { issueHint, issueText, recipientTypeLabel } from './messages';

	let { data }: PageProps = $props();

	const lastPage = $derived(data.page ? pageCount(data.page.total) : 1);
	const filtered = $derived(
		data.params.q !== '' ||
			data.params.type !== '' ||
			data.params.klasa !== '' ||
			data.params.issue !== ''
	);
	const deleted = $derived(pageState.url.searchParams.has('usunieto'));

	// Filters apply as you type: after a pause the form state goes to the URL,
	// and the server load runs again. The submit button stays for no-JS use.
	const FILTER_DELAY_MS = 250;
	let filterTimer: ReturnType<typeof setTimeout> | undefined;

	// The text fields keep what is being typed. The URL holds the normalized form
	// ("Jan " -> "Jan", "3 a" -> "3A"), and writing it back mid-typing would eat
	// the space; so they follow the URL only when it means something else (a
	// "Wyczyść" link, the back button).
	let qInput = $state(untrack(() => data.params.q));
	let klasaInput = $state(untrack(() => data.params.klasa));
	// What applyFilters last put into the URL: a load it caused must not touch the
	// fields, the person may have typed on while it ran.
	let pushed: { q: string; klasa: string } | null = null;
	$effect(() => {
		const { q, klasa } = data.params;
		untrack(() => {
			if (pushed && pushed.q === q && pushed.klasa === klasa) return;
			pushed = null;
			const typed = parseListParams(new URLSearchParams({ q: qInput, klasa: klasaInput }));
			if (typed.q !== q) qInput = q;
			if (typed.klasa !== klasa) klasaInput = klasa;
		});
	});

	function applyFilters(form: HTMLFormElement, delay: number) {
		clearTimeout(filterTimer);
		filterTimer = setTimeout(() => {
			const fd = new FormData(form);
			const search = new URLSearchParams();
			for (const [k, v] of fd) if (typeof v === 'string') search.set(k, v);
			const params = parseListParams(search);
			const href = listHref({ ...params, page: 1 });
			if (href !== pageState.url.pathname + pageState.url.search) {
				pushed = { q: params.q, klasa: params.klasa };
				void goto(href, { keepFocus: true, noScroll: true, replaceState: true });
			}
		}, delay);
	}
</script>

<svelte:head>
	<title>Odbiorcy — DoYouSend</title>
</svelte:head>

{#snippet sortHeader(col: RecipientSortField, label: string)}
	{@const sortState = ariaSort(data.params, col)}
	<th scope="col" aria-sort={sortState}>
		<a class="th-sort" class:active={sortState !== 'none'} href={sortHref(data.params, col)}>
			{label}
			<span class="sort-icon" class:desc={sortState === 'descending'} aria-hidden="true">
				<Icon name="chevron-down" size={14} />
			</span>
		</a>
	</th>
{/snippet}

<div class="page-head">
	<div>
		<h1>Odbiorcy</h1>
		<p class="lead">Rodzice i uczniowie, do których trafiają wiadomości e-mailem i SMS-em</p>
	</div>
	<div class="actions">
		<a class="button" href="/odbiorcy/import"><Icon name="upload" /> Import z pliku</a>
		<a class="button primary" href="/odbiorcy/nowy"><Icon name="user-plus" /> Dodaj odbiorcę</a>
	</div>
</div>

<nav class="shortcuts" aria-label="Porządkowanie bazy">
	<a href="/odbiorcy/do-poprawy"><Icon name="alert-triangle" /> Do poprawy</a>
	<a href="/odbiorcy/duplikaty"><Icon name="copy" /> Możliwe duplikaty</a>
	<a href="/grupy"><Icon name="layers" /> Grupy</a>
</nav>

{#if data.counts && !filtered}
	<HealthPanel counts={data.counts} />
{/if}

{#if deleted}
	<p class="notice" role="status">Odbiorca został usunięty</p>
{/if}

<!-- A plain GET form: the filters land in the URL, so a view can be linked. -->
<form
	method="GET"
	class="filters"
	oninput={(e) => applyFilters(e.currentTarget, FILTER_DELAY_MS)}
	onchange={(e) => applyFilters(e.currentTarget, 0)}
>
	{#if data.params.sort !== 'name'}
		<input type="hidden" name="sort" value={data.params.sort} />
	{/if}
	{#if data.params.order !== 'asc'}
		<input type="hidden" name="order" value={data.params.order} />
	{/if}
	<label class="grow">
		Szukaj
		<span class="search-field">
			<Icon name="search" />
			<input
				type="search"
				name="q"
				bind:value={qInput}
				maxlength="100"
				placeholder="Imię, nazwisko, e-mail lub telefon"
			/>
		</span>
	</label>
	<label>
		Typ
		<select name="type" value={data.params.type}>
			<option value="">wszyscy</option>
			<option value="parent">rodzice</option>
			<option value="student">uczniowie</option>
		</select>
	</label>
	<label>
		Klasa
		<input name="klasa" bind:value={klasaInput} maxlength="6" size="5" placeholder="np. 3A" />
	</label>
	<label>
		Problem z danymi
		<select name="issue" value={data.params.issue}>
			<option value="">dowolny</option>
			<option value="email">bez działającego e-maila</option>
			<option value="sms">bez działającego telefonu</option>
		</select>
	</label>
	<noscript><button type="submit">Filtruj</button></noscript>
	<a
		class="button ghost clear"
		class:hidden={!filtered}
		href="/odbiorcy"
		aria-hidden={!filtered}
		tabindex={filtered ? undefined : -1}><Icon name="x" /> Wyczyść filtry</a
	>
</form>

{#if data.failure}
	<div class="error" role="alert"><p>{data.failure}</p></div>
{:else if data.page}
	<p class="summary" aria-live="polite">
		{#if navigating.to}
			<span class="spinner" aria-hidden="true"></span> Szukam…
		{:else}
			{filtered ? 'Pasujących odbiorców' : 'Odbiorców w bazie'}:
			<strong>{data.page.total}</strong>
		{/if}
	</p>

	{#if data.page.items.length === 0}
		<div class="empty">
			<Icon name={filtered ? 'search' : 'users'} size={24} />
			{#if filtered}
				<p>Nikt nie pasuje do tych filtrów</p>
				<a href="/odbiorcy">Wyczyść filtry</a>
			{:else if data.page.total === 0}
				<p>Baza jest pusta. Dodaj pierwszą osobę albo wczytaj listę z pliku.</p>
				<p class="empty-actions">
					<a class="button primary" href="/odbiorcy/nowy"
						><Icon name="user-plus" /> Dodaj odbiorcę</a
					>
					<a class="button" href="/odbiorcy/import"><Icon name="upload" /> Import z pliku</a>
				</p>
			{:else}
				<p>Ta strona listy jest pusta</p>
				<a href={listHref({ ...data.params, page: 1 })}>Wróć do początku</a>
			{/if}
		</div>
	{:else}
		<div class="list" class:busy={!!navigating.to}>
			<table class="stack">
				<thead>
					<tr>
						{@render sortHeader('name', 'Nazwisko i imię')}
						{@render sortHeader('type', 'Typ')}
						{@render sortHeader('class', 'Klasa')}
						{@render sortHeader('email', 'E-mail')}
						{@render sortHeader('phone', 'Telefon')}
						<th scope="col">Uwagi</th>
					</tr>
				</thead>
				<tbody>
					{#each data.page.items as r (r.id)}
						<tr>
							<td><a class="name" href="/odbiorcy/{r.id}">{r.lastName} {r.firstName}</a></td>
							<td data-label="Typ">{recipientTypeLabel(r.type)}</td>
							<td data-label="Klasa">
								{#if r.classes.length > 0}{r.classes.join(', ')}{:else}<span class="muted">—</span
									>{/if}
							</td>
							<td class="contact" data-label="E-mail"
								>{#if r.email}{r.email}{:else}<span class="muted">—</span>{/if}</td
							>
							<td class="contact" data-label="Telefon"
								>{#if r.phone}{r.phone}{:else}<span class="muted">—</span>{/if}</td
							>
							<td data-label="Uwagi" class:stack-hide={r.issues.length === 0}>
								{#each r.issues as issue (issue.channel)}
									<span class="badge warning" title={issueHint(issue)}>{issueText(issue)}</span>
								{/each}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>

		{#if lastPage > 1}
			<nav class="pager" aria-label="Strony listy">
				{#if data.params.page > 1}
					<a href={listHref({ ...data.params, page: data.params.page - 1 })}
						><Icon name="chevron-left" /> Poprzednia</a
					>
				{:else}
					<span class="spacer"></span>
				{/if}
				<span>Strona {data.params.page} z {lastPage}</span>
				{#if data.params.page < lastPage}
					<a href={listHref({ ...data.params, page: data.params.page + 1 })}
						>Następna <Icon name="chevron-right" /></a
					>
				{:else}
					<span class="spacer"></span>
				{/if}
			</nav>
		{/if}
	{/if}
{/if}

<style>
	.shortcuts {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-1) var(--space-4);
		margin: calc(-1 * var(--space-2)) 0 var(--space-5);
		font-size: var(--text-sm);
	}
	.shortcuts a {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		color: var(--color-text-muted);
		text-decoration: none;
	}
	.shortcuts a:hover {
		color: var(--color-primary);
	}
	.filters .grow {
		flex: 1 1 16rem;
		max-width: 24rem;
	}
	.clear.hidden {
		visibility: hidden;
	}
	.summary {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 1.5rem;
		margin: 0 0 var(--space-3);
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	.summary strong {
		color: var(--color-text);
	}
	.list {
		transition: opacity var(--dur) var(--ease);
	}
	.list.busy {
		opacity: 0.6;
	}
	.name {
		font-weight: 500;
		text-decoration: none;
	}
	.name:hover {
		text-decoration: underline;
	}
	.contact {
		overflow-wrap: anywhere;
	}
	td .badge + .badge {
		margin-left: var(--space-1);
	}
	.th-sort {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
		color: inherit;
		text-decoration: none;
	}
	.th-sort:hover,
	.th-sort.active {
		color: var(--color-text);
	}
	.sort-icon {
		display: inline-flex;
		opacity: 0;
		transform: rotate(180deg);
		transition:
			opacity var(--dur-fast) var(--ease),
			transform var(--dur) var(--ease);
	}
	.th-sort:hover .sort-icon {
		opacity: 0.5;
	}
	.th-sort.active .sort-icon {
		opacity: 1;
	}
	.sort-icon.desc {
		transform: none;
	}
	.empty-actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: center;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
</style>
