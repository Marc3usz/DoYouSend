<script lang="ts">
	import { onDestroy, onMount, tick, untrack } from 'svelte';
	import { afterNavigate } from '$app/navigation';
	import {
		getThread,
		markRead,
		sendReply,
		setOptOut,
		simulateAnswer,
		updateConversation,
		type Thread
	} from '$lib/api/conversations';
	import { errorBody } from '$lib/api/errors';
	import type { Channel } from '$lib/api/recipients';
	import Icon from '$lib/components/Icon.svelte';
	import { askConfirm, toast } from '$lib/components/feedback.svelte';
	import { onInboxRefresh, refreshInbox } from '$lib/inbox/refresh';
	import { newIdempotencyKey } from '../../wiadomosci/send';
	import type { PageProps } from './$types';
	import { archive, changeState, listHref, putBackUnread } from '../actions';
	import { listedConversations } from '../context';
	import {
		channelLabels,
		dateTimeText,
		defaultReplyChannel,
		deliveryText,
		hasQuote,
		personText,
		replyChannels,
		shownBody,
		stateLabels
	} from '../format';
	import { draftOf, keepDraft } from './drafts.svelte';

	let { data }: Pick<PageProps, 'data'> = $props();

	// Replaced by a fresher copy after a reply or a poll, until the page loads again.
	// Two steps on purpose: `data` is also renewed when only the list loads, which
	// must not bring the older copy of the thread back.
	const loaded = $derived(data.thread);
	let thread = $derived(loaded);
	// The component is created anew for every conversation (+page.svelte).
	const id = untrack(() => data.thread.id);

	const listed = listedConversations();
	let gone = false;
	onDestroy(() => (gone = true));

	let round = 0;
	async function refresh() {
		const mine = ++round;
		const fresh = await getThread(id);
		// A slower, older answer must not replace a newer one.
		if (!gone && mine === round) thread = fresh;
	}
	onMount(() => onInboxRefresh(refresh));

	/** Reading the thread takes it off the unread ones in the list and the menu. */
	async function read() {
		try {
			await markRead(id);
			await refreshInbox();
		} catch {
			// It stays unread; nothing is lost.
		}
	}
	onMount(() => void read());

	// The latest message is what somebody came for.
	let list = $state<HTMLOListElement | null>(null);
	afterNavigate(({ type }) => {
		if (type === 'popstate') return;
		window.scrollTo(0, 0);
		showLatest('instant');
	});
	function showLatest(behavior: ScrollBehavior) {
		const last = list?.lastElementChild;
		if (!last) return;
		const box = last.getBoundingClientRect();
		if (box.top >= 0 && box.bottom <= innerHeight) return;
		last.scrollIntoView({ block: box.height > innerHeight / 2 ? 'start' : 'center', behavior });
	}

	// New answers show up on their own, whatever brought them: the regular refresh,
	// a reply just sent. They are announced instead of moving the page under
	// somebody who is typing, and stay unread until somebody had them in sight.
	const lastInbound = $derived(thread.messages.findLast((m) => m.direction === 'in')?.id);
	let known = untrack(() => lastInbound);
	let news = $state(false);
	let unseen = false;
	$effect(() => {
		if (lastInbound === known) return;
		known = lastInbound;
		news = true;
		unseen = true;
	});
	function seen() {
		if (!unseen) return;
		unseen = false;
		void read();
	}
	/** Somebody is at the computer; what is in the window counts as seen. */
	function atWork() {
		if (!unseen) return;
		const box = list?.querySelector(`[data-message="${known}"]`)?.getBoundingClientRect();
		if (box && box.top < innerHeight && box.bottom > 0) seen();
	}
	async function showNews() {
		news = false;
		seen();
		await tick();
		showLatest('smooth');
	}

	// While a reply is on its way, its status is checked every few seconds; one that
	// waits longer (a paused channel) follows with the regular refresh.
	const isWaiting = (t: Thread) =>
		t.messages.some((m) =>
			(m.deliveries ?? []).some((d) => d.status === 'queued' || d.status === 'sending')
		);
	let checks = 0;
	$effect(() => {
		if (!isWaiting(thread) || checks >= 10) return;
		const timer = setTimeout(() => {
			checks++;
			void refresh().catch(() => {});
		}, 3000);
		return () => clearTimeout(timer);
	});

	// --- reply -------------------------------------------------------------

	const options = $derived(replyChannels(thread));
	let picked = $state<Channel | 'auto'>('auto');
	const channel = $derived(picked === 'auto' ? defaultReplyChannel(thread) : picked);
	let replyError = $state<string | null>(null);
	// Kept when another conversation opens; the same object comes back with it.
	const draft = untrack(() => draftOf(data.me, id));
	onMount(() => keepDraft(data.me, id, draft));

	async function onReply(event: SubmitEvent) {
		event.preventDefault();
		if (!channel || draft.sending) return;
		if (!draft.body.trim()) {
			replyError = 'Napisz odpowiedź.';
			return;
		}
		draft.sending = true;
		replyError = null;
		const by = channel;
		try {
			// The body goes exactly as typed: never trimmed or reformatted.
			await sendReply(id, { body: draft.body, channels: [by] }, draft.key);
			draft.sent();
			checks = 0;
			toast(by === 'sms' ? 'Odpowiedź SMS wysłana.' : 'Odpowiedź e-mail wysłana.');
		} catch (err) {
			const code = errorBody(err)?.code;
			// An earlier version did go out although we saw an error. This text is a
			// new reply then, but only its author can say whether to send it as well.
			if (code === 'idempotency_conflict') draft.key = newIdempotencyKey();
			replyError =
				code === 'idempotency_conflict'
					? 'Wcześniejsza wersja tej odpowiedzi już wyszła, widać ją w rozmowie. Jeśli chcesz wysłać także tę, naciśnij „Wyślij” jeszcze raz.'
					: code === 'invalid_input'
						? 'Napisz odpowiedź.'
						: code === 'opted_out'
							? 'Ta osoba zrezygnowała z tego kanału. Wybierz inny.'
							: code === 'no_channel'
								? 'Brak kontaktu na tym kanale. Wybierz inny.'
								: code === 'too_long'
									? 'Odpowiedź jest za długa na SMS. Skróć ją albo wyślij e-mailem.'
									: 'Nie udało się wysłać odpowiedzi. Spróbuj ponownie — nic nie wyjdzie dwa razy.';
			// Somebody who already opened another conversation would not see it.
			if (gone) toast(`${personText(thread)}: ${replyError} Treść czeka w rozmowie.`, 'error');
		} finally {
			draft.sending = false;
		}
		await refreshInbox();
	}

	function onKey(e: KeyboardEvent) {
		if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
			(e.currentTarget as HTMLTextAreaElement).form?.requestSubmit();
		}
	}

	// --- state, owner, opt-out ----------------------------------------------

	let busy = $state(false);

	/** Runs an action with the buttons off. */
	async function during(action: () => Promise<unknown>) {
		busy = true;
		try {
			await action();
		} finally {
			busy = false;
		}
	}

	async function assign(ownerId: string) {
		const name = data.staff.find((s) => s.id === ownerId)?.fullName ?? 'kolejki administratora';
		if (
			!(await askConfirm({
				title: ownerId ? `Przekazać rozmowę: ${name}?` : 'Zostawić rozmowę bez opiekuna?',
				message: ownerId
					? 'Nowy opiekun zobaczy całą historię tej rozmowy i będzie dostawał odpowiedzi.'
					: 'Rozmowa trafi do kolejki „Do przypisania”.',
				confirmLabel: 'Przekaż'
			}))
		) {
			thread = { ...thread };
			return;
		}
		busy = true;
		try {
			await updateConversation(thread.id, { ownerId });
			toast('Rozmowa przekazana.');
			await refreshInbox();
		} catch (err) {
			toast(
				errorBody(err)?.code === 'conflict'
					? 'Ta osoba ma już otwartą rozmowę z wybranym nauczycielem — zamknij jedną z nich.'
					: 'Nie udało się przekazać rozmowy.',
				'error'
			);
			thread = { ...thread };
		} finally {
			busy = false;
		}
	}

	async function toggleOptOut(ch: Channel, optedOut: boolean) {
		if (!thread.recipientId) return;
		if (
			!(await askConfirm({
				title: optedOut
					? `Wypisać tę osobę z ${ch === 'sms' ? 'SMS-ów' : 'e-maili'}?`
					: `Przywrócić ${ch === 'sms' ? 'SMS-y' : 'e-maile'} tej osobie?`,
				message: optedOut
					? 'Nie dostanie już wiadomości tym kanałem, także w wysyłkach do grup.'
					: 'Zrób to tylko na wyraźną prośbę tej osoby — wypisała się sama.',
				confirmLabel: optedOut ? 'Wypisz' : 'Przywróć',
				tone: optedOut ? 'default' : 'danger'
			}))
		) {
			return;
		}
		try {
			await setOptOut(thread.recipientId, ch, optedOut);
			toast(optedOut ? 'Zapisano rezygnację.' : 'Kanał przywrócony.');
			await refreshInbox();
		} catch {
			toast('Nie udało się zmienić zgody.', 'error');
		}
	}

	// --- DRY_RUN simulator (administrators) -----------------------------------

	let simChannel = $state<Channel>('sms');
	let simText = $state('');
	let simulating = $state(false);

	async function onSimulate(event: SubmitEvent) {
		event.preventDefault();
		if (!simText.trim()) return;
		simulating = true;
		try {
			await simulateAnswer({ conversationId: thread.id, channel: simChannel, text: simText });
			simText = '';
			toast('Odpowiedź zasymulowana. Pojawi się za chwilę.', 'info');
			setTimeout(refreshInbox, 1500);
		} catch {
			toast('Nie udało się zasymulować odpowiedzi (brak kontaktu na tym kanale?).', 'error');
		} finally {
			simulating = false;
		}
	}

	let expanded = $state<Record<string, boolean>>({});
