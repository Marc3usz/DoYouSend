<script lang="ts">
	import { getBatch, retryBatch, type BatchDetail } from '$lib/api/batches';
	import { errorBody } from '$lib/api/errors';
	import { batchModeText, batchTitle, channelModeOf, usesChannel } from '$lib/format/batches';
	import {
		costText,
		dateTimeText,
		plural,
		recipientsText,
		repliesText,
		smsText
	} from '$lib/format/text';
	import type { DeliveryStatus } from '$lib/api/batches';
	import Icon from '$lib/components/Icon.svelte';
	import { askConfirm, toast } from '$lib/components/feedback.svelte';
	import type { PageProps } from './$types';
	import {
		batchStatusLabels,
		deliveryOf,
		deliveryText,
		excludedText,
		fromText,
		stillSending,
		rawFailureReason,
		refreshEveryMs,
		timesText,
		unreachableText
	} from '../format';

	let { data }: PageProps = $props();

	// Fresher copy of the batch fetched by the poll or returned by a retry. The
	// page load (with the excluded names) does not run again for that.
	let live = $state<BatchDetail | null>(null);
	const batch = $derived(live && live.id === data.batch.id ? live : data.batch);

	const mode = $derived(channelModeOf(batch.channels));
	const usesEmail = $derived(usesChannel(batch.channels, 'email', batch.respectPreferences));
	const usesSms = $derived(usesChannel(batch.channels, 'sms', batch.respectPreferences));
	const excludedCount = $derived(batch.excludedRecipientIds?.length ?? 0);
	const retriedCount = $derived(
		batch.recipients.reduce((sum, r) => sum + r.deliveries.filter((d) => d.attempts > 1).length, 0)
	);
	// Older backends do not split failures; a plain retry then covers them all.
	const retryable = $derived(batch.retryableCount ?? batch.failedCount);
	const uncertain = $derived(batch.uncertainCount ?? 0);

	// Following preferences, a person reached on one channel skipped the other on
	// purpose ("nie dotyczy"); only someone partial or unreachable lacks a contact.
	function channelUsedFor(r: BatchDetail['recipients'][number], used: boolean): boolean {
		if (!batch.respectPreferences) return used;
		return r.unreachable || r.partial;
	}

	let onlyFailed = $state(false);
	const shownRecipients = $derived(
		onlyFailed
			? batch.recipients.filter((r) => r.deliveries.some((d) => d.status === 'failed'))
			: batch.recipients
	);

	let retrying = $state(false);
	let retryError = $state<string | null>(null);
	let expandedBodies = $state<Record<string, boolean>>({});

	// Messages held back by DRY_RUN or taken by the fake SMS gateway: "sent" there
	// only means recorded, so the page says so plainly.
	const allDeliveries = $derived(batch.recipients.flatMap((r) => r.deliveries));
	const deliveryCount = $derived(allDeliveries.length);
	const simulatedCount = $derived(allDeliveries.filter((d) => d.simulated).length);

	const deliveryTone: Record<DeliveryStatus, string> = {
		pending: 'warning',
		sending: 'warning',
		sent: 'info',
		delivered: 'success',
		failed: 'danger'
	};
	const statusTone = $derived(
		batch.status === 'done'
			? 'success'
			: batch.status === 'done_with_errors'
				? 'danger'
				: batch.status === 'running'
					? 'warning'
					: ''
	);

	function toggleBody(id: string) {
		expandedBodies[id] = !expandedBodies[id];
	}

	async function onRetry(includeUncertain: boolean) {
		if (
			includeUncertain &&
			!(await askConfirm({
				title: 'Ponowić także niepewne wiadomości?',
				message:
					'Niepewne wiadomości mogły już dotrzeć do odbiorców — operator nie potwierdził ani wysłania, ani błędu. Ponowienie może sprawić, że część osób dostanie wiadomość dwa razy.',
				confirmLabel: 'Ponów także niepewne',
				tone: 'danger'
			}))
		) {
			return;
		}
		retrying = true;
		retryError = null;
		try {
			live = await retryBatch(batch.id, { includeUncertain });
			toast('Ponowienie uruchomione. Statusy odświeżą się same.');
		} catch (err) {
			const body = errorBody(err);
			if (body?.code === 'no_failed_deliveries') {
				retryError = 'Brak nieudanych wiadomości do ponowienia.';
			} else if (body?.code === 'batch_running') {
				retryError = 'Wysyłka jest w trakcie — poczekaj, aż się zakończy.';
			} else if (body?.code === 'sender_not_allowed') {
				retryError =
					'Autor tej wysyłki nie może już wysyłać z jej adresu nadawcy (np. administrator cofnął dostęp do skrzynki). Użyj jej jako podstawy nowej wiadomości i wybierz innego nadawcę.';
			} else {
				retryError = 'Nie udało się uruchomić ponowienia. Spróbuj ponownie.';
			}
		} finally {
			retrying = false;
		}
	}

	$effect(() => {
		const every = refreshEveryMs(batch, Date.now());
		if (every === null) return;
		const id = batch.id;
		// One reload per batch change: the new answer re-runs this effect and picks the
		// next interval (or stops once nothing is waiting).
		const timer = setTimeout(async () => {
			try {
				live = await getBatch(id);
			} catch {
				// Keep the last statuses and try again after the same pause.
				live = live ? { ...live } : { ...data.batch };
			}
		}, every);
		return () => clearTimeout(timer);
	});
