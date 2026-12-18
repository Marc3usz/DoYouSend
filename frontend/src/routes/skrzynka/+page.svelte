<script lang="ts">
	import Icon from '$lib/components/Icon.svelte';
	import type { PageProps } from './$types';
	import {
		channelLabels,
		dateTimeText,
		personText,
		previewText,
		stateLabels,
		type StateParam,
		type View
	} from './format';

	let { data }: PageProps = $props();

	const pages = $derived(
		data.conversations ? Math.max(1, Math.ceil(data.conversations.total / data.pageSize)) : 1
	);

	type Params = {
		widok?: View;
		stan?: StateParam;
		nieprzeczytane?: boolean;
		q?: string;
		strona?: number;
	};

	function href(change: Params): string {
		const p: Params = {
			widok: data.view,
			stan: data.state,
			nieprzeczytane: data.unread,
			q: data.q,
			...change
		};
		const q = new URLSearchParams();
		if (p.widok && p.widok !== 'moje') q.set('widok', p.widok);
		if (p.stan) q.set('stan', p.stan);
		if (p.nieprzeczytane) q.set('nieprzeczytane', '1');
		if (p.q) q.set('q', p.q);
		if (p.strona && p.strona > 1) q.set('strona', String(p.strona));
		return q.size > 0 ? `?${q}` : '/skrzynka';
	}

	const viewLabels: Record<View, string> = {
		moje: 'Moje',
		nieprzypisane: 'Do przypisania',
		wszystkie: 'Wszystkie'
	};
	const stateTabs: { value: StateParam | undefined; label: string }[] = [
		{ value: undefined, label: 'Bieżące' },
		{ value: 'zamkniete', label: 'Zamknięte' },
		{ value: 'archiwum', label: 'Archiwum' }
	];
</script>

<svelte:head>
	<title>Skrzynka — DoYouSend</title>
</svelte:head>

<div class="page-head">
	<div>
		<h1>Skrzynka</h1>
		<p class="lead">
			Odpowiedzi rodziców i uczniów na Twoje wiadomości — e-mailem i SMS-em, w jednym wątku na
			osobę. Odpowiadasz stąd, a wiadomość idzie tym kanałem, którym ktoś napisał.
		</p>
	</div>
	<div class="actions">
		<a class="button primary" href="/wiadomosci"><Icon name="send" /> Nowa wiadomość</a>
	</div>
</div>