</script>

<svelte:window onpointerdown={atWork} onkeydown={atWork} onwheel={atWork} />

<svelte:head>
	<title>{personText(thread)} — Skrzynka — DoYouSend</title>
</svelte:head>

<a class="back" href={listHref()}><Icon name="arrow-left" /> Skrzynka</a>

<div class="page-head">
	<div>
		<h1>{personText(thread)}</h1>
		<p class="lead">
			<span class="badge">{stateLabels[thread.state]}</span>
			{#if thread.ownerName}
				Opiekun: {thread.ownerName}{thread.autoAssigned ? ' (przypisany automatycznie)' : ''}
			{:else}
				Bez opiekuna — w kolejce administratora
			{/if}
		</p>
	</div>
	<div class="actions">
		{#if thread.state === 'open'}
			<button
				type="button"
				class="small"
				disabled={busy}
				onclick={() => during(() => changeState(thread, 'closed'))}
				><Icon name="check" /> Zamknij</button
			>
		{:else}
			<button
				type="button"
				class="small"
				disabled={busy}
				onclick={() => during(() => changeState(thread, 'open'))}>Otwórz ponownie</button
			>
		{/if}
		{#if thread.state !== 'archived'}
			<button
				type="button"
				class="ghost small"
				disabled={busy}
				onclick={() => during(() => archive(thread, listed()))}
				><Icon name="archive" /> Do archiwum</button
			>
		{/if}
		{#if thread.lastInboundAt}
			<button
				type="button"
				class="ghost small"
				disabled={busy}
				title="Wróć do tej odpowiedzi później"
				onclick={() => during(() => putBackUnread(thread))}
				><Icon name="mail-dot" /> Nieprzeczytane</button
			>
		{/if}
	</div>
</div>

{#if thread.unknownAddress && !thread.recipientId}
	<p class="notice">
		Nadawca spoza bazy: <strong>{thread.unknownAddress}</strong>. Odpowiedź z aplikacji nie jest
		możliwa — skontaktuj się inną drogą albo dodaj tę osobę do odbiorców.
	</p>
{/if}

{#if data.isAdmin}
	<section class="card admin">
		<label>
			Opiekun rozmowy
			<select
				value={thread.ownerId ?? ''}
				disabled={busy}
				onchange={(e) => assign(e.currentTarget.value)}
			>
				<option value="">— bez opiekuna (kolejka administratora) —</option>
				{#each data.staff as s (s.id)}
					<option value={s.id}>{s.fullName}</option>
				{/each}
			</select>
		</label>
		{#if thread.recipientId}
			<div class="optout">
				<span>Zgody:</span>
				{#each ['sms', 'email'] as const as ch (ch)}
					{@const out = ch === 'sms' ? thread.smsOptedOut : thread.emailOptedOut}
					<button type="button" class="small ghost" onclick={() => toggleOptOut(ch, !out)}>
						{channelLabels[ch]}: {out ? 'wypisany — przywróć' : 'aktywny — wypisz'}
					</button>
				{/each}
			</div>
		{/if}
	</section>
{/if}

<ol class="messages" bind:this={list}>
	{#each thread.messages as m (m.id)}
		<li class={m.direction} data-message={m.id}>
			<div class="bubble">
				<header>
					{#if m.direction === 'in'}
						<Icon name={m.channel === 'sms' ? 'smartphone' : 'mail'} size={14} />
						<span>{personText(thread)}</span>
					{:else if m.kind === 'campaign'}
						<Icon name="send" size={14} />
						<span>
							Wysyłka{m.authorName ? ` (${m.authorName})` : ''}{m.subject ? `: ${m.subject}` : ''}
						</span>
						{#if m.campaignId}<a href="/historia/{m.campaignId}">szczegóły</a>{/if}
					{:else}
						<Icon name="corner-up-left" size={14} />
						<span>{m.authorName ?? 'Odpowiedź'}</span>
					{/if}
					<time datetime={m.createdAt}>{dateTimeText(m.createdAt)}</time>
				</header>
				{#if m.redacted}
					<p class="muted">Treść usunięta zgodnie z zasadami przechowywania danych.</p>
				{:else}
					<p class="body">{expanded[m.id] ? m.body : shownBody(m)}</p>
					{#if hasQuote(m)}
						<button
							type="button"
							class="link small"
							onclick={() => (expanded[m.id] = !expanded[m.id])}
						>
							{expanded[m.id] ? 'Ukryj cytat' : 'Pokaż całą wiadomość z cytatem'}
						</button>
					{/if}
				{/if}
				{#if m.attachments?.length}
					<p class="hint">
						Załączniki (nie są przechowywane): {m.attachments.map((a) => a.name).join(', ')}
					</p>
				{/if}
				{#if m.deliveries?.length}
					<footer>
						{#each m.deliveries as d (d.channel)}
							<span class="delivery {d.status}" title={d.error ?? ''}>
								<Icon name={d.channel === 'sms' ? 'smartphone' : 'mail'} size={12} />
								{deliveryText(d)}
							</span>
						{/each}
					</footer>
				{/if}
			</div>
		</li>
	{/each}
</ol>

<div class="news" role="status">
	{#if news}
		<button type="button" class="primary small" onclick={showNews}
			><Icon name="mail-dot" /> Nowa odpowiedź</button
		>
	{/if}
</div>

{#if thread.recipientId}
	<form class="card composer" onsubmit={onReply}>
		<label for="reply">Odpowiedź</label>
		<textarea
			id="reply"
			bind:value={draft.body}
			rows="4"
			placeholder="Napisz odpowiedź…"
			onkeydown={onKey}
			disabled={!channel}
			readonly={draft.sending}
		></textarea>
		<div class="row">
			<fieldset>
				<legend class="visually-hidden">Kanał odpowiedzi</legend>
				<label>
					<input type="radio" bind:group={picked} value="auto" />
					automatycznie{channel && picked === 'auto' ? ` (${channelLabels[channel]})` : ''}
				</label>
				{#each options as o (o.channel)}
					<label title={o.why ?? ''} class:off={o.why}>
						<input type="radio" bind:group={picked} value={o.channel} disabled={!!o.why} />
						{channelLabels[o.channel]}{o.why ? ` — ${o.why}` : ''}
					</label>
				{/each}
			</fieldset>
			<button type="submit" class="primary" disabled={draft.sending || !channel}>
				<Icon name="send" />
				{draft.sending ? 'Wysyłanie…' : 'Wyślij'}
			</button>
		</div>
		{#if !channel}
			<p class="error">Z tą osobą nie da się skontaktować żadnym kanałem.</p>
		{/if}
		{#if replyError}<p class="error" role="alert">{replyError}</p>{/if}
		<p class="hint">Ctrl+Enter wysyła. Treść idzie dokładnie tak, jak ją napiszesz.</p>
	</form>
{/if}

{#if data.isAdmin && data.dryRun}
	<form class="card sim" onsubmit={onSimulate}>
		<h2>Symulacja odpowiedzi (tryb testowy)</h2>
		<p class="hint">
			DRY_RUN jest włączony, więc nikt naprawdę nie odpowie. Ta odpowiedź przejdzie tę samą drogę co
			prawdziwa (przypisanie do rozmowy, powiadomienia, „STOP”).
		</p>
		<div class="row">
			<select bind:value={simChannel}>
				<option value="sms">SMS</option>
				<option value="email">e-mail</option>
			</select>
			<input bind:value={simText} placeholder="np. Dziękuję, będę. albo STOP" maxlength="500" />
			<button type="submit" disabled={simulating || !simText.trim()}>Symuluj</button>
		</div>
	</form>
{/if}

<style>
	/* The list is right beside the thread, except on a narrow screen. */
	@media (min-width: 60.01rem) {
		.back {
			display: none;
		}
	}
	.page-head h1 {
		font-size: var(--text-xl);
	}
	.messages li {
		scroll-margin: calc(var(--header-height) + var(--space-4)) 0 var(--space-4);
	}
	.news {
		position: sticky;
		bottom: var(--space-4);
		z-index: 5;
		display: flex;
		justify-content: center;
	}
	.lead .badge {
		margin-right: var(--space-2);
	}
	.admin {
		padding: var(--space-3) var(--space-4);
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-4);
		align-items: flex-end;
	}
	.admin label {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	.optout {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-sm);
		color: var(--color-text-muted);
	}
	.messages {
		list-style: none;
		margin: var(--space-4) 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	.messages li {
		display: flex;
	}
	.messages li.out {
		justify-content: flex-end;
	}
	.bubble {
		max-width: min(40rem, 90%);
		border: 1px solid var(--color-border);
		border-radius: var(--radius-lg);
		padding: var(--space-3) var(--space-4);
		background: var(--color-surface);
	}
	.out .bubble {
		background: var(--color-surface-muted);
	}
	.bubble header {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-sm);
		color: var(--color-text-muted);
		margin-bottom: var(--space-2);
	}
	/* Keeps the icon and a long subject on one line. */
	@media (max-width: 40rem) {
		.bubble header span {
			flex: 1 1 8rem;
		}
	}
	.bubble header time {
		margin-left: auto;
	}
	.body {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		margin: 0;
	}
	.bubble footer {
		display: flex;
		gap: var(--space-3);
		margin-top: var(--space-2);
		font-size: var(--text-xs);
		color: var(--color-text-muted);
	}
	.delivery {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
	}
	.delivery.failed,
	.delivery.unknown {
		color: var(--color-danger);
	}
	.delivery.delivered {
		color: var(--color-success);
	}
	.composer textarea {
		width: 100%;
		margin: var(--space-2) 0;
	}
	.row {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-3);
		align-items: center;
		justify-content: space-between;
	}
	fieldset {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-3);
		border: 0;
		margin: 0;
		padding: 0;
		font-size: var(--text-sm);
	}
	fieldset label {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
	}
	fieldset .off {
		color: var(--color-text-faint);
	}
	.sim .row input {
		flex: 1 1 14rem;
	}
	.sim h2 {
		font-size: var(--text-base);
	}
</style>