</script>

<svelte:head>
	<title>{batchTitle(batch)} — Historia — DoYouSend</title>
</svelte:head>

<a class="back" href="/historia"><Icon name="arrow-left" /> Historia wysyłek</a>
<div class="page-head">
	<div>
		<h1>{batchTitle(batch)}</h1>
		<p class="status-line">
			<span class="badge {statusTone}">
				<span class="dot" class:live={stillSending(batch.status)} aria-hidden="true"></span>
				{batchStatusLabels[batch.status]}
			</span>
			{#if stillSending(batch.status)}<span class="hint">Odświeża się samo</span>{/if}
		</p>
	</div>
	<div class="actions">
		<a href="/wiadomosci?kopia={batch.id}" class="button"
			><Icon name="copy" /> Użyj jako podstawy nowej wiadomości</a
		>
		{#if !stillSending(batch.status)}
			{#if retryable > 0}
				<button
					type="button"
					class="primary"
					onclick={() => onRetry(false)}
					disabled={retrying}
					aria-busy={retrying}
				>
					{#if retrying}<span class="spinner" aria-hidden="true"></span>{:else}<Icon
							name="refresh"
						/>{/if}
					Ponów nieudane ({retryable})
				</button>
			{/if}
			{#if uncertain > 0}
				<button type="button" onclick={() => onRetry(true)} disabled={retrying}>
					Ponów także niepewne ({uncertain})
				</button>
			{/if}
		{/if}
	</div>
</div>

{#if simulatedCount > 0}
	<div class="alert-warning simulated" role="status">
		<p>
			<strong>Wysyłka testowa — nic nie wyszło do odbiorców.</strong>
			{simulatedCount === deliveryCount
				? 'Wszystkie wiadomości'
				: `${simulatedCount} z ${deliveryCount} wiadomości`} zatrzymał tryb testowy (DRY_RUN) albo testowa
			bramka SMS, więc u operatora (SendGrid, SMSAPI) ich nie zobaczysz. Prawdziwą wysyłkę włącza administrator
			w <a href="/admin/ustawienia">Ustawieniach wysyłki</a>.
		</p>
	</div>
{/if}

{#if retryError}
	<p class="error" role="alert">{retryError}</p>
{/if}
{#if uncertain > 0 && !stillSending(batch.status)}
	<p class="hint uncertain">
		Niepewne to wiadomości, o których operator nie dał jednoznacznej odpowiedzi — mogły dotrzeć.
		Ponawiaj je tylko wtedy, gdy wiesz, że odbiorcy ich nie dostali.
	</p>
{/if}

<div class="overview">
	<section class="card facts" aria-label="Podsumowanie wysyłki">
		<dl>
			<dt>Kanały</dt>
			<dd>
				<span class="channels">
					<span class:off={!usesEmail}><Icon name="mail" /></span>
					<span class:off={!usesSms}><Icon name="smartphone" /></span>
					{batchModeText(batch)}
				</span>
				{#if mode !== 'both' && !batch.respectPreferences}
					<small class="warn">wysyłka jednym kanałem</small>
				{/if}
			</dd>
			{#if usesEmail}
				<dt>Nadawca e-maila</dt>
				<dd class="wrap">{fromText(batch.from)}</dd>
			{/if}
			<dt>Zatwierdzona przez</dt>
			<dd>{batch.createdBy.fullName}, {dateTimeText(batch.createdAt)}</dd>
			<dt>Zakończona</dt>
			<dd>{dateTimeText(batch.finishedAt)}</dd>
			<dt>Grupy</dt>
			<dd>{batch.groups.map((g) => g.name).join(', ') || '—'}</dd>
			{#if batch.recipientIds.length > 0}
				<dt>Wybrani ręcznie</dt>
				<dd>{recipientsText(batch.recipientIds.length)}</dd>
			{/if}
			<dt>Odbiorcy</dt>
			<dd>
				{recipientsText(batch.recipientCount)}
				{#if batch.failedCount > 0}
					· <span class="bad">{batch.failedCount} z błędem</span>
				{/if}
				{#if batch.partialCount > 0}
					· <span class="warn">{batch.partialCount} jednym kanałem</span>
				{/if}
			</dd>
			{#if excludedCount > 0}
				<dt>Wykluczeni z wysyłki</dt>
				<dd><span class="warn">{excludedText(excludedCount)}</span></dd>
			{/if}
			{#if usesSms}
				<dt>SMS</dt>
				<dd>{smsText(batch.totalSmsParts)}, {costText(batch.costMilli)}</dd>
			{/if}
			{#if batch.allowReplies !== undefined}
				<dt>Odpowiedzi</dt>
				<dd>
					{#if !batch.allowReplies}
						wyłączone dla tej wysyłki
					{:else if (batch.replyCount ?? 0) > 0}
						<a href="/skrzynka">{repliesText(batch.replyCount ?? 0)} w skrzynce</a>
					{:else}
						jeszcze nikt nie odpowiedział
					{/if}
				</dd>
			{/if}
			{#if (batch.retryCount ?? 0) > 0}
				<dt>Ponowienia</dt>
				<dd>
					{timesText(batch.retryCount ?? 0)}, ostatnio {dateTimeText(batch.lastRetryAt)}
				</dd>
			{/if}
			{#if retriedCount > 0}
				<dt>Wiadomości ponawiane</dt>
				<dd>
					{retriedCount}
					{plural(retriedCount, 'wiadomość wymagała', 'wiadomości wymagały', 'wiadomości wymagało')}
					więcej niż jednej próby
				</dd>
			{/if}
		</dl>
	</section>

	<section class="message" aria-labelledby="body-heading">
		<h2 id="body-heading">Treść</h2>
		<pre class="body">{batch.body}</pre>
	</section>
</div>

<div class="recipients-head">
	<h2>Odbiorcy</h2>
	{#if batch.recipients.length > 0 && batch.failedCount > 0}
		<div class="tabs" role="group" aria-label="Którzy odbiorcy">
			<button type="button" aria-pressed={!onlyFailed} onclick={() => (onlyFailed = false)}>
				Wszyscy <span class="count">{batch.recipients.length}</span>
			</button>
			<button type="button" aria-pressed={onlyFailed} onclick={() => (onlyFailed = true)}>
				Tylko z błędem <span class="count">{batch.failedCount}</span>
			</button>
		</div>
	{/if}
</div>

{#if batch.recipients.length === 0}
	<div class="empty"><p>Brak odbiorców</p></div>
{:else}
	<table>
		<thead>
			<tr>
				<th scope="col">Odbiorca</th>
				<th scope="col"><span class="th-icon"><Icon name="mail" /> E-mail</span></th>
				<th scope="col"><span class="th-icon"><Icon name="smartphone" /> SMS</span></th>
			</tr>
		</thead>
		<tbody>
			{#each shownRecipients as r (r.recipientId)}
				{@const email = deliveryOf(r, 'email')}
				{@const sms = deliveryOf(r, 'sms')}
				<tr>
					<td>
						{r.lastName}
						{r.firstName}
						{#if r.unreachable}
							<small class="line bad">{unreachableText(usesEmail, usesSms)}</small>
						{:else if r.renderedBody === null}
							<small class="line bad">brak danych do pola w treści</small>
						{:else if r.partial}
							<small class="line warn">tylko jeden kanał</small>
						{/if}
						{#if r.renderedBody && r.renderedBody !== batch.body}
							<button
								type="button"
								class="link btn-preview"
								aria-expanded={expandedBodies[r.recipientId] ?? false}
								onclick={() => toggleBody(r.recipientId)}
							>
								<Icon name="eye" />
								{expandedBodies[r.recipientId] ? 'Ukryj treść' : 'Spersonalizowana treść'}
							</button>
						{/if}
					</td>
					{#each [{ d: email, used: channelUsedFor(r, usesEmail) }, { d: sms, used: channelUsedFor(r, usesSms) }] as cell, i (i)}
						<td title={rawFailureReason(cell.d)}>
							<span class="delivery {cell.d ? deliveryTone[cell.d.status] : 'none'}">
								<span class="dot" aria-hidden="true"></span>
								{#if cell.d?.simulated && cell.d.status !== 'failed'}Tryb testowy: nie wysłano{:else}{deliveryText(
										cell.d,
										cell.used
									)}{/if}
							</span>
						</td>
					{/each}
				</tr>
				{#if expandedBodies[r.recipientId] && r.renderedBody}
					<tr class="preview-row">
						<td colspan="3">
							<span class="hint">Treść dla: {r.firstName} {r.lastName}</span>
							<pre class="preview-content">{r.renderedBody}</pre>
						</td>
					</tr>
				{/if}
			{:else}
				<tr><td colspan="3" class="muted">Nikt nie ma błędu.</td></tr>
			{/each}
		</tbody>
	</table>
{/if}

{#if data.excludedRecipients.length > 0}
	<section class="excluded-section" aria-labelledby="excluded-heading">
		<h2 id="excluded-heading">
			Wykluczeni z tej wysyłki <span class="muted">({data.excludedRecipients.length})</span>
		</h2>
		<p class="hint">
			Osoby z wybranych grup, które celowo wykluczono z tej wysyłki przed jej zatwierdzeniem.
		</p>
		<ul class="excluded-list">
			{#each data.excludedRecipients as person (person.id)}
				<li class="badge"><Icon name="user-x" size={12} /> {person.name}</li>
			{/each}
		</ul>
	</section>
{/if}

<style>
	.status-line {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		margin: var(--space-2) 0 0;
	}
	.dot.live {
		animation: live 1.6s var(--ease) infinite;
	}
	@keyframes live {
		50% {
			opacity: 0.3;
		}
	}
	.uncertain {
		max-width: 46rem;
		margin-top: calc(-1 * var(--space-3));
		margin-bottom: var(--space-4);
	}
	.overview {
		display: grid;
		grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
		gap: var(--space-5);
		align-items: start;
		margin-bottom: var(--space-5);
	}
	@media (max-width: 56rem) {
		.overview {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	.facts {
		margin: 0;
	}
	.facts dl {
		display: grid;
		grid-template-columns: max-content minmax(0, 1fr);
		gap: var(--space-2) var(--space-5);
		margin: 0;
	}
	.facts dt {
		color: var(--color-text-muted);
		font-size: var(--text-sm);
		padding-top: 0.0625rem;
	}
	.facts dd {
		margin: 0;
	}
	.facts dd small {
		display: block;
	}
	.wrap {
		overflow-wrap: anywhere;
	}
	.channels {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
	}
	.channels .off {
		opacity: 0.3;
	}
	.message h2 {
		margin: 0 0 var(--space-3);
		font-size: var(--text-base);
		color: var(--color-text-muted);
		font-weight: 500;
	}
	/* The stored message, as it went out: a sheet of paper. */
	.body {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		font: inherit;
		margin: 0;
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: var(--radius-lg);
		box-shadow: var(--shadow);
		padding: var(--space-5);
		line-height: 1.6;
	}
	.recipients-head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		margin: var(--space-6) 0 var(--space-3);
	}
	.recipients-head h2 {
		margin: 0;
	}
	.recipients-head .tabs {
		margin: 0;
	}
	.th-icon {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
	}
	.line {
		display: block;
		font-size: var(--text-xs);
	}
	.bad,
	td small.bad {
		color: var(--color-danger);
	}
	.warn,
	td small.warn {
		color: var(--color-warning);
	}
	.delivery {
		display: inline-flex;
		align-items: baseline;
		gap: var(--space-2);
		font-size: var(--text-sm);
	}
	.delivery .dot {
		transform: translateY(-0.0625rem);
	}
	.delivery.success .dot {
		color: var(--color-success);
	}
	.delivery.danger {
		color: var(--color-danger);
	}
	.delivery.warning .dot {
		color: var(--color-warning);
	}
	.delivery.info .dot {
		color: var(--color-primary);
	}
	.delivery.none {
		color: var(--color-text-faint);
	}
	.btn-preview {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
		margin-top: var(--space-1);
		font-size: var(--text-sm);
	}
	.preview-row td {
		background: var(--color-surface-muted);
	}
	.preview-content {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		font: inherit;
		margin: var(--space-2) 0 0;
		padding: var(--space-3) var(--space-4);
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
	}
	.excluded-section {
		margin-top: var(--space-6);
	}
	.excluded-list {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		list-style: none;
		margin: var(--space-3) 0 0;
		padding: 0;
	}
</style>