{#if data.isAdmin}
	<nav class="tabs" aria-label="Czyje rozmowy">
		{#each Object.keys(viewLabels) as View[] as v (v)}
			<a href={href({ widok: v, strona: 1 })} aria-current={data.view === v ? 'page' : undefined}
				>{viewLabels[v]}</a
			>
		{/each}
	</nav>
{/if}

<form class="filters" method="GET" data-sveltekit-keepfocus>
	{#if data.view !== 'moje'}<input type="hidden" name="widok" value={data.view} />{/if}
	{#if data.state}<input type="hidden" name="stan" value={data.state} />{/if}
	<label class="grow">
		Szukaj
		<span class="search-field">
			<Icon name="search" />
			<input
				type="search"
				name="q"
				value={data.q}
				maxlength="100"
				placeholder={data.isAdmin
					? 'Imię, nazwisko albo adres nieznanego nadawcy'
					: 'Imię lub nazwisko'}
			/>
		</span>
	</label>
	<label class="check">
		<input type="checkbox" name="nieprzeczytane" value="1" checked={data.unread} />
		tylko nieprzeczytane
	</label>
	<button type="submit">Pokaż</button>
</form>

<nav class="tabs small" aria-label="Stan rozmów">
	{#each stateTabs as tab (tab.label)}
		<a
			href={href({ stan: tab.value, strona: 1 })}
			aria-current={data.state === tab.value ? 'page' : undefined}>{tab.label}</a
		>
	{/each}
</nav>

{#if data.failed}
	<p class="error" role="alert">Nie udało się wczytać skrzynki. Odśwież stronę.</p>
{:else if data.conversations && data.conversations.items.length === 0}
	<div class="empty">
		<Icon name="inbox" size={24} />
		{#if data.q || data.unread || data.state}
			<p>Nic nie pasuje do filtrów.</p>
			<a class="button" href={href({ q: '', nieprzeczytane: false, stan: undefined, strona: 1 })}
				>Wyczyść filtry</a
			>
		{:else if data.view === 'nieprzypisane'}
			<p>Nie ma odpowiedzi czekających na przypisanie.</p>
		{:else}
			<p>Nikt jeszcze nie odpowiedział. Odpowiedzi na Twoje wiadomości pojawią się tutaj.</p>
		{/if}
	</div>
{:else if data.conversations}
	<ul class="threads">
		{#each data.conversations.items as c (c.id)}
			<li class:unread={c.unread}>
				<a href="/skrzynka/{c.id}">
					<span class="who">
						{#if c.unread}<span class="dot" aria-hidden="true"></span><span class="visually-hidden"
								>Nieprzeczytana:</span
							>{/if}
						<strong>{personText(c)}</strong>
						{#if c.lastInboundChannel}
							<span class="chan" title="Ostatnia odpowiedź: {channelLabels[c.lastInboundChannel]}">
								<Icon name={c.lastInboundChannel === 'sms' ? 'smartphone' : 'mail'} size={14} />
							</span>
						{/if}
						{#if c.smsOptedOut}<span class="tag">wypisany z SMS</span>{/if}
						{#if c.state !== 'open'}<span class="tag">{stateLabels[c.state]}</span>{/if}
					</span>
					<span class="preview">{previewText(c)}</span>
					<span class="meta">
						<time datetime={c.lastMessageAt}>{dateTimeText(c.lastMessageAt)}</time>
						{#if data.view !== 'moje'}
							<span
								>· {c.ownerName ?? 'nieprzypisana'}{c.autoAssigned ? ' (automatycznie)' : ''}</span
							>
						{/if}
					</span>
				</a>
			</li>
		{/each}
	</ul>

	{#if pages > 1}
		<nav class="pager" aria-label="Strony skrzynki">
			{#if data.page > 1}
				<a href={href({ strona: data.page - 1 })}><Icon name="chevron-left" /> Nowsze</a>
			{:else}
				<span class="spacer"></span>
			{/if}
			<span>Strona {data.page} z {pages}</span>
			{#if data.page < pages}
				<a href={href({ strona: data.page + 1 })}>Starsze <Icon name="chevron-right" /></a>
			{:else}
				<span class="spacer"></span>
			{/if}
		</nav>
	{/if}
{/if}

<style>
	.grow {
		flex: 1 1 16rem;
	}
	.filters .check {
		flex-direction: row;
		align-items: center;
		gap: var(--space-2);
		min-height: 2.5rem;
	}
	.tabs.small {
		margin-top: 0;
	}
	.threads {
		list-style: none;
		margin: 0;
		padding: 0;
		border: 1px solid var(--color-border);
		border-radius: var(--radius-lg);
		background: var(--color-surface);
		overflow: hidden;
	}
	.threads li + li {
		border-top: 1px solid var(--color-border);
	}
	.threads a {
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		grid-template-areas:
			'who meta'
			'preview preview';
		gap: var(--space-1) var(--space-3);
		padding: var(--space-3) var(--space-4);
		color: inherit;
		text-decoration: none;
	}
	.threads a:hover {
		background: var(--color-surface-hover);
	}
	.who {
		grid-area: who;
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: var(--space-2);
		min-width: 0;
	}
	.who strong {
		font-weight: 500;
	}
	.unread .who strong {
		font-weight: 700;
	}
	.dot {
		width: 0.5rem;
		height: 0.5rem;
		border-radius: 50%;
		background: var(--color-primary);
	}
	.chan {
		display: inline-flex;
		color: var(--color-text-muted);
	}
	.tag {
		font-size: var(--text-xs);
		color: var(--color-text-muted);
		border: 1px solid var(--color-border);
		border-radius: 999px;
		padding: 0 var(--space-2);
	}
	.preview {
		grid-area: preview;
		color: var(--color-text-muted);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.unread .preview {
		color: var(--color-text);
	}
	.meta {
		grid-area: meta;
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		white-space: nowrap;
	}
	.pager .spacer {
		width: 6rem;
	}
	@media (max-width: 40rem) {
		.threads a {
			grid-template-columns: 1fr;
			grid-template-areas: 'who' 'preview' 'meta';
		}
	}
</style>
