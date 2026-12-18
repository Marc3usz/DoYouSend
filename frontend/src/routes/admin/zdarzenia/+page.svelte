<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import {
		discardChannel,
		reprocessInboundEvent,
		resumeChannel,
		type InboundEvent,
		type InboundEventState
	} from '$lib/api/conversations';
	import type { Channel } from '$lib/api/recipients';
	import Icon from '$lib/components/Icon.svelte';
	import { askConfirm, toast } from '$lib/components/feedback.svelte';
	import { dateTimeText } from '$lib/format/text';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();

	const stateLabels: Record<InboundEventState, string> = {
		pending: 'Czeka',
		retry: 'Ponawiane',
		done: 'Przetworzone',
		dead: 'Nieprzetworzone'
	};
	const kindLabels: Record<InboundEvent['kind'], string> = {
		status: 'Status doręczenia',
		inbound_sms: 'Odpowiedź SMS',
		inbound_email: 'Odpowiedź e-mail'
	};
	const providerLabels: Record<string, string> = {
		smsplanet: 'SMSPlanet',
		sendgrid: 'SendGrid',
		simulator: 'Symulacja'
	};
	const tone: Record<InboundEventState, string> = {
		pending: 'info',
		retry: 'warning',
		done: 'success',
		dead: 'danger'
	};
	const channelLabels: Record<Channel, string> = { email: 'E-mail', sms: 'SMS' };

	const pages = $derived(
		data.events ? Math.max(1, Math.ceil(data.events.total / data.pageSize)) : 1
	);
	function pageHref(page: number): string {
		const q = new URLSearchParams();
		if (data.state) q.set('stan', data.state);
		if (page > 1) q.set('strona', String(page));
		return q.size > 0 ? `?${q}` : '/admin/zdarzenia';
	}

	let busy = $state(false);

	async function reprocess(e: InboundEvent) {
		busy = true;
		try {
			await reprocessInboundEvent(e.id);
			toast('Zdarzenie wróciło do kolejki.');
			await invalidateAll();
		} catch {
			toast('Nie udało się ponowić zdarzenia.', 'error');
		} finally {
			busy = false;
		}
	}

	async function resume(ch: Channel) {
		if (
			!(await askConfirm({
				title: `Wznowić wysyłkę: ${channelLabels[ch]}?`,
				message:
					'Wstrzymane wiadomości wyjdą od razu. Zrób to po poprawieniu ustawień operatora — inaczej kanał zatrzyma się ponownie.',
				confirmLabel: 'Wznów'
			}))
		) {
			return;
		}
		try {
			await resumeChannel(ch);
			toast('Wysyłka wznowiona.');
			await invalidateAll();
		} catch {
			toast('Nie udało się wznowić wysyłki.', 'error');
		}
	}

	async function discard(ch: Channel) {
		if (
			!(await askConfirm({
				title: `Odrzucić zaległe wiadomości: ${channelLabels[ch]}?`,
				message:
					'Wiadomości czekające na tym kanale zostaną oznaczone jako nieudane, a kanał ruszy dla nowych. Użyj tego, gdy czekające wiadomości nie mogą wyjść (np. nadawcy nie da się już użyć). Wysyłki z historii można potem ponowić.',
				confirmLabel: 'Odrzuć i wznów',
				tone: 'danger'
			}))
		) {
			return;
		}
		try {
			const n = await discardChannel(ch);
			toast(`Odrzucono wiadomości: ${n}. Kanał wznowiony.`);
			await invalidateAll();
		} catch {
			toast('Nie udało się odrzucić wiadomości.', 'error');
		}
	}
</script>

<svelte:head>
	<title>Zdarzenia od operatorów — DoYouSend</title>
</svelte:head>

<a class="back" href="/admin"><Icon name="arrow-left" /> Panel administratora</a>

<div class="page-head">
	<div>
		<h1>Zdarzenia od operatorów</h1>
		<p class="lead">
			Wszystko, co przysyłają bramki: statusy doręczeń i odpowiedzi. Każde zdarzenie jest najpierw
			zapisywane, a potem przetwarzane — nieudane są ponawiane, a te, których nie dało się
			przetworzyć, czekają tutaj na ponowienie.
		</p>
	</div>
</div>

