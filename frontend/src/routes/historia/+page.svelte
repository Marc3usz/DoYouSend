<script lang="ts">
	import type { PageProps } from './$types';
	import type { BatchStatus } from '$lib/api/batches';
	import Icon from '$lib/components/Icon.svelte';
	import { batchModeText, batchTitle, channelModeOf, usesChannel } from '$lib/format/batches';
	import { costText, dateTimeText, recipientsText, repliesText } from '$lib/format/text';
	import { batchStatusLabels, filterStatuses } from './format';

	let { data }: PageProps = $props();

	const pages = $derived(
		data.batches ? Math.max(1, Math.ceil(data.batches.total / data.pageSize)) : 1
	);

	function pageHref(page: number): string {
		const q = new URLSearchParams();
		if (data.status) q.set('status', data.status);
		if (page > 1) q.set('strona', String(page));
		return q.size > 0 ? `?${q}` : '/historia';
	}

	const tone: Record<BatchStatus, string> = {
		draft: '',
		scheduled: 'info',
		running: 'warning',
		done: 'success',
		done_with_errors: 'danger',
		cancelled: ''
	};
</script>

<svelte:head>
	<title>Historia wysyłek — DoYouSend</title>
</svelte:head>

<div class="page-head">
	<div>
		<h1>Historia wysyłek</h1>
		<p class="lead">
			Od najnowszej. Wysyłający widzi swoje wysyłki, administrator wszystkie. W szczegółach widać
			status e-maila i SMS-a dla każdego odbiorcy.
		</p>
	</div>
	<div class="actions">
		<a class="button primary" href="/wiadomosci"><Icon name="send" /> Nowa wiadomość</a>
	</div>
</div>

<nav class="tabs" aria-label="Filtr statusu">
	<a href="/historia" aria-current={data.status ? undefined : 'page'}>Wszystkie</a>
	{#each filterStatuses as status (status)}
		<a href="?status={status}" aria-current={data.status === status ? 'page' : undefined}>
			<span class="dot {tone[status]}" aria-hidden="true"></span>
			{batchStatusLabels[status]}
		</a>
	{/each}
</nav>

{#if data.failed}
	<p class="error" role="alert">Nie udało się wczytać historii. Odśwież stronę.</p>
{:else if data.batches && data.batches.items.length === 0}
	<div class="empty">
		<Icon name="inbox" size={24} />
		<p>{data.status ? 'Brak wysyłek z tym statusem' : 'Nie było jeszcze żadnej wysyłki'}</p>
		<a class="button" href="/wiadomosci"><Icon name="send" /> Napisz wiadomość</a>
	</div>
{:else if data.batches}
	<table class="stack">
		<thead>
			<tr>
				<th scope="col">Kiedy</th>
				<th scope="col">Temat</th>
				<th scope="col">Kto</th>
				<th scope="col">Grupy</th>
				<th scope="col">Odbiorcy</th>
				<th scope="col">Status</th>
				<th scope="col" class="num">Koszt SMS</th>
			</tr>
		</thead>
		<tbody>
			{#each data.batches.items as batch (batch.id)}
				{@const mode = channelModeOf(batch.channels)}
				<tr>
					<td class="when" data-label="Kiedy">{dateTimeText(batch.createdAt)}</td>
					<td class="stack-lead">
						<a class="title" href="/historia/{batch.id}">{batchTitle(batch)}</a>
						<span class="channels" title={batchModeText(batch)}>
							<span class:off={!usesChannel(batch.channels, 'email', batch.respectPreferences)}>
								<Icon name="mail" size={14} />
							</span>
							<span class:off={!usesChannel(batch.channels, 'sms', batch.respectPreferences)}>
								<Icon name="smartphone" size={14} />
							</span>
							<span class="visually-hidden">{batchModeText(batch)}</span>
							{#if batch.respectPreferences}<small>wedle preferencji</small>
							{:else if mode !== 'both'}<small>{batchModeText(batch)}</small>{/if}
							{#if (batch.retryCount ?? 0) > 0}
								<small>· ponawiana {batch.retryCount}×</small>
							{/if}
							{#if (batch.replyCount ?? 0) > 0}
								<small class="replies"
									>· <Icon name="corner-up-left" size={12} />
									{repliesText(batch.replyCount ?? 0)}</small
								>
							{/if}
						</span>
					</td>
					<td data-label="Kto">{batch.createdBy.fullName}</td>
					<td class="groups" data-label="Grupy"
						>{batch.groups.map((g) => g.name).join(', ') || '—'}</td
					>
					<td data-label="Odbiorcy">
						{recipientsText(batch.recipientCount)}
						{#if batch.failedCount > 0}
							<small class="line bad">{batch.failedCount} z błędem</small>
						{/if}
						{#if batch.partialCount > 0}
							<small class="line warn">{batch.partialCount} jednym kanałem</small>
						{/if}
					</td>
					<td data-label="Status">
						<span class="badge {tone[batch.status]}">
							<span class="dot" aria-hidden="true"></span>
							{batchStatusLabels[batch.status]}
						</span>
					</td>
					<td class="num" data-label="Koszt SMS">{costText(batch.costMilli)}</td>
				</tr>
			{/each}
		</tbody>
	</table>

	{#if pages > 1}
		<nav class="pager" aria-label="Strony historii">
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
	.num {
		text-align: right;
	}
	@media (max-width: 40rem) {
		.num {
			text-align: left;
		}
		.groups {
			max-width: none;
		}
	}
	.when {
		white-space: nowrap;
		color: var(--color-text-muted);
	}
	.title {
		font-weight: 500;
	}
	.channels {
		display: flex;
		align-items: center;
		gap: var(--space-1);
		margin-top: var(--space-1);
		color: var(--color-text-muted);
	}
	.channels .off {
		opacity: 0.3;
	}
	.channels small {
		margin-left: var(--space-1);
		font-size: var(--text-xs);
	}
	.groups {
		color: var(--color-text-muted);
		max-width: 14rem;
	}
	.line {
		display: block;
		font-size: var(--text-xs);
	}
	.bad {
		color: var(--color-danger);
	}
	.warn {
		color: var(--color-warning);
	}
	.tabs .dot.success {
		color: var(--color-success);
	}
	.tabs .dot.danger {
		color: var(--color-danger);
	}
	.tabs .dot.warning {
		color: var(--color-warning);
	}
	.pager .spacer {
		width: 6rem;
	}
</style>
