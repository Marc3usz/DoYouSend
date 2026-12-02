<script lang="ts">
	import Icon from '$lib/components/Icon.svelte';
	import type { PageProps } from './$types';
	import type { FixView } from '../health';
	import { peopleLabel } from '../health';
	import { issueHint, issueText, recipientTypeLabel } from '../messages';

	let { data }: PageProps = $props();

	const views: { id: FixView; label: string }[] = [
		{ id: 'all', label: 'Wszyscy z problemem' },
		{ id: 'email', label: 'Bez działającego e-maila' },
		{ id: 'sms', label: 'Bez działającego telefonu' },
		{ id: 'both', label: 'Bez żadnego kanału' }
	];
	const href = (id: FixView) => (id === 'all' ? '/odbiorcy/do-poprawy' : `?pokaz=${id}`);
	const pageHref = (p: number) => {
		const q = new URLSearchParams();
		if (data.view !== 'all') q.set('pokaz', data.view);
		if (p > 1) q.set('strona', String(p));
		return q.size > 0 ? `?${q}` : '/odbiorcy/do-poprawy';
	};
</script>

<svelte:head>
	<title>Do poprawy — Odbiorcy — DoYouSend</title>
</svelte:head>

<a class="back" href="/odbiorcy"><Icon name="arrow-left" /> Odbiorcy</a>
<div class="page-head">
	<div>
		<h1>Dane do poprawy</h1>
		<p class="lead">
			Osoby, które nie dostaną wiadomości w jednym kanale albo w żadnym. Popraw dane przed wysyłką
			albo wyklucz te osoby w kreatorze wiadomości.
		</p>
	</div>
</div>

{#if data.failure}
	<div class="error" role="alert"><p>{data.failure}</p></div>
{:else}
	{#if data.summary}
		<dl class="figures">
			<div>
				<dt><Icon name="mail" /> Bez e-maila</dt>
				<dd>{data.summary.noEmail}</dd>
			</div>
			<div>
				<dt><Icon name="smartphone" /> Bez telefonu</dt>
				<dd>{data.summary.noPhone}</dd>
			</div>
			<div class:bad={data.summary.unreachable > 0}>
				<dt><Icon name="user-x" /> Bez żadnego kanału</dt>
				<dd>{data.summary.unreachable}</dd>
			</div>
		</dl>
	{/if}

	<nav class="tabs" aria-label="Rodzaj problemu">
		{#each views as v (v.id)}
			<a href={href(v.id)} aria-current={data.view === v.id ? 'page' : undefined}>{v.label}</a>
		{/each}
	</nav>

	{#if data.items.length === 0}
		<div class="empty" role="status">
			<Icon name={data.view === 'all' ? 'check-circle' : 'search'} size={24} />
			<p>
				{#if data.view === 'all'}
					Nic do poprawy — każdy odbiorca ma poprawny e-mail i numer telefonu
				{:else}
					Nikt nie pasuje do tego widoku
				{/if}
			</p>
		</div>
	{:else}
		<p class="count">{peopleLabel(data.total)} na liście</p>
		<table class="stack">
			<thead>
				<tr>
					<th>Nazwisko i imię</th>
					<th>Typ</th>
					<th>Klasa</th>
					<th>E-mail</th>
					<th>Telefon</th>
					<th>Problem</th>
					<th><span class="visually-hidden">Akcje</span></th>
				</tr>
			</thead>
			<tbody>
				{#each data.items as item (item.recipient.id)}
					{@const r = item.recipient}
					<tr>
						<td class="name">{r.lastName} {r.firstName}</td>
						<td data-label="Typ">{recipientTypeLabel(r.type)}</td>
						<td data-label="Klasa">
							{#if r.classes.length > 0}{r.classes.join(', ')}{:else}<span class="muted">—</span
								>{/if}
						</td>
						<td class="contact" data-label="E-mail">
							{#if r.email}{r.email}{:else}<span class="muted">—</span>{/if}
						</td>
						<td class="contact" data-label="Telefon">
							{#if r.phone}{r.phone}{:else}<span class="muted">—</span>{/if}
						</td>
						<td data-label="Problem">
							<span class="issues">
								{#if item.channels.length > 1}
									<span class="badge danger">Nieosiągalny</span>
								{/if}
								{#each r.issues as issue (issue.channel)}
									<span class="badge warning" title={issueHint(issue)}>{issueText(issue)}</span>
								{/each}
							</span>
						</td>
						<td class="action">
							<a
								class="button small"
								href="/odbiorcy/{r.id}"
								aria-label="Popraw dane: {r.firstName} {r.lastName}"
							>
								<Icon name="pencil" /> Popraw
							</a>
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
		{#if data.pages > 1}
			<nav class="pager" aria-label="Strony listy">
				{#if data.page > 1}
					<a href={pageHref(data.page - 1)}><Icon name="chevron-left" /> Poprzednia</a>
				{:else}
					<span class="spacer"></span>
				{/if}
				<span>Strona {data.page} z {data.pages}</span>
				{#if data.page < data.pages}
					<a href={pageHref(data.page + 1)}>Następna <Icon name="chevron-right" /></a>
				{:else}
					<span class="spacer"></span>
				{/if}
			</nav>
		{/if}
	{/if}
{/if}

<style>
	.figures {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-3);
		margin: 0 0 var(--space-2);
	}
	.figures div {
		display: flex;
		flex-direction: column-reverse;
		min-width: 10rem;
		padding: var(--space-3) var(--space-4);
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: var(--radius-lg);
	}
	.figures dt {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	.figures dd {
		margin: 0;
		font-size: var(--text-2xl);
		font-weight: 600;
		line-height: 1.2;
	}
	.figures .bad dd {
		color: var(--color-danger);
	}
	.count {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
	}
	.name {
		font-weight: 500;
	}
	.contact {
		overflow-wrap: anywhere;
	}
	.issues {
		display: inline-flex;
		flex-wrap: wrap;
		gap: var(--space-1);
	}
	.action {
		text-align: right;
		vertical-align: middle;
		white-space: nowrap;
	}
</style>