{#if data.pauses && data.pauses.length > 0}
	<section class="card paused" aria-labelledby="pauses-heading">
		<h2 id="pauses-heading"><Icon name="alert-triangle" size={18} /> Wstrzymana wysyłka</h2>
		<p class="hint">
			Operator odrzucił klucz API albo nadawcę, więc kanał się zatrzymał, zamiast oznaczać wszystkie
			wiadomości jako nieudane. Popraw <a href="/admin/ustawienia">ustawienia</a> i wznów.
		</p>
		<ul>
			{#each data.pauses as p (p.channel)}
				<li>
					<strong>{channelLabels[p.channel]}</strong> ({providerLabels[p.provider] ?? p.provider})
					od
					{dateTimeText(p.pausedAt)} — <code>{p.reasonCode}</code>
					<button type="button" class="small" onclick={() => resume(p.channel)}>Wznów</button>
					<button type="button" class="small ghost" onclick={() => discard(p.channel)}
						>Odrzuć zaległe i wznów</button
					>
				</li>
			{/each}
		</ul>
	</section>
{:else if data.pauses === null}
	<p class="error" role="alert">Nie udało się sprawdzić, czy wysyłka jest wstrzymana.</p>
{/if}

<nav class="tabs" aria-label="Stan zdarzeń">
	<a href="/admin/zdarzenia" aria-current={data.state ? undefined : 'page'}>Wszystkie</a>
	{#each ['dead', 'retry', 'pending', 'done'] as const as s (s)}
		<a href="?stan={s}" aria-current={data.state === s ? 'page' : undefined}>
			<span class="dot {tone[s]}" aria-hidden="true"></span>
			{stateLabels[s]}
			{#if s === 'dead' && data.events && data.events.deadCount > 0}({data.events.deadCount}){/if}
			{#if s === 'retry' && data.events && data.events.retryCount > 0}({data.events
					.retryCount}){/if}
		</a>
	{/each}
</nav>

{#if data.failed}
	<p class="error" role="alert">Nie udało się wczytać zdarzeń. Odśwież stronę.</p>
{:else if data.events && data.events.items.length === 0}
	<div class="empty">
		<Icon name="inbox" size={24} />
		<p>Brak zdarzeń{data.state ? ' w tym stanie' : ''}.</p>
	</div>
{:else if data.events}
	<table class="stack">
		<thead>
			<tr>
				<th scope="col">Odebrano</th>
				<th scope="col">Rodzaj</th>
				<th scope="col">Stan</th>
				<th scope="col">Wynik</th>
				<th scope="col"><span class="visually-hidden">Akcje</span></th>
			</tr>
		</thead>
		<tbody>
			{#each data.events.items as e (e.id)}
				<tr>
					<td class="when" data-label="Odebrano">{dateTimeText(e.receivedAt)}</td>
					<td class="stack-lead">
						{kindLabels[e.kind] ?? e.kind}
						<small class="line">{providerLabels[e.provider] ?? e.provider} · #{e.id}</small>
					</td>
					<td data-label="Stan">
						<span class="badge {tone[e.state]}">
							<span class="dot" aria-hidden="true"></span>
							{stateLabels[e.state]}
						</span>
						{#if e.attempts > 1}<small class="line">prób: {e.attempts}</small>{/if}
					</td>
					<td data-label="Wynik" class="result">
						{#if e.lastError}<span class="bad">{e.lastError}</span>
						{:else if e.resultRef}<span class="muted">{e.resultRef}</span>
						{:else}—{/if}
					</td>
					<td>
						{#if e.state === 'dead' || e.state === 'retry'}
							<button type="button" class="small" disabled={busy} onclick={() => reprocess(e)}>
								<Icon name="rotate-ccw" size={14} /> Przetwórz ponownie
							</button>
						{/if}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>

	{#if pages > 1}
		<nav class="pager" aria-label="Strony zdarzeń">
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
	.paused {
		border-color: var(--color-warning);
	}
	.paused ul {
		margin: var(--space-2) 0 0;
		padding-left: var(--space-4);
	}
	.paused li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
	}
	.when {
		white-space: nowrap;
		color: var(--color-text-muted);
	}
	.line {
		display: block;
		font-size: var(--text-xs);
		color: var(--color-text-muted);
	}
	.result {
		max-width: 22rem;
		overflow-wrap: anywhere;
		font-size: var(--text-sm);
	}
	.bad {
		color: var(--color-danger);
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
